package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/nelvko/lazyclash/internal/tui/internal/shortcuts"
	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/pages/proxies"
)

// OutputPace connects this instance to its terminal writer.
func (m Model) OutputPace() *terminal.OutputPace { return m.outputPace }

// A pointer identifies a single scheduled paint. A tick from a previous
// batch must never publish or cancel a newer one.
type wheelFrame struct {
	started   time.Time
	button    tea.MouseButton
	grid      proxies.BodyLayout
	motion    tea.MouseMotionMsg
	moved     bool
	reconcile bool
}

// A small movement between wheel events mustn't force every intermediate
// grid onto a slow link. Replay the last hover on the freshly laid out
// cards, including their tooltip anchors. Drags and other panes stay live.
func (m *Model) queueWheelHover(event tea.MouseMotionMsg) bool {
	if event.Button != tea.MouseNone {
		return false
	}
	if m.trackMemberScroll() {
		if !m.menu.Bounds().Contains(event.X, event.Y) {
			return false
		}
	} else if m.proxyScroll == nil {
		return false
	} else {
		g := m.viewport()
		if event.X < g.X || event.X >= g.X+g.Width || event.Y < g.Y || event.Y >= g.Y+g.Height {
			return false
		}
	}
	m.wheelFrame.motion, m.wheelFrame.moved = event, true
	return true
}

func (m *Model) afterWheel(f *wheelFrame, wait time.Duration) tea.Cmd {
	if wait > time.Second/60 && (m.proxyScroll != nil || m.trackProxyScroll()) {
		if done := m.outputPace.ScrollDrained(); done != nil {
			timer := time.NewTimer(wait)
			return func() tea.Msg {
				defer timer.Stop()
				select {
				case <-done:
				case <-timer.C:
				}
				return f
			}
		}
	}
	return tea.Tick(wait, func(time.Time) tea.Msg { return f })
}

func (m *Model) wheelDelay(recheck bool) time.Duration {
	wait := m.outputPace.Delay()
	track := m.trackMemberScroll() || m.trackProxyScroll()
	if h := m.proxyScroll; h != nil {
		wait = max(wait, m.outputPace.ScrollDelay(h.last))
	} else if track {
		wait = max(wait, m.outputPace.ScrollDelay(0))
	}
	// Once a timer is armed, only that timer samples decoder progress.
	// A key arriving just before its tick mustn't consume the sample.
	if wait == 0 && (m.wheelFrame == nil || recheck) && track {
		var start time.Time
		if m.wheelFrame != nil {
			start = m.wheelFrame.started
		}
		if m.outputPace.InputQueued(start) {
			return time.Second / 60
		}
	}
	return wait
}

func (m *Model) finishWheel(tick *wheelFrame) tea.Cmd {
	if m.wheelFrame != tick || m.quitting {
		return nil
	}
	// A write already in progress can finish after the timer was armed.
	// Give queued deltas a chance to arrive before the next paint.
	if wait := m.wheelDelay(true); wait > 0 {
		return m.afterWheel(tick, wait)
	}
	return m.flushWheel()
}

func (m *Model) renderWheel() {
	start := time.Now()
	m.renderFrame(m.wheelFrame != nil && m.wheelFrame.reconcile)
	m.rememberProxyScroll()
	m.outputPace.WheelReady(start)
}

func (m *Model) flushWheel() tea.Cmd {
	if pending := m.wheelFrame; pending != nil {
		if m.routeMembers != nil {
			start := time.Now()
			m.wheelFrame = nil
			if pending.moved {
				m.menu.Mouse(pending.motion)
			}
			m.renderLayout()
			m.outputPace.WheelReady(start)
			return nil
		}
		m.renderWheel()
		m.wheelFrame = nil
		if pending.moved {
			_, cmd := m.updateDashboardHover(pending.motion)
			return cmd
		}
	}
	return nil
}

// Reuse the pending wheel paint for keyboard and scrollbar navigation.
func (m *Model) holdProxyFrame(wait time.Duration) tea.Cmd {
	// The picker records its first frame only when an option actually
	// moves. Cursor changes within the visible rows need no replies.
	if m.proxyScroll == nil && !m.trackMemberScroll() {
		m.proxyScroll = &proxyScrollViews{initial: m.proxyClickLayout()}
	}
	if m.wheelFrame != nil {
		return nil
	}
	m.wheelFrame = &wheelFrame{started: time.Now()}
	return m.afterWheel(m.wheelFrame, wait)
}

