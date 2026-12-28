package terminal

import (
	"image"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi/kitty"
)

func TestImageTilesStayWithinKittyCoordinates(t *testing.T) {
	var c Capabilities
	c.Probe(tea.EnvMsg{"TERM=xterm-kitty"}, AutoGlyphs, false)
	c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 5, CellHeight: 10})
	// A 391-column terminal has a 350-column plot. Scroll its top row
	// behind the header and use a nonzero source origin.
	r := Raster{
		Image:  image.NewRGBA(image.Rect(7, 9, 1757, 79)),
		Bounds: image.Rect(36, 2, 386, 9), Clip: image.Rect(36, 3, 386, 9),
	}
	tiles := c.AppendRaster(nil, r)
	if len(tiles) != 2 || tiles[0].X != 36 || tiles[1].X != 36+tiles[0].Width || tiles[1].X+tiles[1].Width != 386 {
		t.Fatalf("non-contiguous tiles: %+v", tiles)
	}
	for _, tile := range tiles {
		if tile.Y != 2 || tile.Height != 7 || *tile.Clip != r.Clip || kitty.Diacritic(tile.Width-1) == kitty.Diacritic(0) {
			t.Fatalf("invalid placement: %+v", tile)
		}
		x := 7 + (tile.X-36)*5
		if got := tile.Image.Bounds(); got != image.Rect(x, 9, x+5*tile.Width, 79) {
			t.Fatalf("wrong source crop: %v", got)
		}
	}
	r.Clip.Min.X = tiles[1].X
	reused := c.AppendRaster(nil, r)
	if len(reused) != 1 || reused[0].Image != tiles[1].Image {
		t.Fatal("scroll should skip invisible tiles and reuse the same pixels")
	}
	c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolITerm2, CellWidth: 5, CellHeight: 10})
	if got := c.AppendRaster(nil, r); len(got) != 1 || got[0].Image != r.Image {
		t.Fatal("unexpected tiling on other protocols")
	}
}

func TestAppendVisiblePreservesPlacementAndClip(t *testing.T) {
	src := image.NewRGBA(image.Rect(5, 7, 125, 107))
	original := image.Rect(3, 1, 16, 6)
	clip := original
	img := tea.Image{Image: src, X: 1, Y: 2, Width: 12, Height: 5, Fit: tea.FitStretch, Clip: &clip}
	covers := []image.Rectangle{image.Rect(4, 3, 9, 4), image.Rect(7, 3, 12, 7), image.Rect(0, 0, 2, 7)}
	got := AppendVisible(nil, img, covers...)
	if clip != original {
		t.Fatal("modified input clip")
	}
	for _, piece := range got {
		if piece.Clip == nil || piece.Clip.Empty() || piece.Image != src || piece.Fit != img.Fit || piece.X != img.X || piece.Y != img.Y || piece.Width != img.Width || piece.Height != img.Height {
			t.Fatalf("moved or stretched a clipped piece: %+v", piece)
		}
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 18; x++ {
			point := image.Pt(x, y)
			want := point.In(original) && point.In(image.Rect(1, 2, 13, 7))
			for _, box := range covers {
				want = want && !point.In(box)
			}
			count := 0
			for _, piece := range got {
				if point.In(*piece.Clip) {
					count++
				}
			}
			if count > 1 || (count == 1) != want {
				t.Fatalf("painted %v %d times, want visible=%t", point, count, want)
			}
		}
	}
	if untouched := AppendVisible(nil, img, covers[2]); len(untouched) != 1 || untouched[0].Clip != img.Clip {
		t.Fatal("disjoint cover replaced the original placement")
	}
	if len(AppendVisible(nil, img, original)) != 0 {
		t.Fatal("fully covered image still in frame")
	}
}

func TestRasterClipsOverlappingPopupsAcrossKittyTiles(t *testing.T) {
	var c Capabilities
	c.Probe(tea.EnvMsg{"TERM=xterm-kitty"}, AutoGlyphs, false)
	c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 5, CellHeight: 10})
	r := Raster{
		Image:  image.NewRGBA(image.Rect(0, 0, 1600, 80)),
		Bounds: image.Rect(4, -1, 324, 7), Clip: image.Rect(8, 0, 322, 7),
	}
	before := c.AppendRaster(nil, r)
	if len(before) != 2 {
		t.Fatal("missing tiles before opening popups")
	}
	a, b := image.Rect(290, -1, 304, 4), image.Rect(300, 2, 312, 6)
	counts := make(map[image.Point]int)
	for _, img := range c.AppendRaster(nil, r, a, b, a) {
		if img.Clip == nil || !img.Clip.In(r.Clip) || img.Clip.Overlaps(a) || img.Clip.Overlaps(b) {
			t.Fatalf("bad visible region %v", img.Clip)
		}
		if img.Image != before[0].Image && img.Image != before[1].Image {
			t.Fatal("overlay changed source tiles")
		}
		box := image.Rect(img.X, img.Y, img.X+img.Width, img.Y+img.Height).Intersect(*img.Clip)
		if box.Empty() {
			t.Fatal("empty tile placement")
		}
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				counts[image.Pt(x, y)]++
			}
		}
	}
	for y := r.Clip.Min.Y; y < r.Clip.Max.Y; y++ {
		for x := r.Clip.Min.X; x < r.Clip.Max.X; x++ {
			p := image.Pt(x, y)
			if !p.In(a) && !p.In(b) && counts[p] != 1 {
				t.Fatalf("visible cell %v painted %d times", p, counts[p])
			}
		}
	}
	if len(c.AppendRaster(nil, r, r.Clip)) != 0 {
		t.Fatal("fully hidden plot still displayed")
	}
}
