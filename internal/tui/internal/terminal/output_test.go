package terminal

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/charmbracelet/x/term"
)

type frameRecorder struct {
	term.File
	data bytes.Buffer
}

func (r *frameRecorder) Write(p []byte) (int, error) { return r.data.Write(p) }

func TestKittyLightningBeforeTerminalDiscovery(t *testing.T) {
	for _, tc := range []struct {
		env     tea.EnvMsg
		protect bool
	}{
		{tea.EnvMsg{"TERM=xterm-kitty"}, true},
		{tea.EnvMsg{"TERM=xterm-256color", "TERM_PROGRAM=kitty"}, true},
		{tea.EnvMsg{"TERM=xterm-256color", "KITTY_WINDOW_ID=1", "NO_COLOR=1"}, true},
		{tea.EnvMsg{"TERM=xterm-256color", "SSH_TTY=/dev/pts/1"}, true},
		{tea.EnvMsg{"TERM=screen-256color"}, true},
		{tea.EnvMsg{"TERM=xterm", "TMUX=session"}, true},
		{tea.EnvMsg{"TERM=xterm-256color"}, false},
		{tea.EnvMsg{"TERM=linux", "SSH_TTY=/dev/pts/1"}, false},
		{tea.EnvMsg{"TERM=dumb", "KITTY_WINDOW_ID=1"}, false},
	} {
		if protectLightning(tc.env, remoteSession(tc.env)) != tc.protect {
			t.Errorf("lightning protection for %q, want %t", tc.env, tc.protect)
		}
	}
}

func TestKittyLightningPreservesTextPresentationAndCellWidth(t *testing.T) {
	const bolt = "⚡︎"
	const sized = "\x1b]66;w=2;" + bolt + "\x1b\\"
	const link = "\x1b]8;;https://example.org/" + bolt + "\x1b\\"
	for _, tc := range []struct{ version, glyph string }{
		{"", "⚡\u034f\ufe0e"},
		{"kitty(0.26.5)", bolt},
		{"kitty(0.41.1)", sized},
		{"kitty(0.51.1)", bolt},
		{"XTerm(398)", bolt},
	} {
		p := new(OutputPace)
		p.kittyText.Store(kittyUnknown)
		rec := new(frameRecorder)
		if tc.version != "" {
			filter := drainOnQuit(rec, p, ImageSizeFilter())
			filter(nil, tea.TerminalVersionMsg{Name: tc.version})
		}
		out := frameOutput{File: rec, pace: p}
		b := []byte(link + "节点 " + bolt + " 12")
		if n, err := out.Write(b); err != nil || n != len(b) {
			t.Fatal(n, err)
		}
		want := link + "节点 " + ansi.SaveCursor + "  " + ansi.RestoreCursor +
			ansi.SaveCursor + tc.glyph + ansi.RestoreCursor + ansi.CursorForward(2) + " 12"
		if got := rec.data.String(); got != want {
			t.Errorf("%q: got %q, want %q", tc.version, got, want)
		}
	}
}

func TestOutputPaceRecoversFromBlockedWrites(t *testing.T) {
	var p OutputPace
	start := time.Now()
	if (*OutputPace)(nil).Delay() != 0 || p.delay(start) != 0 {
		t.Fatal("a new terminal should paint immediately")
	}
	for _, test := range []struct{ elapsed, delay time.Duration }{
		{time.Millisecond, 0},
		{60 * time.Millisecond, 30 * time.Millisecond},
		{2 * time.Second, 80 * time.Millisecond},
	} {
		end := start.Add(test.elapsed)
		p.observe(nil, start, end)
		if p.delay(end) != test.delay || p.delay(end.Add(test.delay)) != 0 {
			t.Fatalf("write of %s: unexpected delay %s", test.elapsed, p.delay(end))
		}
		start = end.Add(time.Second)
	}
}

func TestOutputPaceTracksWheelFrames(t *testing.T) {
	for _, tc := range []struct {
		render, write, delay time.Duration
	}{
		{18 * time.Millisecond, time.Millisecond, 0},
		{70 * time.Millisecond, 2 * time.Millisecond, time.Second / 60},
		{220 * time.Millisecond, 3 * time.Millisecond, time.Second / 60},
		{100 * time.Millisecond, 90 * time.Millisecond, 45 * time.Millisecond},
		{2 * time.Second, time.Millisecond, 0},
		{2 * time.Second, 60 * time.Millisecond, 30 * time.Millisecond},
	} {
		var p OutputPace
		start := time.Now()
		p.WheelReady(start.Add(-time.Minute))
		p.WheelReady(start)
		if p.delay(start) != 0 {
			t.Fatal("the first scroll must be immediate")
		}
		write := start.Add(tc.render)
		end := write.Add(tc.write)
		p.observe(p.wheel.Swap(nil), write, end)
		if got := p.delay(end); got != tc.delay || p.delay(end.Add(tc.delay)) != 0 {
			t.Fatalf("render %s, write %s: delay %s, want %s", tc.render, tc.write, got, tc.delay)
		}
	}
}

