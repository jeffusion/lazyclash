package terminal

import (
	"bytes"
	"image"
	"image/draw"
	"reflect"
	"slices"

	tea "charm.land/bubbletea/v2"
)

// Animation takes a snapshot of a reusable canvas. A changed tile gets a
// fresh image, so a renderer reading the previous frame never sees a write.
// Storing small independent copies also avoids retaining a whole old frame
// for each static piece of the sky.
type Animation struct {
	Origin image.Point
	tiles  []Raster
}

func (a *Animation) Active() bool { return len(a.tiles) > 0 }

func (a *Animation) Snapshot(src *image.RGBA, cell image.Point) {
	w, h := src.Rect.Dx()/cell.X, src.Rect.Dy()/cell.Y
	// Keep ripples, glyphs and ear movements local without creating an
	// unbounded list of tiny placements on high-resolution displays.
	tw, th := max(12, (w+13)/14), max(3, (h+10)/11)
	a.tiles = snapshotTiles(a.tiles, src, cell, tw, th)
}

// Plot snapshots wide Kitty plots in at most eight strips. The graph may
// change at just one end. Stable strips retain their previous upload even
// when the old chart has scrolled, been clipped or moved behind a dialog.
func (c Capabilities) Plot(r, previous Raster) Raster {
	if c.images.Protocol != tea.ImageProtocolKitty || r.Image == nil || r.Bounds.Empty() || r.Bounds.Dx() < 32 || !c.CanRenderImages() {
		return r
	}
	cell := c.CellSize()
	b := r.Image.Bounds()
	if b.Min != (image.Point{}) || b.Dx() != r.Bounds.Dx()*cell.X || b.Dy() != r.Bounds.Dy()*cell.Y {
		return r
	}
	if reflect.ValueOf(r.Image).Comparable() && r.Image == previous.Image && r.Bounds.Size() == previous.Bounds.Size() {
		r.tiles = previous.tiles
		return r
	}
	src := plotBuffer(r.Image)
	width := stripWidth(r.Bounds.Dx())
	if src == nil || src.Rect != b || densePlot(src, previous, width*cell.X) {
		return r
	}
	// Model values and their previous views can remain in use after Update.
	// Clone only the descriptors. snapshotTiles copies changed pixels.
	r.tiles = snapshotTiles(slices.Clone(previous.tiles), src, cell, width, r.Bounds.Dy())
	return r
}

// Plot renderers return immutable wrappers around *image.RGBA. SubImage
// exposes a read-only view without coupling either page to the terminal.
func plotBuffer(img image.RGBA64Image) *image.RGBA {
	type source interface {
		SubImage(image.Rectangle) image.Image
	}
	if s, ok := img.(source); ok {
		buf, _ := s.SubImage(img.Bounds()).(*image.RGBA)
		return buf
	}
	return nil
}

// Separate PNG streams cost more than a single upload when most of the
// plot changes. Use different thresholds in each direction so a moving
// edge near the cutoff doesn't alternate layouts with every sample.
func densePlot(src *image.RGBA, previous Raster, step int) bool {
	old := plotBuffer(previous.Image)
	if old == nil || old.Rect != src.Rect {
		return false
	}
	width := src.Rect.Dx()
	limit := width / 2
	if previous.tiles == nil {
		limit = width / 3
	}
	changed := 0
	for start := 0; start < width; start += step {
		end := min(start+step, width)
		if !samePixels(old, src, image.Rect(start, 0, end, src.Rect.Dy())) {
			changed += end - start
		}
		if changed > limit {
			return true
		}
		if changed+width-end <= limit {
			return false
		}
	}
	return false
}

func snapshotTiles(tiles []Raster, src *image.RGBA, cell image.Point, tw, th int) []Raster {
	w, h := src.Rect.Dx()/cell.X, src.Rect.Dy()/cell.Y
	n := 0
	for y := 0; y < h; y += th {
		for x := 0; x < w; x += tw {
			box := image.Rect(x, y, min(x+tw, w), min(y+th, h))
			pixels := image.Rect(x*cell.X, y*cell.Y, box.Max.X*cell.X, box.Max.Y*cell.Y)
			if n >= len(tiles) {
				tiles = append(tiles, Raster{})
			}
			if old, ok := tiles[n].Image.(*image.RGBA); !ok || tiles[n].Bounds != box || old.Rect != pixels || !samePixels(old, src, pixels) {
				tile := image.NewRGBA(pixels)
				draw.Draw(tile, pixels, src, pixels.Min, draw.Src)
				tiles[n] = Raster{Image: tile, Bounds: box, Clip: box}
			}
			n++
		}
	}
	clear(tiles[n:])
	return tiles[:n]
}

func samePixels(tile, src *image.RGBA, r image.Rectangle) bool {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i, j := tile.PixOffset(r.Min.X, y), src.PixOffset(r.Min.X, y)
		n := 4 * r.Dx()
		if !bytes.Equal(tile.Pix[i:i+n], src.Pix[j:j+n]) {
			return false
		}
	}
	return true
}

func (a *Animation) Images(c Capabilities) []tea.Image {
	if !a.Active() {
		return nil
	}
	images := make([]tea.Image, 0, len(a.tiles))
	for _, tile := range a.tiles {
		tile.Bounds = tile.Bounds.Add(a.Origin)
		tile.Clip = tile.Clip.Add(a.Origin)
		images = c.AppendRaster(images, tile)
	}
	return images
}
