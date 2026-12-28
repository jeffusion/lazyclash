package tui

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
)

func queuedProxyScroll(t *testing.T) (Model, tea.MouseClickMsg) {
	t.Helper()
	m := proxyHoverModel(t, 300)
	card := findTarget(t, m, "node.0.8")
	click := tea.MouseClickMsg{Button: tea.MouseLeft, X: card.X + 2, Y: card.Y + 1}
	m.proxyScroll = &proxyScrollViews{initial: m.proxyClickLayout()}
	wheel := tea.MouseWheelMsg{X: click.X, Y: click.Y, Button: tea.MouseWheelDown}
	for range 24 {
		m, _ = update(m, wheel)
	}
	if m.scroll != 72 || targetIDAtPoint(m.targets, click.X, click.Y) != "node.0.80" {
		t.Fatalf("expected a different card after scrolling, got %q at %d", targetIDAtPoint(m.targets, click.X, click.Y), m.scroll)
	}
	return m, click
}

func TestProxyScrollClickRestoresDisplayedNode(t *testing.T) {
	m, click := queuedProxyScroll(t)
	before := m.snapshot.Groups[0].Now
	wheel := tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: click.X, Y: click.Y}
	paint := m.scheduleBodyWheel(wheel, time.Nanosecond)
	if paint == nil {
		t.Fatal("expected a pending change of direction")
	}
	m, _ = update(m, wheel)
	m, cmd := update(m, click)
	if cmd == nil || !m.busy || m.focus != "node.0.8" || m.proxies.PendingNode != "节点 008" || m.snapshot.Groups[0].Now != before {
		t.Fatalf("clicked %q with focus %q, busy=%t", m.proxies.PendingNode, m.focus, m.busy)
	}
	m, _ = update(m, paint())
	if m.scroll != 0 || m.wheelFrame != nil || targetIDAtPoint(m.targets, click.X, click.Y) != "node.0.8" {
		t.Fatal("a stale paint moved the pressed card away")
	}
}

func TestProxyScrollKeepsLastPointerOnDeferredPaint(t *testing.T) {
	for _, id := range []string{"node.0.13", "proxies.delay.0.13"} {
		t.Run(id, func(t *testing.T) {
			m, want := proxyHoverModel(t, 300), proxyHoverModel(t, 300)
			m.proxyScroll = &proxyScrollViews{initial: m.proxyClickLayout()}
			node := findTarget(t, m, "node.0.8")
			wheel := tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: node.X + 2, Y: node.Y + 1}
			paint := m.scheduleBodyWheel(wheel, time.Nanosecond)
			start := m.screen
			for range 2 {
				m, _ = update(m, wheel, tea.MouseMotionMsg{X: wheel.X + 1, Y: wheel.Y})
				want, _ = update(want, wheel)
			}
			target := findTarget(t, want, id)
			last := tea.MouseMotionMsg{X: target.X + target.W/2, Y: target.Y + target.H/2}
			m, _ = update(m, last)
			want, wantCmd := update(want, last)
			if m.wheelFrame == nil || m.screen != start {
				t.Fatal("pointer motion published an intermediate grid")
			}
			m, cmd := update(m, paint())
			if m.hover != id || m.screen != want.screen || m.tooltip.pointer != want.tooltip.pointer ||
				(cmd == nil) != (wantCmd == nil) {
				t.Fatalf("last hover %q, expected %q with matching tooltip", m.hover, want.hover)
			}
		})
	}
}

func TestProxyScrollPointerDoesNotDelayOtherPanesOrDrags(t *testing.T) {
	for _, event := range []tea.MouseMotionMsg{{X: 1, Y: 1}, {X: 31, Y: 15, Button: tea.MouseLeft}} {
		m := proxyHoverModel(t, 300)
		m.proxyScroll = &proxyScrollViews{initial: m.proxyClickLayout()}
		wheel := tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 31, Y: 15}
		m.scheduleBodyWheel(wheel, time.Nanosecond)
		m, _ = update(m, wheel, event)
		if m.wheelFrame != nil {
			t.Fatal("delayed a drag or hover outside the grid")
		}
	}
}

