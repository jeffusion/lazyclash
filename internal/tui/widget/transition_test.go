package widget

import (
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func TestButtonTransitionOnlyChangesCornerGeometry(t *testing.T) {
	face := func(hovered bool, kind ButtonKind) Painted {
		d := new(Decorations)
		text := Button("保存", ButtonOptions{Decorations: d, Kind: kind, Surface: theme.Panel, Hovered: hovered})
		_, p := d.Resolve(text)
		return p
	}
	a, b := face(false, ButtonPrimary), face(true, ButtonPrimary)
	before := slices.Clone(b.Faces)
	half, moved := b.Transition(a, .5, true, false)
	if !moved || len(half.Faces) != 1 || half.Faces[0].rounding != .5 || !slices.Equal(before, b.Faces) {
		t.Fatal("hover changed the committed placement")
	}
	f := half.Faces[0]
	if f.Fill != b.Faces[0].Fill || f.Width != a.Faces[0].Width {
		t.Fatal("the label and corner fills must match at every step")
	}
	mid := f.AppendImages(nil, image.Pt(10, 20), colorprofile.TrueColor, false)
	end := b.Faces[0].AppendImages(nil, image.Pt(10, 20), colorprofile.TrueColor, false)
	if len(mid) != 2 || mid[0].X != end[0].X || mid[1].X != end[1].X || mid[0].Image.At(2, 2) == end[0].Image.At(2, 2) {
		t.Fatal("corner radius did not change in place")
	}
	danger := face(true, ButtonDangerConfirm)
	if _, moved := danger.Transition(face(false, ButtonDangerConfirm), .5, true, false); moved {
		t.Fatal("destructive action must show its final state immediately")
	}
}

func TestTabTransitionKeepsLabelsAndRailSeparate(t *testing.T) {
	paint := func(id string, w int) Painted {
		d := new(Decorations)
		tabs := Tabs{Decorations: d, Variant: LineTabs, Selected: id, Gap: 3, Inset: 2,
			Items: []Tab{{ID: "a", Label: "One"}, {ID: "b", Label: "第二页"}, {ID: "c", Label: "Three"}}}
		_, p := d.Resolve(strings.Join(tabs.Layout(w).Lines, "\n"))
		return p
	}
	a, b := paint("a", 40), paint("b", 40)
	half, moved := b.Transition(a, .5, false, false)
	if !moved || len(half.Meters) != 1 {
		t.Fatal("missing moving selection")
	}
	old, current, target := a.Meters[0], half.Meters[0], b.Meters[0]
	wantLeft := float64(old.X+target.X) * .5
	wantRight := float64(old.X+old.Width+target.X+target.Width) * .5
	if current.tab.left != wantLeft || current.tab.right != wantRight || current.X+current.Width != target.X+target.Width || current.Y != target.Y || target.tab.left != 0 {
		t.Fatal("wrong indicator position or mutated target")
	}
	raster := current.Image(image.Pt(10, 21), colorprofile.TrueColor, false)
	x := int((wantLeft + wantRight - 2*float64(current.X)) * 5)
	if raster.At(x, 10) == raster.At(raster.Bounds().Max.X-1, 10) || raster.At(x, 10) == raster.At(x, 0) {
		t.Fatal("solid stroke, rail and background must remain distinct")
	}
	back, reversed := a.Transition(half, 0, false, false)
	if !reversed || back.Meters[0].tab.left != wantLeft || back.Meters[0].tab.right != wantRight {
		t.Fatal("reversal did not start at the current position")
	}
	for _, other := range []Painted{paint("b", 13), paint("b", 42), a} {
		if _, changed := other.Transition(a, .5, false, false); changed {
			t.Fatal("animated a wrapped, resized or stationary tab")
		}
	}
}
