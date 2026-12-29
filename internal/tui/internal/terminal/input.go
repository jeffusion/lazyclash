package terminal

import (
	"bytes"
	"os"
	"sync"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"
)

// Request distinct press and release sequences even for Enter, Tab and
// Backspace. Kitty can otherwise send the same control byte twice.
// Include the typed text so shifted and composed characters survive.
func KeyboardEnhancements() tea.KeyboardEnhancements {
	return tea.KeyboardEnhancements{
		ReportEventTypes:           true,
		ReportAllKeysAsEscapeCodes: true,
		ReportAssociatedText:       true,
	}
}

// The terminal can read ahead of the event loop. Record only counts and
// timing for resize hit testing and shutdown. Pass all bytes through.
type inputReader struct {
	*os.File
	pace *OutputPace
}

type partialRead struct {
	at    time.Time
	order uint64
}

type finalRead struct {
	until   time.Time
	replies int
}

func (r *partialRead) active(latest uint64) bool {
	return r != nil && (r.order == latest || time.Since(r.at) < uv.DefaultEscTimeout)
}

func (in inputReader) Read(b []byte) (int, error) {
	// CancelReader calls Read only after the terminal becomes readable.
	// Reserve this read before the kernel can consume the bytes.
	in.pace.started.Store(in.pace.reads.Load() + 1)
	n, err := in.File.Read(b)
	if final := in.pace.scroll.final.Load(); final != nil {
		// A late key release, motion or earlier discovery reply can
		// precede the final DA1 by seconds. Keep them in the same read
		// for Bubble Tea. Never extend the original wire deadline.
		in.pace.scroll.final.Store(nil)
		for n > 0 && err == nil && n < len(b) && inspectRead(b[:n]).attributes < final.replies &&
			time.Now().Before(final.until) && in.pace.pollInput(final.until) {
			var next int
			next, err = in.File.Read(b[n:])
			n += next
			if next == 0 {
				break
			}
		}
	}
	if n > 0 {
		in.pace.recordRead(b[:n])
	} else {
		in.pace.started.Store(0)
	}
	return n, err
}

func (p *OutputPace) recordRead(data []byte) {
	order := p.reads.Add(1)
	batch := inspectRead(data)
	// Measure before the event loop can delay delivery of these replies.
	if batch.keyboardReply {
		p.keyboard.reply()
	}
	if batch.syncReplies > 0 {
		p.syncMode.reply()
		p.reports.add(order, batch.syncReplies)
	}
	if batch.incomplete {
		// Later bytes can arrive before the decoder dispatches the first.
		p.partialRead.Store(&partialRead{at: time.Now(), order: order})
	}
	if batch.queued > 0 {
		p.queuedInput.record(readCount{
			order: order, remaining: batch.queued,
			key: batch.key && !batch.incomplete && batch.presses == 0,
		})
	}
	if batch.presses > 0 {
		p.presses.record(readCount{
			order: order, remaining: batch.presses, burst: batch.queued > 1,
			paired: batch.queued == 2 && batch.paired,
		})
	}
}

type inputBatch struct {
	presses, queued, syncReplies, attributes int
	incomplete, keyboardReply, paired, key   bool
}

// Plain text contributes its byte length. This avoids a second Unicode
// segmentation pass over large pastes. KeyPressMsg.Text accounts for the
// whole grapheme, including when its bytes span two reads. Escapes are
// counted according to the events Ultraviolet will send.
func inspectRead(data []byte) (batch inputBatch) {
	var decoder uv.EventDecoder
	for {
		start := bytes.IndexByte(data, ansi.ESC)
		if start < 0 {
			start = len(data)
		}
		// Ultraviolet treats a replacement rune as an unknown event
		// even when its UTF-8 encoding is valid. Look beyond the suffix
		// because another key can follow it in the same read.
		text := data[:start]
		batch.incomplete = batch.incomplete || !utf8.Valid(text) || bytes.Contains(text, []byte("\ufffd"))
		batch.queued += start
		batch.key = batch.key || start > 0
		if start == len(data) {
			return batch
		}
		data = data[start:]
		n, event := decoder.Decode(data)
		switch e := event.(type) {
		case uv.MouseEvent:
			batch.queued++
			if click, ok := e.(uv.MouseClickEvent); ok && click.Button == uv.MouseLeft {
				batch.presses++
			} else if up, ok := e.(uv.MouseReleaseEvent); ok && up.Button == uv.MouseLeft && batch.presses == 1 {
				batch.paired = true
			}
		case uv.KeyPressEvent:
			batch.key = true
			batch.queued += max(1, len(e.Text))
		case uv.ModeReportEvent:
			if e.Mode == ansi.ModeSynchronizedOutput {
				batch.syncReplies++
			}
		case uv.KeyboardEnhancementsEvent:
			batch.keyboardReply = true
		case uv.PrimaryDeviceAttributesEvent:
			batch.attributes++
		case uv.UnknownEvent:
			batch.incomplete = true
			batch.queued++
		}
		batch.incomplete = batch.incomplete || n <= 2
		data = data[max(1, n):]
	}
}