func TestProxyScrollClickCannotRedirect(t *testing.T) {
	for _, reason := range []string{"refresh", "gap", "tooltip", "evicted"} {
		t.Run(reason, func(t *testing.T) {
			m, click := queuedProxyScroll(t)
			old := m.proxyScroll.initial
			switch reason {
			case "refresh":
				m.snapshot.Groups = slices.Clone(m.snapshot.Groups)
				m.snapshot.Groups[0].All = slices.Clone(m.snapshot.Groups[0].All)
				m.snapshot.Groups[0].All[8] = "replacement"
			case "gap":
				old.targets = nil
			case "tooltip":
				old.tip = layout.Region{X: click.X, Y: click.Y, W: 1, H: 1}
			case "evicted":
				m.proxyScroll.first = 0
				m.proxyScroll.last = uint64(len(m.proxyScroll.views))
			}
			m, _ = update(m, click)
			if m.busy || m.proxies.PendingNode != "" || m.focus != "group.0" || m.scroll != 72 {
				t.Fatalf("redirected stale press to %q, focus %q, scroll %d", m.proxies.PendingNode, m.focus, m.scroll)
			}
			if len(m.notification.Items) != 1 || m.notification.Items[0].Key != "proxies.list_changed" {
				t.Fatal("missing feedback after an ambiguous click")
			}
		})
	}
}

func TestProxyScrollRetryRequiresNoticeFrame(t *testing.T) {
	m, click := queuedProxyScroll(t)
	m.proxyScroll.initial.targets = nil // ambiguous hit
	m, _ = update(m, click)
	h := m.proxyScroll
	if h == nil || !h.awaitingRetry() || h.noticeID == 0 || !m.notification.NeedsMouseUpdate() {
		t.Fatal("missing notice frame")
	}
	notice := h.last
	for _, dx := range []int{0, 1, 2, 0} {
		again := click
		again.X += dx
		m, _ = update(m, tea.MouseMotionMsg{X: again.X, Y: again.Y})
		m, _ = update(m, again)
		if m.busy || m.proxyScroll != h || h.last != notice || len(m.notification.Items) != 1 {
			t.Fatal("an early click or a pointer adjustment blocked the notice or selected a node")
		}
	}
	close, found := layout.Find(m.notification.Targets(), "notification.close."+strconv.FormatUint(h.noticeID, 10))
	if !found {
		t.Fatal("no visible close button")
	}
	m, _ = update(m, tea.MouseClickMsg{X: close.X + close.W/2, Y: close.Y, Button: tea.MouseLeft})
	if m.busy || m.proxyScroll != nil || len(m.notification.Items) != 0 {
		t.Fatal("closing the notice should only acknowledge the visible layout")
	}
	m, _ = update(m, click)
	if !m.busy || m.proxies.PendingNode != "节点 080" {
		t.Fatal("a click after acknowledging the visible list did not activate its node")
	}
}

func TestProxyScrollDoubleClickAcrossSelectionRefresh(t *testing.T) {
	m, click := queuedProxyScroll(t)
	m, _ = update(m, click)
	if m.proxies.PendingNode != "节点 008" {
		t.Fatal("first press did not select the displayed node")
	}
	// The write and the subsequent snapshot completed before the
	// second press reached the server.
	m.busy = false
	m.proxies.PendingGroup, m.proxies.PendingNode = "", ""
	m.snapshot.Groups = slices.Clone(m.snapshot.Groups)
	m.snapshot.Groups[0].Now = "节点 008"
	m, _ = update(m, click)
	if m.busy || m.proxies.PendingNode != "" || m.scrollNoticeIndex() >= 0 {
		t.Fatal("duplicate press retried or asked to retry an active node")
	}
	// A deferred redraw may have no confirmed hit regions yet.
	m.proxyScroll.initial = nil
	m, _ = update(m, click)
	if m.busy || m.proxies.PendingNode != "" || m.scrollNoticeIndex() >= 0 {
		t.Fatal("duplicate press during redraw asked for another retry")
	}
	m.snapshot.Groups[0].All = slices.Clone(m.snapshot.Groups[0].All)
	m.snapshot.Groups[0].All[8], m.snapshot.Groups[0].Now = "replacement", "replacement"
	m, _ = update(m, click)
	if m.busy || m.proxies.PendingNode != "" || m.scrollNoticeIndex() < 0 {
		t.Fatal("same position in a changed directory was mistaken for a duplicate")
	}
}

