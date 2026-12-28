package tui

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/download"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/pages/overview"
	"github.com/nelvko/lazyclash/internal/tui/pages/settings"
	"github.com/nelvko/lazyclash/internal/tui/panels/core"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func graphicalDashboard(t *testing.T) Model {
	t.Helper()
	b := newOverviewPTYBackend("running")
	m := ready(b.fakeBackend)
	directionCleanup(t, &m)
	m.width, m.height = 100, 32
	m.page, m.focus = "overview", "overview.card.dashboard.core.title"
	m.noColor, m.colorProfile = false, colorprofile.TrueColor
	m.layout()
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty", "LAZYCLASH_SWITCH_STYLE=pixel"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21})
	m.layout()
	return m
}

func checkGraphicTargets(t *testing.T, before, after []layout.Region) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("graphics changed target count from %d to %d", len(before), len(after))
	}
	for i, a := range before {
		b := after[i]
		// Only the live uptime text may tick between layout passes.
		if a.ID == layout.TooltipPrefix+"sidebar.uptime" && a.Tooltip.Live && b.Tooltip.Live {
			a.Tooltip.Text, b.Tooltip.Text = "", ""
		}
		if a != b {
			t.Fatalf("graphics changed %q from %+v to %+v", a.ID, a, b)
		}
	}
}

// On the overview only the three mode buttons grow with the graphical
// rail. Keep the whole group centered and every other hit area unchanged.
func checkOverviewGraphicTargets(t *testing.T, text, graphic []layout.Region) {
	t.Helper()
	middle, ok := layout.Find(text, "mode.global")
	if !ok {
		t.Fatal("missing mode selection")
	}
	want := slices.Clone(text)
	center := middle.X + middle.W/2
	modes := []string{"mode.rule", "mode.global", "mode.direct"}
	for i, hit := range want {
		if col := slices.Index(modes, hit.ID); col >= 0 {
			const width = 12
			want[i].X = center - len(modes)*width/2 + col*width
			want[i].W = width
		}
	}
	checkGraphicTargets(t, want, graphic)
}

func TestGraphicalNavigationCorners(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		page          string
	}{
		{160, 49, "overview"}, {160, 49, "settings"}, {160, 24, "profiles"},
		{160, 19, "settings"}, {160, 16, "logs"}, {120, 9, "settings"}, {80, 24, "settings"},
	} {
		m := graphicalDashboard(t)
		m.width, m.height, m.sidebarOpen = tc.width, tc.height, tc.width == 80
		m.page, m.focus = tc.page, "nav."+tc.page
		m.layout()
		checkGraphicGeometry(t, &m)
		hit := findTarget(t, m, "nav."+tc.page)
		images := m.View().Images
		at := func(x, y int) image.Image {
			for _, img := range images {
				if image.Pt(x, y).In(visibleImageBox(img)) {
					return img.Image
				}
			}
			return nil
		}
		if at(0, hit.Y+hit.H/2) != nil {
			t.Fatalf("%+v: selection still paints the leading gutter", tc)
		}
		if tc.height == 9 {
			rail := findTarget(t, m, sidebarScrollRailID)
			if at(rail.X, hit.Y) == nil || at(rail.X, hit.Y+hit.H) != nil {
				t.Fatal("scrolled sidebar must keep the rail clear of selection corners")
			}
			continue
		}
		right := hit.X + hit.W - 1
		above := hit.Y - 1
		if hit.H == 2 {
			above++ // The first row is shared with the preceding item.
		}
		for i, y := range []int{above, hit.Y + hit.H} {
			corner := at(right, y)
			if m.sidebarOpen {
				if corner != nil || at(right+1, y) != nil {
					t.Fatal("drawer selection crossed its border")
				}
				continue
			}
			if corner == nil || corner.Bounds().Size() != m.capabilities.CellSize() {
				t.Fatalf("%+v: missing corner at %d,%d", tc, right, y)
			}
			b := corner.Bounds()
			near, far := b.Max.Y-1, b.Min.Y
			if i == 1 {
				near, far = far, near
			}
			expectThemeColor(t, "body at inner corner", corner.At(b.Max.X-1, near), theme.Background)
			expectThemeColor(t, "sidebar away from selection", corner.At(b.Max.X-1, far), theme.SidebarBackground)
		}
		m, _ = update(m, tea.ImageSupportMsg{})
		if len(m.View().Images) != 0 || findTarget(t, m, "nav."+tc.page) != hit {
			t.Fatal("text fallback changed the navigation geometry")
		}
	}
}

