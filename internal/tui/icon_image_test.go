package tui

import (
	"image"
	"image/color"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/tui/internal/notice"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/pages/settings"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

// Find the actual image handed to Bubble Tea, not just a pre-clipping mark.
func targetIcon(t *testing.T, m Model, id string) tea.Image {
	t.Helper()
	hit := findTarget(t, m, id)
	images := m.View().Images
	for _, face := range m.controlMotion.frame(m.painted).Icons {
		if !hit.Contains(face.X, face.Y) || !hit.Contains(face.X+face.Width-1, face.Y) {
			continue
		}
		want := face.Image(m.capabilities.CellSize(), m.colorProfile, m.effectiveTheme() == prefs.ThemeLight)
		if slices.ContainsFunc(images, func(img tea.Image) bool {
			return img.X == want.X && img.Y == want.Y && img.Image == want.Image
		}) {
			return want
		}
	}
	t.Fatalf("no graphic inside %s at (%d,%d) %dx%d", id, hit.X, hit.Y, hit.W, hit.H)
	return tea.Image{}
}

func TestIconGraphicsNavigation(t *testing.T) {
	t.Setenv("LAZYCLASH_ICONS", "")
	m := graphicalDashboard(t)
	m.width, m.height = 160, 45
	m.layout()
	first := targetIcon(t, m, "nav.overview")
	for _, page := range prefs.StartPages() {
		icon := targetIcon(t, m, "nav."+page)
		if icon.Width != 2 || icon.X != first.X || icon.Image.Bounds().Size() != image.Pt(20, 21) {
			t.Fatalf("unaligned icon on %s: %+v", page, icon)
		}
	}
	const id = "nav.profiles"
	hit := findTarget(t, m, id)
	idle := targetIcon(t, m, id)
	m, _ = update(m, tea.MouseMotionMsg{X: idle.X + 1, Y: idle.Y})
	hover := targetIcon(t, m, id)
	if m.hover != id || idle.Image == hover.Image || idle.X != hover.X || idle.Y != hover.Y {
		t.Fatalf("hover on the second icon cell did not tint in place: %q", m.hover)
	}
	m, _ = clickTarget(t, m, id)
	selected := targetIcon(t, m, id)
	if m.page != "profiles" || selected.Image == hover.Image || findTarget(t, m, id) != hit {
		t.Fatal("selection failed to repaint in the same navigation target")
	}
	for _, language := range []string{i18n.Chinese, i18n.English} {
		m.locale = i18n.New(language)
		for _, width := range []int{160, 80} {
			m.width = width
			m.layout()
			checkGraphicGeometry(t, &m)
			icon := targetIcon(t, m, "profiles.url.paste")
			paste := findTarget(t, m, "profiles.url.paste")
			if d := 2*(icon.X-paste.X) + icon.Width - paste.W; d < -1 || d > 1 {
				t.Errorf("%s/%d: paste icon off center by %d half cells", language, width, d)
			}
		}
	}
}

func TestGraphicSettingsDetailsStayInTheirRows(t *testing.T) {
	t.Setenv("LAZYCLASH_ICONS", "")
	m := graphicalDashboard(t)
	m.width, m.height = 160, 45
	m.page, m.focus = "settings", settings.AdvancedID
	for _, language := range []string{i18n.Chinese, i18n.English} {
		m.locale = i18n.New(language)
		m.iconOverride = prefs.IconsBasic
		m.layout()
		plain := slices.Clone(m.targets)
		m.iconOverride = prefs.IconsAuto
		m.layout()
		checkGraphicGeometry(t, &m)
		for _, id := range []string{"editor.configure", "network", settings.AdvancedID, settings.AboutID, "runtime-settings"} {
			icon := targetIcon(t, m, id)
			hit, ok := layout.Find(plain, id)
			if !ok || hit != findTarget(t, m, id) || icon.Width != 2 {
				t.Fatalf("%s/%s: detail arrow moved its row or lost the label gap", language, id)
			}
		}
	}
}

func TestIconAutoTracksCapabilities(t *testing.T) {
	t.Setenv("LAZYCLASH_ICONS", "")
	m := graphicalDashboard(t)
	m.width, m.height = 160, 45
	m.layout()
	check := func(graphic bool) {
		t.Helper()
		if (m.icons() == widget.GraphicIcons) != graphic || (len(m.painted.Icons) > 0) != graphic {
			t.Fatalf("graphics=%v: mode=%v, painted=%d", graphic, m.icons(), len(m.painted.Icons))
		}
		if got := m.navigationOptions().settingsView().Select("settings.iconStyle").Value; got != prefs.IconsAuto {
			t.Fatalf("capability changed the stored choice to %q", got)
		}
		checkGraphicGeometry(t, &m)
	}
	check(true)
	before := targetIcon(t, m, "nav.overview")
	small := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 5, CellHeight: 10}
	m, _ = update(m, small)
	check(false)
	m, _ = update(m, tea.ImageSupportMsg{})
	check(false)
	kitty := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 11, CellHeight: 23}
	m, _ = update(m, kitty)
	check(true)
	after := targetIcon(t, m, "nav.overview")
	if after.Image.Bounds().Size() != image.Pt(22, 23) || before.Image.Bounds().Size() != image.Pt(20, 21) {
		t.Fatal("font change reused a stale mask or mutated a published frame")
	}
	m, _ = update(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolITerm2, CellWidth: 10, CellHeight: 20})
	check(false)
	m, _ = update(m, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
	check(true)
	m, _ = update(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 10, CellHeight: 18})
	check(true)
	m, _ = update(m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 10, CellHeight: 19})
	check(false)
	for _, env := range []tea.EnvMsg{{"TERM=linux"}, {"TERM=xterm-kitty", "TMUX=session"}, {"TERM=xterm-kitty", "NO_COLOR=1"}} {
		m, _ = update(m, env, kitty)
		check(false)
	}
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, kitty)
	m.colorProfile = colorprofile.ANSI
	m.layout()
	check(false)
}