func TestProxyScrollAcceptedRetryClearsOnlyTemporaryPrompt(t *testing.T) {
	m, click := queuedProxyScroll(t)
	m.proxyScroll.initial.targets = nil
	m, _ = update(m, click)
	id := m.proxyScroll.noticeID
	if id == 0 {
		t.Fatal("expected a manual acknowledgement")
	}
	// A keyboard action is independent of any pending mouse reports.
	m.proxyActivate("node.0.0")
	if m.scrollNoticeIndex() < 0 || m.proxyScroll.noticeID != id {
		t.Fatal("removed the only way to acknowledge the displayed layout")
	}
	// A reporting terminal can retire the prompt's frame before the
	// user retries. Its timed notification is still on screen.
	m.proxyScroll = nil
	m, _ = update(m, click)
	if !m.busy || m.proxies.PendingNode != "节点 080" || m.scrollNoticeIndex() >= 0 || len(m.notification.Overlays) != 0 {
		t.Fatal("accepted retry retained the previous prompt or selected the wrong node")
	}
}

func TestProxyScrollNewInputClearsManualNotice(t *testing.T) {
	m, click := queuedProxyScroll(t)
	m.proxyScroll.initial.targets = nil
	m, _ = update(m, click)
	h, notice := m.proxyScroll, m.proxyScroll.last
	// A visible notification goes through the full dashboard update.
	wheel := tea.MouseWheelMsg{X: click.X, Y: click.Y, Button: tea.MouseWheelDown}
	m, _ = update(m, wheel)
	if m.scroll != 75 || h.last <= notice || h.visible(notice).scroll != 72 || h.visible(h.last).scroll != m.scroll {
		t.Fatal("lost track of the scrolling list behind a notification")
	}
	if h.noticeID != 0 || len(m.notification.Items) != 0 {
		t.Fatal("scrolling must invalidate the previous acknowledgement")
	}
	m, _ = update(m, click)
	if m.busy || m.proxyScroll.noticeID == 0 {
		t.Fatal("a further scroll still needs a displayed target")
	}
	m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyHome})
	if m.proxyScroll == nil || m.proxyScroll.noticeID != 0 || m.scroll >= 75 || len(m.notification.Items) > 0 || len(m.notification.Overlays) > 0 {
		t.Fatalf("keyboard retained a notice: pending=%t scroll=%d notices=%d overlays=%d", m.proxyScroll != nil, m.scroll, len(m.notification.Items), len(m.notification.Overlays))
	}
}

func TestProxyScrollNoticeIsDismissibleInNarrowLayouts(t *testing.T) {
	for _, language := range []string{i18n.Chinese, i18n.English} {
		for _, size := range [][2]int{{40, 15}, {80, 23}, {120, 32}, {200, 45}} {
			m := proxyHoverModel(t, 300)
			m.locale = i18n.New(language)
			m.width, m.height = size[0], size[1]
			m.layout()
			m.proxyScroll = &proxyScrollViews{initial: m.proxyClickLayout()}
			m.proxyScrollMiss(tea.MouseClickMsg{})
			id := m.proxyScroll.noticeID
			close, ok := layout.Find(m.notification.Targets(), "notification.close."+strconv.FormatUint(id, 10))
			if !ok || close.X < 0 || close.X+close.W > m.width || close.Y < 0 || close.Y >= m.height {
				t.Fatalf("%s %v: manual acknowledgement has no visible close button", language, size)
			}
			m, _ = update(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: close.X + close.W/2, Y: close.Y})
			if m.proxyScroll != nil || m.busy || len(m.notification.Items) != 0 {
				t.Fatalf("%s %v: close activated a covered target or left a stale notice", language, size)
			}
		}
	}
}

