package terminal

import (
	"image"

	tea "charm.land/bubbletea/v2"
)

// Raster places an immutable, cell-aligned image in the viewport. Bounds
// and Clip are in screen cells. The image has one pixel per screen pixel.
type Raster struct {
	Image        image.RGBA64Image
	Bounds, Clip image.Rectangle
	// Optional immutable snapshots, positioned relative to Bounds.Min.
	tiles []Raster
}

// A procedural image can omit state that has no effect on a given range
// of pixel columns. The returned source uses the original coordinates.
type columnSource interface {
	ForColumns(left, right int) image.RGBA64Image
}

func stripWidth(columns int) int { return max(16, (columns+7)/8) }

// AppendRaster subtracts opaque overlays from the visible cells. All pieces
// share the same image and placement, so opening a popup neither stretches
// the plot nor changes its Kitty upload.
func (c Capabilities) AppendRaster(dst []tea.Image, r Raster, overlays ...image.Rectangle) []tea.Image {
	if r.Image == nil || !r.Bounds.Overlaps(r.Clip) {
		return dst
	}
	if len(r.tiles) != 0 {
		for _, tile := range r.tiles {
			tile.Bounds = tile.Bounds.Add(r.Bounds.Min)
			tile.Clip = tile.Bounds.Intersect(r.Clip)
			dst = c.AppendRaster(dst, tile, overlays...)
		}
		return dst
	}
	// Kitty's Unicode placeholders encode coordinates 0 through 296.
	// Tile the full image on cell boundaries, independently of the clip.
	const limit = 297
	w, h := r.Bounds.Dx(), r.Bounds.Dy()
	columns, variable := r.Image.(columnSource)
	if c.images.Protocol == tea.ImageProtocolKitty {
		if variable && w >= 32 {
			w = stripWidth(w)
		}
		w, h = min(w, limit), min(h, limit)
	}
	cell := c.CellSize()
	for y := r.Bounds.Min.Y; y < r.Bounds.Max.Y; y += h {
		for x := r.Bounds.Min.X; x < r.Bounds.Max.X; x += w {
			box := image.Rect(x, y, x+w, y+h).Intersect(r.Bounds)
			if !box.Overlaps(r.Clip) {
				continue
			}
			src := r.Image
			if box != r.Bounds {
				offset := box.Min.Sub(r.Bounds.Min)
				pixels := image.Rect(0, 0, box.Dx()*cell.X, box.Dy()*cell.Y)
				pixels = pixels.Add(src.Bounds().Min).Add(image.Pt(offset.X*cell.X, offset.Y*cell.Y))
				if variable {
					src = columns.ForColumns(pixels.Min.X, pixels.Max.X)
				}
				src = rasterTile{src, pixels}
			}
			dst = AppendVisible(dst, tea.Image{
				Image: src, X: x, Y: y, Width: box.Dx(), Height: box.Dy(), Fit: tea.FitStretch, Clip: &r.Clip,
			}, overlays...)
		}
	}
	return dst
}

// VisibleBounds returns the occupied cells of a fixed-size placement.
func VisibleBounds(img tea.Image) image.Rectangle {
	if img.Image == nil || img.Width <= 0 || img.Height <= 0 {
		return image.Rectangle{}
	}
	visible := image.Rect(img.X, img.Y, img.X+img.Width, img.Y+img.Height)
	if img.Clip != nil {
		visible = visible.Intersect(*img.Clip)
	}
	return visible
}

// AppendVisible keeps the source and anchor of a cell-sized image, cutting
// only its visible region. The same placement can be shared by multiple
// frames, so neither the original Clip nor its source may be mutated.
func AppendVisible(dst []tea.Image, img tea.Image, covers ...image.Rectangle) []tea.Image {
	visible := VisibleBounds(img)
	if visible.Empty() {
		return dst
	}
	for i, cover := range covers {
		cut := visible.Intersect(cover)
		if cut.Empty() {
			continue
		}
		a, b := visible.Min, visible.Max
		for _, rect := range [...]image.Rectangle{
			image.Rect(a.X, a.Y, b.X, cut.Min.Y),
			image.Rect(a.X, cut.Max.Y, b.X, b.Y),
			image.Rect(a.X, cut.Min.Y, cut.Min.X, cut.Max.Y),
			image.Rect(cut.Max.X, cut.Min.Y, b.X, cut.Max.Y),
		} {
			if !rect.Empty() {
				img.Clip = &rect
				dst = AppendVisible(dst, img, covers[i+1:]...)
			}
		}
		return dst
	}
	return append(dst, img)
}

// A comparable crop lets Bubble Tea reuse uploads when the viewport moves.
type rasterTile struct {
	image.RGBA64Image
	bounds image.Rectangle
}

func (t rasterTile) Bounds() image.Rectangle { return t.bounds }
