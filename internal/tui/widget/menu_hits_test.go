package widget

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/tui/layout"
)

func memberOptions(long bool) Menu {
	var m Menu
	d := Select{Layout: SelectInline, SearchPlaceholder: "Search", Value: "0"}
	for i := range 32 {
		item := MenuItem{ID: strconv.Itoa(i), Label: "Node " + strconv.Itoa(i)}
		if i == 3 {
			item.DisabledReason = "unavailable"
		}
		if long && i == 0 {
			item.Label = strings.Repeat("long node ", 12)
		}
		d.Items = append(d.Items, item)
	}
	d.Show(&m, layout.Region{X: 2, Y: 4, W: 12, H: 1})
	return m
}

func TestVisibleMenuOptionsMatchEveryClick(t *testing.T) {
	for _, long := range []bool{false, true} {
		for _, width := range []int{18, 40, 80} {
			for _, height := range []int{7, 12, 24} {
				m := memberOptions(long)
				m.View("", width, height, height, false)
				hits, b := m.OptionTargets(), m.Bounds()
				if len(hits) == 0 {
					t.Fatalf("missing options at %dx%d", width, height)
				}
				for y := b.Y; y < b.Y+b.H; y++ {
					for x := b.X; x < b.X+b.W; x++ {
						var want string
						for _, r := range hits {
							if r.Contains(x, y) {
								want = r.ID
								break
							}
						}
						copy := m
						got := copy.Mouse(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
						if got.Action != want {
							t.Fatalf("%dx%d, long=%v, point (%d,%d): got %q, hit region %q", width, height, long, x, y, got.Action, want)
						}
					}
				}
				if result := m.ChooseID("3"); result.Closed || !m.IsOpen() {
					t.Fatal("accepted disabled option")
				}
				if result := m.ChooseID("31"); !result.Closed || result.Action != "31" || m.IsOpen() || len(m.OptionTargets()) != 0 {
					t.Fatal("could not activate a displayed member after scrolling")
				}
			}
		}
	}
}

func TestMenuWheelBeforeDeferredPaint(t *testing.T) {
	paint := func(m *Menu) { m.View("", 80, 24, 23, false) }
	for _, n := range []int{1, 12, 40} {
		pending, immediate := memberOptions(false), memberOptions(false)
		paint(&pending)
		paint(&immediate)
		start := pending.OptionRegion(0)
		wheel := tea.MouseWheelMsg{X: start.X, Y: start.Y, Button: tea.MouseWheelDown}
		for i := range n + 5 {
			if i == n {
				wheel.Button = tea.MouseWheelUp
			}
			immediate.Mouse(wheel)
			paint(&immediate)
			if !pending.StepWheel(wheel) {
				t.Fatal("unexpected layout request")
			}
		}
		paint(&pending)
		if !slices.Equal(pending.OptionTargets(), immediate.OptionTargets()) || pending.SelectedIndex() != immediate.SelectedIndex() {
			t.Fatalf("turn at step %d changed the visible choices", n)
		}
		wheel.X = -1
		if pending.StepWheel(wheel) {
			t.Fatal("captured a wheel outside the menu")
		}
	}
	m := memberOptions(true)
	paint(&m)
	p := m.OptionRegion(0)
	if m.StepWheel(tea.MouseWheelMsg{X: p.X, Y: p.Y, Button: tea.MouseWheelDown}) {
		t.Fatal("expanded label needs fresh geometry")
	}
}