func TestProxyScrollReversalCanShowIntermediateNode(t *testing.T) {
	m, click := queuedProxyScroll(t)
	h := m.proxyScroll
	m.scroll = h.initial.scroll
	m.renderWheel()
	if id := targetIDAtPoint(m.targets, click.X, click.Y); id != "node.0.8" || h.sameHit(&m, click, id, 0, h.last) {
		t.Fatal("matching start and end cards hid a different intermediate target")
	}
}

func TestProxyScrollDoesNotRedirectHeaderOrKeyboard(t *testing.T) {
	m, _ := queuedProxyScroll(t)
	button := findTarget(t, m, "mode.global")
	m, cmd := update(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: button.X + button.W/2, Y: button.Y})
	if !m.busy || cmd == nil || m.proxies.PendingNode != "" {
		t.Fatal("scroll prevented mode change")
	}
	m, _ = queuedProxyScroll(t)
	want, _ := queuedProxyScroll(t)
	want.proxyScroll = nil
	home := tea.KeyPressMsg{Code: tea.KeyHome}
	m, _ = update(m, home)
	want, _ = update(want, home)
	if m.scroll != want.scroll || m.focus != want.focus || m.screen != want.screen {
		t.Fatalf("Home after a queued scroll: got %q at %d, want %q at %d", m.focus, m.scroll, want.focus, want.scroll)
	}
}

func TestProxyScrollbarDoesNotRetargetAnEarlierClick(t *testing.T) {
	for _, id := range []string{contentScrollDownID, contentScrollRailID} {
		t.Run(id, func(t *testing.T) {
			m := proxyHoverModel(t, 300)
			card := findTarget(t, m, "node.0.8")
			m.proxyScroll = &proxyScrollViews{initial: m.proxyClickLayout()}
			m.rememberProxyScroll()
			m, _ = clickTarget(t, m, id)
			h := m.proxyScroll
			if h == nil || h.last == 0 || m.scroll == 0 || h.visible(h.last).scroll != m.scroll {
				t.Fatal("scrollbar moved the list without saving the corresponding hit regions")
			}
			m, _ = update(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: card.X + 2, Y: card.Y + 1})
			if m.proxies.PendingNode != "节点 008" || m.focus != "node.0.8" || m.scroll != 0 {
				t.Fatalf("click after %s went to %q at offset %d", id, m.proxies.PendingNode, m.scroll)
			}
		})
	}
}

func TestProxyScrollKeysDoNotRetargetAnEarlierClick(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEnd}, {Code: tea.KeyPgDown}, {Code: '@', Text: "@"}} {
		m, click := queuedProxyScroll(t)
		m, _ = update(m, key)
		h := m.proxyScroll
		if h == nil || h.visible(h.last).scroll != m.scroll {
			t.Fatalf("%s lost track of the scrolling list", key.String())
		}
		m, _ = update(m, click)
		if m.proxies.PendingNode != "节点 008" || m.focus != "node.0.8" {
			t.Fatalf("click after %s went to %q, focus %q", key.String(), m.proxies.PendingNode, m.focus)
		}
	}
	m, _ := queuedProxyScroll(t)
	for range 18 {
		m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	_, _, focused, ok := m.proxyFrame().AtFocus()
	if !ok || focused == "" || focused == m.snapshot.Groups[0].Now {
		t.Fatalf("expected a selectable node at %q", m.focus)
	}
	m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.proxies.PendingNode != focused {
		t.Fatalf("keyboard activation went to %q, want %q", m.proxies.PendingNode, focused)
	}
}

