// Package terminal keeps Bubble Tea's cell grid and the physical cursor aligned.
package terminal

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/charmbracelet/x/term"
	"golang.org/x/text/width"
)

// NewProgram uses the same grapheme widths as layout, including over SSH and
// on terminals that don't advertise Unicode core mode.
func NewProgram(m tea.Model, w io.Writer, opts ...tea.ProgramOption) *tea.Program {
	return NewProgramWithInput(m, os.Stdin, w, opts...)
}

// NewProgramWithInput shares terminal negotiation with standalone commands.
func NewProgramWithInput(m tea.Model, in io.Reader, w io.Writer, opts ...tea.ProgramOption) *tea.Program {
	filter := ImageSizeFilter()
	var probe *kittyProbe
	if f, ok := w.(term.File); ok && term.IsTerminal(f.Fd()) && os.Getenv("TERM") != "dumb" {
		out := frameOutput{File: f}
		if model, ok := m.(interface{ OutputPace() *OutputPace }); ok {
			out.pace = model.OutputPace()
		}
		var env tea.EnvMsg
		if out.pace != nil {
			// The first paint can precede EnvMsg and XTVERSION.
			env = tea.EnvMsg(os.Environ())
			out.pace.scroll.remote = remoteSession(env)
			if protectLightning(env, out.pace.scroll.remote) {
				out.pace.kittyText.Store(kittyUnknown)
			}
		}
		if tty, ok := in.(*os.File); ok && term.IsTerminal(tty.Fd()) {
			if out.pace != nil {
				out.pace.input = tty
				cols, rows, _ := term.GetSize(f.Fd())
				if text := newTextProbe(env, cols, rows); text != nil {
					out.text = text
					filter = text.filter(filter)
				}
			}
			probe = new(kittyProbe)
			in = &probeReader{inputReader: inputReader{tty, out.pace}, probe: probe}
		}
		if tty, ok := f.(*os.File); ok {
			filter = drainOnQuit(tty, out.pace, filter)
		}
		w = out
		m = startup{m}
	}
	// Preserve Bubble Tea's /dev/tty fallback when stdin is redirected.
	if in != os.Stdin {
		opts = append([]tea.ProgramOption{tea.WithInput(in)}, opts...)
	}
	install := func(p *tea.Program) {
		if probe != nil {
			filter = probe.filter(p, filter)
		}
		tea.WithFilter(filter)(p)
	}
	opts = append([]tea.ProgramOption{install}, opts...)
	return tea.NewProgram(m, append(opts, tea.WithOutput(w))...)
}

// The output adapter provides grapheme positioning. Report that capability to
// Bubble Tea before loading data: its default per-rune buffer can clip a row
// containing ZWJ emoji before Write ever sees the missing cells. The embedded
// Update returns the original model from the first update onward.
type startup struct{ tea.Model }

func (m startup) Init() tea.Cmd {
	return tea.Sequence(func() tea.Msg {
		return tea.ModeReportMsg{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeSet}
	}, m.Model.Init())
}

// ExecProcess gives interactive processes the real terminal. Passing
// our adapters to os/exec would put a pipe between the process and its TTY.
func ExecProcess(cmd *exec.Cmd, done tea.ExecCallback) tea.Cmd {
	if cmd.Stdin == nil && term.IsTerminal(os.Stdin.Fd()) {
		cmd.Stdin = os.Stdin
	}
	if cmd.Stdout == nil {
		cmd.Stdout = os.Stdout
	}
	return tea.ExecProcess(cmd, done)
}

// Keep the terminal descriptor visible for sizing and color detection.
type frameOutput struct {
	term.File
	pace *OutputPace
	text *textProbe
}

// OutputPace shares timing and ordering between terminal I/O and Bubble
// Tea's event loop. A slow frame can leave several inputs queued.
type OutputPace struct {
	scroll                       scrollOutput
	kittyText                    atomic.Uint32
	press                        readCount
	keyboard, syncMode           queryTiming
	partialRead                  atomic.Pointer[partialRead]
	queuedInput                  readCounts
	input                        *os.File
	started, reads, beforeResize atomic.Uint64
	presses, reports             readCounts
	wheel                        atomic.Pointer[time.Time]
	until                        atomic.Pointer[time.Time]
}

// queryTiming samples only the first exchange. A renderer may reissue
// the same request when an external editor returns control.
type queryTiming struct {
	sent      atomic.Pointer[time.Time]
	roundTrip atomic.Int64
}

func (q *queryTiming) observe(frame []byte, request string, now time.Time) {
	if q.sent.Load() == nil && bytes.Contains(frame, []byte(request)) {
		stamp := now
		q.sent.CompareAndSwap(nil, &stamp)
	}
}

