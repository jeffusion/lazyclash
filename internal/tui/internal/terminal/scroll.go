package terminal

import (
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
)

// A PTY accepting a write says nothing about what the SSH client can see.
// A mode report requested after a synchronized update orders that update
// with mouse presses on the same input stream.
type scrollOutput struct {
	serial              atomic.Uint64
	opening             atomic.Bool
	final               atomic.Pointer[finalRead]
	kitty               bool      // event loop only
	queued              readCount // event loop only
	openingReleaseUntil time.Time // event loop only
	paintChecked        time.Time // event loop only

	mu                          sync.Mutex
	tagged, primed, stopped     bool
	remote, serverMux, restored bool

	// Capabilities and the number of application DA1s on the wire,
	// excluding the grid's own progress markers.
	responds, synchronized, useDA1 bool
	askedDA1, answeredDA1          int
	discovery                      time.Time
	missingBoundary, reportsSet    bool

	// Order and pace the writes that actually left Bubble Tea.
	sent, shown, previous       uint64
	transit, interval, transfer time.Duration
	lastReceipt                 time.Time
	pending                     []scrollReport
	drained                     chan struct{}
	deferred                    int // bytes submitted without a trailing query
	ahead                       time.Time
	overtaken                   bool

	// Kitty may still be presenting an acknowledged update.
	paintUntil, burstUntil, settleUntil time.Time
	lastWheel, lastBatch, paintDue      time.Time
	overlapping                         bool

	// Fallback when no reports arrive.
	written time.Time
	before  uint64
	grace   time.Duration
}

// Only a closing reply commits a grid. Startup discovery and the
// optional DA1 boundary are tracked separately so they cannot advance it.
type scrollMarker uint8

const (
	gridEnd scrollMarker = iota
	gridStart
	gridMiddle
	openingProgress
	kittyPaintCheck
)

type scrollReport struct {
	kind          scrollMarker
	number        uint64
	start         time.Time
	firstHalf     time.Duration // elapsed before the progress checkpoint
	openingBudget time.Duration // queued output before an opening marker
	size          int
	// A progress request follows at least one successful DA1. Preserve
	// the order even when the next discovery query is still in flight.
	afterDA1 int
	marked   bool // the first cells may now be visible
	// On SSH the last mode queries and DA1 precede the reset. Only
	// the mode reply after the reset confirms the complete grid.
	resetModes int
	atReset    bool
}

// If a terminal stops replying, keep consuming outstanding reports but
// stop adding to the queue. Time alone never confirms a different row.
const (
	scrollReplyLimit = 2 * time.Second
	scrollMaxWait    = 6 * time.Second
	scrollMinRate    = 8 << 10
	scrollSlack      = 500 * time.Millisecond
)

const (
	kittyPaintLimit = 200 * time.Millisecond
	kittyBurstGap   = 50 * time.Millisecond
)

func (s *scrollOutput) stalled(now time.Time) bool {
	if len(s.pending) == 0 {
		return false
	}
	first := s.pending[0]
	if first.kind == openingProgress {
		return now.Sub(first.start) >= scrollMaxWait
	}
	return now.Sub(first.start) >= s.replyBudget(first.size)
}

func (s *scrollOutput) checkingPaint() bool {
	return len(s.pending) != 0 && s.pending[0].kind == kittyPaintCheck
}

// At 8 KiB/s even a working terminal needs five seconds for a 40 KiB
// frame. Only allow for those bytes if the header was acknowledged.
func (s *scrollOutput) replyBudget(size int) time.Duration {
	if !s.primed {
		return scrollReplyLimit
	}
	transmit := time.Duration(size) * time.Second / scrollMinRate
	return min(scrollMaxWait, max(scrollReplyLimit, transmit+scrollSlack))
}

func (s *scrollOutput) pendingBytes() int {
	var size int
	for _, report := range s.pending {
		size += report.size
	}
	return size
}