func TestProxyScrollHoldsPaintButKeepsKeyboardFocus(t *testing.T) {
	for _, action := range []string{"press", "enter", "paint", "quit"} {
		t.Run(action, func(t *testing.T) {
			m, click := queuedProxyScroll(t)
			last, view, screen := m.proxyScroll.last, m.View(), m.screen
			paint := m.holdProxyFrame(time.Nanosecond)
			for range 27 {
				m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyDown})
			}
			m, _ = update(m, runtimeResultMsg{}) // regular status refresh
			_, _, node, ok := m.proxyFrame().AtFocus()
			if !ok || node != "节点 104" || m.scroll == 72 || m.proxyScroll.last != last ||
				m.View().Content != view.Content || m.screen != screen {
				t.Fatalf("queued focus %q at %d, submitted %d, want %d", node, m.scroll, m.proxyScroll.last, last)
			}
			switch action {
			case "press":
				m, _ = update(m, click)
				if m.proxies.PendingNode != "节点 008" || m.scroll != 0 {
					t.Fatal("press did not use the visible card")
				}
			case "enter":
				m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
				if m.proxies.PendingNode != node || m.wheelFrame != nil {
					t.Fatal("Enter did not use the latest focus")
				}
			case "paint":
				m, _ = update(m, paint())
				h := m.proxyScroll
				if m.wheelFrame != nil || h.last == last || h.visible(h.last).scroll != m.scroll || m.View().Content == view.Content {
					t.Fatal("did not publish the last keyboard position and its hits together")
				}
			case "quit":
				m, _ = update(m, tea.KeyPressMsg{Code: 'q', Text: "q"})
				m, _ = update(m, tea.KeyReleaseMsg{Code: 'q'})
				m, _ = update(m, runtimeResultMsg{})
				m, _ = update(m, paint())
				if !m.quitting || m.proxyScroll.last != last || m.View().Content != view.Content {
					t.Fatal("published a queued grid after quit")
				}
			}
		})
	}
}

func TestProxyScrollRefreshDoesNotMoveOrReviveStaleViews(t *testing.T) {
	m, _ := queuedProxyScroll(t)
	h := m.proxyScroll
	h.retryFrame = h.last
	id, screen := h.last, m.screen
	m, _ = update(m, terminal.ScrollRefreshMsg(id))
	if h.retryFrame != h.last || h.last <= id || m.screen != screen || h.visible(h.last).scroll != m.scroll {
		t.Fatal("fresh report request must keep the same retry prompt and hits")
	}
	last := h.last
	m, _ = update(m, terminal.ScrollRefreshMsg(id))
	if h.last != last {
		t.Fatal("an old request retriggered a probe")
	}
}

