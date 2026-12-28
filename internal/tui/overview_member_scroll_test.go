package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/pages/overview"
)

func openScrollTestMenu(t *testing.T) (Model, tea.MouseClickMsg) {
	t.Helper()
	m := proxyHoverModel(t, 300)
	g := m.snapshot.Groups[0]
	proxy := m.snapshot.Proxies[g.Name]
	proxy.All, proxy.Now = g.All, g.Now
	m.snapshot.Proxies[g.Name] = proxy
	m.navigate("overview")
	m.focus = overview.RouteMemberID
	m.revealContentFocus()
	m.layout()
	m, _ = update(m, special(tea.KeyEnter))
	if m.routeMembers == nil {
		t.Fatal("missing member picker")
	}
	m.trackMemberChoices(m.screen)
	return m, menuMouse(m.menu, 3, tea.MouseLeft)
}

func scrolledRouteMenu(t *testing.T) (Model, tea.MouseClickMsg) {
	t.Helper()
	m, press := openScrollTestMenu(t)
	wheel := tea.MouseWheelMsg{X: press.X, Y: press.Y, Button: tea.MouseWheelDown}
	for range 24 {
		m, _ = update(m, wheel)
		m.trackMemberChoices(m.screen)
	}
	if m.proxyScroll == nil || targetIDAtPoint(m.routeMembers.choices.targets, press.X, press.Y) != "节点 020" {
		t.Fatal("expected node 020 to replace node 003")
	}
	return m, press
}

func TestOverviewMemberWheelBurstBeforeFirstScroll(t *testing.T) {
	for _, count := range []int{3, 24} {
		m, press := openScrollTestMenu(t)
		paint := m.holdProxyFrame(time.Nanosecond)
		initial := m.screen
		wheel := tea.MouseWheelMsg{X: press.X, Y: press.Y, Button: tea.MouseWheelDown}
		for range count {
			m, _ = update(m, wheel, tea.MouseMotionMsg{X: press.X, Y: press.Y})
		}
		if m.wheelFrame == nil || !m.wheelFrame.moved || m.proxyScroll != nil || initial != m.screen {
			t.Fatalf("published intermediate choices for %d steps", count)
		}
		m, _ = update(m, paint())
		m.trackMemberChoices(m.screen)
		id := targetIDAtPoint(m.routeMembers.choices.targets, press.X, press.Y)
		if count == 3 {
			if m.proxyScroll != nil || id != "节点 003" {
				t.Fatal("cursor steps requested confirmation without moving the options")
			}
		} else if m.proxyScroll == nil || id != "节点 020" {
			t.Fatalf("the first scroll did not record the new choices: %q", id)
		}
		if m.wheelFrame != nil {
			t.Fatal("pending menu paint was not flushed")
		}
		m, _ = update(m, press)
		if !m.busy || m.proxies.PendingNode != "节点 003" {
			t.Fatal("the original option did not survive a queued scroll")
		}
	}
}

func TestOverviewMemberScrollUsesDisplayedOption(t *testing.T) {
	for _, input := range []string{"click", "Enter", "Escape"} {
		t.Run(input, func(t *testing.T) {
			m, k := scrolledRouteMenu(t)
			before := m.snapshot.Groups[0].Now
			var msg tea.Msg = k
			want := "节点 003"
			switch input {
			case "Enter":
				msg, want = special(tea.KeyEnter), "节点 024"
			case "Escape":
				msg, want = special(tea.KeyEscape), ""
			}
			m, _ = update(m, msg)
			if m.proxies.PendingNode != want || m.busy != (want != "") || m.snapshot.Groups[0].Now != before || m.proxyScroll != nil || m.menu.IsOpen() || m.routeMembers != nil {
				t.Fatalf("pending %q, busy %t, retained scroll %t", m.proxies.PendingNode, m.busy, m.proxyScroll != nil)
			}
		})
	}
}

func TestOverviewMemberScrollRetryKeepsSearch(t *testing.T) {
	m, k := scrolledRouteMenu(t)
	m, _ = update(m, paste("12"))
	m.trackMemberChoices(m.screen)
	k = menuMouse(m.menu, 3, tea.MouseLeft)
	want := m.menu.Items()[3].ID
	if want == "节点 003" {
		t.Fatal("filtered item did not move")
	}
	m, _ = update(m, k)
	m, _ = update(m, k)
	if m.busy || m.routeMembers == nil || !m.routeMembers.retry || m.proxies.PendingNode != "" {
		t.Fatal("unconfirmed click selected an option")
	}
	hint := m.trackMemberChoices(m.screen)
	ack := m.routeMembers.ack
	field, _, ok := m.menu.SearchField()
	if !ok || field.Value() != "12" || ack.W == 0 || layout.Overlap(m.menu.Bounds(), ack) || !strings.Contains(ansi.Strip(hint), m.tr("proxies.menu_unconfirmed")) {
		t.Fatal("retry obscured the search or available choices")
	}
	m, _ = update(m, tea.MouseClickMsg{X: ack.X, Y: ack.Y, Button: tea.MouseLeft})
	if m.busy || m.proxyScroll != nil || !m.menu.IsOpen() {
		t.Fatal("acknowledgement changed the selection or closed the menu")
	}
	m, _ = update(m, k)
	if !m.busy || m.proxies.PendingNode != want {
		t.Fatalf("retry got %q, want %q", m.proxies.PendingNode, want)
	}
}
