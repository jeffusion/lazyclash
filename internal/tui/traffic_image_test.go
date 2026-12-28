package tui

import (
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/internal/frame"
	"github.com/nelvko/lazyclash/internal/tui/internal/notice"
	"github.com/nelvko/lazyclash/internal/tui/layout"
)

func trafficImageModel(t *testing.T) Model {
	t.Helper()
	m := runtimeModel(t, &fakeBackend{})
	m.width, m.height, m.page = 160, 49, "overview"
	m.noColor, m.colorProfile = false, colorprofile.TrueColor
	m.focus = "overview.card.dashboard.traffic.title"
	now := time.Now()
	for _, d := range []time.Duration{3 * time.Second, 2 * time.Second, time.Second} {
		sample := liveRuntime()
		sample.ObservedAt = now.Add(-d)
		m.runtime.history.Observe(sample, now)
	}
	m.layout()
	return m
}

func TestTrafficImagesAreIndependentOfSwitches(t *testing.T) {
	m := trafficImageModel(t)
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty", "LAZYCLASH_SWITCH_STYLE=pixel"})
	before := slices.Clone(m.targets)
	check := func(w, h int) {
		t.Helper()
		view := m.View()
		if w == 0 {
			if len(view.Images) != 0 {
				t.Fatal("expected text fallback")
			}
			return
		}
		var charts []tea.Image
		for _, img := range view.Images {
			if img.Height > 1 && visibleImageBox(img).In(m.chartImage.Clip) {
				charts = append(charts, img)
			} else if img.Width == 4 {
				t.Fatal("forced pixel switch style should not draw switch images")
			}
		}
		plot := m.chartImage.Bounds
		if plot.Dx() < 100 || plot.Dy() < 2 || len(charts) == 0 {
			t.Fatalf("missing chart at %v", plot)
		}
		x := plot.Min.X
		for _, img := range charts {
			if img.X != x || img.Y != plot.Min.Y || img.Height != plot.Dy() || img.Clip == nil || img.Image.Bounds().Size() != image.Pt(img.Width*w, img.Height*h) {
				t.Fatalf("incorrect image size or placement: %+v", img)
			}
			x += img.Width
		}
		if x != plot.Max.X {
			t.Fatal("incomplete plot")
		}
		rows := strings.Split(ansi.Strip(view.Content), "\n")
		for y := m.chartImage.Clip.Min.Y; y < m.chartImage.Clip.Max.Y; y++ {
			for _, r := range ansi.Cut(rows[y], plot.Min.X, plot.Max.X) {
				if r != ' ' && (r < 0x2800 || r > 0x28ff) {
					t.Fatalf("plot covers %q at row %d: %s", r, y, rows[y])
				}
			}
		}
		if !strings.Contains(rows[plot.Max.Y], "-60s") {
			t.Fatal("plot does not end above the time axis")
		}
	}
	check(0, 0)
	kitty := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20}
	m, _ = update(m, kitty)
	check(10, 20)
	checkOverviewGraphicTargets(t, before, m.targets)
	kitty.CellWidth, kitty.CellHeight = 11, 23
	m, _ = update(m, kitty)
	check(11, 23)
	m, _ = update(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 12, CellHeight: 24})
	check(0, 0)
	m, _ = update(m, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
	check(12, 24)
	m, _ = update(m, tea.ColorProfileMsg{Profile: colorprofile.ANSI})
	check(0, 0)
	m, _ = update(m, tea.ColorProfileMsg{Profile: colorprofile.ANSI256})
	check(12, 24)
	m, _ = update(m, tea.ImageSupportMsg{})
	check(0, 0)
}

