package tui

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/download"
	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/tui/internal/frame"
	"github.com/nelvko/lazyclash/internal/tui/internal/notice"
	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func visibleImageBox(img tea.Image) image.Rectangle {
	r := image.Rect(img.X, img.Y, img.X+img.Width, img.Y+img.Height)
	if img.Clip != nil {
		return r.Intersect(*img.Clip)
	}
	return r
}

func TestGraphicalBackdropKeepsPage(t *testing.T) {
	t.Setenv("LAZYCLASH_ICONS", "")
	for _, style := range []string{prefs.ThemeDark, prefs.ThemeLight} {
		for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
			m := graphicalDashboard(t)
			m.width, m.height, m.theme, m.colorProfile = 160, 49, style, profile
			m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
			m.layout()
			page := targetIcon(t, m, "nav.profiles")
			hit := findTarget(t, m, "nav.profiles")
			light := style == prefs.ThemeLight
			var want image.Image
			for _, f := range m.painted.Icons {
				if f.X == page.X && f.Y == page.Y {
					original := f.Image(m.capabilities.CellSize(), colorprofile.TrueColor, light)
					want = theme.ShadeImage(original.Image, profile, light)
				}
			}
			m, _ = update(m, key("a"))
			if !m.showsBackdrop() || !m.dialogLayerOpen() {
				t.Fatalf("expected floating dialog: %s %+v", m.form, m.dialogBounds)
			}
			if _, ok := layout.Find(m.targets, "nav.profiles"); ok {
				t.Fatal("inactive page navigation received a hit target")
			}
			for _, size := range []image.Point{{160, 49}, {132, 36}, {100, 32}, {80, 24}, {40, 16}, {24, 10}, {1, 1}, {160, 49}} {
				m, _ = update(m, tea.WindowSizeMsg{Width: size.X, Height: size.Y})
				checkGraphicGeometry(t, &m)
				if size.X != 160 {
					continue
				}
				if !slices.ContainsFunc(m.View().Images, func(img tea.Image) bool {
					return img.X == page.X && img.Y == page.Y && img.Image == want && img.Image != page.Image
				}) {
					t.Fatalf("%s/%v: missing shaded navigation image", style, profile)
				}
				m.notification.Items = []notice.Item{{ID: 8, Kind: "info", Message: "Example"}}
				m.layout()
				checkGraphicGeometry(t, &m)
				if len(m.notification.Overlays) == 0 {
					t.Fatal("notice did not render over the dialog")
				}
				m.notification.Items = nil
				m.layout()
			}
			m, _ = update(m, special(tea.KeyEscape))
			if m.dialogLayerOpen() || findTarget(t, m, "nav.profiles") != hit || targetIcon(t, m, "nav.profiles").Image != page.Image {
				t.Fatal("dismissal did not restore the original page")
			}
		}
	}
}

func TestGraphicalBackdropsAcrossPages(t *testing.T) {
	t.Setenv("LAZYCLASH_ICONS", "auto")
	for _, page := range []string{"overview", "proxies", "profiles", "connections", "rules", "logs", "settings"} {
		t.Run(page, func(t *testing.T) {
			m := graphicalDashboard(t)
			m.page, m.focus = page, ""
			m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 11, CellHeight: 21})
			m.openProfileCreate()
			for _, size := range []image.Point{{160, 49}, {80, 24}, {40, 16}, {24, 10}, {1, 1}, {391, 49}} {
				m, _ = update(m, tea.WindowSizeMsg{Width: size.X, Height: size.Y})
				checkGraphicGeometry(t, &m)
				if size.X < 160 {
					continue
				}
				if !m.showsBackdrop() || !slices.ContainsFunc(m.View().Images, func(img tea.Image) bool {
					return img.X < 16 && !visibleImageBox(img).Overlaps(regionBox(m.dialogBounds))
				}) {
					t.Fatalf("missing graphical backdrop at %v", size)
				}
				if slices.ContainsFunc(m.targets, func(hit layout.Region) bool {
					return strings.HasPrefix(hit.ID, "nav.")
				}) {
					t.Fatal("inactive sidebar captured input")
				}
			}
		})
	}
}