func TestIconGraphicsRespectExplicitStyle(t *testing.T) {
	b := &fakeBackend{}
	m := iconSettingsModel(t, b)
	directionCleanup(t, &m)
	m.noColor, m.colorProfile = false, colorprofile.TrueColor
	m.width, m.height = 160, 45
	m, _ = update(m, tea.EnvMsg{"TERM=xterm-kitty"}, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21})
	for _, style := range []string{prefs.IconsBasic, prefs.IconsNerd} {
		m.iconOverride = style
		m.layout()
		if len(m.painted.Icons) != 0 || len(m.View().Images) == 0 {
			t.Fatalf("%q should disable only the icon layer", style)
		}
		if got := m.navigationOptions().settingsView().Select("settings.iconStyle").Value; got != style {
			t.Fatalf("override %s displayed as %s", style, got)
		}
	}
	m, _ = clickTarget(t, m, "settings.iconStyle")
	m, cmd := update(m, menuMouse(m.menu, 0, tea.MouseLeft))
	m, _ = update(m, inlineOperationMsg(t, cmd))
	if m.form != "" || b.prefs.IconStyle != prefs.IconsAuto || m.icons() != widget.GraphicIcons {
		t.Fatal("selecting Auto did not immediately restore vector icons")
	}
	targetIcon(t, m, "nav.settings")
}