// A multiplexer on the server can answer DA1 or DECRQM before the SSH
// client sees any cells. TERM alone can describe a client-side multiplexer,
// whose replies still travel over the link.
func (s *scrollOutput) environment(env tea.EnvMsg) {
	s.kitty = env.Getenv("TERM") == "xterm-kitty"
	s.mu.Lock()
	defer s.mu.Unlock()
	s.remote = remoteSession(env)
	if env.Getenv("TMUX") != "" || env.Getenv("STY") != "" || env.Getenv("ZELLIJ") != "" {
		s.serverMux, s.responds = true, false
	}
}

// TrackScroll requires a paired terminal reader and writer.
func (p *OutputPace) TrackScroll() bool {
	return p != nil && p.input != nil
}

func (p *OutputPace) NextScroll() uint64 { return p.scroll.serial.Add(1) }

// Independent pointer input after a paint shows that the event loop is
// running again. Don't count events from the same burst as the press.
func (s *scrollOutput) pointerActivity(read readCount, wheel bool) {
	at := read.at
	if !s.kitty || at.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if wheel {
		if read.remaining > 1 || at.Sub(s.lastWheel) < 10*time.Millisecond {
			s.lastBatch = at
		}
		s.lastWheel = at
	}
	if at.After(s.paintUntil) && at.Add(kittyBurstGap).Before(s.burstUntil) {
		s.burstUntil = at.Add(kittyBurstGap)
	}
}

// ScrollAtPress returns the last reported layout and the oldest layout
// that could still be visible. In the overlap, only a hit common to both
// layouts is unambiguous.
func (p *OutputPace) ScrollAtPress(retry uint64) (shown, previous uint64, ok bool) {
	s := &p.scroll
	s.mu.Lock()
	defer s.mu.Unlock()
	at := p.press.at
	if at.IsZero() {
		at = time.Now()
	}
	if s.shown == awaitingPaint || len(s.pending) > 0 && (!s.responds || s.stalled(at)) {
		// A terminal may stop answering even after a positive probe.
		return 0, 0, false
	}
	if s.sent == 0 || s.responds {
		if len(s.pending) > 0 && (p.press.order > s.before || s.pending[0].marked) {
			if !s.primed {
				return 0, 0, false
			}
			report := s.pending[0]
			// A terminal can stop replying after the initial header. Once
			// an entire frame could have arrived even without a reply,
			// lack of a closing marker cannot authorize an older grid.
			if s.remote && at.Sub(report.start) >= scrollSlack && at.Sub(s.lastReceipt) >= max(scrollSlack, s.transfer+s.transfer/3) {
				// The next mode reply can be in the same read as the press.
				if p.press.order == 0 || p.reports.first(p.reads.Load(), 0).order != p.press.order {
					return 0, 0, false
				}
			}
			if s.remote && report.kind == gridStart {
				// A progressive terminal may have painted the row after
				// losing every header reply. With a single pending grid
				// only clicks common to both layouts are unambiguous.
				return s.shown, s.sent, len(s.pending) == 2 && s.deferred == 0
			}
			uncertain := report.atReset || report.marked || s.missingBoundary || s.remote && report.afterDA1 == 0
			if report.kind == gridEnd && (uncertain || !s.synchronized || at.Sub(report.start) >= scrollReplyLimit) {
				// Rows on either side of the cursor can already belong
				// to different frames during a progressive paint. Even
				// synchronized output can time out during a long transfer.
				// With a deferred query the only remaining report belongs
				// to a grid between shown and sent. A reversal can put the
				// same card at both ends while another one is visible.
				return s.shown, s.sent, len(s.pending) == 1 && s.deferred == 0
			}
		}
		// A stalled Kitty can deliver the preceding wheel events and
		// the click together just before acknowledging a newer frame.
		burst := p.press.burst && !s.paintUntil.IsZero() && (at.Before(s.burstUntil) || len(s.pending) > 0)
		// SSH can combine a single press and release even when the
		// client sent them separately. Allow that pair after the retry
		// prompt or an independent check of this particular frame has
		// had another paint interval. Never exempt wheel or double clicks.
		if burst && p.press.paired && len(s.pending) == 0 {
			checked := s.paintChecked.After(s.lastReceipt) && at.Sub(s.paintChecked) >= 2*kittyBurstGap
			prompted := retry != 0 && retry == s.shown && at.Sub(s.paintUntil) >= kittyPaintLimit
			burst = !checked && !prompted
		}
		catchingUp := retry == 0 && at.Before(s.settleUntil) && at.Before(s.burstUntil)
		if s.checkingPaint() || at.Before(s.paintUntil) || burst || catchingUp {
			// With multiple reports in the same paint interval even
			// the previous frame might never have reached the display.
			return s.shown, s.previous, !s.overlapping
		}
		return s.shown, s.shown, true
	}
	// Never reinterpret a queued press against a frame still being written.
	ok = !s.written.IsZero() && p.press.order > s.before && at.Sub(s.written) >= s.grace
	// A buffered SSH channel can accept the entire burst in milliseconds
	// while the visible list is seconds behind. Without any replies, only
	// a hit that didn't move is safe until the user acknowledges the notice.
	return s.sent, 0, ok
}

