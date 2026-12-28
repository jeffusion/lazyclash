package widget

import (
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
)

// Transition interpolates only the artwork. The new frame already owns its
// text, focus, selection and mouse targets. Clone a slice only if it moves.
func (p Painted) Transition(from Painted, t float64, pointer, light bool) (Painted, bool) {
	if t >= 1 {
		return p, false
	}
	if !pointer {
		return p.slideTab(from, t)
	}
	icons, corners := false, false
	for i, f := range p.Icons {
		if i >= len(from.Icons) {
			break
		}
		a := from.Icons[i]
		if a.mask != f.mask || a.X != f.X || a.Y != f.Y || a.Width != f.Width || a == f {
			continue
		}
		if !icons {
			p.Icons, icons = slices.Clone(p.Icons), true
		}
		p.Icons[i].tint = interpolate(a.color(colorprofile.TrueColor, light), f.color(colorprofile.TrueColor, light), t)
	}
	for i, f := range p.Faces {
		if i >= len(from.Faces) {
			break
		}
		a := from.Faces[i]
		if a.rounding == f.rounding || a.X != f.X || a.Y != f.Y || a.Width != f.Width || a.Capsule || f.Capsule || a.arrow != nil || f.arrow != nil {
			continue
		}
		if !corners {
			p.Faces, corners = slices.Clone(p.Faces), true
		}
		p.Faces[i].rounding = a.rounding + (f.rounding-a.rounding)*t
	}
	return p, icons || corners
}

type tabMark struct {
	group, selected string
	offset, width   int
	left, right     float64 // Absolute cell coordinates during a slide.
}

func (p Painted) slideTab(from Painted, t float64) (Painted, bool) {
	for i, b := range p.Meters {
		if b.tab.group == "" {
			continue
		}
		for _, a := range from.Meters {
			if a.tab.group != b.tab.group || a.tab.selected == b.tab.selected || a.Surface != b.Surface ||
				a.Y != b.Y || a.tab.width != b.tab.width || a.X-a.tab.offset != b.X-b.tab.offset {
				continue
			}
			left, right := a.tab.left, a.tab.right
			if right <= left {
				left, right = float64(a.X), float64(a.X+a.Width)
			}
			b.tab.left = left + (float64(b.X)-left)*t
			b.tab.right = right + (float64(b.X+b.Width)-right)*t
			// Cover both the moving stroke and the fallback at its destination.
			// Leave the rest of the line alone, even on very wide tabs.
			x := min(b.X, int(math.Floor(b.tab.left)))
			b.tab.offset += x - b.X
			b.Width = max(b.X+b.Width, int(math.Ceil(b.tab.right))) - x
			b.X = x
			p.Meters = slices.Clone(p.Meters)
			p.Meters[i] = b
			return p, true
		}
	}
	return p, false
}

type slidingMark struct {
	progressImage
	left, right float64
	rail        color.RGBA64
}

func (s slidingMark) At(x, y int) color.Color { return s.RGBA64At(x, y) }

func (s slidingMark) RGBA64At(x, y int) color.RGBA64 {
	if !image.Pt(x, y).In(s.Bounds()) {
		return color.RGBA64{}
	}
	px := float64(x) + .5
	dy := float64(y) + .5 - float64(s.size.Y)/2
	track := min(1, max(0, max(.5, float64(s.size.Y)*.035)+.5-math.Abs(dy)))
	bg := interpolate(s.surface, s.rail, track)
	r := min(s.radius, (s.right-s.left)/2)
	dx := max(0, r-min(px-s.left, s.right-px))
	return interpolate(bg, s.start, graphics.DiscCoverage(dx, dy, r))
}
