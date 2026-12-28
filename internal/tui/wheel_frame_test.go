package tui

import (
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/nelvko/lazyclash/internal/app"
)

func TestWheelFrameKeepsTurnAndLastPosition(t *testing.T) {
	for _, page := range []string{"rules", "proxies"} {
		t.Run(page, func(t *testing.T) {
			newModel := func() Model {
				if page == "rules" {
					return rulesMouseModel(t, 200, 150, 34)
				}
				return proxyHoverModel(t, 100)
			}
			m, want := newModel(), newModel()
			g := m.viewport()
			m.scroll = max(0, m.total-g.Height-4)
			want.scroll = m.scroll
			m.renderLayout()
			want.renderLayout()
			initial := m.screen
			event := tea.MouseWheelMsg{X: g.X + 8, Y: g.Y + 1, Button: tea.MouseWheelDown}
			paint := m.scheduleBodyWheel(event, time.Nanosecond)
			if paint == nil {
				t.Fatal("missing deferred paint")
			}
			tick := paint()
			for range 3 {
				m, _ = update(m, event)
				want, _ = update(want, event)
			}
			if page == "proxies" && (m.wheelFrame.grid.Width != g.Width || m.hover != want.hover) {
				t.Fatal("pending scroll used stale grid geometry")
			}
			if m.screen != initial || m.scroll != want.scroll || m.scroll != m.total-g.Height {
				t.Fatal("pending events did not clamp at the bottom")
			}
			event.Button = tea.MouseWheelUp
			m, paint = update(m, event)
			if m.screen != want.screen || paint == nil || m.scroll != want.scroll-3 {
				t.Fatal("the turn was lost or the opposite scroll was dropped")
			}
			want, _ = update(want, event)
			m, _ = update(m, tick)
			if m.wheelFrame == nil {
				t.Fatal("stale timer committed a later batch")
			}
			m, _ = update(m, paint())
			if m.wheelFrame != nil || m.screen != want.screen || m.hover != want.hover ||
				!reflect.DeepEqual(m.targets, want.targets) || m.focus != want.focus {
				t.Fatal("deferred paint does not match ordinary scrolling")
			}
		})
	}
}

func TestPendingWheelFlushesBeforeHitTesting(t *testing.T) {
	m := rulesMouseModel(t, 200, 160, 38)
	g := m.viewport()
	event := tea.MouseWheelMsg{X: g.X + 8, Y: g.Y + 1, Button: tea.MouseWheelDown}
	if m.canBatchWheel(tea.MouseWheelMsg{X: 1, Y: 1, Button: event.Button}) {
		t.Fatal("sidebar scroll was deferred")
	}
	m.sidebarOpen = true
	if m.canBatchWheel(event) {
		t.Fatal("popup scroll was deferred")
	}
	m.sidebarOpen = false
	want := rulesMouseModel(t, 200, 160, 38)
	m.scheduleBodyWheel(event, time.Nanosecond)
	click := tea.MouseClickMsg{X: event.X, Y: event.Y, Button: tea.MouseLeft}
	m, _ = update(m, event, click)
	want, _ = update(want, event, click)
	if m.wheelFrame != nil || m.focus != want.focus || m.rules.Selected != want.rules.Selected ||
		m.rules.Expanded != want.rules.Expanded || m.screen != want.screen {
		t.Fatal("click used the previous viewport")
	}
}

func TestHiddenLogsLeavePendingWheelFrameScheduled(t *testing.T) {
	for _, page := range []string{"proxies", "rules"} {
		t.Run(page, func(t *testing.T) {
			var m Model
			if page == "rules" {
				m = rulesMouseModel(t, 200, 150, 34)
			} else {
				m = proxyHoverModel(t, 100)
			}
			m.runtime.active, m.runtime.received, m.runtime.pending = true, true, false
			m.runtime.instance, m.runtime.snapshot.State = 1, "ready"
			m.logs.Connected(time.Now())
			m.layout()
			g := m.viewport()
			event := tea.MouseWheelMsg{X: g.X + 8, Y: g.Y + 1, Button: tea.MouseWheelDown}
			before := m.screen
			paint := m.scheduleBodyWheel(event, time.Nanosecond)
			if paint == nil {
				t.Fatal("no pending paint")
			}
			pending := m.wheelFrame
			m, _ = update(m, event)
			scroll := m.scroll
			batch := runtimeResultMsg{generation: m.runtime.generation, events: []app.RuntimeEvent{logSessionEvent("hidden")}}
			m, _ = update(m, batch)
			if m.logs.Reading().Retained != 1 || m.wheelFrame != pending || m.screen != before || m.scroll != scroll {
				t.Fatal("hidden log repainted the pending wheel frame or lost input")
			}
			m, _ = update(m, paint())
			if m.wheelFrame != nil || m.screen == before || m.scroll != scroll {
				t.Fatal("the queued scroll did not reach the screen")
			}
		})
	}
}

func TestKeyReleaseKeepsWheelFrame(t *testing.T) {
	m := rulesMouseModel(t, 200, 160, 38)
	m.syncNotification()
	g := m.viewport()
	wheel := tea.MouseWheelMsg{X: g.X + 8, Y: g.Y + 1, Button: tea.MouseWheelDown}
	before := m.screen
	paint := m.scheduleBodyWheel(wheel, time.Nanosecond)
	if paint == nil {
		t.Fatal("missing wheel frame")
	}
	frame := m.wheelFrame
	m, _ = update(m, wheel)
	top := m.scroll
	m, _ = update(m, tea.KeyReleaseMsg{Code: 'x', Text: "x"})
	if m.screen != before || m.wheelFrame != frame || m.scroll != top {
		t.Fatal("key release flushed the pending wheel frame")
	}
	m, _ = update(m, paint())
	if m.screen == before || m.wheelFrame != nil || m.scroll != top {
		t.Fatal("lost pending wheel frame")
	}
}
