package terminal

import (
	"bytes"
	"slices"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// OpeningGrid is only a pacing hint. Actual hit regions always travel
// with their own numbered view, including when a view is skipped.
func (p *OutputPace) OpeningGrid(active bool) {
	p.scroll.opening.Store(active)
}

// Bubble Tea can skip intermediate views. Carry the layout number with
// the view itself, not in a variable sampled by the asynchronous writer.
// The dashboard leaves the title unused. Its paired writer consumes the
// tag and the following clear locally, preserving the user's title.
const scrollTag = "\x1eLC-scroll-"

func (p *OutputPace) TagScroll(view *tea.View, number uint64) {
	if p.TrackScroll() && number != 0 {
		view.WindowTitle = scrollTag + strconv.FormatUint(number, 10)
	}
}

func (p *OutputPace) scrollFrame(b []byte, now time.Time) ([]byte, uint64) {
	s := &p.scroll
	// Glyph and image discovery use DA1 too. Account for their own
	// requests before appending any scroll queries.
	da1 := bytes.Count(b, []byte(ansi.RequestPrimaryDeviceAttributes))
	restored := bytes.Contains(b, []byte(ansi.ResetModeAltScreenSaveCursor))
	s.mu.Lock()
	defer s.mu.Unlock()
	// Include small startup writes until the first grid receipt.
	// Several partial paints together can exceed the final reader's
	// entire timeout on a slow connection.
	count := s.remote && !s.primed || (s.responds || s.remote) && len(b) >= 4096
	if !count && da1 == 0 && !restored && s.serial.Load() == 0 {
		return b, 0
	}
	if s.stopped && restored {
		s.restored = true
	}
	if da1 != 0 && s.askedDA1 == s.answeredDA1 {
		s.discovery = now
	}
	s.askedDA1 += da1
	const prefix = "\x1b]2;" + scrollTag
	i := bytes.Index(b, []byte(prefix))
	if i < 0 {
		if count {
			b = p.beforeGrid(b, now, s.askedDA1-da1)
		}
		if s.tagged {
			if before, after, found := bytes.Cut(b, []byte(ansi.SetWindowTitle(""))); found {
				s.tagged = false
				b = append(before[:len(before):len(before)], after...)
			}
		}
		return b, 0
	}
	tag, tail, found := bytes.Cut(b[i+len(prefix):], []byte{ansi.BEL})
	if !found {
		return b, 0
	}
	id, err := strconv.ParseUint(string(tag), 10, 64)
	if err != nil {
		return b, 0
	}
	s.tagged = true
	track := !s.stopped && id > s.sent
	query := ansi.RequestModeSynchronizedOutput
	if s.useDA1 {
		query = ansi.RequestPrimaryDeviceAttributes
	}
	endSync := -1
	if track && s.responds {
		// Leave room for the header, progress and completion replies.
		if len(s.pending) > 29 || s.stalled(now) || s.useDA1 && s.answeredDA1 < s.askedDA1 {
			s.responds = false
		}
		// Some terminals (including xterm) answer DECRQM but paint
		// progressively. The reply still marks completion.
		if s.synchronized {
			endSync = bytes.LastIndex(tail, []byte(ansi.ResetModeSynchronizedOutput))
			s.synchronized = endSync >= 0
		}
	}
	// Leave the original io.Writer input untouched even if it needed no anchors.
	buf := make([]byte, 0, i+len(tail)+5*len(query)+len(ansi.RequestPrimaryDeviceAttributes))
	deferQuery := track && s.responds && s.deferQuery(i+len(tail))
	first := !s.primed && (len(s.pending) == 0 || s.pending[len(s.pending)-1].kind == openingProgress)
	if track && s.responds && (first || len(s.pending) == 0) {
		// A queued motion can be read together with a later press.
		// Only completed reads predate the first outstanding grid.
		s.before = p.reads.Load()
	}
	var boundary int
	if track && s.responds && !deferQuery && (!s.synchronized || first) {
		// A reply before the first cells establishes the original list.
		// Progressive terminals also need the start of each later paint.
		s.pending = append(s.pending, scrollReport{kind: gridStart, start: now})
		if !s.remote || !s.synchronized {
			buf = append(buf, query...)
		}
		if !s.synchronized && !s.useDA1 && s.answeredDA1 > 0 {
			// Progressive output can replace a row as soon as the
			// first cells arrive. Keep a second, distinct marker here
			// so a lost mode report can't authorize the previous grid.
			boundary = s.askedDA1 - da1
			buf = append(buf, ansi.RequestPrimaryDeviceAttributes...)
		}
	}
	b = append(append(buf, b[:i]...), tail...)

	if !track {
		// The final renderer flush can still have a title prepared
		// before quit. Only account for its bytes, never add a query.
		if s.stopped && s.remote && count {
			b = p.beforeGrid(b, now, s.askedDA1-da1)
		}
		return b, 0
	}
	s.sent = id
	s.written = time.Time{}
	if !s.responds {
		s.deferred = 0
	} else if deferQuery {
		s.deferred += len(b)
	} else {
		report := scrollReport{number: id, start: now, afterDA1: boundary, size: len(b) + s.deferred}
		if endSync >= 0 && (s.answeredDA1 > 0 || first && s.remote) {
			b = s.markSynchronized(b, len(b)-len(tail)+endSync, first, &report)
		}
		s.pending = append(s.pending, report)
		s.deferred = 0
		b = append(b, query...)
	}
	return b, id
}

// Leave room for the return trip even at the minimum supported rate.
const scrollPayloadLimit = int((scrollMaxWait - scrollSlack) * scrollMinRate / time.Second)

// An activation may interrupt a pending scroll. Send the cells now,
// but don't put a second query beyond the shutdown drain window. The
// next receipt will ask for a fresh tag if the program is still running.
func (s *scrollOutput) deferQuery(size int) bool {
	if len(s.pending) == 0 {
		return false
	}
	if s.deferred != 0 {
		return true
	}
	// All cells preceding DA1 arrived even if the closing reply was lost.
	if s.interval > 0 || len(s.pending) == 1 && s.synchronized && s.pending[0].marked {
		return false
	}
	return s.pendingBytes()+size > scrollPayloadLimit
}

// A press can fall between the reset and the closing mode query.
// On SSH, keep three replies together just before reset. Even if two
// adjacent replies are lost we can no longer assume the old grid is visible.
func (s *scrollOutput) markSynchronized(b []byte, reset int, first bool, report *scrollReport) []byte {
	const mode = ansi.RequestModeSynchronizedOutput
	// A monochrome session skips image discovery. Keep its first
	// mode request inside the synchronized block as well, so Kitty
	// can demonstrate support without a new device-attribute query.
	if s.answeredDA1 > 0 {
		marker := ansi.RequestPrimaryDeviceAttributes
		if s.remote {
			marker = mode + mode + ansi.RequestPrimaryDeviceAttributes
			report.resetModes = 2
		}
		b = slices.Insert(b, reset, []byte(marker)...)
		report.afterDA1 = s.askedDA1
		report.size += len(marker)
	}
	if !s.remote || len(s.pending) == 0 {
		return b
	}

	// A mode report inside the paint separates overlapping updates
	// even after two adjacent replies go missing. The first grid also
	// measures transit before any cells and progress during transfer.
	begin, mid := insideUpdate(b[:reset])
	if mid > 0 && s.answeredDA1 > 0 {
		b = slices.Insert(b, mid, []byte(mode)...)
		s.pending = append(s.pending, scrollReport{kind: gridMiddle, start: report.start, size: mid})
		report.size += len(mode) - mid
	}
	if first {
		b = slices.Insert(b, begin, []byte(mode)...)
		report.size += len(mode)
	}
	return b
}

// Use an existing CSI boundary, never the middle of a glyph or an
// escape sequence. The reply can carry the synchronized mode's set bit.
func insideUpdate(b []byte) (int, int) {
	const start = ansi.SetModeSynchronizedOutput
	pos := bytes.Index(b, []byte(start))
	if pos < 0 {
		return 0, 0
	}
	begin := pos + len(start)
	mid := len(b) / 2
	if i := bytes.Index(b[mid:], []byte("\x1b[")); i >= 0 && i < len(b)/8 {
		return begin, max(begin, mid+i)
	}
	return begin, begin
}

// Balance the two parts, leaving room for a small hover redraw after
// a large upload. If the middle is inside a long image, try the preceding
// CSI instead. Do not cut into the image or the text itself.
func openingBoundary(b []byte) int {
	if len(b) <= scrollPayloadLimit {
		return 0
	}
	// Leave a normal reply window for SSH to start delivering the
	// first packet after accepting the write.
	mid := min(len(b)/2, scrollPayloadLimit-int(scrollReplyLimit*scrollMinRate/time.Second))
	if i := bytes.Index(b[mid:scrollPayloadLimit+1], []byte("\x1b[")); i >= 0 {
		return mid + i
	}
	return bytes.LastIndex(b[:mid+1], []byte("\x1b["))
}

// A rapid page switch, icon refresh and group expansion can put several
// screens ahead of the first scroll. Request progress before exceeding
// the drain window. By the time a key is queued the previous writes may
// already be too far ahead. Don't issue probes outside the remote grid.
func (p *OutputPace) beforeGrid(b []byte, now time.Time, priorDA1 int) []byte {
	s := &p.scroll
	base := now
	n := len(s.pending)
	if n != 0 {
		last := s.pending[n-1]
		if last.kind != openingProgress {
			return b
		}
		base = last.start
	}
	transfer := time.Duration(len(b)) * time.Second / scrollMinRate
	ahead := max(scrollSlack, s.ahead.Sub(base)) + transfer
	if ahead > scrollMaxWait && !s.stopped && s.sent == 0 && s.opening.Load() &&
		s.responds && s.answeredDA1 > 0 && !s.useDA1 && n < 4 && !s.stalled(now) {
		// A single icon upload can exceed the entire reader window.
		// Account for it in sections at existing CSI boundaries so
		// progress is requested within the frame, not after it. Count
		// only the application's DA1s when ordering discovery replies.
		if split := openingBoundary(b); split > 0 {
			head, tail := b[:split], b[split:]
			prior := priorDA1 + bytes.Count(head, []byte(ansi.RequestPrimaryDeviceAttributes))
			left := p.beforeGrid(head, now, priorDA1)
			right := p.beforeGrid(tail, now, prior)
			return append(left[:len(left):len(left)], right...)
		}
		// Multiple outstanding sections already establish a backlog,
		// even if the first wheel arrives just after the first reply.
		s.overtaken = n != 0 || p.inputWaiting() || p.queuedInput.first(p.reads.Load(), 0).order != 0
		s.pending = append(s.pending, scrollReport{
			kind: openingProgress, start: now, afterDA1: priorDA1,
			openingBudget: min(2*scrollMaxWait, s.ahead.Sub(base)),
		})
		b = append([]byte(ansi.RequestPrimaryDeviceAttributes), b...)
		base, ahead = now, scrollSlack+transfer
	}
	limit := scrollMaxWait
	if s.remote && !s.primed {
		// Both discovery and the final renderer flush can follow a
		// full screen and a redraw. Before the first DA1 and after
		// quit we can't insert progress markers. Count up to two
		// screens of queued bytes. Replies still wake quit.
		limit *= 2
	}
	s.ahead = base.Add(min(ahead, limit))
	return b
}

// On a very early exit Bubble Tea writes a final DA1 after leaving the
// alternate screen. Its 500 ms reader timeout starts when Write returns.
// A queued opening paint can take much longer over SSH. Wait for input
// readiness only, so fast links pay no extra delay and Bubble Tea still
// owns the reply. Never issue an additional query here.
func (p *OutputPace) waitForFinalQuery() {
	s := &p.scroll
	s.mu.Lock()
	// On early exit discovery replies may still be in transit. A
	// monochrome session skips discovery altogether. In either case
	// a keyboard or mode reply also establishes a responsive link.
	responsive := s.answeredDA1 > 0 || p.roundTrip() > 0
	wait := s.remote && !s.serverMux && s.restored && responsive
	replies := s.askedDA1 - s.answeredDA1
	until := s.ahead
	if wait && s.deferred > 0 {
		// The last scroll reply can precede one or more paints sent
		// without a query. Their bytes still precede the final DA1.
		// Preserve the opening screen's bound and count time in flight.
		if base := s.lastReceipt.Add(scrollSlack); base.After(until) {
			until = base
		}
		until = until.Add(time.Duration(s.deferred) * time.Second / scrollMinRate)
		if limit := time.Now().Add(2 * scrollMaxWait); until.After(limit) {
			until = limit
		}
	}
	s.mu.Unlock()
	// If no input arrives, the reader still has its full 500 ms.
	// If input arrived early, that timer may expire during the read.
	if wait && time.Until(until) > scrollSlack && p.pollInput(until.Add(-scrollSlack)) {
		s.final.Store(&finalRead{until: until, replies: max(1, replies)})
	}
}

func (p *OutputPace) scrollWritten(id uint64, start, end time.Time) {
	if id == 0 {
		return
	}
	s := &p.scroll
	s.mu.Lock()
	defer s.mu.Unlock()
	s.written = end
	if !s.responds {
		s.before = p.readCutoff()
		s.grace = min(max(end.Sub(start), p.roundTrip()), 250*time.Millisecond)
	}
}
