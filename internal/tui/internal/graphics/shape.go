// Package graphics draws antialiased shapes in pixel coordinates. The origin
// is the upper left corner of the canvas, with the first pixel centered at .5.
package graphics

import (
	"image"
	"math"
)

// DiscCoverage integrates horizontal chords through one pixel. Fractional
// centers redistribute coverage without changing the area of a moving disc.
func DiscCoverage(dx, dy, radius float64) float64 {
	return EllipseCoverage(dx, dy, radius, radius)
}

// EllipseCoverage handles the non-square cells at the end of a rail.
func EllipseCoverage(dx, dy, rx, ry float64) float64 {
	const samples = 4
	var area float64
	for i := range samples {
		y := dy + (float64(i)+.5)/samples - .5
		if r2 := ry*ry - y*y; r2 > 0 {
			span := rx * math.Sqrt(r2) / ry
			area += min(1, 2*span, max(0, span+.5-math.Abs(dx)))
		}
	}
	return area / samples
}

// Stroke adds a round-ended line segment to an opacity mask. Use the maximum
// coverage at a join so that overlapping endpoints don't darken the curve.
func Stroke(mask *image.Alpha, x0, y0, x1, y1, radius float64) {
	box := image.Rect(
		int(math.Floor(min(x0, x1)-radius)), int(math.Floor(min(y0, y1)-radius)),
		int(math.Ceil(max(x0, x1)+radius)), int(math.Ceil(max(y0, y1)+radius)),
	).Intersect(mask.Rect)
	dx, dy := x1-x0, y1-y0
	length2 := dx*dx + dy*dy
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			px, py := float64(x)+.5-x0, float64(y)+.5-y0
			var coverage float64
			if length2 == 0 {
				coverage = DiscCoverage(px, py, radius)
			} else {
				t := max(0, min(1, (px*dx+py*dy)/length2))
				ex, ey := px-t*dx, py-t*dy
				coverage = max(0, min(1, radius+.5-math.Sqrt(ex*ex+ey*ey)))
			}
			i := mask.PixOffset(x, y)
			mask.Pix[i] = max(mask.Pix[i], uint8(coverage*255+.5))
		}
	}
}

const maxPixels = 2 << 20

// PixelSize caps the buffer for a chart or illustration at 8 MiB of RGBA.
// Check dimensions before multiplying values supplied by the terminal.
func PixelSize(size, cell image.Point) image.Point {
	if size.X < 1 || size.Y < 1 || cell.X < 1 || cell.Y < 1 ||
		size.X > maxPixels/cell.X || size.Y > maxPixels/cell.Y/(size.X*cell.X) {
		return image.Point{}
	}
	return image.Pt(size.X*cell.X, size.Y*cell.Y)
}

// Fit returns a centered canvas size in whole cells. Keep native resolution
// and the window aspect ratio even when a HiDPI window exceeds the budget.
func Fit(size, cell image.Point) image.Point {
	if size.X <= 0 || size.Y <= 0 || cell.X <= 0 || cell.Y <= 0 {
		return image.Point{}
	}
	if PixelSize(size, cell).X > 0 {
		return size
	}
	scale := math.Sqrt(maxPixels / (float64(size.X) * float64(size.Y) * float64(cell.X) * float64(cell.Y)))
	return image.Pt(int(float64(size.X)*scale), int(float64(size.Y)*scale))
}
