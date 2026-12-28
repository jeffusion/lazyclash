package widget

import (
	"image"
	"image/color"
	"math"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

type segmentPadding struct {
	surface, rail string
	first, last   bool
	cols          int
}

// Only paint the two margins and the blank cells beside the native label.
// Every piece uses the same origin so the two curves meet across rows.
type segmentImage struct {
	area                image.Rectangle
	size                image.Point
	surface, rail, fill color.RGBA64
	first, last         bool
	rx, ry, inset       float64
}

func (f ButtonFace) appendSegment(dst []tea.Image, cell image.Point, profile colorprofile.Profile, light bool) []tea.Image {
	w, h := f.Width*cell.X, cell.Y
	p := f.Padding
	bg := func(c string) color.RGBA64 {
		return rgba64(theme.BackgroundForProfile(lipgloss.Color(c), profile, light))
	}
	// Aim for a 3.2:1 segment and use at most half a row on each side.
	// Keep the inner capsule at least as high as the native text cell.
	half := float64(h) / 2
	target := float64(min(f.Width, comfortableSegmentWidth)*cell.X) * 5 / 32
	margin := min(half, max(1, math.Round(half/7), math.Round(target-half)))
	ry := half + margin
	rx := min(float64(p.cols*cell.X), ry)
	inset := min(margin, rx/2, max(1, math.Round(ry/8)))
	s := segmentImage{size: image.Pt(w, h), surface: bg(p.surface), rail: bg(p.rail), fill: rgba64(f.Fill),
		first: p.first, last: p.last, inset: inset, rx: rx, ry: ry}
	add := func(x, y, width int) {
		s.area = image.Rect(x*cell.X, y*h, (x+width)*cell.X, (y+1)*h)
		dst = append(dst, tea.Image{Image: s, X: f.X + x, Y: f.Y + y - 1, Width: width, Height: 1, Fit: tea.FitStretch})
	}
	cols := int(math.Ceil(rx / float64(cell.X)))
	add(0, 0, f.Width)
	if f.Left != nil {
		add(0, 1, cols)
	}
	if f.Right != nil {
		add(f.Width-cols, 1, cols)
	}
	add(0, 2, f.Width)
	return dst
}

func (s segmentImage) ColorModel() color.Model { return color.RGBA64Model }
func (s segmentImage) Bounds() image.Rectangle { return s.area }
func (s segmentImage) At(x, y int) color.Color { return s.RGBA64At(x, y) }

func (s segmentImage) RGBA64At(x, y int) color.RGBA64 {
	if !image.Pt(x, y).In(s.area) {
		return color.RGBA64{}
	}
	dy := math.Abs(float64(y) + .5 - 1.5*float64(s.size.Y))
	if dy >= s.ry+.5 {
		return s.surface
	}
	outer := s.first
	if x >= s.size.X/2 {
		x, outer = s.size.X-x-1, s.last
	}
	dx := s.rx - float64(x) - .5
	coverage := func(inset float64, rounded bool) float64 {
		if rounded && dx > 0 {
			return graphics.EllipseCoverage(dx, dy, s.rx-inset, s.ry-inset)
		}
		return min(1, max(0, s.ry-inset+.5-dy))
	}
	// Only the ends of the whole track touch the parent. A selection or
	// hover sits inside that continuous track, even at the very first end.
	base := interpolate(s.surface, s.rail, coverage(0, outer))
	if s.fill == s.rail {
		return base
	}
	return interpolate(base, s.fill, coverage(s.inset, true))
}
