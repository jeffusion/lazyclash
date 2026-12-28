package sleepcat

import (
	"bytes"
	"image"
	"testing"
)

func TestIllustrationUsesHomepageMascot(t *testing.T) {
	src, err := original()
	if err != nil || src.Bounds().Size() != image.Pt(840, 420) {
		t.Fatalf("homepage artwork: %v", err)
	}
	for _, pt := range []image.Point{image.Pt(206, 252), image.Pt(387, 278), image.Pt(320, 310)} {
		r, g, b, a := src.At(pt.X, pt.Y).RGBA()
		if min(r, g, b, a) < 50000 {
			t.Errorf("face missing at %v", pt)
		}
	}
	var art Illustration
	for _, size := range [][3]int{{40, 5, 0}, {80, 16, 2}, {128, 30, 5}} {
		o := Options{Width: size[0], Height: size[1], Frame: 36}
		cell := image.Pt(9, 21)
		w, h := o.Width, o.Height+size[2]
		img, cat, sky := art.Draw(o, size[2], cell, false)
		if img == nil || img.Rect.Size() != image.Pt(w*cell.X, h*cell.Y) || !img.Opaque() {
			t.Fatalf("%dx%d invalid frame", w, h)
		}
		if !cat.Contains(int(art.place.catX+120*art.place.scale)/cell.X, int(art.place.catY+105*art.place.scale)/cell.Y) || !sky.Contains(int(art.place.orbX)/cell.X, int(art.place.orbY)/cell.Y) {
			t.Fatalf("%dx%d mismatched artwork targets %+v %+v", w, h, cat, sky)
		}
		before := bytes.Clone(img.Pix)
		o.Pet = 4
		pat, _, _ := art.Draw(o, size[2], cell, true)
		if bytes.Equal(before, pat.Pix) {
			t.Fatal("pat did not move the mascot")
		}
		o.Pet = 0
		still, _, _ := art.Draw(o, size[2], cell, false)
		if !bytes.Equal(before, still.Pix) {
			t.Fatal("pat left residual pixels")
		}
		o.Transition, o.Light = 4, true
		dawn, _, _ := art.Draw(o, size[2], cell, false)
		if bytes.Equal(dawn.Pix, before) {
			t.Fatal("sky unchanged")
		}
		reverse := bytes.Clone(dawn.Pix)
		o.Transition, o.Light = Reverse(o.Transition), false
		dusk, _, _ := art.Draw(o, size[2], cell, false)
		if !bytes.Equal(dusk.Pix, reverse) {
			t.Fatal("reversing sky changed the current frame")
		}
	}
}

func TestIllustrationSizeLimits(t *testing.T) {
	var a Illustration
	for _, cell := range []image.Point{{}, {1, 1}, {128, 256}} {
		if pic, _, _ := a.Draw(Options{Width: 80, Height: 16}, 2, cell, false); pic != nil || a.frame != nil {
			t.Fatalf("did not fall back for %v cells", cell)
		}
	}
}
