package widget

import (
	"image"
	"image/color"
	"math"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

// A panel paints just its perimeter. No raster covers the contents, even
// when the panel is taller than the viewport or wider than one Kitty tile.
type PanelImage struct {
	area              image.Rectangle
	size              image.Point
	radius, thickness float64
	inset             image.Point
	divider           float64
	outer             [4]color.RGBA64
	surface, edge     color.RGBA64
	rail              color.RGBA64
	railEnd           int
}

func NewPanelImage(size, cell image.Point, surface, outer, edge string, profile colorprofile.Profile, light bool) PanelImage {
	bg := func(token string) color.RGBA64 {
		return rgba64(theme.BackgroundForProfile(lipgloss.Color(token), profile, light))
	}
	p := PanelImage{size: image.Pt(size.X*cell.X, size.Y*cell.Y),
		surface: bg(surface), radius: float64(min(cell.X, cell.Y)) * .95}
	p.radius = min(p.radius, float64(p.size.Y)/2)
	c := bg(outer)
	p.outer = [4]color.RGBA64{c, c, c, c}
	if edge != "" {
		p.edge = rgba64(theme.ForegroundForProfile(lipgloss.Color(edge), profile, light))
		p.thickness = max(1, math.Round(float64(cell.Y)*.085))
	}
	return p
}

func rgba64(c color.Color) color.RGBA64 {
	return color.RGBA64Model.Convert(c).(color.RGBA64)
}

// CornerColors takes resolved background colors in reading order.
func (p PanelImage) CornerColors(colors [4]color.Color) PanelImage {
	for i, c := range colors {
		if c != nil {
			p.outer[i] = rgba64(c)
		}
	}
	return p
}

// WithRail paints a stripe inside the outline, following its rounded ends.
func (p PanelImage) WithRail(width int, ink color.Color) PanelImage {
	p.rail, p.railEnd = rgba64(ink), width
	return p
}

// Inset keeps a field's stroke in the existing border cells, with enough
// separation for adjacent editors and their labels.
func (p PanelImage) Inset(cell image.Point) PanelImage {
	p.inset = image.Pt(cell.X/3, cell.Y/3)
	p.radius *= .68
	return p
}

// BottomGap separates adjacent cards within their existing padding row.
func (p PanelImage) BottomGap(cell image.Point) PanelImage {
	p.size.Y -= max(1, cell.Y/7)
	return p
}

// Divider continues the rule between a menu's trigger and list through
// the two border cells, at the center of the original text row.
func (p PanelImage) Divider(row int, cell image.Point) PanelImage {
	if row > 0 {
		p.divider = (float64(row) + .5) * float64(cell.Y)
	}
	return p
}

func (p PanelImage) Piece(rect image.Rectangle) PanelImage {
	p.area = rect
	return p
}

func (p PanelImage) ColorModel() color.Model { return color.RGBA64Model }
func (p PanelImage) Bounds() image.Rectangle { return p.area }
func (p PanelImage) At(x, y int) color.Color { return p.RGBA64At(x, y) }

// CornerPixels records the images under the four corners in reading order.
// Offsets translate panel pixels to the original, possibly tiled source.
type CornerPixels [4]struct {
	Image  image.RGBA64Image
	Offset image.Point
}

type panelOverImage struct {
	PanelImage
	pixels CornerPixels
}

func (p PanelImage) Over(pixels CornerPixels) image.RGBA64Image {
	// Keep unrelated tiles out of a piece's cache key. The two sides of
	// a tooltip can sit on independently changing parts of the graph.
	for i, pt := range [...]image.Point{
		{}, {X: p.size.X - 1}, {Y: p.size.Y - 1}, p.size.Sub(image.Pt(1, 1)),
	} {
		if pixels[i].Image != nil && !pt.In(p.area) {
			pixels[i].Image, pixels[i].Offset = nil, image.Point{}
		}
	}
	if pixels == (CornerPixels{}) {
		return p
	}
	return panelOverImage{p, pixels}
}

func (p panelOverImage) At(x, y int) color.Color { return p.RGBA64At(x, y) }
func (p panelOverImage) RGBA64At(x, y int) color.RGBA64 {
	return p.pixel(x, y, &p.pixels)
}

func (p PanelImage) RGBA64At(x, y int) color.RGBA64 {
	return p.pixel(x, y, nil)
}

func (p PanelImage) pixel(x, y int, pixels *CornerPixels) color.RGBA64 {
	if !image.Pt(x, y).In(p.area) {
		return color.RGBA64{}
	}
	dx := float64(min(x, p.size.X-x-1)-p.inset.X) + .5
	dy := float64(min(y, p.size.Y-y-1)-p.inset.Y) + .5
	inward := min(dx, dy)
	if dx < p.radius && dy < p.radius {
		inward = p.radius - math.Hypot(p.radius-dx, p.radius-dy)
	}
	if p.divider > 0 {
		inward = min(inward, math.Abs(float64(y)+.5-p.divider)+p.thickness/2)
	}
	ink := p.surface
	if x < p.railEnd {
		ink = p.rail
	}
	if p.thickness > 0 {
		ink = interpolate(p.edge, p.surface, min(1, max(0, inward+.5-p.thickness)))
	}
	if inward >= .5 {
		return ink
	}
	corner := 0
	if x >= p.size.X/2 {
		corner++
	}
	if y >= p.size.Y/2 {
		corner += 2
	}
	bg := p.outer[corner]
	if pixels != nil && pixels[corner].Image != nil {
		tile := pixels[corner]
		c := tile.Image.RGBA64At(x+tile.Offset.X, y+tile.Offset.Y)
		// Transparent icon margins reveal the underlying terminal cell.
		if c.A != 0xffff {
			over := func(fg, background uint16) uint16 {
				return fg + uint16((uint32(background)*uint32(0xffff-c.A)+32767)/65535)
			}
			c = color.RGBA64{over(c.R, bg.R), over(c.G, bg.G), over(c.B, bg.B), over(c.A, bg.A)}
		}
		bg = c
	}
	return interpolate(bg, ink, max(0, inward+.5))
}

// NavigationCorner rounds the sidebar above or below the current page.
// The exposed background joins the selection to the body.
func NavigationCorner(cell image.Point, above, shared bool, profile colorprofile.Profile, light bool) PanelImage {
	panel := NewPanelImage(image.Pt(2, 2), cell, theme.SidebarBackground, theme.Background, "", profile, light)
	if shared {
		// On odd cell heights the upper block (▀) gets the extra pixel.
		// Use the shorter half for both radii to keep the curves symmetric.
		panel.inset.Y = cell.Y / 2
		if !above {
			panel.inset.Y = cell.Y - panel.inset.Y
		}
		panel.radius = min(panel.radius, float64(cell.Y/2))
	}
	y := 0
	if above {
		y = cell.Y // Bottom right of the preceding sidebar section.
	}
	return panel.Piece(image.Rect(cell.X, y, 2*cell.X, y+cell.Y))
}

type scrollbarImage struct {
	size                image.Point
	top, bottom, radius float64
	base, rail, thumb   color.RGBA64
}

// ScrollbarImage uses the real viewport offsets. Reserving a cell for the
// direction button must not change the last reachable position of the thumb.
func ScrollbarImage(size image.Point, top, visible, total int, surface string, hover bool, profile colorprofile.Profile, light bool) image.RGBA64Image {
	if total <= visible || visible <= 0 || size.X < 1 || size.Y < 1 {
		return nil
	}
	fg := func(token string) color.RGBA64 {
		return rgba64(theme.ForegroundForProfile(lipgloss.Color(token), profile, light))
	}
	bar := scrollbarImage{size: size, radius: max(1, float64(size.X)*.19), thumb: fg(theme.Muted), rail: fg(theme.Divider),
		base: rgba64(theme.BackgroundForProfile(lipgloss.Color(surface), profile, light))}
	if hover {
		bar.radius *= 1.35
		bar.thumb = fg(theme.Focus)
	}
	h := float64(size.Y)
	length := min(h, max(4*bar.radius, h*float64(visible)/float64(total)))
	bar.top = (h - length) * float64(max(0, min(top, total-visible))) / float64(total-visible)
	bar.bottom = bar.top + length
	return bar
}

func (s scrollbarImage) ColorModel() color.Model { return color.RGBA64Model }
func (s scrollbarImage) Bounds() image.Rectangle { return image.Rectangle{Max: s.size} }
func (s scrollbarImage) At(x, y int) color.Color { return s.RGBA64At(x, y) }
func (s scrollbarImage) RGBA64At(x, y int) color.RGBA64 {
	if !image.Pt(x, y).In(s.Bounds()) {
		return color.RGBA64{}
	}
	dx := math.Abs(float64(x) + .5 - float64(s.size.X)/2)
	py := float64(y) + .5
	dy := max(0, s.top+s.radius-py, py-(s.bottom-s.radius))
	base := interpolate(s.base, s.rail, min(1, max(0, float64(s.size.X)*.08+.5-dx)))
	return interpolate(base, s.thumb, min(1, max(0, s.radius+.5-math.Hypot(dx, dy))))
}