func TestProxyScrollDirectoryRefreshNeedsOwnReceipt(t *testing.T) {
	for _, origin := range []string{"action", "status", "profile"} {
		for _, change := range []string{"selection", "reorder", "source", "replacement"} {
			t.Run(origin+"/"+change, func(t *testing.T) {
				m, click := queuedProxyScroll(t)
				h := m.proxyScroll
				sent := h.last
				next := m.snapshot
				if change == "source" {
					// Even an identical directory can belong to a new process.
					next.Source.Started++
				} else {
					next.Groups = slices.Clone(next.Groups)
					g := &next.Groups[0]
					g.All = slices.Clone(g.All)
					g.Now = g.All[1]
					if change == "replacement" {
						name := g.All[80]
						// Keep the display name, type and group indexes unchanged.
						proxy := next.Proxies[name]
						proxy.ID = "replacement"
						next.ProxyMembers = controller.ProxyMembers{g.Name: {name: {Proxy: proxy}}}
					} else if change == "reorder" {
						g.All[80], g.All[140] = g.All[140], g.All[80]
					}
				}
				result := resultMsg{id: m.id, snapshot: next, hasSnapshot: true, transient: true}
				switch origin {
				case "action":
					m, _ = update(m, result)
				case "status":
					m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: next})
				case "profile":
					check := &profileCheck{id: "fixture", generation: m.statusGeneration, cancel: func() {}}
					m.profileChecks = map[string]*profileCheck{check.id: check}
					m, _ = update(m, profileCheckDone{check: check, resultMsg: result})
				}
				if m.proxyScroll != h || targetIDAtPoint(m.targets, click.X, click.Y) != "node.0.80" {
					t.Fatal("the directory read moved the card or lost the pending scroll")
				}
				if change == "selection" {
					if h.last != sent {
						t.Fatal("a selection-only refresh requested another scroll receipt")
					}
					m, _ = update(m, click)
					if !m.busy || m.proxies.PendingNode != "节点 008" || m.scrollNoticeIndex() >= 0 {
						t.Fatalf("selection-only refresh blocked a valid click (%q)", m.proxies.PendingNode)
					}
					return
				}
				if h.last <= sent || h.visible(sent).sameDirectory(&m) || !h.visible(h.last).sameDirectory(&m) {
					t.Fatal("the previous scroll receipt would confirm a replacement directory")
				}
				if change == "reorder" && (h.visible(sent).directory.groups[0].All[80] != "节点 080" ||
					h.visible(h.last).directory.groups[0].All[80] != "节点 140") {
					t.Fatal("visible node indexes did not follow their original directories")
				}
				m, _ = update(m, click)
				if m.busy || m.proxies.PendingNode != "" || m.scrollNoticeIndex() < 0 {
					t.Fatal("a press before the new directory arrived activated its replacement node")
				}
			})
		}
	}
}

func TestProxyScrollExpansionNeedsOwnReceipt(t *testing.T) {
	for _, width := range []int{101, 120, 160, 200} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			m, _ := proxiesModel(t, width, 45)
			group, node := "group.2", "node.2.0"
			if width < 115 {
				// The narrow directory opens just one group.
				m.proxyActivate("group.0")
				m.layout()
				group, node = "group.0", "node.0.1"
			}
			before := m.proxyClickLayout()
			m.proxyScroll = &proxyScrollViews{initial: before}
			m, _ = clickTarget(t, m, group)
			card := findTarget(t, m, node)
			click := tea.MouseClickMsg{Button: tea.MouseLeft, X: card.X + 2, Y: card.Y}
			for click.Y < card.Y+card.H && !strings.HasPrefix(targetIDAtPoint(before.targets, click.X, click.Y), "group.") {
				click.Y++
			}
			if click.Y >= card.Y+card.H || before.scroll != m.scroll {
				t.Fatal("expected a new member to replace a header without scrolling")
			}
			if m.proxyScroll == nil || m.proxyScroll.last == 0 {
				t.Fatal("opening the group left its nodes in the previous frame")
			}
			stale, _ := update(m, click)
			if stale.busy || stale.proxies.PendingNode != "" || stale.scrollNoticeIndex() < 0 {
				t.Fatal("a pending press on a group header activated a new node")
			}
			m.proxyScroll = nil // the expanded layout is now confirmed
			current, _ := update(m, click)
			if !current.busy || current.focus != node {
				t.Fatal("a confirmed node now needs an extra click")
			}
			current.cancelActionRefresh()
			current.cancel()
		})
	}
}

