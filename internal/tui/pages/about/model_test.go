package about

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/tui/internal/sleepcat"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/version"
)

func TestAboutTerminalSizesAndFallback(t *testing.T) {
	for _, language := range []string{i18n.Chinese, i18n.English} {
		for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256, colorprofile.ANSI, colorprofile.ASCII} {
			m := New(i18n.New(language), prefs.ThemeLight, profile, false)
			for _, size := range [][2]int{{160, 45}, {120, 32}, {80, 24}, {64, 20}, {48, 16}, {40, 8}, {39, 15}, {29, 12}, {24, 12}, {12, 5}, {1, 1}} {
				w, h := size[0], size[1]
				m.Handle(tea.WindowSizeMsg{Width: w, Height: h})
				view := m.View()
				pixel := profile >= colorprofile.ANSI256 && w >= 40 && h >= 8
				if !view.AltScreen || !view.ReportFocus || strings.Contains(view.Content, "▀") != pixel {
					t.Fatalf("%s %v %v: wrong presentation", language, profile, size)
				}
				if profile <= colorprofile.ANSI && strings.Contains(view.Content, "\x1b") ||
					profile == colorprofile.ANSI256 && strings.Contains(view.Content, ";2;") {
					t.Fatalf("profile %v: unexpected colors at %v", profile, size)
				}
				rows := strings.Split(view.Content, "\n")
				if len(rows) != h {
					t.Fatalf("%v: got %d lines", size, len(rows))
				}
				for _, row := range rows {
					if ansi.StringWidth(row) != w {
						t.Fatalf("%v: clipped row %q", size, ansi.Strip(row))
					}
				}
				for _, hit := range m.targets {
					if clipped, ok := layout.Clip(hit, 0, 0, w, h); !ok || clipped != hit {
						t.Fatalf("%v: target out of bounds: %+v", size, hit)
					}
				}
				if w >= 40 && (!strings.Contains(view.Content, version.Display()) || !strings.Contains(view.Content, project)) {
					t.Fatalf("missing project information: %v", size)
				}
				if w == 24 && version.IsDev() {
					plain := ansi.Strip(view.Content)
					if !strings.Contains(plain, "lazyclash dev") || strings.Contains(plain, "dev (") {
						t.Fatalf("missing compact development version: %q", plain)
					}
				}
			}
		}
	}
}

