package widget

import (
	"image"
	"image/color"
	"testing"

	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func TestPanelPiecesShareTheSamePerimeter(t *testing.T) {
	for _, light := range []bool{false, true} {
		p := NewPanelImage(image.Pt(31, 7), image.Pt(11, 23), theme.Panel, theme.Background, theme.Focus, colorprofile.TrueColor, light)
		left, right := p.Piece(image.Rect(0, 0, 11, 23)), p.Piece(image.Rect(330, 0, 341, 23))
		if left.RGBA64At(0, 0) != p.outer[0] || left.RGBA64At(0, 22) != p.edge || left.RGBA64At(10, 22) != p.surface || left.RGBA64At(11, 0).A != 0 {
			t.Fatal("unrounded, unbounded, or missing focus stroke")
		}
		for x := range 11 {
			for y := range 23 {
				if left.At(x, y) != right.At(340-x, y) {
					t.Fatal("asymmetric corner after cropping")
				}
			}
		}
	}
}

func TestPanelPiecesKeepOnlyTheirOwnCornerSources(t *testing.T) {
	panel := NewPanelImage(image.Pt(10, 3), image.Pt(10, 20), theme.Panel, theme.Background, "", colorprofile.TrueColor, false)
	left, right := panel.Piece(image.Rect(0, 0, 10, 60)), panel.Piece(image.Rect(90, 0, 100, 60))
	var pixels CornerPixels
	pixels[0].Image = image.NewUniform(color.RGBA64{R: 0x8000, A: 0x8000})
	top := left.Over(pixels)
	bg := left.RGBA64At(0, 0)
	if got := top.RGBA64At(0, 0); got.A != 0xffff || got.R <= bg.R || got.G >= bg.G || top.RGBA64At(0, 59) != left.RGBA64At(0, 59) {
		t.Fatalf("transparent art over a panel corner: got %v over %v", got, bg)
	}
	pixels[3].Image, pixels[3].Offset = image.NewUniform(color.White), image.Pt(13, 7)
	if left.Over(pixels) != top || right.Over(pixels) == right {
		t.Fatal("the bottom right tile should invalidate only the right side")
	}
}

func TestPanelPiecesKeepGapInBottomPadding(t *testing.T) {
	cell := image.Pt(11, 22)
	for _, edge := range []string{"", theme.Focus} {
		base := NewPanelImage(image.Pt(12, 3), cell, theme.Panel, theme.Background, edge, colorprofile.TrueColor, false)
		bottom := image.Rect(0, 44, 132, 66)
		p := base.BottomGap(cell).Piece(bottom)
		for x := range bottom.Dx() {
			for y := 63; y < 66; y++ {
				if p.At(x, y) != p.outer[0] {
					t.Fatalf("gap contains panel at (%d,%d)", x, y)
				}
			}
			if p.At(x, 62) != base.Piece(bottom).At(x, 65) {
				t.Fatal("bottom gap changed the stroke or curvature")
			}
		}
	}
}

func TestNavigationCornerJoinsSharedRows(t *testing.T) {
	for _, cell := range []image.Point{{10, 19}, {10, 20}, {11, 23}, {12, 16}} {
		top := NavigationCorner(cell, true, true, colorprofile.TrueColor, false)
		bottom := NavigationCorner(cell, false, true, colorprofile.TrueColor, false)
		// At the left edge of each corner the fill must line up with
		// the adjacent ▄ or ▀, including the extra pixel on odd heights.
		split := (cell.Y + 1) / 2
		for y := range cell.Y {
			a, b := top.surface, top.outer[0]
			if y >= split {
				a, b = b, a
			}
			if top.At(top.area.Min.X, top.area.Min.Y+y) != a || bottom.At(bottom.area.Min.X, bottom.area.Min.Y+y) != b {
				t.Fatalf("misaligned spacer at row %d of %v", y, cell)
			}
		}
		if top.At(top.area.Max.X-1, top.area.Min.Y+split-1) != top.outer[0] ||
			bottom.At(bottom.area.Max.X-1, bottom.area.Min.Y+split) != bottom.outer[0] {
			t.Fatalf("sidebar does not curve into the body for %v", cell)
		}
	}
}

func TestScrollbarImageFollowsViewport(t *testing.T) {
	bar := func(top, total int, hover bool) image.RGBA64Image {
		return ScrollbarImage(image.Pt(11, 200), top, 20, total, theme.Panel, hover, colorprofile.TrueColor, false)
	}
	first, last := bar(-5, 100, false), bar(100, 100, false)
	if bar(0, 20, false) != nil || first != bar(0, 100, false) || last != bar(80, 100, false) {
		t.Fatal("did not clamp to the viewport range")
	}
	if first.At(5, 2) == last.At(5, 2) || first.At(5, 2) != last.At(5, 197) || first.At(5, 2) != bar(40, 100, false).At(5, 100) || first.At(5, 2) == bar(0, 100, true).At(5, 2) || first.RGBA64At(-1, 2).A != 0 {
		t.Fatal("incorrect thumb or hover placement")
	}
}