func (q *queryTiming) reply() {
	if sent := q.sent.Load(); sent != nil {
		q.roundTrip.CompareAndSwap(0, int64(time.Since(*sent)))
	}
}

// WheelReady marks the most recent scroll layout available to the renderer.
// The writer may still be working on a previous frame.
func (p *OutputPace) WheelReady(start time.Time) {
	if p != nil {
		p.wheel.Store(&start)
	}
}

func (p *OutputPace) observe(wheel *time.Time, start, end time.Time) {
	const frame = time.Second / 60
	var delay time.Duration
	if elapsed := end.Sub(start); elapsed >= frame {
		delay = min(elapsed/2, 80*time.Millisecond)
	}
	// Layout and diffing can also stall input before a fast write. If
	// a wheel frame took at least 50 ms, allow one 60 Hz interval to
	// catch up. Ignore stale marks left by skipped, unchanged frames.
	if wheel != nil && start.Sub(*wheel) < time.Second && end.Sub(*wheel) >= 3*frame {
		delay = max(delay, frame)
	}
	if delay == 0 {
		return
	}
	until := end.Add(delay)
	p.until.Store(&until)
}

// Delay is zero outside the brief recovery period following a slow frame.
func (p *OutputPace) Delay() time.Duration {
	if p == nil {
		return 0
	}
	return p.delay(time.Now())
}

func (p *OutputPace) delay(now time.Time) time.Duration {
	if until := p.until.Load(); until != nil {
		return max(0, until.Sub(now))
	}
	return 0
}

// Unwrap returns the original output for text written outside the cell grid.
func Unwrap(w io.Writer) io.Writer {
	if out, ok := w.(frameOutput); ok {
		return out.File
	}
	return w
}

func (out frameOutput) Write(frame []byte) (int, error) {
	var wheel *time.Time
	var sizing uint32
	if out.pace != nil {
		wheel = out.pace.wheel.Swap(nil)
		sizing = out.pace.kittyText.Load()
	}
	data := anchorCells(frame, sizing)
	if out.text != nil {
		data = out.text.insert(data)
	}
	// Bubble Tea serializes resize with output and invalidates the old
	// view before Update. Mark the boundary before exposing any new cells.
	out.pace.markResizeOutput()
	start := time.Now()
	var scroll uint64
	// Reuse the startup probes to budget ordinary key and mouse waits.
	// Any extra query must be consumed before returning to the shell.
	if p := out.pace; p != nil {
		p.keyboard.observe(data, ansi.RequestKittyKeyboard, start)
		p.syncMode.observe(data, ansi.RequestModeSynchronizedOutput, start)
		data, scroll = p.scrollFrame(data, start)
	}
	n, err := out.File.Write(data)
	if out.pace != nil && err == nil && n == len(data) {
		end := time.Now()
		out.pace.observe(wheel, start, end)
		out.pace.scrollWritten(scroll, start, end)
		if bytes.HasSuffix(data, []byte(ansi.RequestPrimaryDeviceAttributes)) {
			out.pace.waitForFinalQuery()
		}
	}
	if n != len(data) {
		if err == nil {
			err = io.ErrShortWrite
		}
		return 0, err
	}
	return len(frame), err
}

// Multi-codepoint graphemes may be rendered as separate characters. Symbols,
// private-use glyphs and East Asian ambiguous characters can also vary even
// when the local width tables agree. Kitty image cells encode coordinates in
// combining marks and must reach the terminal unchanged.
func needsAnchor(cluster []byte) bool {
	r, size := utf8.DecodeRune(cluster)
	if r == kitty.Placeholder || r == utf8.RuneError && size == 1 {
		return false
	}
	if len(cluster) > size {
		return true
	}
	if r < utf8.RuneSelf || unicode.Is(unicode.Braille, r) {
		return false
	}
	return unicode.IsSymbol(r) || unicode.IsPunct(r) || unicode.Is(unicode.Co, r) ||
		width.LookupRune(r).Kind() == width.EastAsianAmbiguous
}

// Bubble Tea emits 7-bit VT controls. A UTF-8 payload can contain 0x9c
// inside a rune, which a byte-oriented decoder treats as an 8-bit ST.
func controlLen(b []byte) int {
	if len(b) >= 2 && b[0] == ansi.ESC {
		switch b[1] {
		case ']', 'P', '_', '^', 'X':
			for i := 2; i < len(b); i++ {
				switch b[i] {
				case ansi.ESC:
					return i // The ST or next escape is decoded separately.
				case ansi.BEL:
					if b[1] == ']' {
						return i + 1
					}
				case ansi.CAN, ansi.SUB:
					return i + 1
				}
			}
			return len(b)
		}
	}
	_, _, n, _ := ansi.DecodeSequence(b, 0, nil)
	return max(1, n)
}

