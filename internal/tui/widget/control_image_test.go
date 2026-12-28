package widget

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func TestGraphicalButtonFaces(t *testing.T) {
	for _, kind := range []ButtonKind{ButtonSecondary, ButtonModalSecondary, ButtonModalAccent, ButtonPrimary, ButtonDanger, ButtonDangerConfirm, ButtonSubtle, ButtonText, ButtonFlatLabel, ButtonInlineIcon, ButtonIcon} {
		for _, opts := range []ButtonOptions{{}, {Focused: true}, {Hovered: true}, {Disabled: true}, {Busy: true}, {Compact: true}, {Dim: true}, {Plain: true}} {
			opts.Kind, opts.Surface = kind, theme.ModalBackground
			opts.Decorations = &Decorations{}
			s := Button("启用 "+lipgloss.NewStyle().Underline(true).Render("X"), opts)
			width := ansi.StringWidth(s)
			_, painted := opts.Decorations.Resolve("前 " + s)
			faces := painted.Faces
			if opts.Plain || opts.Dim || kind.flat() {
				if len(faces) != 0 {
					t.Fatalf("decorated flat or plain kind %d: %+v", kind, opts)
				}
				continue
			}
			x := 3 + ansi.StringWidth(opts.FocusGutter())
			if len(faces) != 1 || faces[0].X != x || faces[0].Width != width+3-x {
				t.Fatalf("face %d, %+v: %+v", kind, opts, faces)
			}
			if _, clipped := opts.Decorations.Resolve(ansi.Truncate(s, width-1, "")); len(clipped.Faces) != 0 {
				t.Fatal("ornament over a clipped label")
			}
		}
	}
	// A plain text control must not be inferred from its label alone.
	if _, plain := new(Decorations).Resolve("  ›  确认  "); len(plain.Faces) != 0 {
		t.Fatal("decorated unstyled text")
	}
}

func TestGraphicalButtonMirrorsPadding(t *testing.T) {
	cell := image.Pt(11, 23)
	imgs := AppendButtonCorners(nil, 3, 7, 9, cell, color.Black, color.White)
	if len(imgs) != 2 || imgs[0].X != 3 || imgs[1].X != 11 || imgs[0].Y != 7 || imgs[1].Y != 7 {
		t.Fatal("covered label")
	}
	l, r := imgs[0].Image, imgs[1].Image
	for x := range cell.X {
		for y := range cell.Y {
			if l.At(x, y) != r.At(cell.X-1-x, y) {
				t.Fatal("asymmetric button ends")
			}
		}
	}
	if l.At(0, 0) == l.At(0, 11) || l.At(10, 0) != l.At(0, 11) {
		t.Fatal("corner did not join label background")
	}
}

func TestMeterPlacementAfterLayout(t *testing.T) {
	m := &Decorations{}
	p := Progress{Width: 13, Decorations: m}
	a, b := p.ViewAs(.252), p.ViewAs(.253)
	plain := Progress{Width: 13}.ViewAs(.252)
	for _, tc := range []struct {
		screen string
		want   int
	}{
		{theme.Render("前缀 "+a+" "+b, theme.Foreground, theme.Panel, false), 2},
		{ansi.Truncate(a, 5, ""), 0},
		{ansi.Cut(a, 4, 13), 0},
		{layout.Overlay(a, "oops", 4, 0, 13, 1), 0},
		{"\n" + plain + "\n" + b, 1},
		{"\n" + strings.Repeat("━", 13), 0},
	} {
		clean, painted := m.Resolve(tc.screen)
		meters := painted.Meters
		if strings.Contains(clean, drawMark) || ansi.Strip(clean) != ansi.Strip(tc.screen) || len(meters) != tc.want {
			t.Fatalf("resolved %q to %q with %d bars, expected %d", tc.screen, clean, len(meters), tc.want)
		}
		if tc.want == 2 && (meters[0].X != 5 || meters[1].X != 19 || meters[1].Fraction != .253 || meters[0].Fraction != .252) {
			t.Fatalf("lost exact bar values: %+v", meters)
		}
		if tc.want == 1 && (meters[0].Y != 2 || meters[0].Fraction != .253) {
			t.Fatal("scrolling attributed the wrong bar")
		}
	}
}

func TestMeterPixelsUseRealFraction(t *testing.T) {
	m := &Decorations{}
	p := Progress{Width: 10, FullColor: "#ffffff", EmptyColor: "#000000", Surface: "#112233", Decorations: m}
	meter := func(f float64) image.RGBA64Image {
		_, bars := m.Resolve(p.ViewAs(f))
		return bars.Meters[0].Image(image.Pt(10, 21), colorprofile.TrueColor, false)
	}
	zero, part, full := meter(0), meter(.251), meter(1)
	if part.Bounds().Size() != image.Pt(100, 21) || part.At(4, 10) != full.At(4, 10) || part.At(30, 10) != zero.At(30, 10) {
		t.Fatal("wrong coverage")
	}
	if part.At(25, 10) == meter(.257).At(25, 10) {
		t.Fatal("fraction rounded to whole character")
	}
	if meter(.0001).At(0, 10) == zero.At(0, 10) || meter(.9999).At(99, 10) == full.At(99, 10) {
		t.Fatal("premature endpoint")
	}
	p.GradientEnd = "#0000ff"
	p.Style = ProgressStrip
	stripe := meter(1)
	if stripe.At(20, 10) == stripe.At(80, 10) || stripe.At(20, 0) != part.At(20, 0) {
		t.Fatal("lost gradient or surface")
	}
}

func TestGraphicalSelectionPreservesTextAndWrapping(t *testing.T) {
	for _, width := range []int{9, 20, 50} {
		s := Segmented{Surface: theme.Panel, Items: []Segment{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "乙"}, {ID: "c", Label: "特别长的标签"}}, Selected: "b"}
		d := new(Decorations)
		s.Shape.Decorations = d
		view := s.Layout(width)
		clean, painted := d.Resolve(strings.Join(view.Lines, "\n"))
		if len(painted.Faces) == 0 || strings.Contains(clean, drawMark) {
			t.Fatalf("missing segment or leaked marker at %d", width)
		}
		for _, f := range painted.Faces {
			if !f.Capsule || f.Y >= len(view.Lines) || f.X < 0 || f.X+f.Width > width {
				t.Fatalf("segment out of bounds: %+v", f)
			}
		}
		for _, expanded := range []bool{false, true} {
			sel := Select{Layout: SelectColumn, Items: []MenuItem{{ID: "a", Label: "很长的菜单项 Long title"}}, Value: "a"}
			opts := ButtonOptions{Decorations: d, Surface: theme.Panel}
			line, hit := sel.Render("item", opts, expanded, width)
			clean, painted := d.Resolve(line)
			opts.Decorations = nil
			plain, other := sel.Render("item", opts, expanded, width)
			if clean != plain || hit != other || len(painted.Faces) != 1 {
				t.Fatalf("selection geometry changed at %d", width)
			}
			f := painted.Faces[0]
			img := f.AppendImages(nil, image.Pt(11, 21), colorprofile.TrueColor, false)
			if len(img) != 2 || img[1].X != f.X+f.Width-2 || img[1].Width != 2 || f.up != expanded || img[1].Image.Bounds().Dx() != 22 {
				t.Fatal("chevron overlaps label or has the wrong direction")
			}
		}
	}
}