// The proxy list calculates its next focus and reveals it in logical body
// coordinates. Only the scroll clamp from layout is needed between steps.
// Let changes of service, directory and notifications through immediately.
func (m *Model) deferProxyLayout() bool {
	f, h := m.wheelFrame, m.proxyScroll
	if f == nil || h == nil {
		return false
	}
	shown := h.visible(h.last)
	if shown == nil || !shown.sameDirectory(m) || m.busy || m.notification.NeedsMouseUpdate() ||
		m.runtime.refreshNeeded || !m.proxyFrame().Ready() || m.inputLayer() != layerPage {
		m.wheelFrame = nil
		return false
	}
	f.reconcile = true
	m.scroll = min(m.scroll, max(0, m.total-m.viewport().Height))
	return true
}

func (m *Model) proxyScrollStep(msg tea.Msg) bool {
	switch event := msg.(type) {
	case tea.KeyPressMsg:
		switch event.String() {
		case "up", "down", "k", "j", "home", "end", "pgup", "pgdown":
			return true
		}
	case tea.MouseClickMsg:
		if event.Button == tea.MouseLeft {
			switch targetIDAtPoint(m.targets, event.X, event.Y) {
			case contentScrollUpID, contentScrollDownID, contentScrollRailID:
				return true
			}
		}
	case tea.MouseReleaseMsg, runtimeResultMsg:
		// A heartbeat still updates the model. It mustn't force the
		// intermediate nodes onto the wire once per second.
		return m.wheelFrame != nil
	}
	return false
}

// Apply every scroll step and flush before unrelated interactions.
func (m *Model) scheduleWheel(msg tea.Msg) tea.Cmd {
	if wheel, ok := msg.(tea.MouseWheelMsg); ok {
		return m.scheduleBodyWheel(wheel, m.wheelDelay(false))
	}
	// Hidden log entries do not affect hit testing.
	batch, heartbeat := msg.(runtimeResultMsg)
	if m.wheelFrame != nil && heartbeat && m.backgroundLogBatch(batch) {
		return nil
	}
	if m.page != "proxies" || m.busy || m.proxies.Editing || m.ctrlQuit.waiting || m.sidebarOpen ||
		m.about != nil || m.inputLayer() != layerPage || m.proxyScroll == nil && !m.trackProxyScroll() {
		return m.flushWheel()
	}
	if m.wheelFrame != nil {
		// Discovery can finish halfway through a burst on slow SSH.
		// Apply its replies now, but keep the pending paint and its
		// last pointer position. A real window resize still flushes.
		switch msg.(type) {
		case tea.ImageSupportMsg, tea.ModeReportMsg, tea.TerminalVersionMsg, terminal.TextSizingMsg,
			uv.PrimaryDeviceAttributesEvent, uv.CellSizeEvent, uv.PixelSizeEvent, uv.UnknownOscEvent, uv.UnknownApcEvent:
			return nil
		}
	}
	// Don't send an extra screenful of nodes just before leaving.
	if k, ok := msg.(tea.KeyPressMsg); ok && shortcuts.Quit.Matches(k) && !m.keyHints.pending {
		return nil
	}
	if !m.proxyScrollStep(msg) || m.notification.NeedsMouseUpdate() {
		return m.flushWheel()
	}
	wait := m.wheelDelay(false)
	if wait <= 0 && m.wheelFrame == nil {
		return nil
	}
	if !heartbeat && m.wheelFrame != nil {
		m.wheelFrame.moved = false
	}
	return m.holdProxyFrame(wait)
}

func (m *Model) scheduleBodyWheel(wheel tea.MouseWheelMsg, wait time.Duration) tea.Cmd {
	if wait <= 0 && m.wheelFrame == nil {
		return nil
	}
	if !m.canBatchWheel(wheel) {
		m.flushWheel()
		return nil
	}
	if pending := m.wheelFrame; pending != nil {
		// The wheel event carries a newer pointer position.
		pending.moved = false
		// Turning back must still clamp every delta, but queuing an
		// unseen turning point over SSH can hide the current position.
		if pending.button == wheel.Button || m.proxyScroll != nil && m.outputPace.ScrollDelay(m.proxyScroll.last) > 0 {
			return nil
		}
		// Paint the turning point before starting a new batch.
		m.flushWheel()
		wait = max(wait, time.Second/60)
	}
	frame := &wheelFrame{button: wheel.Button, started: time.Now()}
	m.wheelFrame = frame
	return m.afterWheel(frame, wait)
}

func (m *Model) canBatchWheel(wheel tea.MouseWheelMsg) bool {
	if wheel.Button != tea.MouseWheelUp && wheel.Button != tea.MouseWheelDown ||
		m.page != "rules" && m.page != "proxies" || m.inputLayer() != layerPage ||
		m.about != nil || m.ctrlQuit.waiting || m.tooltip.open != "" || m.notification.NeedsMouseUpdate() {
		return false
	}
	g := m.viewport()
	return wheel.X >= g.X && wheel.X < g.X+g.Width && wheel.Y >= g.Y && wheel.Y < g.Y+g.Height
}