func TestGraphicalNestedMirrorGuide(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "remote")
	clearDownloadProxyEnvironment(t)
	for _, style := range []string{prefs.ThemeDark, prefs.ThemeLight} {
		m := graphicalDashboard(t)
		m.page, m.theme = "settings", style
		m, _ = update(m, tea.WindowSizeMsg{Width: 160, Height: 49}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m.openDownloads()
		m.layout()
		m.selectDownloadMethod(download.MethodAccelerated)
		m.layout()
		before, draft := m.dialogBounds, m.downloads.Route()
		m, _ = clickTarget(t, m, "mirror-guide")
		for _, size := range []image.Point{{160, 49}, {120, 32}, {80, 24}, {60, 20}, {40, 16}, {24, 10}, {1, 1}, {160, 49}} {
			m, _ = update(m, tea.WindowSizeMsg{Width: size.X, Height: size.Y})
			if m.inputLayer() != layerMirrorGuide || m.targetVisible("prefix") {
				t.Fatalf("hidden editor is active on %v", size)
			}
			checkGraphicGeometry(t, &m)
			if size.X == 160 {
				// The editor's upper left corner stays visible below the guide.
				box := regionBox(before)
				if !box.In(regionBox(m.dialogBounds)) || !slices.ContainsFunc(m.View().Images, func(img tea.Image) bool {
					return box.Min.In(visibleImageBox(img))
				}) {
					t.Fatalf("lost editor %v below guide %v", box, m.dialogBounds)
				}
			}
		}
		m, _ = update(m, special(tea.KeyEscape))
		checkGraphicGeometry(t, &m)
		if !m.targetVisible("prefix") || m.tooltipFocus() != "mirror-guide" || m.downloads.Route() != draft || m.dialogBounds != before {
			t.Fatal("dismissing the guide lost editor state")
		}
	}
}

func TestGraphicalBackdropPlotClips(t *testing.T) {
	m := trafficImageModel(t)
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	g := m.viewport()
	plot := m.overviewFrame().Page(g.Width).Plot
	if plot == nil {
		t.Fatal("missing plot")
	}
	m.scroll = max(0, plot.Bounds.Min.Y-g.Height/2)
	m.form = "website-editor"
	m.dialogBounds = layout.Region{X: 49, Y: 18, W: 65, H: 12}
	m.chartImage = m.placeChart(plot, layout.Region{}, g)
	chart := m.chartImage
	box := regionBox(m.dialogBounds)
	if chart.Image == nil || !chart.Clip.Overlaps(box) || chart.Clip.In(box) {
		t.Fatalf("expected partially hidden plot, got %v under %v", chart.Clip, box)
	}
	p := surfacePainter{m: &m, cell: m.capabilities.CellSize(), behind: true}
	m.surfaces = p.backdrop(pageBackdrop{shade: true})
	m.painted = widget.Painted{}
	sources := m.capabilities.AppendRaster(nil, chart)
	checkGraphicGeometry(t, &m)
	visible := 0
	for _, img := range m.View().Images {
		r := visibleImageBox(img)
		if r.Overlaps(box) || !r.In(chart.Clip) || !slices.ContainsFunc(sources, func(src tea.Image) bool {
			return r.In(visibleImageBox(src)) && img.Image == theme.ShadeImage(src.Image, m.colorProfile, false)
		}) {
			t.Fatalf("plot covered the dialog or used the wrong source: %v", r)
		}
		visible += r.Dx() * r.Dy()
	}
	cut := chart.Clip.Intersect(box)
	if visible != chart.Clip.Dx()*chart.Clip.Dy()-cut.Dx()*cut.Dy() {
		t.Fatalf("unexpected visible plot area %d", visible)
	}
	m.dialogBounds = layout.Region{W: m.width, H: m.modalHeight()}
	if m.showsBackdrop() || m.placeChart(plot, layout.Region{}, g).Image != nil {
		t.Fatal("fullscreen dialog retained the plot")
	}
}