func TestProxyScrollSortNeedsOwnReceipt(t *testing.T) {
	for _, source := range []string{"key", "button", "unchanged"} {
		t.Run(source, func(t *testing.T) {
			m := proxyHoverModel(t, 300)
			if source != "unchanged" {
				all := m.snapshot.Groups[0].All
				all[12], all[140] = all[140], all[12]
				m.layout()
			}
			m.proxyScroll = &proxyScrollViews{initial: m.proxyClickLayout()}
			m, _ = update(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 31, Y: 15})
			h := m.proxyScroll
			sent := h.last
			card := findTarget(t, m, "node.0.12")
			if source == "button" {
				// The pinned sort button is pressed on the scrolled grid.
				h.initial = h.visible(sent)
				m, _ = clickTarget(t, m, "proxies.sort.0")
			} else {
				m, _ = update(m, tea.KeyPressMsg{Code: 's', Text: "s"})
			}
			if m.scroll != 3 || m.proxyFrame().SortOrder("PROXY") != "name" {
				t.Fatal("expected an in-place sort")
			}
			if source == "unchanged" {
				if h.last != sent {
					t.Fatal("sorting already ordered cards requested another receipt")
				}
				return
			}
			id := targetIDAtPoint(m.targets, card.X+2, card.Y)
			if id != "node.0.140" || h.last <= sent || targetIDAtPoint(h.visible(sent).targets, card.X+2, card.Y) != "node.0.12" {
				t.Fatalf("the scroll and the subsequent sort share the same hits, current card %q", id)
			}
		})
	}
}

func TestProxyScrollResizeRequiresFreshHits(t *testing.T) {
	m, _ := queuedProxyScroll(t)
	m.proxyScrollMiss(tea.MouseClickMsg{})
	m, _ = update(m, tea.WindowSizeMsg{Width: 120, Height: 32})
	if h := m.proxyScroll; h == nil || h.initial != nil || h.last == 0 || len(m.notification.Items) != 0 {
		t.Fatal("resize retained a stale notice or lost its layout")
	}
	for _, target := range m.targets {
		if strings.HasPrefix(target.ID, "node.") {
			m, _ = update(m, tea.MouseClickMsg{Button: tea.MouseLeft, X: target.X + 1, Y: target.Y})
			if m.busy || m.proxies.PendingNode != "" || len(m.notification.Items) == 0 {
				t.Fatal("click on the pending resize should be protected")
			}
			return
		}
	}
	t.Fatal("no visible card after resize")
}

func TestProxyScrollMergesLateTerminalReports(t *testing.T) {
	m, want := proxyHoverModel(t, 300), proxyHoverModel(t, 300)
	for _, model := range []*Model{&m, &want} {
		model.noColor, model.colorProfile = false, colorprofile.TrueColor
		model.capabilities.Probe(tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/7"}, terminal.ImagesOnly, false)
	}
	m.proxyScroll = &proxyScrollViews{initial: m.proxyClickLayout()}
	wheel := tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 31, Y: 15}
	paint := m.scheduleBodyWheel(wheel, time.Nanosecond)
	start := m.screen
	m, _ = update(m, wheel, wheel)
	want, _ = update(want, wheel, wheel)
	card := findTarget(t, want, "node.0.13")
	last := tea.MouseMotionMsg{X: card.X + card.W/2, Y: card.Y + card.H/2}
	m, _ = update(m, last)
	for _, reply := range []tea.Msg{
		tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 19},
		uv.PrimaryDeviceAttributesEvent{62, 22}, uv.CellSizeEvent{Width: 10, Height: 19},
		uv.PixelSizeEvent{Width: 2000, Height: 855}, tea.TerminalVersionMsg{Name: "kitty(0.41.1)"},
	} {
		m, _ = update(m, reply)
		want, _ = update(want, reply)
		if m.wheelFrame == nil || m.screen != start || !m.wheelFrame.moved {
			t.Fatalf("%T flushed the pending paint or lost its hover", reply)
		}
	}
	if !m.capabilities.CanRenderImages() {
		t.Fatal("ignored the graphics report during scrolling")
	}
	m, _ = update(m, paint())
	want, _ = update(want, last)
	images, expected := len(m.View().Images), len(want.View().Images)
	if m.wheelFrame != nil || images == 0 || images != expected || m.screen != want.screen || m.hover != "node.0.13" ||
		m.hover != want.hover || m.scroll != want.scroll || m.proxyScroll.last == 0 {
		t.Fatalf("inconsistent last frame: position %d, hover %q, images %d/%d, matching text %v", m.scroll, m.hover, images, expected, m.screen == want.screen)
	}
}
