package graphics

import (
	"image"
	"math"
)

// Pen draws monochrome vector paths on a square mask. Coordinates are in a
// 24×24 view box, independent of cell aspect ratio, palette and transport.
type Pen struct {
	mask          *image.Alpha
	scale, radius float64
}

// DrawMask returns an immutable alpha mask. Strokes have round caps and
// joins, with a one-pixel minimum weight at small terminal font sizes.
func DrawMask(size int, weight float64, draw func(*Pen)) *image.Alpha {
	scale := float64(size) / 24
	p := &Pen{image.NewAlpha(image.Rect(0, 0, size, size)), scale, max(.5, weight*scale/2)}
	draw(p)
	return p.mask
}

func (p *Pen) Line(x, y float64, points ...float64) {
	for i := 0; i+1 < len(points); i += 2 {
		nx, ny := points[i], points[i+1]
		Stroke(p.mask, x*p.scale, y*p.scale, nx*p.scale, ny*p.scale, p.radius)
		x, y = nx, ny
	}
}

func (p *Pen) Dot(x, y, radius float64) {
	Stroke(p.mask, x*p.scale, y*p.scale, x*p.scale, y*p.scale, radius*p.scale)
}

// Arc angles run clockwise in degrees from the right edge. Keep the
// deviation of a chord below a fraction of a pixel at HiDPI sizes.
func (p *Pen) Arc(x, y, rx, ry, start, end float64) {
	a, delta := start*math.Pi/180, (end-start)*math.Pi/180
	steps := max(1, int(math.Ceil(math.Abs(delta)*math.Sqrt(max(rx, ry)*p.scale*2))))
	for i := range steps {
		b := (start * math.Pi / 180) + delta*float64(i+1)/float64(steps)
		p.Line(x+rx*math.Cos(a), y+ry*math.Sin(a), x+rx*math.Cos(b), y+ry*math.Sin(b))
		a = b
	}
}

func (p *Pen) Ring(x, y, r float64) {
	p.Arc(x, y, r, r, 0, 360)
}

// Box traces a rounded rectangle. A filled box shares its outer edge with
// the corresponding outline, so selecting an icon never changes its size.
func (p *Pen) Box(x, y, w, h, r float64, fill bool) {
	cx, cy := (x+w/2)*p.scale, (y+h/2)*p.scale
	r *= p.scale
	hw, hh := w*p.scale/2-r, h*p.scale/2-r
	for row := range p.mask.Rect.Dy() {
		dy := math.Abs(float64(row)+.5-cy) - hh
		for col := range p.mask.Rect.Dx() {
			dx := math.Abs(float64(col)+.5-cx) - hw
			d := math.Hypot(max(0, dx), max(0, dy)) + min(max(dx, dy), 0) - r
			if !fill {
				d = math.Abs(d)
			}
			i := p.mask.PixOffset(col, row)
			p.mask.Pix[i] = max(p.mask.Pix[i], uint8(255*max(0, min(1, p.radius+.5-d))+.5))
		}
	}
}
