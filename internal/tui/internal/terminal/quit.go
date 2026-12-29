package terminal

import (
	"io"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

type quitCheck struct{ reset bool }

const (
	quitChecks         = 8 // Bound shutdown even if the mouse keeps moving.
	quitQuiet          = 3 * time.Millisecond
	quitMotion         = quitChecks * quitQuiet
	quitStartup        = 5 * time.Millisecond
	remoteReleaseLimit = 180 * time.Millisecond
	remoteTap          = 120 * time.Millisecond
)

// After accepting QuitMsg Bubble Tea stops reading its unbuffered message
// channel. Ultraviolet can still be sending events decoded from the same
// read. A blocked send survives cancellation and triggers Bubble Tea's
// 500 ms input timeout. Keep receiving briefly without executing input.
// Remove this guard once the input reader supports cancellable sends.
func drainOnQuit(out io.Writer, pace *OutputPace, filter func(tea.Model, tea.Msg) tea.Msg) func(tea.Model, tea.Msg) tea.Msg {
	var releases, remote, localKitty bool
	var kittyReady func() bool
	var lastMotion, lastPress time.Time
	var drain quitDrain
	return func(model tea.Model, msg tea.Msg) tea.Msg {
		pace.observeInput(msg)
		if _, ok := msg.(uv.PrimaryDeviceAttributesEvent); ok && pace != nil && pace.scroll.attributes() {
			return pace.refresh(out)
		}
		if v, ok := msg.(tea.ModeReportMsg); ok && pace != nil && v.Mode == ansi.ModeSynchronizedOutput {
			if pace.scroll.reply(v, pace.reports.first(pace.reads.Load(), 1).at) {
				return pace.refresh(out)
			}
			pace.syncMode.reply()
		}
		if drain.remaining > 0 {
			return drain.receive(out, pace, msg)
		}
		switch v := msg.(type) {
		case kittyPaintIdle:
			if pace != nil && pace.scroll.serial.Load() == uint64(v) {
				return pace.refresh(out)
			}
			return nil
		case tea.KeyPressMsg:
			// Count even a press that precedes the first keyboard reply.
			// Forget unmatched presses after an idle second. A terminal
			// may only report releases for a subset of keys.
			now := time.Now()
			if !releases || now.Sub(lastPress) >= time.Second {
				drain.held = 0
			}
			drain.pressKey(v.IsRepeat)
			lastPress = now
			// Full keyboard reports include the Ctrl key on its own.
			// Count it for shutdown but don't disarm a pending Ctrl+C.
			if v.Code >= tea.KeyLeftShift && v.Code <= tea.KeyIsoLevel5Shift {
				return nil
			}
		case tea.KeyReleaseMsg:
			drain.releaseKey()
		case tea.BlurMsg:
			drain.held = 0
		case tea.MouseMotionMsg:
			lastMotion = time.Now()
		case tea.EnvMsg:
			remote = remoteSession(v)
			if pace != nil {
				pace.scroll.environment(v)
			}
			localKitty = !remote && kittyWindow(v)
		case tea.TerminalVersionMsg:
			if pace != nil {
				pace.terminalVersion(v.Name)
			}
		case tea.KeyboardEnhancementsMsg:
			// A reply split across reads may only be recognizable here.
			releases = v.SupportsEventTypes()
			if !releases {
				drain.held = 0
			}
			if pace != nil {
				pace.keyboard.reply()
			}
		case tea.InterruptMsg:
			// An interrupt can end the program before probe cleanup runs.
			if kittyReady != nil {
				kittyReady()
			}
		case tea.QuitMsg:
			release, motion := pace.quitWaits(remote)
			drain.remaining = quitChecks
			motionAge := time.Since(lastMotion)
			drain.moving = motionAge < quitMotion
			if pace != nil {
				drain.lastRead = pace.reads.Load()
				pace.scroll.stop()
			}
			// Stop mouse reports while we still have a reader. Waiting
			// until renderer shutdown can leave coordinates for the shell.
			stop := ansi.ResetModeMouseButtonEvent + ansi.ResetModeMouseAnyEvent + ansi.ResetModeMouseExtSgr
			if releases {
				// The renderer still pops our keyboard stack entry.
				stop += ansi.KittyKeyboard(ansi.KittyReportEventTypes, 3)
			}
			if kittyReady != nil && kittyReady() && localKitty && releases && drain.held > 0 && release > quitStartup {
				var sequence string
				drain.marker, sequence = kittyResetMarker()
				if drain.marker != "" {
					stop += sequence
					// A stalled terminal can resume with pending key releases.
					// The marker or the final release ends this wait early.
					release = time.Second
				}
			}
			_, _ = io.WriteString(out, stop)
			reset := time.Now()
			drain.motionUntil = reset.Add(motion)
			// SSH may deliver pointer events in bursts. If the last event
			// is older than the local motion window but could still be in
			// the current exchange, briefly check for another one. Only
			// confirmed movement needs the full remote wait.
			if remote && !drain.moving && motionAge < motion {
				drain.probeUntil = reset.Add(min(motion, 2*quitMotion))
			}
			if releases && drain.held > 0 {
				drain.released = make(chan struct{})
				// A slow link or a recently stalled GUI can queue a
				// release long after the measured round trip. Give taps
				// their usual chance to complete without another query.
				if remote && pace != nil && (release > remoteTap || reset.Sub(pace.scroll.paintChecked) < scrollMaxWait) &&
					pace.scroll.resetBudget(reset) != 0 {
					drain.releaseUntil = reset.Add(release)
					release = min(release, remoteTap)
				}
				return drain.checkAfter(release)
			}
			return drain.checkAfter(quitQuiet)
		}
		// The keyboard response can precede EnvMsg. Monochrome sessions
		// also report releases, even though they never request images.
		if localKitty && releases && kittyReady == nil {
			kittyReady = probeKittyMarker(out)
		}
		return filter(model, msg)
	}
}

func (p *OutputPace) roundTrip() time.Duration {
	rtt := time.Duration(p.keyboard.roundTrip.Load())
	// xterm can answer the synchronized output query without keyboard
	// enhancements. The shorter exchange is less affected by initial paint.
	if syncRTT := time.Duration(p.syncMode.roundTrip.Load()); syncRTT > 0 && (rtt == 0 || syncRTT < rtt) {
		return syncRTT
	}
	return rtt
}

// A key held past the reset may never send a release. Motion reports
// can arrive later than a key release or on terminals that never
// report releases. Both ordinary waits start at reset. An explicit
// reset confirmation, if needed, has its own bounded reply window.
func (p *OutputPace) quitWaits(remote bool) (release, motion time.Duration) {
	var rtt time.Duration
	if p != nil {
		rtt = time.Duration(p.keyboard.roundTrip.Load())
		if remote {
			// A connection can slow down after the startup probes. The
			// scroll header crosses the link before the large grid. Use
			// that exchange too, without charging for the grid itself.
			rtt = max(p.roundTrip(), p.scroll.transit)
		} else if sent := p.keyboard.sent.Load(); sent != nil && time.Since(*sent) < 700*time.Millisecond {
			// Bubble Tea drains replies for a second after a query.
			// Leave time for restoration within that window.
			return quitStartup, 0
		}
	}
	if remote {
		grace := rtt + max(6*time.Millisecond, rtt/3)
		release = min(max(grace, 12*time.Millisecond), remoteReleaseLimit)
		// A severely delayed Kitty session may no longer have recent
		// enough reports to request a reset confirmation. Allow one
		// measured trip for the outstanding key only. Taps wake it.
		if p != nil && p.scroll.kitty && p.scroll.serial.Load() != 0 && rtt > remoteReleaseLimit {
			release = min(grace, time.Second)
		}
		motion = min(max(grace, quitMotion), 250*time.Millisecond)
		return release, motion
	}
	// Initial painting can inflate the first local round trip. Allow
	// at least three 60 Hz frames for a later stall while the terminal
	// is processing the reset. The last release ends this wait early.
	release = min(max(rtt/2+12*time.Millisecond, 50*time.Millisecond), 70*time.Millisecond)
	return release, quitMotion
}

type quitDrain struct {
	releaseUntil time.Time
	resetReply   chan struct{}
	marker       string
	held         int
	moving       bool
	motionUntil  time.Time
	probeUntil   time.Time
	remaining    int
	lastRead     uint64
	pending      readCount
	received     bool
	partial      *partialRead
	released     chan struct{}
}

func (d *quitDrain) pressKey(repeat bool) {
	if !repeat || d.held == 0 {
		d.held++
	}
}

// Overlapping keys can be released in either order. A release for
// the preceding key must not end the wait for the exit key.
func (d *quitDrain) releaseKey() {
	if d.held == 0 {
		return
	}
	d.held--
	if d.held == 0 && d.released != nil {
		close(d.released)
		d.released = nil
	}
}

func (d *quitDrain) receive(out io.Writer, p *OutputPace, msg tea.Msg) tea.Msg {
	switch v := msg.(type) {
	case quitCheck:
		if until := d.releaseUntil; !until.IsZero() && d.released != nil {
			d.releaseUntil = time.Time{}
			// A release can still be in flight after a stalled paint.
			// The DA1 reply follows the reset and any queued releases.
			// Once sent, consume it even if a release beats the reply.
			if budget := p.scroll.resetBudget(time.Now()); budget > 0 && p.readCutoff() == d.lastRead {
				const query = ansi.RequestPrimaryDeviceAttributes
				if n, err := io.WriteString(out, query); err == nil && n == len(query) {
					d.released = nil
					d.resetReply = make(chan struct{})
					return waitForInput(budget, d.resetReply, "")
				}
			}
			if remaining := time.Until(until); remaining > 0 {
				return d.checkAfter(remaining)
			}
		}
		d.marker = ""
		if v.reset {
			d.received = true
			d.motionUntil = time.Time{}
		}
		d.remaining--
		if d.remaining > 0 {
			return d.next(p)
		}
		return tea.Quit()
	case tea.InterruptMsg:
		if d.marker != "" {
			_ = os.Remove(d.marker)
		}
		return msg
	case uv.PrimaryDeviceAttributesEvent:
		if d.resetReply != nil {
			close(d.resetReply)
			d.resetReply = nil
			d.motionUntil, d.probeUntil = time.Time{}, time.Time{}
			return nil
		}
		// Let Bubble Tea account for terminal replies before restoration.
		return msg
	case tea.KeyPressMsg:
		// Another key can be in the same input burst as the exit key.
		// Account for its release without restarting the timer.
		if d.released != nil {
			d.pressKey(v.IsRepeat)
		}
		d.received = true
	case tea.KeyReleaseMsg:
		d.releaseKey()
		d.received = true
	case tea.MouseMotionMsg:
		d.moving, d.received = true, true
	case tea.MouseMsg, tea.PasteMsg, uv.UnknownEvent:
		d.received = true
	}
	return nil
}

func (d *quitDrain) next(p *OutputPace) tea.Msg {
	if p != nil {
		if done, until := p.scroll.drain(); done != nil {
			return waitForInput(time.Until(until), done, "")
		}
		// Keep listening only for a key that outlasted the opening
		// marker. Its release can end the wait without a further query.
		if wait := time.Until(p.scroll.openingReleaseUntil); d.released != nil && wait > 0 {
			return d.checkAfter(wait)
		}
	}
	d.released = nil
	if p != nil {
		// The reader and the event loop can wake together.
		ready := p.inputWaiting()
		last := p.reads.Load()
		pending := p.queuedInput.first(last, 0)
		// One read can contain thousands of keys. Give the decoder time
		// to finish only while the same batch is shrinking. New reads and
		// stalled counts still spend the shutdown budget.
		if last == d.lastRead && pending.order == d.pending.order && pending.remaining < d.pending.remaining {
			d.remaining++
		}
		queued := pending.order != 0
		d.received = d.received || ready || p.started.Load() > last || last != d.lastRead || queued
		d.lastRead, d.pending = last, pending
		// Cancellation also dispatches incomplete sequences. A trailing
		// byte arriving after the first timeout can start a new timeout.
		// Do not extend the wait for a grapheme already dispatched.
		hint := p.partialRead.Load()
		if hint != d.partial && (d.partial == nil || queued) && hint.active(last) {
			d.partial, d.received = hint, true
			return d.checkAfter(uv.DefaultEscTimeout)
		}
	}
	var wait time.Duration
	if d.received {
		d.received = false
		wait = quitQuiet
	}
	// A key release may arrive before the terminal processes the mouse
	// reset. Cover that gap only while the pointer is moving. Later motion
	// cannot move the deadline.
	if d.moving {
		wait = max(wait, time.Until(d.motionUntil))
	} else if !d.probeUntil.IsZero() {
		wait = max(wait, time.Until(d.probeUntil))
	}
	if wait > 0 {
		return d.checkAfter(wait)
	}
	d.remaining = 0
	return tea.Quit()
}

// Bubble Tea runs a BatchMsg directly, without another model update.
// Releasing the last key ends the first wait immediately. Later checks
// use a nil channel so they only wait for the timer.
func (d *quitDrain) checkAfter(after time.Duration) tea.Msg {
	return waitForInput(after, d.released, d.marker)
}

func waitForInput(after time.Duration, released <-chan struct{}, marker string) tea.Msg {
	timer := time.NewTimer(after)
	return tea.BatchMsg{func() tea.Msg {
		defer timer.Stop()
		if marker != "" {
			return waitKittyReset(marker, released, timer.C)
		}
		select {
		case <-released:
		case <-timer.C:
		}
		return quitCheck{}
	}}
}
