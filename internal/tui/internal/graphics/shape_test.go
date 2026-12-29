package graphics

import (
	"bytes"
	"image"
	"testing"
)

func TestStrokeClipsAndPreservesCoverageAtJoins(t *testing.T) {
	mask := image.NewAlpha(image.Rect(2, 3, 16, 12))
	Stroke(mask, -1, 6.25, 9.5, 6.25, 1)
	if a := mask.AlphaAt(3, 5).A; a == 0 || a == 255 || mask.AlphaAt(3, 6).A != 255 || mask.AlphaAt(3, 4).A != 0 {
		t.Fatalf("incorrect subpixel edge %d", a)
	}
	first := bytes.Clone(mask.Pix)
	Stroke(mask, 9.5, 6.25, -1, 6.25, 1)
	if !bytes.Equal(first, mask.Pix) {
		t.Fatal("drawing a segment twice changed coverage")
	}
	Stroke(mask, 10.5, 9.5, 10.5, 9.5, 1.5)
	if mask.AlphaAt(10, 9).A != 255 || mask.AlphaAt(9, 8).A == 0 || mask.AlphaAt(12, 9).A != 0 {
		t.Fatal("degenerate line did not draw a round point")
	}
}

func TestPixelSizeBoundsBeforeMultiplication(t *testing.T) {
	huge := int(^uint(0) >> 1)
	for _, v := range [][2]image.Point{
		{{X: 80, Y: 24}, {}}, {{X: -1, Y: 90}, {X: 15, Y: 30}},
		{{X: huge, Y: 2}, {X: 32, Y: 64}}, {{X: 1, Y: huge}, {X: 32, Y: 64}},
		{{X: 2, Y: 2}, {X: huge, Y: 16}}, {{X: 2, Y: 2}, {X: 8, Y: huge}},
	} {
		if got := PixelSize(v[0], v[1]); got != (image.Point{}) {
			t.Fatalf("accepted %+v", v)
		}
	}
	if got := PixelSize(image.Pt(128, 32), image.Pt(16, 32)); got != image.Pt(2048, 1024) {
		t.Fatal(got)
	}
}
