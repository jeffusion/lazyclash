package terminal

import (
	"io"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Startup discovery can arrive after the first scroll. A stalled link
// can also recover once all outstanding replies have come back. Frames
// sent in the meantime had no queries, so start with a fresh measurement.
func (s *scrollOutput) enableReports(synchronized, useDA1 bool) {
	if s.serverMux || s.stopped || len(s.pending) != 0 || useDA1 && s.answeredDA1 < s.askedDA1 {
		return
	}
	if s.sent != 0 {
		if s.responds {
			return
		}
		s.interval, s.primed, s.transfer = 0, false, 0
		s.shown = awaitingPaint
	}
	s.responds, s.synchronized, s.useDA1 = true, synchronized, useDA1
}

// The filter sees reports and clicks in wire order, even across split
// reads or when multiple replies and a press share one read.
func (s *scrollOutput) reply(v tea.ModeReportMsg, at time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) == 0 || s.useDA1 || s.pending[len(s.pending)-1].kind == openingProgress {
		s.enableReports(v.Value == ansi.ModeReset, false)
		return false
	}
	// A scroll header is after every earlier DA1 on the same stream.
	// A missing progress reply mustn't consume the header or shift
	// subsequent hits back one layout.
	for s.pending[0].kind == openingProgress {
		s.accept(at)
	}
	// DA1 follows both mode queries, so it also accounts for missing
	// replies. Until then each one only signals a possible reset.
	if first := &s.pending[0]; first.resetModes > 0 && !first.marked {
		first.resetModes--
		first.atReset = true
		return true
	}
	// A set report belongs inside the update. A reset at the
	// checkpoint can also mean the terminal resumed painting early.
	if s.synchronized && v.Value == ansi.ModeSet {
		s.reportsSet = true
		first := s.pending[0].kind
		if (first == gridEnd || first == kittyPaintCheck) && len(s.pending) > 1 && s.pending[1].kind == gridMiddle {
			s.accept(at)
		}
	} else if s.synchronized && s.remote && s.pending[0].kind == gridMiddle {
		// A reset here can be the closing reply or a premature end
		// of synchronization. Neither one proves which row is visible.
		s.missingBoundary = true
	}
	return s.accept(at)
}

// Some terminals ignore DECRQM but answer device attributes. Use that
// exchange for progressive output only after all startup DA1s returned.
// Leave the original replies to Bubble Tea and glyph discovery.
func (s *scrollOutput) attributes() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) != 0 {
		if s.useDA1 {
			return s.accept(time.Now())
		}
		first := s.pending[0]
		// The next DA1 boundary can follow a missing mode report,
		// a missing header, or both. Account for discovery requests
		// between them before skipping any missing mode replies.
		if first.kind != openingProgress && (first.marked || first.kind != gridEnd) {
			i := 1
			for i < len(s.pending) && s.pending[i].kind != gridEnd {
				i++
			}
			if i < len(s.pending) && s.pending[i].afterDA1 != 0 && s.answeredDA1 >= s.pending[i].afterDA1 {
				for range i {
					s.accept(time.Now())
				}
				if first.kind == gridStart {
					s.transit = 0
				}
				first = s.pending[0]
			}
		}
		if !first.marked && first.afterDA1 != 0 && s.answeredDA1 >= first.afterDA1 {
			if first.kind == openingProgress {
				return s.accept(time.Now())
			}
			s.pending[0].marked = true
			if s.synchronized && len(s.pending) == 1 && !s.stopped && s.interval == 0 {
				// All cells reached the terminal. A missing mode reply
				// must not hold the next paint for a full transfer.
				s.lastReceipt = time.Now()
				s.wake()
			}
			return true
		}
	}
	if s.answeredDA1 < s.askedDA1 {
		s.answeredDA1++
		// Until the first grid header, discovery can be our only sign
		// of progress through the opening screens. Give the remaining
		// output its own window without confirming any scroll.
		if len(s.pending) == 0 && s.answeredDA1 == s.askedDA1 {
			s.wake()
		} else if s.remote && !s.primed && (len(s.pending) == 0 || s.pending[0].kind == gridStart) &&
			s.ahead.After(s.discovery) && time.Since(s.discovery) >= scrollSlack {
			remaining := min(scrollMaxWait, s.ahead.Sub(s.discovery))
			s.discovery = time.Now()
			s.ahead = s.discovery.Add(remaining)
		}
		if !s.responds {
			s.enableReports(false, true)
		}
	}
	return false
}

// The wheel timer always rechecks pacing. Once stopped only a fully
// drained queue can wake the quit handler.
func (s *scrollOutput) wake() {
	if s.drained != nil {
		close(s.drained)
		s.drained = nil
	}
}

