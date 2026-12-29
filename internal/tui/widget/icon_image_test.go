package widget

import (
	"bytes"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func vectorMarks(cell image.Point) *Decorations {
	return &Decorations{Icons: (*IconSet)(nil).ForCell(cell)}
}

func TestCenteredIconRequiresBothSlots(t *testing.T) {
	d := vectorMarks(image.Pt(10, 21))
	top, bottom := d.CenteredIcon(IconEnter, " → ", "   ", theme.Muted)
	for _, tc := range []struct {
		view string
		want int
	}{
		{top + "\n" + bottom, 2},
		{top, 1},
		{top + "\n " + bottom, 1},
		{top + "\n" + ansi.Truncate(bottom, 2, ""), 1},
		{d.Icon(IconCopy, " + ", theme.Muted) + "\n" + bottom, 1},
	} {
		_, p := d.Resolve(tc.view)
		if len(p.Icons) != 1 || p.Icons[0].Height() != tc.want {
			t.Fatalf("unexpected icon coverage for %q: %+v", tc.view, p.Icons)
		}
	}
}

func TestGraphicIconsCoverNavigationAndTools(t *testing.T) {
	for page := range pageGlyphs {
		if iconPaths[page] == nil || ansi.StringWidth(pageSymbols[page]) != 1 {
			t.Errorf("missing or unstable page icon for %s", page)
		}
	}
	for _, name := range cardSymbols {
		if iconPaths[name] == nil {
			t.Fatalf("missing card shape %s", name)
		}
	}
	for _, name := range []string{IconTest, IconCopy, IconPaste, IconRefresh, IconPause, IconResume, IconConfig, IconAdjust, IconLocate, IconSort, IconMore, IconClose, IconZoom, IconRestore, IconUndo, IconShuffle, "/"} {
		if iconPaths[name] == nil {
			t.Errorf("missing action %q", name)
		}
	}
	for _, cell := range []image.Point{{6, 12}, {10, 21}, {15, 28}, {20, 40}} {
		d := vectorMarks(cell)
		for name := range iconPaths {
			face := d.Icon(name, "  ", theme.Foreground)
			plain, painted := d.Resolve(face)
			if plain != "  " || len(painted.Icons) != 1 {
				t.Fatalf("unresolved icon %q at %v", name, cell)
			}
			icon := painted.Icons[0].Image(cell, colorprofile.TrueColor, false)
			im := icon.Image
			if im.Bounds().Size() != image.Pt(2*cell.X, cell.Y) {
				t.Fatal("image does not fit native grid")
			}
			var filled, partial int
			for y := 0; y < cell.Y; y++ {
				for x := 0; x < cell.X*2; x++ {
					r, g, b, a := im.At(x, y).RGBA()
					if max(r, g, b) > a {
						t.Fatalf("non-premultiplied pixel in %q", name)
					}
					if a > 0 {
						filled++
					}
					if a > 0 && a < 65535 {
						partial++
					}
				}
			}
			if filled == 0 || filled >= 2*cell.X*cell.Y || partial == 0 {
				t.Errorf("invalid outline for %q at %v: %d pixels, %d partial", name, cell, filled, partial)
			}
		}
	}
}

func TestGraphicIconMasksAndColors(t *testing.T) {
	cell := image.Pt(10, 21)
	d := vectorMarks(cell)
	var original IconFace
	for i, fg := range []string{theme.Foreground, theme.Accent, theme.Disabled} {
		_, p := d.Resolve(d.Icon(IconRefresh, " ↻ ", fg))
		f := p.Icons[0]
		if i == 0 {
			original = f
		}
		if f.mask != original.mask {
			t.Fatal("re-rasterized the same shape")
		}
		for _, light := range []bool{false, true} {
			for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
				got := f.Image(cell, profile, light).Image
				if got != f.Image(cell, profile, light).Image {
					t.Fatal("identical icons do not share uploads")
				}
				if i != 0 && got == original.Image(cell, profile, light).Image {
					t.Fatal("changed tint kept stale picture")
				}
				if _, _, _, a := got.At(0, 0).RGBA(); a != 0 {
					t.Fatal("icon padded with an opaque background")
				}
			}
		}
	}
	if len(d.Icons.masks) != 1 || d.Icons.ForCell(cell) != d.Icons {
		t.Fatal("cache not scoped to current metrics")
	}
	before := bytes.Clone(original.mask.Pix)
	other := d.Icons.ForCell(image.Pt(12, 24))
	if other == nil || other == d.Icons || len(other.masks) != 0 || !bytes.Equal(before, original.mask.Pix) {
		t.Fatal("resize reused or mutated masks")
	}
	for _, size := range []image.Point{{}, {5, 12}, {11, 8}, {-1, 22}, {129, 24}, {10, 257}} {
		if d.Icons.ForCell(size) != nil {
			t.Errorf("accepted unreadable or out-of-range cell %v", size)
		}
	}
}