func TestGraphicalTooltipCornersOverClippedPlot(t *testing.T) {
	m := graphicalDashboard(t)
	m.targets, m.painted = nil, widget.Painted{}
	m.screen = strings.Repeat(strings.Repeat(" ", m.width)+"\n", m.height)
	cell := m.capabilities.CellSize()
	// The tooltip crosses three strips of a scrolled plot. Use distinct
	// colors at all four corners to catch a lost tile or viewport offset.
	plot := image.Rect(4, -1, 84, 9)
	tip := image.Rect(15, 2, 47, 5)
	m.tooltip.bounds = layout.Region{X: tip.Min.X, Y: tip.Min.Y, W: tip.Dx(), H: tip.Dy()}
	src := image.NewRGBA(image.Rect(0, 0, plot.Dx()*cell.X, plot.Dy()*cell.Y))
	corners := []image.Point{
		{}, {X: tip.Dx()*cell.X - 1}, {Y: tip.Dy()*cell.Y - 1}, {X: tip.Dx()*cell.X - 1, Y: tip.Dy()*cell.Y - 1},
	}
	offset := image.Pt((tip.Min.X-plot.Min.X)*cell.X, (tip.Min.Y-plot.Min.Y)*cell.Y)
	for i, pt := range corners {
		at := offset.Add(pt)
		src.SetRGBA(at.X, at.Y, color.RGBA{R: 15, G: uint8(40 + i*30), B: 233, A: 255})
	}
	r := terminal.Raster{Image: src, Bounds: plot, Clip: plot.Intersect(image.Rect(0, 1, m.width, m.height))}
	m.chartImage = m.capabilities.Plot(r, terminal.Raster{})
	m.surfaces = m.surfaceImages(frame.Geometry{}, nil, "", m.screen, pageBackdrop{})
	checkGraphicGeometry(t, &m)
	for _, pt := range corners {
		at := offset.Add(pt)
		want := src.RGBA64At(at.X, at.Y)
		if !slices.ContainsFunc(m.surfaces, func(img tea.Image) bool {
			return pt.In(img.Image.Bounds()) && img.Image.At(pt.X, pt.Y) == want
		}) {
			t.Fatalf("tooltip corner %v did not reveal the plot at %v", pt, at)
		}
	}
}

func TestGraphicalOcclusionPreservesExposedEdges(t *testing.T) {
	m := graphicalDashboard(t)
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	// A tooltip crosses an outlined input field and the adjacent rail. Its
	// contents should neither be overwritten nor invalidate the visible ends.
	bounds := image.Rect(0, 0, 10, 6)
	tip := image.Rect(0, 2, 10, 4)
	p := surfacePainter{
		m: &m, cell: m.capabilities.CellSize(), covers: []image.Rectangle{tip},
		rows: []string{
			"╭──────╮ │",
			"│      │ ┃",
			"0123456789",
			"0123456789",
			"│      │ │",
			"╰──────╯ │",
		},
	}
	p.fields(widget.Painted{Frames: []widget.FieldFrame{{Width: 8, Height: 6, Surface: theme.Panel, Edge: theme.Focus}}}, bounds)
	p.rail(image.Rect(9, 0, 10, 6), 5, 6, 21, theme.Background, false, false)
	covered := map[image.Point]bool{}
	for _, img := range p.images {
		r := visibleImageBox(img)
		if r.Overlaps(tip) {
			t.Fatalf("overlay at %v hidden by %v", tip, r)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				covered[image.Pt(x, y)] = true
			}
		}
	}
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			point := image.Pt(x, y)
			want := !point.In(tip) && (x == 0 || x == 7 || x == 9 || x < 8 && (y == 0 || y == 5))
			if covered[point] != want {
				t.Fatalf("edge at %v: got painted=%v, want %v", point, covered[point], want)
			}
		}
	}
}

func TestGraphicalBackdropFallback(t *testing.T) {
	m := graphicalDashboard(t)
	m.width, m.height = 160, 49
	m, _ = update(m, key("a"))
	if !m.showsBackdrop() {
		t.Fatal("missing dialog")
	}
	for _, protocol := range []tea.ImageProtocol{tea.ImageProtocolKitty, tea.ImageProtocolITerm2, tea.ImageProtocolSixel} {
		m, _ = update(m, tea.ImageSupportMsg{Protocol: protocol, CellWidth: 12, CellHeight: 24}, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
		checkGraphicGeometry(t, &m)
		if !slices.ContainsFunc(m.View().Images, func(img tea.Image) bool {
			return !visibleImageBox(img).Overlaps(regionBox(m.dialogBounds))
		}) {
			t.Fatalf("missing background graphics on %s", protocol)
		}
		focus := m.focus
		m, _ = update(m, tea.ImageSupportMsg{})
		if len(m.View().Images) > 0 || strings.Contains(m.screen, "lazyclash-draw") || m.focus != focus {
			t.Fatal("fallback left images, marks or changed focus")
		}
	}
}
