package terminal

import (
	"image"
	"image/color"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPlotReusesOnlyUnchangedStrips(t *testing.T) {
	var c Capabilities
	c.Probe(tea.EnvMsg{"TERM=xterm-kitty"}, Square, false)
	c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	box := image.Rect(36, 11, 155, 18)
	canvas := image.NewRGBA(image.Rect(0, 0, 1190, 140))
	first := c.Plot(Raster{Image: canvas, Bounds: box, Clip: box}, Raster{})
	old := c.AppendRaster(nil, first)
	if len(old) < 2 || len(old) > 8 {
		t.Fatalf("unexpected plot strip count %d", len(old))
	}
	fresh := image.NewRGBA(canvas.Bounds())
	fresh.SetRGBA(1188, 98, color.RGBA{G: 200, A: 255})
	second := c.Plot(Raster{Image: fresh, Bounds: box, Clip: box}, first)
	next := c.AppendRaster(nil, second)
	changed := 0
	for i, part := range next {
		if part.Image != old[i].Image {
			changed++
			if !image.Pt(1188, 98).In(part.Image.Bounds()) || part.Width > 16 {
				t.Fatal("a one-pixel update invalidated the wrong strip")
			}
		}
		if part.Image.At(part.Image.Bounds().Min.X, 0) != fresh.At(part.Image.Bounds().Min.X, 0) {
			t.Fatal("tile does not line up with the source")
		}
		if prior := c.AppendRaster(nil, first)[i]; prior.Image != old[i].Image {
			t.Fatal("mutated a previous plot")
		}
	}
	if changed != 1 || next[len(next)-1].Image.At(1188, 98) != fresh.At(1188, 98) {
		t.Fatal("one change should refresh exactly one strip")
	}
	scrolled := c.Plot(Raster{Image: fresh, Bounds: box.Add(image.Pt(0, -1)), Clip: box}, second)
	for i, part := range c.AppendRaster(nil, scrolled) {
		if part.Image != next[i].Image || part.Y+1 != next[i].Y || part.Clip.Min.Y != box.Min.Y {
			t.Fatal("scroll changed a source or stretched its placement")
		}
	}
	// Switching away from Kitty releases the tile cache and keeps one plot.
	c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolITerm2, CellWidth: 10, CellHeight: 20})
	other := c.Plot(Raster{Image: fresh, Bounds: box, Clip: box}, second)
	if got := c.AppendRaster(nil, other); len(got) != 1 || got[0].Image != fresh || other.tiles != nil {
		t.Fatal("unexpected tiling for non-Kitty protocol")
	}
}

func TestPlotAdaptsToDenseUpdates(t *testing.T) {
	var c Capabilities
	c.Probe(tea.EnvMsg{"TERM=xterm-kitty"}, Square, false)
	c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	box := image.Rect(0, 0, 128, 4)
	first := image.NewRGBA(image.Rect(0, 0, 1280, 80))
	plot := c.Plot(Raster{Image: first, Bounds: box, Clip: box}, Raster{})
	// Change one pixel in each of the first n strips. Never mutate a
	// buffer which may still be in the terminal's rendering queue.
	for _, step := range []struct{ dirty, placements int }{
		{3, 8}, {4, 8}, {5, 1}, {8, 1}, {4, 1}, {3, 1}, {2, 8}, {1, 8},
	} {
		last := plot.Image.(*image.RGBA)
		next := image.NewRGBA(last.Rect)
		copy(next.Pix, last.Pix)
		for i := range step.dirty {
			at := image.Pt(i*160+10, 41)
			next.SetRGBA(at.X, at.Y, color.RGBA{G: last.RGBAAt(at.X, at.Y).G + 1, A: 255})
		}
		r := Raster{Image: next, Bounds: box, Clip: box}
		plot = c.Plot(r, plot)
		images := c.AppendRaster(nil, plot)
		if len(images) != step.placements {
			t.Fatalf("changed %d strips, got %d placements, want %d", step.dirty, len(images), step.placements)
		}
		again := c.AppendRaster(nil, c.Plot(r, plot))
		if len(again) != len(images) {
			t.Fatal("unchanged source changed placement count")
		}
		for i, img := range images {
			if img.Image != again[i].Image {
				t.Fatal("unchanged source invalidated cached pixels")
			}
			for x := img.Image.Bounds().Min.X; x < img.Image.Bounds().Max.X; x++ {
				if img.Image.At(x, 41) != next.At(x, 41) {
					t.Fatalf("adaptive redraw lost column %d", x)
				}
			}
		}
	}
}

func TestAnimationReusesImmutableTiles(t *testing.T) {
	var c Capabilities
	c.Probe(tea.EnvMsg{"TERM=xterm-kitty"}, Square, false)
	c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	src := image.NewRGBA(image.Rect(0, 0, 800, 380))
	var a Animation
	a.Snapshot(src, c.CellSize())
	old := a.Images(c)
	if len(old) < 2 {
		t.Fatal("expected a tiled canvas")
	}
	point := image.Pt(787, 357)
	src.SetRGBA(point.X, point.Y, color.RGBA{R: 255, A: 255})
	a.Snapshot(src, c.CellSize())
	next := a.Images(c)
	changed := 0
	for j, im := range next {
		if im.Image != old[j].Image {
			changed++
			if !point.In(im.Image.Bounds()) || im.Image.At(point.X, point.Y) == old[j].Image.At(point.X, point.Y) {
				t.Fatal("snapshot mutated previous view or uploaded the wrong tile")
			}
		}
	}
	if changed != 1 {
		t.Fatalf("1 pixel changed %d tiles", changed)
	}
	small := image.NewRGBA(image.Rect(0, 0, 80, 40))
	a.Snapshot(small, c.CellSize())
	if imgs := a.Images(c); len(imgs) != 1 || imgs[0].Width != 8 || imgs[0].Height != 2 {
		t.Fatal("stale tiles after resize")
	}
}
