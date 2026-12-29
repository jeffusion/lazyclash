package tui

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

func pendingSelection(t testing.TB, mode string) Model {
	t.Helper()
	m := proxyHoverModel(t, 300)
	m.noColor = mode == "plain"
	m.colorProfile = colorprofile.TrueColor
	if mode == "images" || mode == "reduced" {
		env := tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/8"}
		if mode == "reduced" {
			env = append(env, "LAZYCLASH_REDUCE_MOTION=1")
		}
		m, _ = update(m, env, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 19})
		if len(m.View().Images) == 0 {
			t.Fatal("expected image support")
		}
	}
	if m.submitProxyMember(m.snapshot.Groups[0], "节点 008") == nil {
		t.Fatal("no selection")
	}
	t.Cleanup(m.cancel)
	t.Cleanup(m.cancelActionRefresh)
	m.syncNotification()
	if len(m.notification.Items) != 1 {
		t.Fatal("expected one selection notification")
	}
	m.notification.Items[0].ShowAfter = time.Time{}
	m.layout()
	return m
}

func TestSelectionActivityMatchesLayout(t *testing.T) {
	for _, mode := range []string{"plain", "color", "images", "reduced"} {
		t.Run(mode, func(t *testing.T) {
			m := pendingSelection(t, mode)
			for range spinner.MiniDot.Frames {
				old := m.View()
				tick := m.spinner.Tick()
				next, cmd := m.Update(tick)
				got := next.(*Model)
				if cmd == nil || &m.targets[0] != &got.targets[0] {
					t.Fatal("rebuilt the node list or stopped the spinner")
				}
				if !reflect.DeepEqual(m.View(), old) {
					t.Fatal("changed a published frame")
				}
				ref := m
				ref.spinner, _ = ref.spinner.Update(tick.(spinner.TickMsg))
				ref.layout()
				want, actual := ref.View(), got.View()
				if got.screen != ref.screen || !reflect.DeepEqual(actual, want) {
					t.Fatalf("frame %q differs from full draw", got.spinner.View())
				}
				if !reflect.DeepEqual(got.notification.Overlays, ref.notification.Overlays) ||
					!reflect.DeepEqual(got.targets, ref.targets) {
					t.Fatalf("frame %q changed click targets", got.spinner.View())
				}
				m = *got
			}
		})
	}
}

func TestSelectionActivityRebuildsForProgress(t *testing.T) {
	m := pendingSelection(t, "images")
	read := make(chan struct{})
	m.notification.operation.nodeReadback = read
	close(read)
	m, _ = update(m, m.spinner.Tick())
	if !strings.Contains(m.screen, m.tr("proxies.checking_selection")) {
		t.Fatal("lost the readback message")
	}
}

func TestSelectionActivityPreservesNodeName(t *testing.T) {
	m := pendingSelection(t, "images")
	group := &m.snapshot.Groups[0]
	member := m.snapshot.Proxies[group.All[1]]
	member.Name = "node" + m.spinner.View()
	group.All[1] = member.Name
	m.snapshot.Proxies[member.Name] = member
	prepareProxyTestDirectory(&m)
	m.layout()
	if !strings.Contains(m.screen, member.Name) {
		t.Fatal("expected a node with the spinner glyph")
	}
	m, _ = update(m, m.spinner.Tick())
	if !strings.Contains(m.screen, member.Name) || !strings.Contains(m.notification.Overlays[0].Content, m.spinner.View()) {
		t.Fatal("animation affected user text or skipped a frame")
	}
}

func TestSelectionActivityDuringQuit(t *testing.T) {
	for _, mode := range []string{"plain", "color", "images", "reduced"} {
		t.Run(mode, func(t *testing.T) {
			m := pendingSelection(t, mode)
			before, target := m.View(), &m.targets[0]
			oldTick := m.spinner.Tick()
			m, cleanupTick := update(m, key("q"))
			if cleanupTick == nil || !m.quitting || !m.busy || m.opCtx.Err() == nil {
				t.Fatal("must cancel immediately and await cleanup")
			}
			for _, msg := range []tea.Msg{
				oldTick, tea.KeyReleaseMsg(key("q")), tea.MouseMotionMsg{X: 8, Y: 8}, key("down"),
			} {
				next, cmd := m.Update(msg)
				m = *next.(*Model)
				if cmd != nil || &m.targets[0] != target || m.View().Content != before.Content {
					t.Fatalf("%T: redrew the list before the cancellation could finish", msg)
				}
			}
			m, cmd := update(m, cleanupTick())
			if cmd == nil || !m.busy || !strings.Contains(ansi.Strip(m.View().Content), m.tr("model.canceling")) {
				t.Fatal("slow cleanup lost the cancellation notice or stopped the spinner")
			}
			old := m
			m, _ = update(m, tea.KeyReleaseMsg{Code: 'q'}, m.spinner.Tick())
			if &m.targets[0] != &old.targets[0] || !strings.Contains(m.notification.Overlays[0].Content, m.spinner.View()) || m.spinner.View() == old.spinner.View() {
				t.Fatal("rebuilt the dashboard or froze the cancellation indicator")
			}
			expected := m
			expected.layout()
			if !reflect.DeepEqual(expected.View(), m.View()) {
				t.Fatal("cancellation feedback differs from the full draw")
			}
			m, cmd = update(m, resultMsg{id: m.id, err: m.opCtx.Err()})
			if cmd == nil || m.busy {
				t.Fatal("did not finish cancellation")
			}
			m, _ = update(m, runtimeResultMsg{}, tea.KeyReleaseMsg{Code: 'q'})
			if m.screen != expected.screen {
				t.Fatal("flashed a stale dashboard between cancellation and terminal reset")
			}
		})
	}
}

func TestProxyQuitIgnoresQueuedEventsUntilTerminalReset(t *testing.T) {
	m := proxyHoverModel(t, 300)
	m, cmd := update(m, tea.KeyPressMsg{Code: 'q', Text: "q"})
	if !m.quitting || m.busy || cmd == nil {
		t.Fatal("expected asynchronous quit")
	}
	before := m
	for _, event := range []tea.Msg{
		tea.KeyReleaseMsg{Code: 'q'},
		runtimeResultMsg{},
		tea.MouseMotionMsg{X: 10, Y: 5},
		tea.MouseWheelMsg{X: 30, Y: 15, Button: tea.MouseWheelDown},
		tea.WindowSizeMsg{Width: 100, Height: 30},
	} {
		m, cmd = update(m, event)
		if cmd != nil || &m.targets[0] != &before.targets[0] || m.scroll != before.scroll || m.screen != before.screen {
			t.Fatalf("%T triggered work while waiting for terminal reset", event)
		}
	}
}

func BenchmarkSelectionActivity(b *testing.B) {
	for _, mode := range []string{"plain", "color", "images"} {
		b.Run(mode, func(b *testing.B) {
			m := pendingSelection(b, mode)
			b.ReportAllocs()
			for b.Loop() {
				next, _ := m.Update(m.spinner.Tick())
				m = *next.(*Model)
				_ = m.View()
			}
		})
	}
}
