package sleepcat

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
)

// Artwork is drawn in local coordinates. The cat, trees and lettering each
// use a uniform scale, even with wide fonts or unusually tall line spacing.
type brush struct {
	dst         *image.RGBA
	raster      *vector.Rasterizer
	x, y, scale float64
}

func paint(dst *image.RGBA) brush {
	return brush{dst: dst, raster: &vector.Rasterizer{}, scale: 1}
}

func (b brush) at(x, y, scale float64) brush {
	b.x += x * b.scale
	b.y += y * b.scale
	b.scale *= scale
	return b
}

type wash struct {
	top, bottom color.RGBA
}

func rgb(v uint32) color.RGBA {
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}

func solid(v uint32) wash              { return gradient(v, v) }
func gradient(top, bottom uint32) wash { return wash{rgb(top), rgb(bottom)} }

func blend(a, b color.RGBA, t float64) color.RGBA {
	t = max(0, min(1, t))
	f := func(x, y uint8) uint8 { return uint8((1-t)*float64(x) + t*float64(y) + .5) }
	return color.RGBA{R: f(a.R, b.R), G: f(a.G, b.G), B: f(a.B, b.B), A: 255}
}

func (w wash) daylight(day wash, t float64) wash {
	return wash{blend(w.top, day.top, t), blend(w.bottom, day.bottom, t)}
}

func (b brush) bounds(p []float64, pad float64) image.Rectangle {
	x0, y0, x1, y1 := p[0], p[1], p[0], p[1]
	for i := 2; i < len(p); i += 2 {
		x0, y0 = min(x0, p[i]), min(y0, p[i+1])
		x1, y1 = max(x1, p[i]), max(y1, p[i+1])
	}
	return image.Rect(int(math.Floor(b.x+x0*b.scale-pad)), int(math.Floor(b.y+y0*b.scale-pad)),
		int(math.Ceil(b.x+x1*b.scale+pad)), int(math.Ceil(b.y+y1*b.scale+pad))).Intersect(b.dst.Rect)
}

// Only rasterize the bounding box of each path. A paw or a star shouldn't
// need a screen-sized mask. The rasterizer reuses its scratch buffer.
func (b brush) fill(ink wash, cubic bool, p []float64) {
	r := b.bounds(p, 0)
	if r.Empty() {
		return
	}
	z := b.raster
	z.Reset(r.Dx(), r.Dy())
	x := func(i int) float32 { return float32(b.x + p[i]*b.scale - float64(r.Min.X)) }
	y := func(i int) float32 { return float32(b.y + p[i]*b.scale - float64(r.Min.Y)) }
	z.MoveTo(x(0), y(1))
	if cubic {
		for i := 2; i < len(p); i += 6 {
			z.CubeTo(x(i), y(i+1), x(i+2), y(i+3), x(i+4), y(i+5))
		}
	} else {
		for i := 2; i < len(p); i += 2 {
			z.LineTo(x(i), y(i+1))
		}
	}
	z.ClosePath()
	if ink.top == ink.bottom {
		z.Draw(b.dst, r, image.NewUniform(ink.top), image.Point{})
		return
	}
	mask := image.NewAlpha(r)
	z.DrawOp = draw.Src
	z.Draw(mask, r, image.Opaque, image.Point{})
	for py := r.Min.Y; py < r.Max.Y; py++ {
		c := blend(ink.top, ink.bottom, float64(py-r.Min.Y)/float64(max(1, r.Dy()-1)))
		row := image.Rect(r.Min.X, py, r.Max.X, py+1)
		draw.DrawMask(b.dst, row, image.NewUniform(c), image.Point{}, mask, row.Min, draw.Over)
	}
}

// A curve starts with a point followed by groups of two handles and an endpoint.
func (b brush) curve(ink wash, p ...float64)   { b.fill(ink, true, p) }
func (b brush) polygon(ink wash, p ...float64) { b.fill(ink, false, p) }

func (b brush) oval(ink wash, x, y, rx, ry float64) {
	const k = .55228475
	u, v := rx*k, ry*k
	b.curve(ink, x+rx, y,
		x+rx, y+v, x+u, y+ry, x, y+ry,
		x-u, y+ry, x-rx, y+v, x-rx, y,
		x-rx, y-v, x-u, y-ry, x, y-ry,
		x+u, y-ry, x+rx, y-v, x+rx, y)
}

func (b brush) line(ink wash, width float64, p ...float64) {
	radius := max(.45, width*b.scale/2)
	r := b.bounds(p, radius)
	if r.Empty() {
		return
	}
	mask := image.NewAlpha(r)
	for i := 2; i < len(p); i += 2 {
		graphics.Stroke(mask, b.x+p[i-2]*b.scale, b.y+p[i-1]*b.scale, b.x+p[i]*b.scale, b.y+p[i+1]*b.scale, radius)
	}
	draw.DrawMask(b.dst, r, image.NewUniform(ink.top), image.Point{}, mask, r.Min, draw.Over)
}

func (b brush) arc(ink wash, width, x, y, cx, cy, ex, ey float64) {
	var p [34]float64
	for i := 0; i <= 16; i++ {
		t := float64(i) / 16
		p[2*i] = (1-t)*(1-t)*x + 2*t*(1-t)*cx + t*t*ex
		p[2*i+1] = (1-t)*(1-t)*y + 2*t*(1-t)*cy + t*t*ey
	}
	b.line(ink, width, p[:]...)
}