// ScrollReplying distinguishes a paint in progress from a display that
// cannot tell us when even a retry prompt becomes visible.
func (p *OutputPace) ScrollReplying() bool {
	s := &p.scroll
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.responds && !s.stalled(time.Now())
}

// Limit unacknowledged scrolls. Keep applying every delta and periodically
// publish even without feedback.
func (p *OutputPace) ScrollDelay(id uint64) time.Duration {
	s := &p.scroll
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.responds || s.stopped {
		return 0
	}
	const frame = time.Second / 60
	// A submitted layout can still be waiting for Bubble Tea to diff it.
	if id > s.sent {
		return frame
	}
	if n := len(s.pending); n != 0 {
		if n == 1 && s.checkingPaint() {
			return 0
		}
		if s.pending[0].kind == openingProgress {
			// A fresh precautionary request needn't delay an isolated
			// first step. Once behind, collect all deltas until the
			// opening paint advances instead of queuing unseen grids.
			age := time.Since(s.pending[0].start)
			if !s.overtaken && id == 0 && age < scrollSlack {
				return 0
			}
			return max(0, scrollMaxWait-age)
		}
		wait := time.Second
		if s.interval > 0 {
			frames := 0
			for _, r := range s.pending {
				if r.kind == gridEnd {
					frames++
				}
			}
			if frames < 6 {
				wait = s.interval
			}
			return min(frame, max(0, wait-time.Since(s.pending[n-1].start)))
		}
		if n == 1 && s.synchronized && s.pending[0].marked {
			// Allow the closing reply to arrive in the following read.
			return max(0, 2*frame-time.Since(s.lastReceipt))
		}
		// One frame at a time. A receipt wakes the timer, so we only
		// need the deadline for a missing reply, not a 60 Hz poll.
		if budget := s.replyBudget(s.pending[0].size); budget > scrollReplyLimit {
			wait = budget
		}
		return max(0, wait-time.Since(s.pending[0].start))
	}
	return 0
}

func (p *OutputPace) ScrollDrained() <-chan struct{} {
	done, _ := p.scroll.drain()
	return done
}

// Once the current layout has arrived, no future press needs the older
// hit regions. The event loop checks this before handling the next input.
func (p *OutputPace) ScrollDisplayed(id uint64) bool {
	s := &p.scroll
	s.mu.Lock()
	defer s.mu.Unlock()
	// A stalled GUI can queue an old press for longer than the
	// ordinary burst window. Keep the hit regions until it responds.
	if id == 0 || s.shown != id || s.checkingPaint() {
		return false
	}
	if s.burstUntil.IsZero() {
		return true
	}
	queued := p.presses.first(p.reads.Load(), 0)
	return !time.Now().Before(s.burstUntil) && (queued.at.IsZero() || !queued.at.Before(s.burstUntil))
}

// A selection redraw after a confirmed scroll doesn't move any cards.
// Its bytes can still precede the keyboard reset, so include the rest of
// that transfer in the reply deadline. Never add a query behind another
// pending reply or more than one normal reply window of output.
func (s *scrollOutput) resetBudget(now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	ahead := s.ahead.Sub(now)
	if ahead > scrollReplyLimit || s.answeredDA1 == 0 || !s.readyKitty(now) {
		return 0
	}
	return scrollReplyLimit + max(scrollSlack, ahead)
}

