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

// Only the two padding cells are images. Labels, focus markers, shortcut
// underlines and wide characters are still drawn by the terminal itself.
func AppendButtonCorners(dst []tea.Image, x, y, width int, cell image.Point, surface, fill color.Color) []tea.Image {
	return ButtonFace{X: x, Y: y, Width: width, Left: surface, Right: surface, Fill: fill}.appendCorners(dst, cell)
}

func (f ButtonFace) AppendImages(dst []tea.Image, cell image.Point, profile colorprofile.Profile, light bool) []tea.Image {
	if f.Left != nil {
		f.Left = theme.BackgroundForProfile(f.Left, profile, light)
	}
	if f.Right != nil {
		f.Right = theme.BackgroundForProfile(f.Right, profile, light)
	}
	if f.arrow != nil {
		f.arrow = theme.ForegroundForProfile(f.arrow, profile, light)
	}
	f.Fill = theme.BackgroundForProfile(f.Fill, profile, light)
	if f.Padding != nil && cell.X >= 2 && cell.Y >= 2 {
		return f.appendSegment(dst, cell, profile, light)
	}
	return f.appendCorners(dst, cell)
}

func (f ButtonFace) appendCorners(dst []tea.Image, cell image.Point) []tea.Image {
	if f.Width < 3 || cell.X < 2 || cell.Y < 2 {
		return dst
	}
	for i, surface := range [2]color.Color{f.Left, f.Right} {
		if surface == nil {
			continue
		}
		corner := buttonCorner{cell: cell, right: i == 1, capsule: f.Capsule,
			rounding: f.rounding,
			surface:  color.RGBA64Model.Convert(surface).(color.RGBA64),
			fill:     color.RGBA64Model.Convert(f.Fill).(color.RGBA64)}
		x, width := f.X+i*(f.Width-1), 1
		if i == 1 && f.arrow != nil {
			// A field reserves both a gap and the disclosure icon. Center
			// the chevron across these cells without crowding the corner.
			x, width = x-1, 2
			corner.cell.X *= 2
			corner.arrow = rgba64(f.arrow)
			corner.up = f.up
		}
		dst = append(dst, tea.Image{X: x, Y: f.Y, Width: width, Height: 1, Fit: tea.FitStretch, Image: corner})
	}
	return dst
}

type buttonCorner struct {
	cell               image.Point
	surface, fill      color.RGBA64
	right, capsule, up bool
	rounding           float64
	arrow              color.RGBA64
}

func (b buttonCorner) ColorModel() color.Model { return color.RGBA64Model }
func (b buttonCorner) Bounds() image.Rectangle { return image.Rectangle{Max: b.cell} }
func (b buttonCorner) At(x, y int) color.Color { return b.RGBA64At(x, y) }

func (b buttonCorner) RGBA64At(x, y int) color.RGBA64 {
	if !image.Pt(x, y).In(b.Bounds()) {
		return color.RGBA64{}
	}
	if b.arrow.A > 0 {
		// A symmetrical chevron belongs to the arrow cell even at odd
		// font widths. Its orientation follows the open/closed menu.
		w, h := float64(b.cell.X), float64(b.cell.Y)
		vx := math.Abs(float64(x) + .5 - w/2)
		vy := float64(y) + .5 - h/2
		if b.up {
			vy = -vy
		}
		const slope = .7
		size := min(w*.205, h*.21)
		dy := vy - size*slope/2
		u := min(size, max(0, (vx-slope*dy)/(1+slope*slope)))
		distance := math.Hypot(vx-u, dy+slope*u)
		coverage := min(1, max(0, max(.8, w*.05)+.5-distance))
		if coverage > 0 {
			return interpolate(b.fill, b.arrow, coverage)
		}
	}
	if b.right {
		x = b.cell.X - 1 - x
	}
	radius := min(float64(b.cell.X), (.32+.16*b.rounding)*float64(b.cell.Y))
	if b.capsule {
		w, h := float64(b.cell.X), float64(b.cell.Y)
		radius = h / 2
		edge := w - float64(x) - .5
		dy := float64(y) + .5 - radius
		return interpolate(b.surface, b.fill, graphics.EllipseCoverage(edge, dy, w, radius))
	}
	dx := radius - float64(x) - .5
	dy := radius - float64(min(y, b.cell.Y-y-1)) - .5
	if dx <= 0 || dy <= 0 {
		return b.fill
	}
	return interpolate(b.surface, b.fill, graphics.DiscCoverage(dx, dy, radius))
}

