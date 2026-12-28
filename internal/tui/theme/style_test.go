package theme

import (
	"image/color"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

func TestRenderMatchesLipGlossColorSpans(t *testing.T) {
	colors := []string{Foreground, Panel, "#0f0", "212", "", "#gggggg"}
	for _, fg := range colors {
		for _, bg := range colors {
			style := lipgloss.NewStyle().Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg))
			open, _, _ := strings.Cut(style.Render("x"), "x")
			for _, text := range []string{
				"", "  ", " 节点 e\u0301 🇨🇳 ", "▄▀", "a\tb", "a\r\n字",
				"\x1b[1mA\x1b[0m B\x1b[m字 ", "\x1b[31m红\x1b[m\x1b[0m",
			} {
				want := style.Render(RestoreAfterReset(text, open))
				if got := Render(text, fg, bg, false); got != want {
					t.Errorf("%q on %q, %q: got %q, want %q", fg, bg, text, got, want)
				}
			}
		}
	}
}

func TestCanvasKeepsNestedStylesOnAlignedRows(t *testing.T) {
	for _, bg := range []string{Background, BackdropBackground} {
		for _, screen := range []string{"", " ", "A 字\n🙂e\u0301 ", "\t\r\n",
			Render("内容", Foreground, Panel, false) + " \n\x1b[1mhi\x1b[0m!  ",
			"\x1b[48;5;27m文\x1b[m\n  ",
		} {
			if got, want := Canvas(screen, bg), Render(screen, Foreground, bg, false); got != want {
				t.Errorf("canvas %q: got %q, want %q", screen, got, want)
			}
		}
	}
}

func TestRowHoverIsDarkerThanCardAndCanvas(t *testing.T) {
	for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
		for _, light := range []bool{false, true} {
			palette := framePalette{profile: profile, light: light}
			gray := func(token string) uint8 {
				bg := palette.color(lipgloss.Color(token), 48)
				return color.GrayModel.Convert(bg).(color.Gray).Y
			}
			hover, card, canvas := gray(SettingsRowHover), gray(Panel), gray(Background)
			if hover >= card || card >= canvas {
				t.Errorf("%s light=%t: want hover < card < canvas, got %d, %d, %d", profile, light, hover, card, canvas)
			}
			// Hovering a label leaves the controls in their resting colors.
			offRail, _ := SwitchColors(false, 0)
			hoverRail, _ := SwitchHoverColors(false, false)
			for _, control := range []string{
				Raised, SelectSurface(SettingsRowHover, true, false),
				offRail, hoverRail, ButtonSelectedBackground, ButtonSecondaryBackground,
			} {
				if hover == gray(control) {
					t.Errorf("%s light=%t: control %s blends into the row", profile, light, control)
				}
			}
		}
	}
}

func TestHoverColorsRemainDistinct(t *testing.T) {
	for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
		for _, light := range []bool{false, true} {
			palette := framePalette{profile: profile, light: light}
			bg := func(token string) color.Color { return palette.color(lipgloss.Color(token), 48) }
			if bg(ButtonPrimaryHoverBackground) == bg(PrimaryButtonBackground) {
				t.Errorf("%s light=%v: primary button loses hover feedback", profile, light)
			}
			fg := func(token string) color.Color { return palette.color(lipgloss.Color(token), 38) }
			for _, pair := range [][2]string{
				{Muted, Accent}, {Muted, Error}, {Muted, Success}, {Accent, ButtonAccentHoverForeground},
				{NoticeText, NoticeIconHover}, {NoticeErrorText, NoticeIconHover}, {NoticeText, NoticeCancelHover},
			} {
				if fg(pair[0]) == fg(pair[1]) {
					t.Errorf("%s light=%v: indistinguishable icon colors %v", profile, light, pair)
				}
			}
		}
	}
}

func TestRenderKeepsEnclosingSurface(t *testing.T) {
	style := lipgloss.NewStyle().Foreground(lipgloss.Color(Foreground)).Background(lipgloss.Color(Panel))
	open, _, _ := strings.Cut(style.Render("x"), "x")
	for _, s := range []string{"", "    ", " 节点 A\n香港 ", "\x1b[1mA\x1b[22m B"} {
		if got, want := Render(s, Foreground, Panel, false), style.Render(s); got != want {
			t.Errorf("plain or partial reset: got %q, want %q", got, want)
		}
	}
	const nested = "\x1b[31m红\x1b[0m\x1b[m 中文\n\x1b[1mA\x1b[m  "
	restored := "\x1b[31m红\x1b[0m" + open + "\x1b[m" + open + " 中文\n\x1b[1mA\x1b[m" + open + "  "
	if got, want := Render(nested, Foreground, Panel, false), style.Render(restored); got != want {
		t.Errorf("nested: got %q, want %q", got, want)
	}
	if got, want := Render(nested, Foreground, Panel, true), Backdrop(ansi.Strip(nested)); got != want {
		t.Errorf("dimmed: got %q, want %q", got, want)
	}
}