func (s *scrollOutput) readyKitty(now time.Time) bool {
	return s.kitty && s.responds && s.primed && !s.useDA1 && !s.missingBoundary &&
		s.answeredDA1 == s.askedDA1 &&
		s.sent == s.shown && len(s.pending) == 0 &&
		(now.Sub(s.paintUntil) < scrollMaxWait || now.Sub(s.paintChecked) < scrollMaxWait)
}

// Stop issuing reports before the final renderer flush.
func (s *scrollOutput) stop() {
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
}

// Recheck after the first timeout: the start of the frame may have
// arrived while we were already shutting down.
func (s *scrollOutput) drain() (<-chan struct{}, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Count time already spent on the wire, not just quit time.
	var until time.Time
	switch {
	case len(s.pending) == 0:
		// Glyph and graphics queries can be behind the entire opening
		// screen even if we quit before the first scroll was written.
		if s.stopped && s.remote && !s.serverMux && s.answeredDA1 < s.askedDA1 &&
			(s.answeredDA1 > 0 || s.kitty && s.responds && s.askedDA1 > 1) {
			until = s.ahead
		}
	case s.pending[0].kind == openingProgress:
		// Before discovery completes there may already be more than
		// one window of output. Allow for only the bytes preceding
		// this marker. Later graphics must not delay its timeout.
		first := s.pending[0]
		until = first.start.Add(max(scrollMaxWait, first.openingBudget))
	case s.stopped && s.checkingPaint() && len(s.pending) == 1:
		// An already-issued presentation check follows the slow
		// frame. Allow its return trip after a GUI or SSH stall.
		wait := min(scrollMaxWait, scrollReplyLimit+max(scrollSlack, s.transit))
		until = s.pending[0].start.Add(wait)
	default:
		until = s.pending[len(s.pending)-1].start.Add(s.replyBudget(s.pendingBytes()))
		if s.stopped && s.pending[0].kind != gridEnd && s.ahead.After(until) {
			until = s.ahead
		}
	}
	if !until.After(time.Now()) {
		return nil, time.Time{}
	}
	if s.drained == nil {
		s.drained = make(chan struct{})
	}
	return s.drained, until
}

// OpeningDelay allows a few frames to coalesce motion only while a large
// opening paint is in flight. A PTY write can return immediately even
// when reversing the wheel would queue many screenfuls on the SSH link.
func (p *OutputPace) OpeningDelay(images bool) time.Duration {
	if !p.TrackScroll() {
		return 0
	}
	s := &p.scroll
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !s.kitty || !s.remote || s.serverMux || s.stopped || s.sent != 0 {
		return 0
	}
	const wait = 4 * time.Second / 60
	if !images && len(s.pending) > 0 && s.pending[0].kind == openingProgress {
		if (now.Sub(s.pending[0].start) >= time.Second/60 || p.roundTrip() >= time.Second/60) && !s.stalled(now) {
			return wait
		}
		return 0
	}
	sent := p.keyboard.sent.Load()
	rtt := time.Duration(p.keyboard.roundTrip.Load())
	if sent == nil || rtt <= 0 || s.ahead.Sub(now) < time.Second {
		return 0
	}
	age := now.Sub(*sent) - rtt
	if images {
		// Only a discovery reply appreciably slower than keyboard
		// negotiation warrants separating the first image upload.
		if age > scrollSlack || s.discovery.IsZero() || now.Sub(s.discovery) < rtt+wait {
			return 0
		}
	} else {
		if rtt < wait || age > scrollReplyLimit {
			return 0
		}
		if s.askedDA1 == 0 {
			// NO_COLOR skips discovery. Limit the hint to input that
			// arrived alongside the keyboard reply.
			if age > wait {
				return 0
			}
		} else if s.askedDA1 == s.answeredDA1 {
			return 0
		}
	}
	return wait
}