func TestAboutReducedMotionKeepsIllustrationAndExplicitGestures(t *testing.T) {
	m := New(i18n.New("en"), prefs.ThemeLight, colorprofile.TrueColor, false)
	m.Handle(tea.EnvMsg{"TERM=xterm-kitty", "LAZYCLASH_REDUCE_MOTION=1"})
	m.Handle(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Handle(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	if m.pending || len(m.View().Images) == 0 {
		t.Fatal("requested a static illustration")
	}
	click := func(hit layout.Region) {
		m.Handle(tea.MouseClickMsg{Button: tea.MouseLeft, X: hit.X + hit.W/2, Y: hit.Y + hit.H/2})
	}
	click(m.targets[1])
	if m.scene.Light || m.scene.Transition != 0 || m.pending {
		t.Fatal("the sky should change immediately")
	}
	click(m.targets[0])
	if !m.pending || m.scene.Pet == 0 {
		t.Fatal("an explicit pet gesture should still work")
	}
	for i := 0; i < 60 && m.pending; i++ {
		m.Handle(Tick{m})
	}
	if m.pending || m.scene.Pet != 0 {
		t.Fatal("idle clock resumed after a gesture")
	}
}

func TestAboutGesturesAndClock(t *testing.T) {
	m := New(i18n.New("en"), prefs.ThemeAuto, colorprofile.TrueColor, false)
	if m.Init() == nil {
		t.Fatal("auto theme did not query the terminal")
	}
	m.Handle(tea.BackgroundColorMsg{Color: color.White})
	if _, cmd := m.Handle(tea.WindowSizeMsg{Width: 120, Height: 32}); cmd == nil || !m.scene.Light {
		t.Fatal("expected light scene with an active clock")
	}
	click := func(id string) {
		t.Helper()
		for _, r := range m.targets {
			if r.ID == id && r.H > 1 {
				if done, cmd := m.Handle(tea.MouseClickMsg{Button: tea.MouseLeft, X: r.X + r.W/2, Y: r.Y + r.H/2}); done || cmd != nil {
					t.Fatal("a click closed the page or started a duplicate timer")
				}
				return
			}
		}
		t.Fatalf("no artwork hit for %s", id)
	}
	click(skyID) // The sun is visible and clickable on the first frame.
	for range 3 {
		m.Handle(Tick{m})
	}
	level := m.scene.Daylight()
	m.Handle(tea.KeyPressMsg{Code: 's', Mod: tea.ModShift})
	if !m.scene.Light || m.scene.Daylight() != level || level != 6 {
		t.Fatal("jump during reversal")
	}
	m.Handle(tea.BackgroundColorMsg{Color: color.Black})
	click(petID)
	if m.scene.Pet != 1 || !m.scene.Light {
		t.Fatal("missed pet or late theme reply overrode the user")
	}
	m.Handle(tea.BlurMsg{})
	frame := m.scene.Frame
	if _, cmd := m.Handle(Tick{m}); cmd != nil || m.pending || m.scene.Frame != frame {
		t.Fatal("animation ran in the background")
	}
	if _, cmd := m.Handle(tea.FocusMsg{}); cmd == nil {
		t.Fatal("focus did not resume scene")
	}
	m.Handle(Tick{new(Model)})
	if m.scene.Frame != frame || !m.pending {
		t.Fatal("stale tick advanced a later visit")
	}
	for range 8 {
		m.Handle(Tick{m})
	}
	if m.scene.Transition != 0 || m.scene.Pet != 0 || !m.pending {
		t.Fatal("gesture lifetime and ambient motion diverged")
	}
}

func TestAboutMonochromeAndNavigation(t *testing.T) {
	m := New(i18n.New("zh-Hans"), prefs.ThemeDark, colorprofile.TrueColor, true)
	m.Handle(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Handle(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	if m.pending || strings.Contains(m.screen, "\x1b") || !strings.Contains(m.screen, "(-.-)") {
		t.Fatal("NO_COLOR not respected")
	}
	if !strings.Contains(m.screen, " S  白天") || strings.Contains(m.screen, " L ") {
		t.Fatalf("wrong daytime keycap: %q", m.screen)
	}
	for _, code := range []rune{'l', 'L'} {
		m.Handle(tea.KeyPressMsg{Code: code})
		if m.scene.Light || m.locale.Language() != i18n.Chinese {
			t.Fatal("About must leave the installer's language shortcut unbound")
		}
	}
	m.Handle(tea.KeyPressMsg{Code: 's'})
	if !m.scene.Light || !strings.Contains(m.screen, " S  夜晚") {
		t.Fatal("lowercase s did not switch the sky")
	}
	m.Handle(tea.KeyPressMsg{Code: 'S'})
	if m.scene.Light {
		t.Fatal("uppercase S did not switch the sky back")
	}
	for _, want := range []string{closeID, skyID, petID, closeID} {
		m.Handle(tea.KeyPressMsg{Code: tea.KeyTab})
		if m.focus != want {
			t.Fatalf("expected %s, got %s", want, m.focus)
		}
	}
	m.Handle(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	m.Handle(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.focus != petID || !m.pending || !strings.Contains(m.screen, "(^.^)") {
		t.Fatal("keyboard pet failed")
	}
	for range 8 {
		m.Handle(Tick{m})
	}
	if m.pending || !strings.Contains(m.screen, "(-.-)") {
		t.Fatal("monochrome timer did not stop")
	}
	m.Handle(tea.PasteMsg{Content: "sq"})
	m.Handle(tea.KeyPressMsg{Code: 's', IsRepeat: true})
	if m.scene.Light {
		t.Fatal("paste or auto-repeat triggered an action")
	}
	for _, code := range []rune{'q', 'Q', tea.KeyEscape} {
		if done, _ := m.Handle(tea.KeyPressMsg{Code: code}); !done {
			t.Fatalf("%q did not close About", code)
		}
	}
}

func TestAboutLandscapeKeepsPlayingDuringPet(t *testing.T) {
	m := New(i18n.New("en"), prefs.ThemeDark, colorprofile.TrueColor, false)
	m.Handle(tea.WindowSizeMsg{Width: 120, Height: 32})
	tick := func(n int) {
		t.Helper()
		for range n {
			if _, cmd := m.Handle(Tick{m}); cmd == nil {
				t.Fatal("lost the single page clock")
			}
		}
	}
	cat := m.targets[0]
	o := sleepcat.Options{Width: 120, Height: 21}
	rows := strings.Split(m.screen, "\n")
	for y, line := range append(sleepcat.Render(o), sleepcat.Lake(o, 5)...) {
		if !strings.Contains(rows[y], strings.TrimSuffix(line, ansi.ResetStyle)) {
			t.Fatalf("missing full landscape on the first frame at row %d", y)
		}
	}
	water := func() string {
		rows := strings.Split(m.screen, "\n")
		return rows[m.scene.Height]
	}
	for range 3 {
		before := water()
		m.Handle(tea.MouseClickMsg{Button: tea.MouseLeft, X: cat.X + cat.W/2, Y: cat.Y + cat.H/2})
		if m.scene.Pet == 0 {
			t.Fatal("click should pet the cat without resetting the landscape")
		}
		tick(2)
		if before == water() {
			t.Fatal("click cleared the scenery or stopped the waves")
		}
	}
	tick(6)
	if m.scene.Pet != 0 || m.targets[0] != cat {
		t.Fatal("click did not settle in the same landscape")
	}
}

func TestAboutIllustrationAndFallback(t *testing.T) {
	m := New(i18n.New(i18n.Chinese), prefs.ThemeLight, colorprofile.TrueColor, false)
	m.Handle(tea.EnvMsg{"TERM=xterm-kitty"})
	m.Handle(tea.WindowSizeMsg{Width: 80, Height: 24})
	if len(m.View().Images) > 0 {
		t.Fatal("unconfirmed graphics")
	}
	reply := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21}
	m.Handle(reply)
	view := m.View()
	if len(view.Images) < 7 || strings.Contains(view.Content, "▀") || !strings.Contains(view.Content, project) {
		t.Fatal("expected the illustration with a native footer")
	}
	for _, im := range view.Images {
		if im.X < 0 || im.Y < 0 || im.X+im.Width > 80 || im.Y+im.Height > 24 {
			t.Fatal("image outside terminal")
		}
	}
	cat, sky := m.targets[0], m.targets[1]
	if cat.ID != petID || sky.ID != skyID || !cat.Contains(36, 12) || !sky.Contains(67, 3) {
		t.Fatal("wrong artwork targets")
	}
	m.Handle(tea.MouseClickMsg{Button: tea.MouseLeft, X: cat.X + cat.W/2, Y: cat.Y + cat.H/2})
	if m.scene.Pet != 1 {
		t.Fatal("missed the cat")
	}
	m.Handle(Tick{owner: m})
	if !m.halfStep || m.scene.Pet != 1 {
		t.Fatal("pet should have an intermediate frame")
	}
	m.Handle(tea.BlurMsg{})
	if _, cmd := m.Handle(Tick{owner: m}); cmd != nil || m.pending {
		t.Fatal("background render loop")
	}
	m.Handle(tea.FocusMsg{})
	m.Handle(tea.MouseClickMsg{Button: tea.MouseLeft, X: sky.X + sky.W/2, Y: sky.Y + sky.H/2})
	if m.scene.Light {
		t.Fatal("sun did not switch sky")
	}
	m.Handle(tea.ImageSupportMsg{})
	if m.animation.Active() || !strings.Contains(m.View().Content, "▀") || len(m.View().Images) > 0 {
		t.Fatal("stale graphic on downgrade")
	}
	m.Handle(reply)
	m.Handle(tea.WindowSizeMsg{Width: 39, Height: 15})
	if m.animation.Active() || len(m.View().Images) > 0 {
		t.Fatal("stale graphic after resize")
	}
}

func TestAboutRemoteSendsOnlyDreamTilesAtRest(t *testing.T) {
	m := New(i18n.New(i18n.English), prefs.ThemeDark, colorprofile.TrueColor, false)
	m.Handle(tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/1"})
	m.Handle(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Handle(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21})
	before := m.View()
	m.Handle(Tick{m})
	now := m.View()
	if m.scene.Frame != 2 || len(before.Images) == 0 || len(before.Images) != len(now.Images) {
		t.Fatal("remote cadence or layout changed")
	}
	changed := 0
	for i, img := range now.Images {
		if img.Image != before.Images[i].Image {
			changed += img.Width * img.Height
		}
	}
	if changed == 0 || changed > 80*18/5 {
		t.Fatalf("changed %d cells for the floating glyphs", changed)
	}
	m.Handle(tea.KeyPressMsg{Code: 'z', Text: "z"})
	if m.scene.Pet != 1 {
		t.Fatal("remote interaction ignored")
	}
	for range 8 {
		m.Handle(Tick{m})
	}
	if m.scene.Pet != 0 || m.halfStep || !m.slowIdle() {
		t.Fatal("did not resume quiet animation after gesture")
	}
}

func TestAboutLargeCanvasKeepsHitRegionsAndPixelsAligned(t *testing.T) {
	m := New(i18n.New(i18n.Chinese), prefs.ThemeDark, colorprofile.TrueColor, false)
	m.Handle(tea.EnvMsg{"TERM=xterm-kitty"})
	m.Handle(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 16, CellHeight: 32})
	m.Handle(tea.WindowSizeMsg{Width: 178, Height: 60})
	if !m.animation.Active() || !m.slowIdle() || m.animation.Origin.X <= 0 || m.animation.Origin.Y <= 0 {
		t.Fatal("did not fit a large image")
	}
	origin := m.animation.Origin
	v := m.View()
	if v.Images[0].X != origin.X || v.Images[0].Y != origin.Y || v.Images[0].Clip.Min != origin {
		t.Fatal("image offset differs from its clip")
	}
	cat := m.targets[0]
	m.Handle(tea.MouseClickMsg{Button: tea.MouseLeft, X: cat.X + cat.W/2, Y: cat.Y + cat.H/2})
	if m.scene.Pet != 1 || m.slowIdle() {
		t.Fatal("missed centered mascot")
	}
	m.Handle(tea.WindowSizeMsg{Width: 80, Height: 24})
	if m.animation.Origin.X != 0 || m.animation.Origin.Y != 0 || !m.animation.Active() {
		t.Fatal("offset survived resize")
	}
}

func TestAboutReleaseNotesSuspendFramesUntilVisible(t *testing.T) {
	m := New(i18n.New(i18n.English), prefs.ThemeDark, colorprofile.TrueColor, false)
	m.Handle(tea.EnvMsg{"TERM=xterm-kitty"})
	m.Handle(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 21})
	m.Handle(tea.WindowSizeMsg{Width: 80, Height: 24})
	frame := m.scene.Frame
	for _, blur := range []bool{true, false} {
		if !m.pending || !m.animation.Active() {
			t.Fatal("expected visible artwork")
		}
		if m.SetReleaseNotes(true, "") != nil || !m.animation.Active() || strings.Contains(m.View().Content, "▀") {
			t.Fatal("did not freeze the backdrop")
		}
		if _, cmd := m.Handle(Tick{m}); cmd != nil || m.pending || m.scene.Frame != frame {
			t.Fatal("advanced covered animation")
		}
		if _, cmd := m.Handle(tea.WindowSizeMsg{Width: 96, Height: 29}); cmd != nil || !m.animation.Active() || m.pending || m.scene.Frame != frame {
			t.Fatal("resize should recompose the frozen illustration without advancing it")
		}
		if blur {
			m.Handle(tea.BlurMsg{})
		}
		cmd := m.SetReleaseNotes(false, "done")
		if blur {
			if cmd != nil || m.pending {
				t.Fatal("resumed while blurred")
			}
			_, cmd = m.Handle(tea.FocusMsg{})
		}
		if cmd == nil || !m.animation.Active() || !m.pending || !strings.Contains(m.screen, "done") {
			t.Fatal("did not resume exactly once")
		}
		if _, cmd := m.Handle(tea.FocusMsg{}); cmd != nil {
			t.Fatal("started a second animation timer")
		}
	}
	m.Handle(tea.EnvMsg{"TERM=screen-256color", "TMUX=test"})
	if m.animation.Active() || len(m.View().Images) != 0 {
		t.Fatal("new text-only environment kept stale tiles")
	}
}