func TestTrafficImageDrawerKeepsExposedColumns(t *testing.T) {
	m := trafficImageModel(t)
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20}, tea.WindowSizeMsg{Width: 80, Height: 24})
	m.scroll = max(0, m.total-m.viewport().Height)
	m.layout()
	before := m.chartImage
	if before.Image == nil || before.Clip.Min.X >= frame.SidebarWidth || before.Clip.Max.X <= frame.SidebarWidth {
		t.Fatalf("expected a partially exposed chart, got %v", before.Clip)
	}
	m.activate("menu")
	m.layout()
	checkGraphicGeometry(t, &m)
	want := before.Clip
	want.Min.X = frame.SidebarWidth
	if !m.sidebarOpen || m.chartImage.Image != before.Image || m.chartImage.Clip != want {
		t.Fatalf("drawer moved or discarded the plot: got %v, want %v", m.chartImage.Clip, want)
	}
	sources := m.capabilities.AppendRaster(nil, before)
	area := 0
	for _, img := range m.View().Images {
		if slices.ContainsFunc(sources, func(src tea.Image) bool { return src.Image == img.Image }) {
			r := visibleImageBox(img)
			if !r.In(want) {
				t.Fatalf("plot covered the drawer at %v", r)
			}
			area += r.Dx() * r.Dy()
		}
	}
	if area != want.Dx()*want.Dy() {
		t.Fatalf("missing visible cells in plot %v, got %d", want, area)
	}
	m, _ = update(m, special(tea.KeyEscape))
	checkGraphicGeometry(t, &m)
	if m.chartImage.Clip != before.Clip || m.chartImage.Image != before.Image {
		t.Fatal("closing the drawer did not restore the full plot")
	}
}

func TestTrafficImageScrollAndOcclusion(t *testing.T) {
	m := trafficImageModel(t)
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"})
	m, _ = update(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 12, CellHeight: 24})
	g := m.viewport()
	plot := m.overviewFrame().Page(g.Width).Plot
	if plot == nil || m.chartImage.Image == nil {
		t.Fatal("missing visible plot")
	}
	visible := func() bool { return m.placeChart(plot, layout.Region{}, g).Image != nil }
	original := m.chartImage
	sources := m.capabilities.AppendRaster(nil, original)
	check := func(bottom int, hidden ...image.Rectangle) {
		t.Helper()
		m.chartImage = m.placeChart(plot, layout.Region{}, g)
		if m.chartImage.Image != original.Image {
			t.Fatal("a popup changed the plot's source pixels")
		}
		view := m.appendGraphics(nil, false, bottom)
		for y := original.Clip.Min.Y; y < original.Clip.Max.Y; y++ {
			for x := original.Clip.Min.X; x < original.Clip.Max.X; x++ {
				pt := image.Pt(x, y)
				want := 1
				if y >= bottom || slices.ContainsFunc(hidden, pt.In) {
					want = 0
				}
				got := 0
				for _, img := range view {
					if pt.In(visibleImageBox(img)) && slices.ContainsFunc(sources, func(src tea.Image) bool {
						return img.Image == src.Image && pt.In(visibleImageBox(src))
					}) {
						got++
					}
				}
				if got != want {
					t.Fatalf("plot cell %v painted %d times, want %d under %v", pt, got, want, hidden)
				}
			}
		}
	}
	target := layout.Region{X: original.Clip.Min.X, Y: original.Clip.Min.Y, W: 1, H: 1}
	m.notification.Overlays = []notice.Overlay{{Bounds: target}}
	check(m.height, regionBox(target))
	m.tooltip.bounds = layout.Region{X: target.X + 10, Y: target.Y + 1, W: 15, H: 2}
	check(m.height, regionBox(target), regionBox(m.tooltip.bounds))
	m.notification.Panel.Open, m.notification.Panel.Bounds = true, layout.Region{X: target.X + 12, Y: target.Y, W: 20, H: 2}
	m.notification.Overlays = nil
	check(original.Clip.Max.Y-1, regionBox(m.notification.Panel.Bounds), regionBox(m.tooltip.bounds))
	m.notification.Panel.Open = false
	m.tooltip.bounds = layout.Region{}
	check(m.height)
	m.form = "website-editor"
	if visible() {
		t.Fatal("image obscured dialog")
	}
	m.form = ""
	m.scroll = plot.Bounds.Min.Y + 1
	img := m.placeChart(plot, layout.Region{}, g)
	if img.Image == nil || img.Bounds.Min.Y != g.Y-1 || img.Clip.Min.Y != g.Y || img.Clip.Dy() != img.Bounds.Dy()-1 {
		t.Fatal("scroll stretched the plot or covered the header")
	}
	m.scroll = plot.Bounds.Max.Y
	if visible() {
		t.Fatal("off-screen plot was still rendered")
	}
	m.page = "settings"
	m.layout()
	if m.chartImage.Image != nil {
		t.Fatal("chart survived page change")
	}
}