// Allow a new layout to finish while the writer is still busy.
type nextWheelRecorder struct {
	frameRecorder
	pace *OutputPace
	next time.Time
}

func (w *nextWheelRecorder) Write(data []byte) (int, error) {
	w.pace.WheelReady(w.next)
	return w.frameRecorder.Write(data)
}

func TestOutputPaceRetainsNextWheelDuringWrite(t *testing.T) {
	var p OutputPace
	next := time.Now()
	p.WheelReady(next.Add(-50 * time.Millisecond))
	rec := &nextWheelRecorder{pace: &p, next: next}
	out := frameOutput{File: rec, pace: &p}
	if _, err := out.Write([]byte("page")); err != nil {
		t.Fatal(err)
	}
	if pending := p.wheel.Load(); pending == nil || *pending != next {
		t.Fatal("lost a newer wheel layout during output")
	}
}

func TestAnchorWholeGraphemes(t *testing.T) {
	for _, tc := range []struct {
		text  string
		cells int
	}{
		{"⚡︎", 2}, {"⚡", 2}, {"✈️", 2}, {"🇭🇰", 2}, {"👍🏽", 2}, {"👨‍👩‍👧‍👦", 2},
		{"👩‍💻", 2}, {"1️⃣", 2}, {"🚀", 2}, {"✈︎", 1}, {"↻", 1}, {"·", 1}, {"\ue0b6", 1}, {"e\u0301", 1},
	} {
		t.Run(tc.text, func(t *testing.T) {
			in := "HK 香港" + tc.text + " 42ms"
			slot := ansi.SaveCursor + tc.text + ansi.RestoreCursor + ansi.CursorForward(tc.cells)
			if tc.cells == 2 {
				slot = ansi.SaveCursor + "  " + ansi.RestoreCursor + slot
			}
			want := "HK 香港" + slot + " 42ms"
			rec := new(frameRecorder)
			n, err := (frameOutput{File: rec}).Write([]byte(in))
			if err != nil || n != len(in) || rec.data.String() != want {
				t.Fatalf("wrote %d/%d, err %v, got %q, want %q", n, len(in), err, rec.data.String(), want)
			}
		})
	}
}

func TestCardEdgeAnchorsStayInsideRun(t *testing.T) {
	for _, block := range []string{"▄", "▀", "▆", "▂"} {
		for width := 1; width <= 400; width++ {
			got := string(anchorCells([]byte(strings.Repeat(block, width)), 0))
			if width == 40 && len(got) >= width*len(ansi.SaveCursor+block+ansi.RestoreCursor+ansi.CursorForward(1)) {
				t.Fatal("card edge was anchored one glyph at a time")
			}
			for left := width; left > 0; {
				run, rest, found := strings.Cut(got, ansi.RestoreCursor)
				run, anchored := strings.CutPrefix(run, ansi.SaveCursor)
				n := strings.Count(run, block)
				rest, advanced := strings.CutPrefix(rest, ansi.CursorForward(n))
				if !found || !anchored || !advanced || n == 0 || run != strings.Repeat(block, n) {
					t.Fatalf("bad anchor at column %d of %d: %q", width-left, width, got)
				}
				if n > 1 && (2*n > left || n%2 != 0) {
					t.Fatalf("%d blocks with %d cells left at width %d could overwrite adjacent cells or split a wide glyph", n, left, width)
				}
				left -= n
				got = rest
			}
			if got != "" {
				t.Fatalf("extra data at width %d: %q", width, got)
			}
		}
	}
}

func TestCardEdgeAnchorsRespectGraphemesAndControls(t *testing.T) {
	edge := strings.Repeat("▄", 15)
	mark := "▄\u0301"
	title := "\x1b]2;" + edge + "\x07"
	color := "\x1b[44m"
	anchored := string(anchorCells([]byte(edge), 0))
	want := title + anchored + ansi.SaveCursor + mark + ansi.RestoreCursor + ansi.CursorForward(1) + color + anchored + "!"
	if got := string(anchorCells([]byte(title+edge+mark+color+edge+"!"), 0)); got != want {
		t.Fatalf("changed control payload or split final mark: %q, want %q", got, want)
	}
}

func TestPlainTextAndControlPayloadsPassThrough(t *testing.T) {
	const controls = "\x1b]8;;https://example.com/東夜/✜⚡︎\x1b\\link\x1b]8;;\x1b\\" +
		"\x1b]2;🚀\a\x1b_G⚡︎\x1b\\\x1bPq✈️\x1b\\\x1b]52;c;QUJD\a"
	frame := []byte(controls + string(kitty.Placeholder) + "\u0305\u0305\u0305\x1b[44m香港 台北 ABC ⠙\x1b[0m")
	if got := anchorCells(frame, 0); !bytes.Equal(got, frame) || &got[0] != &frame[0] {
		t.Fatalf("unexpected rewrite: %q", got)
	}
}

