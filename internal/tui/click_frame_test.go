package tui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/tui/internal/notice"
	"github.com/nelvko/lazyclash/internal/tui/layout"
)

func TestQueuedProxyClickKeepsModeInsteadOfChangingPage(t *testing.T) {
	m, _ := proxiesModel(t, 40, 16)
	old := m.proxyClickLayout()
	mode := findTarget(t, m, "mode.global")
	press := tea.MouseClickMsg{X: mode.X + mode.W/2, Y: mode.Y, Button: tea.MouseLeft}
	m, _ = update(m, tea.WindowSizeMsg{Width: 160, Height: 45})
	m.proxyClick = old
	mapped, ok := m.proxyResizeClick(press)
	if !ok || !findTarget(t, m, "mode.global").Contains(mapped.X, mapped.Y) || mapped == press {
		t.Fatalf("mode did not follow the new header: %+v -> %+v (%t)", press, mapped, ok)
	}
	m, cmd := update(m, mapped)
	if m.page != "proxies" || !m.busy || cmd == nil {
		t.Fatal("queued mode click missed its action")
	}
	m, _ = update(m, actionCmd(t, cmd)())
	if m.snapshot.Mode.Actual != "global" {
		t.Fatal("queued mode click did not set Global")
	}
}

func TestQueuedProxyClickDoesNotStartAnotherTest(t *testing.T) {
	m, _ := proxiesModel(t, 200, 50)
	delay := findTarget(t, m, "proxies.delay.0.5")
	press := tea.MouseClickMsg{X: delay.X, Y: delay.Y, Button: tea.MouseLeft}
	sort := findTarget(t, m, "proxies.sort.0")
	old := m.proxyClickLayout()
	m.proxyClick = old
	// At the old width the sort button occupied the new delay cell.
	old.targets = []layout.Region{{ID: sort.ID, X: press.X, Y: press.Y, W: 1, H: 1}}
	mapped, ok := m.proxyResizeClick(press)
	if !ok || !sort.Contains(mapped.X, mapped.Y) {
		t.Fatalf("lost the sort action: %+v", mapped)
	}
	reject := func(t *testing.T) {
		t.Helper()
		if k, allowed := m.proxyResizeClick(press); allowed {
			t.Fatalf("redirected to an unrelated control at %+v", k)
		}
	}
	old.tip = old.targets[0]
	reject(t)
	old.tip = layout.Region{}
	old.cards = []notice.Overlay{{ItemID: 1, Bounds: old.targets[0]}}
	reject(t)
	old.cards = nil
	m.notification.Overlays = []notice.Overlay{{ItemID: 2, Bounds: sort}}
	reject(t)
	m.notification.Overlays = nil
	m.snapshot.Groups = slices.Clone(m.snapshot.Groups)
	reject(t)
	old.targets = nil
	reject(t)
}
