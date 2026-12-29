package theme

import (
	"image"
	"image/color"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestBackdropImageMatchesAdjacentCells(t *testing.T) {
	for _, light := range []bool{false, true} {
		for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
			for _, token := range []string{Panel, SidebarBackground, Foreground, SettingsRowHover, ButtonSelectedBackground, PrimaryButtonForeground, InputBackground} {
				// Resolve actual terminal escapes, including Mist's different
				// foreground and background treatments of the same token.
				screen := uv.NewScreenBuffer(1, 1)
				text := ShadeBackdrop(Render("X", token, token, false), profile, light)
				uv.NewStyledString(Adapt(text, profile, light)).Draw(screen, screen.Bounds())
				style := screen.CellAt(0, 0).Style
				src := image.NewRGBA(image.Rect(4, 7, 6, 8))
				c := lipgloss.Color(token)
				src.Set(4, 7, ForegroundForProfile(c, colorprofile.TrueColor, light))
				src.Set(5, 7, BackgroundForProfile(c, colorprofile.TrueColor, light))
				shaded := ShadeImage(src, profile, light)
				if shaded.Bounds() != src.Bounds() || shaded != ShadeImage(src, profile, light) {
					t.Fatal("unstable image geometry or cache identity")
				}
				for i, want := range []color.Color{style.Fg, style.Bg} {
					if got := rgba(shaded.At(4+i, 7)); got != rgba(want) {
						t.Errorf("light=%t profile=%v token=%v role=%d: pixel %v, adjacent cell %v", light, profile, token, i, got, rgba(want))
					}
				}
			}
		}
	}
}

func TestBackdropImageKeepsAlphaAndSource(t *testing.T) {
	type plainImage struct{ image.Image }
	src := image.NewRGBA64(image.Rect(0, 0, 1, 1))
	for _, a := range []uint16{0, 1, 203, 32778, 65534, 65535} {
		original := color.RGBA64{a, a / 2, a / 3, a}
		src.SetRGBA64(0, 0, original)
		for _, source := range []image.Image{src, plainImage{src}} {
			got := ShadeImage(source, colorprofile.TrueColor, false).RGBA64At(0, 0)
			if got.A != a || max(got.R, got.G, got.B) > a || a > 255 && got.R >= a {
				t.Fatalf("invalid premultiplied pixel %v for %v", got, original)
			}
			if src.RGBA64At(0, 0) != original {
				t.Fatal("mutated a reusable source")
			}
		}
	}
}