func TestGraphicalControlsPreserveInteraction(t *testing.T) {
	m := graphicalDashboard(t)
	check := func() {
		t.Helper()
		v := m.View()
		if strings.Contains(v.Content, "lazyclash-draw") || strings.Contains(m.screen, "lazyclash-draw") || m.decorations != nil {
			t.Fatal("private layout mark escaped to terminal")
		}
		if len(m.painted.Meters) != 1 || m.painted.Meters[0].Fraction != .3 || len(m.painted.Faces) == 0 {
			t.Fatalf("missing quota or buttons: %d,%d", len(m.painted.Meters), len(m.painted.Faces))
		}
		b := m.painted.Meters[0]
		line := strings.Split(v.Content, "\n")[b.Y]
		if !strings.Contains(ansi.Strip(ansi.Cut(line, b.X, b.X+b.Width)), "━") {
			t.Fatal("did not overlay the text bar")
		}
		if !slices.ContainsFunc(v.Images, func(im tea.Image) bool { return im.X == b.X && im.Y == b.Y && im.Width == b.Width && im.Height == 1 }) {
			t.Fatal("missing progress image")
		}
	}
	check()
	before := slices.Clone(m.targets)
	focus := m.focus
	m.renderLayout()
	check()
	m, _ = update(m, tea.ImageSupportMsg{})
	checkOverviewGraphicTargets(t, m.targets, before)
	if len(m.View().Images) != 0 || len(m.painted.Meters) != 0 || m.focus != focus {
		t.Fatal("fallback left stale images or moved controls")
	}
}

func TestGraphicalAboutSharesSession(t *testing.T) {
	m := graphicalDashboard(t)
	m.openAbout()
	v := m.View()
	if len(v.Images) == 0 || strings.Contains(v.Content, "▀") {
		t.Fatal("about did not reuse dashboard capabilities")
	}
	m, _ = update(m, tea.ImageSupportMsg{})
	if len(m.View().Images) != 0 || !strings.Contains(m.View().Content, "▀") {
		t.Fatal("about missed capability loss")
	}
	m, _ = update(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21})
	if len(m.View().Images) == 0 {
		t.Fatal("about missed capability recovery")
	}
	m, _ = update(m, key("q"))
	if m.about != nil || len(m.painted.Meters) == 0 || len(m.View().Images) == 0 {
		t.Fatal("did not restore dashboard graphics")
	}
}

func TestGraphicalWebsiteSpinner(t *testing.T) {
	t.Setenv("LAZYCLASH_ICONS", "auto")
	m := graphicalDashboard(t)
	m.width, m.height, m.focus = 160, 49, "website.all"
	m.layout()
	sites := m.overview.Sites()
	if len(sites) < 4 {
		t.Fatal("missing sample sites")
	}
	// The idle two-cell lightning bolt and a one-cell Bubbles frame must
	// have the same pixel center after the graphical slot is resolved.
	center := func(m Model, id string) tea.Image {
		t.Helper()
		r := findTarget(t, m, id)
		for _, img := range m.View().Images {
			if img.Y == r.Y && img.Height == 1 && img.X <= r.X && img.X+img.Width >= r.X+r.W {
				return img
			}
		}
		t.Fatalf("no icon at %s (%d,%d)", id, r.X, r.Y)
		return tea.Image{}
	}
	one, two := overview.WebsiteActionID(sites[0]), overview.WebsiteActionID(sites[1])
	idle := center(m, one)
	m, cmd := update(m, special(tea.KeyEnter))
	defer func() { m.overview.Stop() }()
	if cmd == nil || !m.probeSpinnerVisible() {
		t.Fatal("batch did not start")
	}
	hit := findTarget(t, m, one)
	first := center(m, one)
	if first.Image == idle.Image || 2*first.X+first.Width != 2*idle.X+idle.Width || first.Image != center(m, two).Image {
		t.Fatalf("spinner moved or missed its shared upload: %d/%d to %d/%d", idle.X, idle.Width, first.X, first.Width)
	}
	checkGraphicGeometry(t, &m)
	m, cmd = update(m, m.probeSpinner.Tick())
	if cmd == nil || findTarget(t, m, one) != hit || center(m, one).Image == first.Image {
		t.Fatal("spinner changed the hit region or did not advance")
	}
	m, _ = update(m, tea.ImageSupportMsg{})
	if len(m.View().Images) != 0 || !m.probeSpinnerVisible() || findTarget(t, m, one) != hit {
		t.Fatal("losing graphics interrupted a running batch")
	}
}

