package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/tui/pages/overview"
)

func pendingOverview(t *testing.T) (Model, tea.MouseWheelMsg) {
	t.Helper()
	t.Setenv("NO_COLOR", "")
	m := proxyHoverModel(t, 48)
	g := m.snapshot.Groups[0]
	proxy := m.snapshot.Proxies[g.Name]
	proxy.All, proxy.Now = g.All, g.Now
	m.snapshot.Proxies[g.Name] = proxy
	m.navigate("overview")
	m.width, m.height = 120, 32
	m.focus = overview.RouteMemberID
	m.revealContentFocus()
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4"})
	m.layout()
	r := findTarget(t, m, overview.RouteMemberID)
	m.openingPaint.tick = &openingTick{}
	return m, tea.MouseWheelMsg{X: r.X + 1, Y: r.Y, Button: tea.MouseWheelDown}
}

func TestOpeningWheelPreservesClicksAndQuit(t *testing.T) {
	m, w := pendingOverview(t)
	old, offset, frame := m.screen, m.scroll, m.openingPaint.tick
	m, _ = update(m, w)
	if m.screen != old || m.scroll <= offset || m.openingPaint.tick != frame {
		t.Fatalf("pending wheel scroll=%d->%d, pending=%t", offset, m.scroll, m.openingPaint.tick != nil)
	}
	m, _ = update(m, tea.MouseClickMsg{X: w.X, Y: w.Y, Button: tea.MouseLeft})
	if m.routeMembers == nil || m.openingPaint.tick != nil {
		t.Fatal("click did not open the visible member picker")
	}
	current := m.screen
	m, _ = update(m, frame)
	if m.screen != current || m.routeMembers == nil {
		t.Fatal("stale wheel tick repainted a modal")
	}
	m, w = pendingOverview(t)
	old, frame = m.screen, m.openingPaint.tick
	m, _ = update(m, w, key("q"), frame)
	if !m.quitting || m.screen != old {
		t.Fatal("quit published a pending wheel frame")
	}
}

func TestOpeningPaintAndNewerImageSize(t *testing.T) {
	m, w := pendingOverview(t)
	frame, old := m.openingPaint.tick, m.screen
	m, _ = update(m, w, frame)
	if m.openingPaint.tick != nil || m.screen == old {
		t.Fatal("timer did not publish the last wheel position")
	}
	first := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 19}
	frame = &openingTick{}
	m.openingPaint.images = &first
	m.openingPaint.tick = frame
	newer := first
	newer.CellWidth = 12
	m, _ = update(m, newer, frame)
	if m.openingPaint.tick != nil || m.capabilities.CellSize().X != 12 {
		t.Fatal("stale image reply restored an old cell size")
	}
}

func TestOpeningPaintReleasesGraphicsWhileWheelContinues(t *testing.T) {
	m, wheel := pendingOverview(t)
	images := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 19}
	m, _ = update(m, images, wheel, m.openingPaint.tick)
	release := m.openingPaint.tick
	if release == nil || m.capabilities.CanRenderImages() {
		t.Fatal("text scroll should precede graphics")
	}
	wheel.Button = tea.MouseWheelUp
	m, _ = update(m, wheel, release)
	if !m.capabilities.CanRenderImages() || m.openingPaint.tick != nil {
		t.Fatal("continued movement postponed image support")
	}
}