func TestGraphicGridEdgesAcrossDensityChange(t *testing.T) {
	t.Setenv("LAZYCLASH_ICONS", "")
	m := graphicalDashboard(t)
	m.width, m.height = 132, 36
	m.layout()
	m, _ = update(m, key("2"), special(tea.KeyDown), special(tea.KeyEnter))
	for _, page := range []string{"proxies", "profiles"} {
		if page == "profiles" {
			m, _ = update(m, key("3"))
		}
		for _, height := range []int{36, 35, 24, 36} {
			m, _ = update(m, tea.WindowSizeMsg{Width: 132, Height: height})
			checkGraphicGeometry(t, &m)
			if m.page != page || len(m.painted.Corners) < 4 {
				t.Fatalf("%s/%d has %d corners on page %s", page, height, len(m.painted.Corners), m.page)
			}
			view := m.View()
			for _, c := range m.painted.Corners {
				if !slices.ContainsFunc(view.Images, func(img tea.Image) bool {
					_, ok := img.Image.(widget.PanelImage)
					return ok && img.X == c.X && img.Y == c.Y && img.Width == c.Width
				}) {
					t.Fatalf("%s/%d missing corner at (%d,%d)", page, height, c.X, c.Y)
				}
			}
		}
	}
	targets := slices.Clone(m.targets)
	m, _ = update(m, tea.ImageSupportMsg{})
	checkGraphicTargets(t, targets, m.targets)
	if len(m.painted.Corners) != 0 {
		t.Fatalf("fallback kept %d corners", len(m.painted.Corners))
	}
}

func TestGraphicOverlayMargins(t *testing.T) {
	t.Setenv("LAZYCLASH_ICONS", "")
	m := graphicalDashboard(t)
	for _, size := range []image.Point{{160, 45}, {80, 24}} {
		m.width, m.height = size.X, size.Y
		m.page, m.focus = "settings", "settings.iconStyle"
		m.revealContentFocus()
		m.layout()
		targetIcon(t, m, layout.TooltipPrefix+m.focus)
		m, _ = update(m, key("?"))
		checkGraphicGeometry(t, &m)
		box := regionBox(m.tooltip.bounds)
		if box.Empty() {
			t.Fatalf("missing tooltip at %v", size)
		}
		edges := 0
		light := m.effectiveTheme() == prefs.ThemeLight
		fill := theme.BackgroundForProfile(lipgloss.Color(theme.TooltipBackground), m.colorProfile, light)
		for _, img := range m.View().Images {
			r := visibleImageBox(img)
			if !box.Overlaps(r) {
				continue
			}
			if img.Width != 1 || !r.In(box) || img.X != box.Min.X && img.X != box.Max.X-1 {
				t.Fatalf("image covers tooltip text at %v", r)
			}
			b := img.Image.Bounds()
			if img.Image.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2) != color.RGBA64Model.Convert(fill) {
				t.Fatalf("tooltip edge at %v lost the tooltip background", r)
			}
			edges++
		}
		if edges != 2 {
			t.Fatalf("expected two tooltip edges, got %d", edges)
		}
		m, _ = update(m, special(tea.KeyEscape))
		if m.tooltip.open != "" {
			t.Fatal("tooltip did not close")
		}
		for _, kind := range []string{"done", "error", "warning", "info"} {
			m.notification.Items = []notice.Item{{ID: 1, Kind: kind, Message: "test message"}}
			m.layout()
			checkGraphicGeometry(t, &m)
			if len(m.notification.Overlays) != 1 {
				t.Fatalf("missing %s overlay at %v", kind, size)
			}
			card := m.notification.Overlays[0]
			rail := theme.ForegroundForProfile(lipgloss.Color(card.Face.Signal), m.colorProfile, light)
			if !slices.ContainsFunc(m.View().Images, func(img tea.Image) bool {
				b := img.Image.Bounds()
				return img.X == card.Bounds.X && img.Y == card.Bounds.Y && img.Width == 1 && img.Height == card.Bounds.H &&
					img.Image.At(b.Min.X, b.Min.Y+b.Dy()/2) == color.RGBA64Model.Convert(rail)
			}) {
				t.Fatalf("missing signal rail at %v", card.Bounds)
			}
			targetIcon(t, m, "notification.close.1")
		}
		m.notification.Items = nil
		m.layout()
		checkGraphicGeometry(t, &m)
	}
}