func TestUnwrapPreservesManualText(t *testing.T) {
	rec := new(frameRecorder)
	if Unwrap(frameOutput{File: rec}) != rec || Unwrap(rec) != rec {
		t.Fatal("manual text must bypass cell positioning")
	}
}

func TestExecOnTerminalPreservesStreams(t *testing.T) {
	cmd := new(exec.Cmd)
	ExecProcess(cmd, nil)
	if cmd.Stdout != os.Stdout || (term.IsTerminal(os.Stdin.Fd()) && cmd.Stdin != os.Stdin) {
		t.Fatal("interactive process lost the terminal")
	}
	var buf bytes.Buffer
	cmd.Stdin, cmd.Stdout = &buf, &buf
	ExecProcess(cmd, nil)
	if cmd.Stdin != &buf || cmd.Stdout != &buf {
		t.Fatal("overrode explicit command streams")
	}
}

func TestResizeTracksInputAcrossPaint(t *testing.T) {
	var p OutputPace
	if p.BeginResize() || p.TrackInput(nil) {
		t.Fatal("custom input without a tracked terminal must use current coordinates")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	p.input = r
	in := inputReader{r, &p}
	out := frameOutput{File: new(frameRecorder), pace: &p}
	send := func(data string) {
		t.Helper()
		if _, err := w.WriteString(data); err != nil {
			t.Fatal(err)
		}
	}
	read := func(data string) {
		t.Helper()
		b := make([]byte, len(data))
		if n, err := in.Read(b); n != len(b) || err != nil || string(b) != data {
			t.Fatalf("read %d bytes %q: %v", n, b, err)
		}
	}
	feed := func(data string) {
		t.Helper()
		send(data)
		read(data)
	}
	paint := func() {
		t.Helper()
		if _, err := out.Write([]byte("new frame")); err != nil {
			t.Fatal(err)
		}
	}

	const down = "\x1b[<0;5;4M"
	const up = "\x1b[<0;5;4m"
	const click = down + up
	const move = "\x1b[<35;1;1M"
	const response = "\x1b[6;19;10t\x1b[4;855;1600t"
	press := tea.MouseClickMsg{X: 4, Y: 3, Button: tea.MouseLeft}
	feed(click)
	if p.TrackInput(press) {
		t.Fatal("unrelated press before the first resize")
	}
	for _, queued := range []bool{false, true} {
		if !p.BeginResize() || p.BeginResize() {
			t.Fatal("multiple resizes must preserve the last visible layout")
		}
		batch := move + click + click
		send(batch)
		if !queued {
			read(batch)
		}
		if !p.TrackInput(nil) {
			t.Fatal("input during layout lost its old coordinates")
		}
		paint()
		if queued {
			read(batch)
		}
		// The renderer and the reader can both overtake dispatch.
		feed(response + move)
		feed(click)
		if !p.TrackInput(tea.MouseMotionMsg{}) || !p.TrackInput(press) ||
			!p.TrackInput(tea.MouseReleaseMsg{}) || !p.TrackInput(press) {
			t.Fatal("lost an earlier press when a new terminal report arrived")
		}
		if p.TrackInput(press) {
			t.Fatal("used stale coordinates for a new click")
		}
	}

	// The OS may have returned the bytes while the reader is still
	// waiting to run. Poll can see this read or an empty terminal.
	for _, ready := range []bool{false, true} {
		p.BeginResize()
		p.started.Store(p.reads.Load() + 1)
		if ready {
			send(click)
		}
		paint()
		if !ready {
			send(click)
		}
		read(click)
		feed(click)
		if !p.TrackInput(press) || p.TrackInput(press) {
			t.Fatal("an in-flight read must include exactly the earlier click")
		}
	}

	feed("\x1b[200~" + down + "\x1b[201~")
	p.TrackInput(tea.PasteMsg{Content: down})
	p.BeginResize()
	paint()
	feed(click)
	if p.TrackInput(press) {
		t.Fatal("pasted escape sequence redirected the next click")
	}

	feed("q\x1b[")
	incomplete := p.partialRead.Load()
	feed("A1")
	if incomplete == nil || p.partialRead.Load() != incomplete {
		t.Fatal("a second read retired the first before dispatch")
	}
}

func TestResizeCountsOnlyLeftPresses(t *testing.T) {
	for data, want := range map[string]int{
		"Mixed input M 中文":                                     0,
		"\x1b[<0;1;1m\x1b[<1;3;4M\x1b[<2;2;3M":                 0,
		"\x1b[<32;5;1M\x1b[<35;3;2M\x1b[<64;9;5M\x1b[<65;1;1M": 0,
		"\x1b[M":                                 0,
		"\x1b[<0;1;":                             0,
		"\x1b[M !!":                              1,
		"\x1b[<0;1;1M\x1b[<4;10;20M\x1b[<0;3;4m": 2,
	} {
		b := []byte(data)
		if got := inspectRead(b).presses; got != want || string(b) != data {
			t.Fatalf("presses in %q: %d, want %d, input after count %q", data, got, want, b)
		}
	}
}
