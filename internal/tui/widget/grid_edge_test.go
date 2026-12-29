package widget

import (
	"image"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func TestGridEdgeOnlyPaintsExistingPadding(t *testing.T) {
	for rail, symbols := range map[GridRail]string{NoRail: "▄▀", RailLeft: "▖▘", RailRight: "▗▝"} {
		var fallback *Decorations
		for j, stripe := range []rune(symbols) {
			const width = 18
			edge := fallback.GridEdge(width, theme.Raised, rail, j == 0)
			plain := ansi.Strip(edge)
			if !strings.HasPrefix(plain, string(stripe)) || ansi.StringWidth(edge) != width {
				t.Fatalf("wrong fallback for rail %d: %q", rail, plain)
			}
			d := &Decorations{}
			line := d.GridEdge(width, theme.Raised, rail, j == 0)
			text, p := d.Resolve("  " + line)
			if ansi.Strip(text) != "  "+plain || len(p.Corners) != 2 {
				t.Fatalf("lost text or corners: %q, %+v", text, p.Corners)
			}
			left, right := p.Corners[0], p.Corners[1]
			if left.X != 2 || right.X != width+1 || left.Width > 2 || right.Width != 1 {
				t.Fatalf("corners occupy body: %v", p.Corners)
			}
			partial, clipped := d.Resolve(ansi.Truncate(line, width-1, ""))
			if strings.Contains(partial, drawMark) || len(clipped.Corners) != 1 || !clipped.Corners[0].left {
				t.Fatal("clipping the right corner affected its neighbor")
			}
			for _, cell := range []image.Point{{10, 20}, {11, 23}, {20, 32}} {
				for _, light := range []bool{false, true} {
					img := left.Image(cell, colorprofile.TrueColor, light)
					bodyY, outsideY := img.Bounds().Max.Y-1, img.Bounds().Min.Y
					if !left.top {
						bodyY, outsideY = outsideY, bodyY
					}
					if img.RGBA64At(0, outsideY) != img.outer[0] || img.RGBA64At(img.Bounds().Max.X-1, bodyY) != img.surface {
						t.Fatal("corner missing background or fill")
					}
					if rail != NoRail {
						x := cell.X / 4
						if rail == RailRight {
							x += cell.X / 2
						}
						if img.RGBA64At(x, bodyY) != img.rail || img.rail == img.surface {
							t.Fatalf("rail %d breaks at body: %v, light=%v", rail, cell, light)
						}
					}
				}
			}
		}
	}
}

func TestGridEdgeMeetsHalfBlockAtOddCellHeights(t *testing.T) {
	for _, cell := range []image.Point{{10, 20}, {11, 23}, {13, 25}} {
		for _, top := range []bool{true, false} {
			c := GridCorner{Width: 2, surface: theme.GridCardBackground, rail: RailLeft, left: true, top: top}
			img := c.Image(cell, colorprofile.TrueColor, false)
			for y := 0; y < cell.Y; y++ {
				want := img.surface
				if top == (y < (cell.Y+1)/2) {
					want = img.outer[0]
				}
				if got := img.RGBA64At(img.Bounds().Max.X-1, img.Bounds().Min.Y+y); got != want {
					t.Fatalf("edge differs from adjacent half-block, cell=%v top=%v y=%d", cell, top, y)
				}
			}
		}
	}
}

func TestNodeGridEdgesLeaveOneRowAcrossTheWholeCard(t *testing.T) {
	for _, rail := range []GridRail{NoRail, RailRight} {
		d := &Decorations{}
		top := d.GridTop(25, theme.GridCardBackground, rail)
		bottom := d.GridRowGap(25, theme.GridCardBackground, rail)
		text, painted := d.Resolve(top + "\n" + bottom)
		if len(painted.Corners) != 4 {
			t.Fatalf("incorrect edges for rail %d: %q, %+v", rail, ansi.Strip(text), painted.Corners)
		}
		for row, line := range strings.Split(ansi.Strip(text), "\n") {
			left, right := painted.Corners[row*2], painted.Corners[row*2+1]
			if ansi.StringWidth(line) != 25 || left.X != 0 || left.Width != right.X || right.X+right.Width != 25 {
				t.Fatalf("edge %d does not span the card: %q, %+v %+v", row, line, left, right)
			}
		}
		for _, height := range []int{19, 20, 21, 22, 23, 28, 36} {
			cell := image.Pt(12, height)
			for side := range 2 {
				var outside [2]int
				for row := range outside {
					c := painted.Corners[row*2+side]
					img := c.Image(cell, colorprofile.TrueColor, false)
					if c.left && rail == RailRight {
						// The rounded end must reach the same scanline as the flat edge.
						y := img.Bounds().Min.Y + (height+1)/2
						if !c.top {
							y--
						}
						if img.RGBA64At(cell.X-1, y) == img.outer[0] || img.RGBA64At(cell.X/2-1, y) != img.outer[0] {
							t.Fatalf("height %d, top %t: half-column rail does not meet edge", height, c.top)
						}
					}
					x := img.Bounds().Min.X
					if c.left {
						x = img.Bounds().Max.X - 1
					}
					for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
						if img.RGBA64At(x, y) == img.outer[0] {
							outside[row]++
						}
					}
				}
				if outside != [2]int{height - height/2, height / 2} {
					t.Fatalf("height %d, rail %d, side %d: outside top and bottom = %v", height, rail, side, outside)
				}
			}
		}
	}
}

func TestGridEdgeCompactRowsPreserveContent(t *testing.T) {
	d := vectorMarks(image.Pt(10, 21))
	icon := d.Icon(IconTest, " ⚡︎ ", theme.Foreground)
	row := "▌ node " + icon + " "
	got, p := d.Resolve(d.CompactGridRow(row, theme.GridCardBackground, true, true))
	if got != ansi.Strip(row) || len(p.Corners) != 2 || len(p.Icons) != 1 || p.Corners[1].X != ansi.StringWidth(row)-1 {
		t.Fatalf("bad nested compact card: %q %+v", got, p)
	}
	for _, row := range []string{" test!", "name  ", "▌ xx ", "  text"} {
		if got := d.CompactGridRow(row, theme.Panel, false, false); got != row {
			t.Fatalf("decorated a nonempty margin: %q", row)
		}
	}
}

func TestGridBottomReservesAllInteriorCellsForSizedText(t *testing.T) {
	for _, rail := range []GridRail{NoRail, RailRight} {
		d := &Decorations{}
		row := rail.Cell(theme.GridCardBackground) + strings.Repeat(" ", 24)
		got, p := d.Resolve("  " + d.GridBottom(row, 25, theme.GridCardBackground, rail))
		if got != "  "+row || len(p.Corners) != 2 {
			t.Fatalf("changed lower row or lost a corner: %q %+v", got, p)
		}
		left, right := p.Corners[0], p.Corners[1]
		if left.X != 2 || left.Width != 1 || left.rail != rail || right.X != 26 || right.Width != 1 {
			t.Fatalf("corner would overwrite the lower half of a text block: %+v", p.Corners)
		}
	}
}
