package theme

import (
	"image"
	"image/color"

	"github.com/charmbracelet/colorprofile"
)

type backdropTint struct {
	veil    color.RGBA
	palette framePalette
}

func newBackdropTint(profile colorprofile.Profile, light bool) backdropTint {
	veil := color.RGBA{8, 15, 26, 255}
	if light {
		veil = color.RGBA{157, 177, 197, 255}
	} else if profile == colorprofile.ANSI256 {
		// Keep the primary action above the first blue step in the xterm cube.
		veil = color.RGBA{18, 25, 36, 255}
	}
	return backdropTint{veil, framePalette{profile, light}}
}

// mix is shared by the terminal's opaque cell colors and image fills.
func (t backdropTint) mix(c color.RGBA) color.RGBA {
	blend := func(ink, cover uint8) uint8 {
		return uint8((45*int(ink) + 55*int(cover) + 50) / 100)
	}
	r, g, b := blend(c.R, t.veil.R), blend(c.G, t.veil.G), blend(c.B, t.veil.B)
	if t.palette.profile == colorprofile.ANSI256 && max(r, g, b)-min(r, g, b) < 32 {
		// Near-neutral fills can otherwise jump to saturated cyan or blue.
		v := uint8((int(r) + int(g) + int(b)) / 3)
		r, g, b = v, v, v
	}
	return color.RGBA{r, g, b, 255}
}

// ShadeImage accepts an image already drawn in the active theme's RGB
// colors. Keeping the source and tint comparable lets Bubble Tea recognize
// a stable picture as the dialog moves or the visible regions change.
func ShadeImage(src image.Image, profile colorprofile.Profile, light bool) image.RGBA64Image {
	rgba, ok := src.(image.RGBA64Image)
	if !ok {
		rgba = rgba64Source{src}
	}
	return backdropImage{rgba, newBackdropTint(profile, light)}
}

type rgba64Source struct{ image.Image }

func (s rgba64Source) RGBA64At(x, y int) color.RGBA64 {
	return color.RGBA64Model.Convert(s.At(x, y)).(color.RGBA64)
}

type backdropImage struct {
	image.RGBA64Image
	tint backdropTint
}

func (b backdropImage) ColorModel() color.Model { return color.RGBA64Model }
func (b backdropImage) At(x, y int) color.Color { return b.RGBA64At(x, y) }

func (b backdropImage) RGBA64At(x, y int) color.RGBA64 {
	p := b.RGBA64Image.RGBA64At(x, y)
	if p.A == 0 {
		return color.RGBA64{}
	}
	if p.A != 0xffff {
		// The edge already carries coverage. Premultiply the veil by that
		// same coverage without rounding the original alpha to 8 bits.
		blend := func(ink uint16, cover uint8) uint16 {
			return uint16((45*uint32(ink)*255 + 55*uint32(cover)*uint32(p.A) + 12750) / 25500)
		}
		v := b.tint.veil
		return color.RGBA64{blend(p.R, v.R), blend(p.G, v.G), blend(p.B, v.B), p.A}
	}
	c := b.tint.mix(color.RGBA{uint8(p.R >> 8), uint8(p.G >> 8), uint8(p.B >> 8), 255})
	if b.tint.palette.profile == colorprofile.ANSI256 {
		c = rgba(b.tint.palette.color(c, 48))
	}
	return color.RGBA64{uint16(c.R) * 257, uint16(c.G) * 257, uint16(c.B) * 257, p.A}
}