func TestGraphicalInstallationProjectsTheCurrentTransfer(t *testing.T) {
	for _, width := range []int{80, 126} {
		m := ready(&fakeBackend{})
		directionCleanup(t, &m)
		m.width, m.height = width, 35
		m.noColor, m.colorProfile = false, colorprofile.TrueColor
		m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21})
		m.newJob("install")
		m.wizard.Step = core.Installing
		m.wizard.Plan = app.InstallPlan{Operation: "install", Release: testRelease()}
		for j, n := range []int64{0, 20, 40, 60} {
			p := download.Progress{Stage: "download", Downloaded: n, Total: 100}
			m, _ = update(m, nextProgressMsg{progressMsg: progressMsg{id: m.id, progress: p, transfers: m.wizard.Transfers.Observe(p, time.Unix(0, int64(j)*100_000_000))}})
			if j == 0 && m.chartImage.Image != nil {
				t.Fatal("fabricated a rate")
			}
		}
		g := m.viewport()
		card := m.inlineInstallCard(m.navigationOptions(), g.Width)
		c := card.Chart
		box := image.Rect(c.X, c.Y, c.X+c.W, c.Y+c.H).Add(image.Pt(g.X, g.Y-m.scroll))
		if m.chartImage.Image == nil || m.chartImage.Bounds != box || len(m.painted.Meters) == 0 || m.painted.Meters[0].Fraction != .6 {
			t.Fatalf("width %d: chart at %v want %v, meters %v", width, m.chartImage.Bounds, box, len(m.painted.Meters))
		}
		img := m.chartImage.Image
		m.renderLayout()
		if m.chartImage.Image != img {
			t.Fatal("recomputed unchanged curve")
		}
		m, _ = update(m, tea.ImageSupportMsg{})
		if m.chartImage.Image != nil || len(m.View().Images) > 0 {
			t.Fatal("stale transfer images")
		}
	}
}