// Discard the corresponding hints as input reaches the event loop.
// Escape sequences inside a paste do not dispatch individual events.
func (p *OutputPace) observeInput(msg tea.Msg) {
	if p == nil {
		return
	}
	switch m := msg.(type) {
	case tea.KeyPressMsg:
		p.queuedInput.first(p.reads.Load(), max(1, len(m.Text)))
	case tea.MouseWheelMsg, tea.MouseMotionMsg:
		read := p.queuedInput.first(p.reads.Load(), 1)
		_, wheel := msg.(tea.MouseWheelMsg)
		p.scroll.pointerActivity(read, wheel)
	case tea.MouseMsg, uv.UnknownEvent:
		p.queuedInput.first(p.reads.Load(), 1)
	case tea.PasteMsg:
		p.queuedInput.clear()
	}
}

// Ultraviolet hands reads to the decoder and events to Bubble Tea over
// unbuffered channels. At most three reads can be in flight: one being
// dispatched, one being decoded, and one just read. Older matches (e.g.
// pasted mouse escape sequences) expire without retaining any input.
type readCounts struct {
	mu     sync.Mutex
	recent [3]readCount
}

type readCount struct {
	order     uint64
	remaining int
	at        time.Time
	burst     bool
	paired    bool
	key       bool
}

func (r *readCounts) add(order uint64, n int) {
	r.record(readCount{order: order, remaining: n})
}

func (r *readCounts) record(read readCount) {
	r.mu.Lock()
	read.at = time.Now()
	r.recent[read.order%uint64(len(r.recent))] = read
	r.mu.Unlock()
}

func (r *readCounts) clear() {
	r.mu.Lock()
	clear(r.recent[:])
	r.mu.Unlock()
}

// first returns a snapshot of the oldest outstanding read before
// consuming up to n units.
// A zero request only checks whether the decoder still has work to do.
func (r *readCounts) first(latest uint64, n int) readCount {
	r.mu.Lock()
	defer r.mu.Unlock()
	const size = uint64(len(r.recent))
	var first readCount
	for i := max(latest, size) - size + 1; i <= latest; i++ {
		b := &r.recent[i%size]
		if b.order != i || b.remaining == 0 {
			continue
		}
		if first.order == 0 {
			first = *b
		}
		used := min(b.remaining, n)
		b.remaining -= used
		n -= used
		if n == 0 {
			break
		}
	}
	return first
}

// Yield a frame while the decoder catches up. A split escape sequence
// can leave extra counts. Only disregard a stalled count near a partial
// read. A complete batch can still be waiting behind a slow update.
func (p *OutputPace) InputQueued(start time.Time) bool {
	s := &p.scroll
	previous := s.queued
	s.queued = p.queuedInput.first(p.reads.Load(), 0)
	partial := p.partialRead.Load()
	stalled := s.queued == previous && partial != nil && s.queued.at.Sub(partial.at) <= uv.DefaultEscTimeout
	if (s.queued.order == 0 || stalled) && !p.inputWaiting() {
		return false
	}
	if start.IsZero() || time.Since(start) < 100*time.Millisecond {
		return true
	}
	// Opening the page can leave a whole navigation sequence queued
	// before the first grid. Only extend the burst while catching up
	// with that output, and never indefinitely on continuous input.
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent == 0 && time.Now().Before(s.ahead) && time.Since(start) < scrollReplyLimit
}

func (p *OutputPace) inputWaiting() bool { return p.pollInput(time.Time{}) }

// Leave all input, including partial replies, for the terminal reader.
func (p *OutputPace) pollInput(until time.Time) bool {
	if p.input == nil {
		return false
	}
	fds := [...]unix.PollFd{{Fd: int32(p.input.Fd()), Events: unix.POLLIN}}
	for {
		wait := max(0, time.Until(until))
		_, err := unix.Poll(fds[:], int((wait+time.Millisecond-1)/time.Millisecond))
		if err != unix.EINTR || wait == 0 {
			return err == nil && fds[0].Revents&unix.POLLIN != 0
		}
	}
}