func (s *scrollOutput) accept(at time.Time) bool {
	report := s.pending[0]
	s.pending = s.pending[1:]
	if len(s.pending) == 0 {
		s.wake()
	}
	if at.IsZero() {
		at = time.Now()
	}
	elapsed := report.firstHalf + at.Sub(report.start)
	// An entire burst may be queued behind the opening paint, including
	// a focus change and the first full grid. Once we see real progress,
	// don't charge that backlog against any of the remaining writes.
	// Keep the original measurements for ordinary fast exchanges.
	if len(s.pending) > 0 && at.Sub(s.pending[0].start) >= scrollSlack {
		if report.kind == gridMiddle {
			// The remaining bytes get their own deadline. Keep the
			// complete transfer time for pacing and paint detection.
			s.pending[0].firstHalf = elapsed
		}
		for i, next := range s.pending {
			if next.start.Before(at) {
				s.pending[i].start = at
			}
		}
	}
	if report.kind == kittyPaintCheck {
		// A suspended GUI can deliver an old click together with this
		// reply, even seconds after the first acknowledgement. Measure
		// the short paint and paired-click guards from its return.
		s.paintChecked = at
		s.settleUntil = time.Time{}
		if until := at.Add(kittyBurstGap); s.paintUntil.Before(until) {
			s.paintUntil = until
		}
		if until := at.Add(2 * kittyBurstGap); s.burstUntil.Before(until) {
			s.burstUntil = until
		}
		return true
	}
	if report.kind == openingProgress {
		if len(s.pending) != 0 && s.pending[0].kind == openingProgress {
			s.pending[0].start = at
		}
		// Move the estimate along with each section's start. The
		// bytes behind the last marker haven't reached the wire yet.
		s.ahead = at.Add(min(scrollMaxWait, s.ahead.Sub(report.start)))
		if s.stopped && s.remote && len(s.pending) == 0 && elapsed >= scrollSlack {
			// The reset follows this screen. A key still down after a
			// slow opening reply may be released during its transfer.
			s.openingReleaseUntil = s.ahead
		}
		return true
	}
	s.lastReceipt = at
	if report.kind != gridEnd {
		s.ahead = time.Time{}
		if !s.primed || !s.synchronized {
			s.transit = elapsed
		} else if report.size > 0 {
			s.transfer = elapsed
		}
		s.primed = true
		return true
	}
	// A terminal can answer DA1 during discovery and filter it later.
	// While the marker is unreliable, either grid may be on screen.
	s.missingBoundary = report.afterDA1 != 0 && !report.marked
	if !s.responds {
		s.enableReports(s.synchronized, s.useDA1)
		return true
	}
	if len(s.pending) == 0 && s.deferred != 0 {
		s.interval, s.shown = 0, awaitingPaint
		return true
	}
	// The request before the first cells measures the link alone. If a
	// full frame costs little more, waiting a round trip between paints
	// makes a fast, distant terminal stutter. Pace by the extra cost of
	// sending the cells. Fall back to one frame if the queue grows.
	s.interval = 0
	if s.synchronized && elapsed > 0 && elapsed < min(2*s.transit, 250*time.Millisecond) {
		s.interval = max(time.Second/60, elapsed-s.transit)
	}
	s.transfer = elapsed
	s.previous, s.shown = s.shown, report.number
	s.recordPaint(at, elapsed)
	return true
}

func (s *scrollOutput) recordPaint(at time.Time, elapsed time.Duration) {
	s.overlapping = at.Before(s.burstUntil)
	s.paintUntil, s.burstUntil, s.settleUntil = time.Time{}, time.Time{}, time.Time{}
	s.paintDue = time.Time{}
	// Even a single step on a LAN can arrive at Kitty in milliseconds
	// while the GUI holds a press against the old pixels for much longer.
	// Include the time spent preparing the frame before the first write.
	gap := at.Sub(s.lastWheel)
	wheel := s.remote && gap >= 0 && gap < scrollReplyLimit
	stalled := s.remote && (at.Sub(s.lastBatch) < scrollReplyLimit || elapsed > kittyPaintLimit)
	if !s.kitty || !wheel && !stalled && elapsed < kittyBurstGap {
		return
	}
	s.paintUntil = at.Add(min(max(elapsed, kittyBurstGap), kittyPaintLimit))
	// Check an isolated step even if rendering took only a few ms.
	// A separate reply can end the longer guard for a responsive GUI.
	// Don't request one for every step in a continuous burst.
	if stalled {
		s.settleUntil = at.Add(3 * kittyPaintLimit)
		s.paintDue = s.lastWheel.Add(2 * kittyBurstGap)
	} else if wheel {
		s.settleUntil = at.Add(kittyPaintLimit)
		s.paintDue = at
		if s.overlapping {
			s.paintDue = s.lastWheel.Add(kittyBurstGap)
		}
	}
	// A blocked GUI can deliver several wheel events, a button press
	// and its release together over 700 ms after the report. Retain
	// the prior hit regions for those bursts only.
	s.burstUntil = at.Add(time.Second)
}

// Discard the timer when another scroll has superseded this layout.
type kittyPaintIdle uint64

// ScrollRefreshMsg asks the event loop to tag the current view again.
// A deferred grid needs a real view to order it with other updates.
type ScrollRefreshMsg uint64

func (p *OutputPace) refresh(out io.Writer) tea.Msg {
	s := &p.scroll
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.paintDue.IsZero() {
		now := time.Now()
		// Poll cannot see a key the reader has already taken. Avoid
		// queuing a new round trip behind navigation or quit. Preserve
		// the presentation check for buffered pointer presses.
		read := p.reads.Load()
		key := p.queuedInput.first(read, 0).key && p.presses.first(read, 0).order == 0
		if !key && !s.stopped && s.reportsSet && !now.Before(s.ahead) &&
			s.readyKitty(now) && s.serial.Load() == s.shown && !p.inputWaiting() {
			// A fast series can end before we know which step was the
			// last. Only check it if no newer layout takes its place.
			if delay := s.paintDue.Sub(now); delay > 0 {
				id := kittyPaintIdle(s.shown)
				return tea.BatchMsg{tea.Tick(delay, func(time.Time) tea.Msg { return id })}
			}
			// The previous write has reached Kitty. Order this one
			// before any subsequent grid while holding the writer lock.
			const query = ansi.RequestModeSynchronizedOutput
			if n, err := io.WriteString(out, query); err == nil && n == len(query) {
				s.pending = append(s.pending, scrollReport{kind: kittyPaintCheck, start: time.Now()})
			}
		}
		s.paintDue = time.Time{}
	}
	if !s.stopped && s.responds && s.deferred != 0 && len(s.pending) == 0 {
		return ScrollRefreshMsg(s.sent)
	}
	return nil
}