func TestGraphicalTransferReusesStripsWithoutSeams(t *testing.T) {
	m := graphicalDashboard(t)
	m.width, m.height = 160, 49
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 11, CellHeight: 21})
	cell := m.capabilities.CellSize()
	for _, style := range []widget.ProgressStyle{widget.ProgressStrip, widget.ProgressRounded} {
		meter := widget.Meter{X: 8, Y: 10, Progress: widget.Progress{
			Width: 101, Style: style, Surface: theme.Panel, FullColor: theme.Accent, GradientEnd: theme.Info, EmptyColor: theme.Divider,
		}}
		place := func(f float64) []tea.Image {
			meter.Fraction = f
			painted := widget.Painted{Meters: []widget.Meter{meter}}
			return m.appendControls(nil, painted, colorprofile.TrueColor, false, m.height, nil)
		}
		for _, f := range []float64{0, .0001, .155, 16.0 / 101, 16.4 / 101, .37, .9999, 1} {
			parts := place(f)
			if len(parts) < 2 || len(parts) > 8 {
				t.Fatalf("unexpected strip count %d", len(parts))
			}
			want := meter.Image(cell, colorprofile.TrueColor, false)
			left := meter.X
			for _, part := range parts {
				b := part.Image.Bounds()
				if part.X != left || part.Y != meter.Y || b.Min.X != (left-meter.X)*cell.X || b.Dx() != part.Width*cell.X || b.Dy() != cell.Y {
					t.Fatalf("bad strip %v at (%d,%d)", b, part.X, part.Y)
				}
				left += part.Width
				for x := b.Min.X; x < b.Max.X; x++ {
					for y := 0; y < cell.Y; y++ {
						if part.Image.At(x, y) != want.At(x, y) {
							t.Fatalf("style %d, progress %.6f: seam at %d,%d", style, f, x, y)
						}
					}
				}
			}
			if left != meter.X+meter.Width {
				t.Fatal("missing end cap")
			}
		}
		before, after := place(.37), place(.375)
		changed := 0
		for i, part := range after {
			if part.Image != before[i].Image {
				changed++
			}
		}
		if changed != 1 {
			t.Fatalf("small update changed %d strips", changed)
		}
	}
}

func TestGraphicalSettingsMenuAndDisabledSwitches(t *testing.T) {
	m := graphicalDashboard(t)
	m.page, m.focus = "settings", "settings.theme"
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21})
	m.layout()
	disabled := 0
	for _, track := range m.painted.Switches {
		if !track.Disabled {
			continue
		}
		disabled++
		if slices.ContainsFunc(m.targets, func(hit layout.Region) bool { return hit.Switch && hit.Contains(track.X, track.Y) }) {
			t.Fatal("disabled switch became interactive")
		}
	}
	if disabled < 2 {
		t.Fatalf("expected disabled proxy switches, got %d", disabled)
	}
	m, _ = clickTarget(t, m, "settings.theme")
	if !m.menu.IsOpen() || len(m.surfaces) == 0 {
		t.Fatal("opening a menu removed unrelated cards")
	}
	checkGraphicGeometry(t, &m)
	popup := m.menu.Frame()
	b := menuBox(popup)
	if b.Dy() < m.menu.Bounds().H || popup.Edge == "" {
		t.Fatal("missing menu frame")
	}
	edges, checks, arrows := 0, 0, 0
	for _, img := range m.View().Images {
		box := visibleImageBox(img)
		if !b.Overlaps(box) {
			continue
		}
		if box.In(b.Inset(1)) && img.Height == 1 && img.Width <= 2 {
			row := strings.Split(m.screen, "\n")[img.Y]
			switch strings.TrimSpace(ansi.Strip(ansi.Cut(row, img.X, img.X+img.Width))) {
			case widget.IconCheck:
				checks++
				continue
			case widget.IconSelectOpen:
				arrows++
				continue
			}
		}
		if _, ok := img.Image.(widget.PanelImage); !ok || !box.In(b) ||
			box.Overlaps(b.Inset(1)) && (img.Y != b.Min.Y+popup.Divider || img.Height != 1) {
			t.Fatalf("image over menu items at %v", box)
		}
		edges++
	}
	if edges < 4 {
		t.Fatalf("incomplete menu frame with %d edges", edges)
	}
	if m.icons() == widget.GraphicIcons && (checks != 1 || arrows != 1) {
		t.Fatalf("expected the selection and joined trigger, got %d checks and %d arrows", checks, arrows)
	}
	m, _ = update(m, special(tea.KeyEscape))
	m, _ = clickTarget(t, m, settings.AdvancedID)
	if m.form != clientPreferenceForm || len(m.painted.Frames) < 2 {
		t.Fatal("form did not paint its input frames")
	}
	checkGraphicGeometry(t, &m)
	for _, f := range m.painted.Frames {
		for _, img := range m.View().Images {
			if visibleImageBox(img).Overlaps(image.Rect(f.X+1, f.Y+1, f.X+f.Width-1, f.Y+f.Height-1)) {
				t.Fatal("a raster obscured editable text")
			}
		}
	}
}

