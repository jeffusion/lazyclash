package widget

import (
	"image"
	"strings"
	"testing"

	"charm.land/bubbles/v2/spinner"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func TestSpinnerSharesMasksAndPreservesFallback(t *testing.T) {
	cell := image.Pt(11, 21)
	d := &Decorations{Icons: (*IconSet)(nil).ForCell(cell)}
	distinct := map[*image.Alpha]bool{}
	for _, frame := range spinner.MiniDot.Frames {
		slot := frame + " "
		s := d.Spinner(slot, theme.Accent)
		clean, p := d.Resolve("前缀 " + s + s + slot + "北京")
		if clean != "前缀 "+strings.Repeat(slot, 3)+"北京" || len(p.Icons) != 2 {
			t.Fatal("the activity slot changed text or matched an unmarked character")
		}
		one, two := p.Icons[0], p.Icons[1]
		if one.X != 5 || two.X != 7 || one.Width != 2 || one.mask != two.mask || one.Image(cell, colorprofile.TrueColor, false).Image != two.Image(cell, colorprofile.TrueColor, false).Image {
			t.Fatal("two simultaneous jobs failed to share their image")
		}
		if distinct[one.mask] || one.mask.Bounds().Dx() != 21 {
			t.Fatal("lost the animation phase or native pixel resolution")
		}
		distinct[one.mask] = true
		if _, cut := d.Resolve(ansi.Cut(s, 0, 1)); len(cut.Icons) != 0 {
			t.Fatal("a partial spinner overwrote a neighboring slot")
		}
	}
	if len(d.Icons.masks) != len(spinner.MiniDot.Frames) {
		t.Fatal("unexpected masks in the cache")
	}
	var empty *Decorations
	for _, d := range []*Decorations{empty, {}, d} {
		for _, unknown := range []string{"", "user content", "⠋ text", "1 ms", "99999"} {
			if d.Spinner(unknown, theme.Accent) != unknown {
				t.Fatal("non-frame became an icon")
			}
		}
	}
}

func TestSpinnerPrefixAndReducedMotion(t *testing.T) {
	cell := image.Pt(10, 20)
	d := &Decorations{Icons: (*IconSet)(nil).ForCell(cell), ReducedMotion: true}
	var first *image.Alpha
	for _, frame := range spinner.MiniDot.Frames {
		line := "    " + frame + " 235"
		clean, p := d.Resolve(d.SpinnerPrefix(line, frame, theme.Info))
		if clean != line || len(p.Icons) != 1 || p.Icons[0].X != 3 || p.Icons[0].Width != 3 {
			t.Fatalf("lost the old latency or used its cells: %q, %+v", clean, p.Icons)
		}
		if first != nil && p.Icons[0].mask != first {
			t.Fatal("reduced motion still rotated")
		}
		first = p.Icons[0].mask
		for _, kind := range []ButtonKind{ButtonIcon, ButtonInlineIcon} {
			o := ButtonOptions{Kind: kind, Surface: theme.Panel, Busy: true, SpinnerColor: theme.Info, Decorations: d}
			label := theme.Render(frame, theme.Info, theme.Panel, false)
			clean, p := d.Resolve(Button(label, o))
			o.Decorations = nil
			if clean != Button(label, o) || len(p.Icons) != 1 || p.Icons[0].Width < 2 {
				t.Fatalf("button lost spinner or changed its label: %q", clean)
			}
		}
	}
}