// Card edges contain runs of identical block glyphs. A terminal may paint
// each block one or two cells wide. Limit each group to half the remaining
// run and advance by an even number of columns so the next group cannot
// split a wide glyph. The final few blocks keep their individual anchors.
func writeBlockRun(buf *bytes.Buffer, rest, block []byte) int {
	switch string(block) {
	case "▀", "▄", "▆", "▂":
	default:
		return 0
	}
	n := 1
	for bytes.HasPrefix(rest[n*len(block):], block) {
		n++
	}
	// A following mark or variation selector could extend the last cluster.
	if end := n * len(block); end < len(rest) && rest[end] >= utf8.RuneSelf {
		n--
	}
	written := 0
	for n >= 4 {
		step := n / 4 * 2
		buf.WriteString(ansi.SaveCursor)
		buf.Write(rest[:step*len(block)])
		buf.WriteString(ansi.RestoreCursor)
		buf.WriteString(ansi.CursorForward(step))
		written += step * len(block)
		n -= step
	}
	return written
}

const (
	kittyUnknown = iota + 1
	kittySized
)

// A multiplexer and an SSH client can both hide Kitty behind a generic
// TERM. Waiting for the first reply would leave the first frame exposed.
func protectLightning(env tea.EnvMsg, remote bool) bool {
	if plainTerminal(env) {
		return false
	}
	term := env.Getenv("TERM")
	return term == "xterm-kitty" || term == "kitty" || env.Getenv("KITTY_WINDOW_ID") != "" ||
		env.Getenv("TERM_PROGRAM") == "kitty" || multiplexer(env) || remote && strings.HasPrefix(term, "xterm")
}

// Kitty 0.41 can stall when it shapes a text-presentation lightning
// bolt on a line with wide glyphs. Reuse the image probe's XTVERSION
// reply. Earlier versions don't understand OSC 66.
func (p *OutputPace) terminalVersion(name string) {
	p.scroll.kitty = strings.HasPrefix(name, "kitty(")
	if strings.HasPrefix(name, "kitty(0.41.") {
		p.kittyText.Store(kittySized)
	} else {
		p.kittyText.Store(0)
	}
}

// Bubble Tea flushes complete frames. Decode controls separately so that
// hyperlinks, clipboard data and graphics never acquire cursor commands.
func anchorCells(frame []byte, sizing uint32) []byte {
	var buf bytes.Buffer
	start := 0
	for pos := 0; pos < len(frame); {
		rest := frame[pos:]
		if rest[0] < ' ' || rest[0] == ansi.DEL {
			if bytes.HasPrefix(rest, []byte(cellMark)) {
				base := buf.Len()
				buf.Write(frame[start:pos])
				if n := writeCenteredCell(&buf, rest); n > 0 {
					pos += n
					start = pos
					continue
				}
				buf.Truncate(base)
			}
			pos += controlLen(rest)
			continue
		}
		// An ASCII base can begin a keycap emoji or a combining sequence.
		if rest[0] < utf8.RuneSelf && (len(rest) == 1 || rest[1] < utf8.RuneSelf) {
			pos++
			continue
		}
		cluster, cells := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
		if cells > 0 && needsAnchor(cluster) {
			if start == 0 {
				buf.Grow(len(frame) + 128)
			}
			buf.Write(frame[start:pos])
			if cells == 1 {
				if written := writeBlockRun(&buf, rest, cluster); written > 0 {
					pos += written
					start = pos
					continue
				}
			}
			// Fill the second cell in the active background even if the
			// terminal paints only one. Always advance from the same origin.
			if cells == 2 {
				buf.WriteString(ansi.SaveCursor + "  " + ansi.RestoreCursor)
			}
			buf.WriteString(ansi.SaveCursor)
			switch {
			case sizing == 0 || string(cluster) != "⚡︎":
				buf.Write(cluster)
			case sizing == kittyUnknown:
				// A combining grapheme joiner separates the width-changing
				// pair without adding a cell or requiring OSC 66 in tmux.
				buf.WriteString("⚡\u034f\ufe0e")
			default:
				buf.WriteString("\x1b]66;w=2;⚡︎\x1b\\")
			}
			buf.WriteString(ansi.RestoreCursor)
			buf.WriteString(ansi.CursorForward(cells))
			start = pos + len(cluster)
		}
		pos += len(cluster)
	}
	if start == 0 {
		return frame
	}
	buf.Write(frame[start:])
	return buf.Bytes()
}