func TestGraphicalDialogCornersMatchShadedBackground(t *testing.T) {
	m := graphicalDashboard(t)
	m.width, m.height = 8, 5
	const blank = "        "
	row := func(left, right string) string {
		return theme.Render("    ", theme.Foreground, left, false) + theme.Render("    ", theme.Foreground, right, false)
	}
	base := strings.Join([]string{blank, row(theme.Panel, theme.Background), blank, row(theme.Raised, theme.SidebarBackground), blank}, "\n")
	box := image.Rect(1, 1, 7, 4)
	for _, light := range []bool{false, true} {
		for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
			m.colorProfile = profile
			shaded := theme.ShadeBackdrop(base, profile, light)
			want := uv.NewScreenBuffer(m.width, m.height)
			uv.NewStyledString(theme.Adapt(shaded, profile, light)).Draw(want, want.Bounds())
			p := surfacePainter{m: &m, cell: m.capabilities.CellSize(), light: light, rows: []string{blank, blank, blank, blank, blank}}
			p.panel(panelSpec{box: box, surface: modalBackground, outer: theme.BackdropBackground, backdrop: shaded}, box)
			if len(p.images) != 4 {
				t.Fatalf("got %d corner images", len(p.images))
			}
			for _, img := range p.images {
				x, y := 0, 0
				if img.X != box.Min.X {
					x = img.Image.Bounds().Max.X - 1
				}
				if img.Y != box.Min.Y {
					y = img.Image.Bounds().Max.Y - 1
				}
				bg := want.CellAt(img.X, img.Y).Style.Bg
				if got := img.Image.At(x, y); got != color.RGBA64Model.Convert(bg) {
					t.Fatalf("%s light=%t corner (%d,%d) got %v, want %v", profile, light, img.X, img.Y, got, bg)
				}
			}
		}
	}
}

func checkGraphicGeometry(t *testing.T, m *Model) {
	t.Helper()
	view := m.View()
	if strings.Contains(view.Content, "lazyclash-draw") || strings.Contains(m.screen, "lazyclash-draw") || m.decorations != nil {
		t.Fatalf("%s: private mark escaped", m.page)
	}
	screen := image.Rect(0, 0, m.width, m.height)
	taken := map[image.Point]int{}
	for i, img := range view.Images {
		r := visibleImageBox(img)
		if r.Empty() || !r.In(screen) || img.Image == nil || img.Width > 297 || img.Height > 297 {
			t.Fatalf("%s at %v: bad image rectangle %v", m.page, screen, r)
		}
		cell := m.capabilities.CellSize()
		if img.Image.Bounds().Size() != image.Pt(cell.X*img.Width, cell.Y*img.Height) {
			t.Fatalf("%s at %v: distorted %v", m.page, screen, r)
		}
		for x := r.Min.X; x < r.Max.X; x++ {
			for y := r.Min.Y; y < r.Max.Y; y++ {
				point := image.Pt(x, y)
				if j, ok := taken[point]; ok {
					t.Fatalf("%s at %v, scroll %d: %T overlaps %T at %v", m.page, screen, m.scroll, img.Image, view.Images[j].Image, point)
				}
				taken[point] = i
			}
		}
	}
}

func TestGraphicalPagesAcrossTerminalSizes(t *testing.T) {
	m := graphicalDashboard(t)
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21})
	for _, page := range []string{"overview", "proxies", "profiles", "connections", "rules", "logs", "settings"} {
		for _, size := range [][2]int{{1, 1}, {24, 10}, {40, 16}, {80, 24}, {100, 32}, {160, 49}, {391, 49}} {
			m.page, m.focus, m.hover, m.width, m.height = page, "", "", size[0], size[1]
			m.scroll = 0
			m.layout()
			checkGraphicGeometry(t, &m)
			if m.total > m.viewport().Height {
				m.scroll = m.total - m.viewport().Height
				m.renderLayout()
				checkGraphicGeometry(t, &m)
			}
		}
	}
}