func TestGraphicIconSlotsPreserveTextAndFocus(t *testing.T) {
	d := vectorMarks(image.Pt(10, 21))
	for _, kind := range []ButtonKind{ButtonInlineIcon, ButtonIcon} {
		for _, opts := range []ButtonOptions{{}, {Hovered: true}, {Focused: true}, {Disabled: true}, {Width: 10}, {Width: 4, Compact: true}} {
			opts.Kind = kind
			plain := Button(IconPaste, opts)
			opts.Decorations = d
			button := Button(IconPaste, opts)
			got, p := d.Resolve("中 " + button)
			if got != "中 "+plain || len(p.Icons) != 1 {
				t.Fatalf("lost text or icon for %+v: %q", opts, got)
			}
			icon := p.Icons[0]
			if icon.X < 3+ansi.StringWidth(opts.FocusGutter()) || icon.X+icon.Width > ansi.StringWidth(got) || icon.Width > 3 {
				t.Fatalf("icon outside button: %+v", icon)
			}
			if !strings.Contains(ansi.Strip(ansi.Cut(got, icon.X, icon.X+icon.Width)), IconPaste) {
				t.Fatal("missed fallback glyph")
			}
			if strings.Contains(ansi.Strip(ansi.Cut(got, icon.X, icon.X+icon.Width)), IconFocus) {
				t.Fatal("covered keyboard focus")
			}
			if opts.Disabled && icon.ink != theme.Disabled || opts.Hovered && icon.ink != theme.Accent {
				t.Fatal("incorrect interaction color")
			}
			_, cut := d.Resolve(ansi.Truncate(button, ansi.StringWidth(button)-2, ""))
			if len(cut.Icons) != 0 {
				t.Fatal("incomplete control painted")
			}
		}
	}
	if _, p := d.Resolve(IconCopy + " " + Button(IconRefresh, ButtonOptions{Decorations: d, Kind: ButtonText})); len(p.Icons) != 0 {
		t.Fatal("decorated arbitrary label")
	}
	for _, o := range []ButtonOptions{{Dim: true}, {Plain: true}} {
		o.Kind, o.Decorations = ButtonIcon, d
		if _, p := d.Resolve(Button(IconCopy, o)); len(p.Icons) != 0 {
			t.Fatal("decorated plain or dimmed icon")
		}
	}
}

func TestGraphicIconPaddedButtonsCoverWholeGlyph(t *testing.T) {
	d := vectorMarks(image.Pt(10, 20))
	for _, kind := range []ButtonKind{ButtonInlineIcon, ButtonIcon} {
		for _, glyph := range []string{IconSort, IconSortDelay, IconSortName, IconTest} {
			for width := 1; width <= 10; width++ {
				for _, left := range []bool{false, true} {
					o := ButtonOptions{Kind: kind, Width: width, AlignLeft: left, Decorations: d, Focused: true}
					text, p := d.Resolve(Button(glyph, o))
					if len(p.Icons) != 1 {
						t.Fatalf("missing %q icon at width %d", glyph, width)
					}
					icon := p.Icons[0]
					covered := ansi.Strip(ansi.Cut(text, icon.X, icon.X+icon.Width))
					if strings.TrimSpace(covered) != glyph || icon.Width > 3 || icon.X == 0 {
						t.Fatalf("%q covered %q in %q for %+v", glyph, covered, ansi.Strip(text), o)
					}
				}
			}
		}
	}
}

func TestGraphicDetailArrowLeavesCustomTextAlone(t *testing.T) {
	d := vectorMarks(image.Pt(10, 20))
	label := "示例 " + IconDetail + " vim " + IconDetail
	text, p := d.Resolve(d.TrailingIcon(label, IconDetail, theme.Foreground))
	if text != label || len(p.Icons) != 1 || p.Icons[0].X != ansi.StringWidth(label)-2 || p.Icons[0].Width != 2 {
		t.Fatalf("incorrect link decoration for %q: %+v", text, p)
	}
	o := ButtonOptions{Kind: ButtonModalSecondary, Decorations: d}
	plain, p := d.Resolve(Button(label, o))
	if len(p.Icons) != 0 {
		t.Fatal("arbitrary text was treated as an icon")
	}
	o.TrailingIcon = IconDetail
	got, p := d.Resolve(Button(label, o))
	if got != plain || len(p.Faces) != 1 || len(p.Icons) != 1 || p.Icons[0].X+p.Icons[0].Width != ansi.StringWidth(got)-1 {
		t.Fatalf("lost detail arrow or padding inside rounded button: %q", got)
	}
}

func TestGraphicIconInRoundedButtonAndOverlay(t *testing.T) {
	d := vectorMarks(image.Pt(10, 21))
	o := ButtonOptions{Kind: ButtonSecondary, Decorations: d, LeadingIcon: IconCollection}
	face := Button(IconCollection+" Providers", o)
	clean, p := d.Resolve(face)
	if len(p.Icons) != 1 || len(p.Faces) != 1 || strings.Contains(clean, drawMark) || p.Icons[0].X != p.Faces[0].X+1 {
		t.Fatalf("lost nested decoration in %q: %+v", clean, p)
	}
	covered := layout.Overlay(face, "xx", p.Icons[0].X, 0, ansi.StringWidth(face), 1)
	clean, p = d.Resolve(covered)
	if len(p.Icons) > 0 || strings.Contains(clean, drawMark) {
		t.Fatal("icon survived overlap")
	}
	if got := GraphicIcons.Heading(d, CardTraffic, "总流量", theme.Foreground, 8); got != "总流量" {
		t.Fatalf("squeezed title %q", got)
	}
	_, p = d.Resolve(GraphicIcons.Heading(d, CardTraffic, "总流量", theme.Foreground, 9))
	if len(p.Icons) != 1 {
		t.Fatal("missing heading image")
	}
	if got := color.RGBA64Model.Convert(p.Icons[0].Image(image.Pt(10, 21), colorprofile.TrueColor, false).Image.At(-1, 2)); got != (color.RGBA64{}) {
		t.Fatal("out-of-range icon pixel")
	}
}
