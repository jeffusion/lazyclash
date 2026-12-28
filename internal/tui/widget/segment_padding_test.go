package widget

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func paddingSegments(d *Decorations) Segmented {
	return Segmented{
		Shape: Shape{Capsule: true, Decorations: d}, Surface: theme.Panel,
		Items:    []Segment{{ID: "a", Label: "规则"}, {ID: "b", Label: "全局"}, {ID: "c", Label: "直连"}},
		Selected: "b", Hovered: "c", Focused: "a",
	}
}

func TestTextSegmentsKeepOriginalSingleLine(t *testing.T) {
	s := paddingSegments(nil)
	s.Size, s.Selected, s.Hovered = SegmentedComfortable, "a", ""
	for _, caps := range []bool{true, false} {
		s.Shape.Capsule = caps
		view := s.Layout(80)
		if len(view.Lines) != 1 || len(view.Targets) != 3 || ansi.StringWidth(view.Lines[0]) != 24 {
			t.Fatalf("unexpected text rail: %+v", view)
		}
		for i, hit := range view.Targets {
			if hit.W != 8 || hit.X != i*8 || hit.Y != 0 || hit.H != 1 {
				t.Fatalf("unexpected text hit: %+v", hit)
			}
		}
		if strings.Contains(view.Lines[0], drawMark) {
			t.Fatal("text rail should not request decorations")
		}
		if caps && ansi.Strip(view.Lines[0]) != "\ue0b6 规则 \ue0b4  全局    直连 \ue0b4" {
			t.Fatalf("unexpected one-line capsule: %q", ansi.Strip(view.Lines[0]))
		}
	}
}

func TestSegmentPaddingRequiresTwoFreeMargins(t *testing.T) {
	d := new(Decorations)
	s := paddingSegments(d)
	face := s.Layout(24).Lines[0]
	space := func(color string) string {
		return theme.Render(strings.Repeat(" ", 24), theme.Foreground, color, false)
	}
	gap := space(s.Surface)
	compact := s
	compact.Size = SegmentedCompact
	for name, screen := range map[string]string{
		"compact":           gap + "\n" + compact.Layout(24).Lines[0] + "\n" + gap,
		"narrow":            gap + "\n" + s.Layout(18).Lines[0] + "\n" + gap,
		"top clipped":       face + "\n" + gap,
		"bottom clipped":    gap + "\n" + face,
		"label clipped":     gap + "\n" + ansi.Truncate(face, 19, "") + "\n" + gap,
		"occupied":          gap + "\n" + face + "\n" + strings.Repeat(" ", 23) + "x",
		"different surface": space(theme.Background) + "\n" + face + "\n" + gap,
		"wrapped":           gap + "\n" + strings.Join(s.Layout(14).Lines, "\n") + "\n" + gap,
		"shared gap":        strings.Join([]string{gap, face, gap, face, gap}, "\n"),
	} {
		clean, painted := d.Resolve(screen)
		if ansi.Strip(clean) != ansi.Strip(screen) || strings.Contains(clean, drawMark) ||
			slices.ContainsFunc(painted.Faces, func(f ButtonFace) bool { return f.Padding != nil }) {
			t.Errorf("%s: failed to keep the compact rail", name)
		}
	}
}

func TestSegmentPaddingImagesUseConcentricCapsules(t *testing.T) {
	d := new(Decorations)
	s := paddingSegments(d)
	s.Size, s.Selected = SegmentedComfortable, "a"
	gap := theme.Render(strings.Repeat(" ", 36), theme.Foreground, s.Surface, false)
	_, painted := d.Resolve(gap + "\n" + s.Layout(36).Lines[0] + "\n" + gap)
	if len(painted.Faces) != 3 {
		t.Fatalf("missing rail pieces: %+v", painted)
	}
	for _, cell := range []image.Point{{X: 10, Y: 24}, {X: 10, Y: 23}, {X: 16, Y: 36}} {
		for _, light := range []bool{false, true} {
			bg := func(c string) color.RGBA64 {
				return rgba64(theme.BackgroundForProfile(lipgloss.Color(c), colorprofile.TrueColor, light))
			}
			f := painted.Faces[0]
			w, h := f.Width*cell.X, cell.Y
			parts := f.AppendImages(nil, cell, colorprofile.TrueColor, light)
			if len(parts) != 4 {
				t.Fatal("expected two margins and two ends")
			}
			for _, part := range parts {
				if part.Height != 1 || part.Y == f.Y && part.X < f.X+8 && part.X+part.Width > f.X+4 {
					t.Fatal("covered native label cells")
				}
			}
			top, bottom := parts[0].Image, parts[3].Image
			for x := range w {
				for y := range h {
					if top.At(x, y) != bottom.At(x, 3*h-y-1) {
						t.Fatalf("uneven edges at %v (%d,%d)", cell, x, y)
					}
				}
			}
			parent, rail, chosen := bg(s.Surface), bg(theme.Raised), bg(theme.PrimaryButtonBackground)
			first, last := parts[1].Image, parts[2].Image
			if top.At(0, h-1) != parent || top.At(w-1, h-1) != rail || top.At(w/2, h-1) != chosen ||
				first.At(1, 3*h/2) != rail || first.At(cell.X-1, 3*h/2) != chosen || last.At(w-1, 3*h/2) != rail {
				t.Fatalf("expected the rail around the selection at %v, light=%v", cell, light)
			}
			var pad, rim int
			for y := range h {
				switch top.At(w/2, y) {
				case parent:
					pad++
				case rail:
					rim++
				}
			}
			if pad < h/2 || rim < 2 || rim > h/8 || h-pad <= rim {
				t.Fatalf("unexpected proportions at %v: margin %d rim %d", cell, h-pad, rim)
			}
			middle := painted.Faces[1].AppendImages(nil, cell, colorprofile.TrueColor, light)
			hover := painted.Faces[2].AppendImages(nil, cell, colorprofile.TrueColor, light)
			if len(middle) != 2 || len(hover) != 4 || hover[0].Image.At(w/2, h-1) != bg(theme.ButtonHoverBackground) {
				t.Fatal("idle and hovered segments lost their distinct fills")
			}
			for y := range h {
				if top.At(w-1, y) != middle[0].Image.At(0, y) || middle[0].Image.At(w-1, y) != hover[0].Image.At(0, y) {
					t.Fatal("broken rail between segments")
				}
			}
		}
	}
}