func interpolate(a, b color.RGBA64, f float64) color.RGBA64 {
	mix := func(u, v uint16) uint16 { return uint16((1-f)*float64(u) + f*float64(v) + .5) }
	return color.RGBA64{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: mix(a.A, b.A)}
}

// Comparable image values allow the renderer to reuse the same upload on
// unchanged frames. Progress is measured in pixels, independently of whether
// the font supports semicircles.
type progressImage struct {
	size                       image.Point
	surface, track, start, end color.RGBA64
	length, radius             float64
	segment                    int
}

func (m Meter) Image(cell image.Point, profile colorprofile.Profile, light bool) image.RGBA64Image {
	resolve := func(s string) color.RGBA64 {
		c := theme.ForegroundForProfile(lipgloss.Color(s), profile, light)
		return color.RGBA64Model.Convert(c).(color.RGBA64)
	}
	surface := theme.BackgroundForProfile(lipgloss.Color(m.Surface), profile, light)
	w, h := m.Width*cell.X, cell.Y
	p := progressImage{size: image.Pt(w, h), surface: color.RGBA64Model.Convert(surface).(color.RGBA64),
		start: resolve(m.FullColor), track: resolve(m.EmptyColor)}
	p.end = p.start
	if m.GradientEnd != "" {
		p.end = resolve(m.GradientEnd)
	}
	// A download has a more prominent track than a quota indicator.
	thickness := .24
	switch m.Style {
	case ProgressRounded, ProgressStrip:
		thickness = .48
	case ProgressSegmented:
		p.segment = cell.X
	case progressUnderline:
		thickness = .14
	}
	p.radius = min(float64(w), float64(h), max(1, math.Round(thickness*float64(h)))) / 2
	if m.tab.right > m.tab.left {
		rail := resolve(theme.TabDivider)
		return slidingMark{p, (m.tab.left - float64(m.X)) * float64(cell.X), (m.tab.right - float64(m.X)) * float64(cell.X), rail}
	}
	p.length = m.Fraction * float64(w)
	if m.Fraction > 0 && m.Fraction < 1 && w >= 2 {
		p.length = min(float64(w-1), max(1, p.length))
	}
	if m.Style == ProgressStrip || m.Style == ProgressRounded {
		return transferImage{p}
	}
	return p
}

// Only a moving download marker benefits from separate uploads. Keep
// quotas and tab underlines as single placements.
type transferImage struct{ progressImage }

// ForColumns leaves the global gradient and end caps intact. Away from
// the moving tip a strip is identical to either a full or an empty track.
func (p transferImage) ForColumns(left, right int) image.RGBA64Image {
	switch {
	case p.length <= float64(left):
		p.length = 0
	case p.length >= float64(right)+p.radius:
		p.length = float64(p.size.X)
	}
	return p.progressImage
}

func (p progressImage) ColorModel() color.Model { return color.RGBA64Model }
func (p progressImage) Bounds() image.Rectangle { return image.Rectangle{Max: p.size} }
func (p progressImage) At(x, y int) color.Color { return p.RGBA64At(x, y) }

func (p progressImage) RGBA64At(x, y int) color.RGBA64 {
	if !image.Pt(x, y).In(p.Bounds()) {
		return color.RGBA64{}
	}
	px, dy := float64(x)+.5, float64(y)+.5-float64(p.size.Y)/2
	if math.Abs(dy) >= p.radius+.5 {
		return p.surface
	}
	if p.segment > 1 && (x+1)%p.segment == 0 {
		return p.surface
	}
	width := float64(p.size.X)
	edge := max(0, p.radius-min(px, width-px))
	coverage := graphics.DiscCoverage(edge, dy, p.radius)
	fill := p.start
	if p.start != p.end {
		fill = interpolate(p.start, p.end, px/width)
	}
	amount := min(1, max(0, p.length-float64(x)))
	// Start and end on the track silhouette. The moving end rounds off
	// progressively, without making a just-started transfer look complete.
	r := min(p.radius, p.length/2, width-p.length)
	if r > 0 && px > p.length-r && math.Abs(dy) > p.radius-r {
		dx := px - (p.length - r)
		amount = graphics.DiscCoverage(dx, math.Abs(dy)-(p.radius-r), r)
	}
	return interpolate(p.surface, interpolate(p.track, fill, amount), coverage)
}
