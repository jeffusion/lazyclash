package widget

import (
	"image"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

// GridRail is the extent of a selected card's stripe in the first cell.
type GridRail uint8

const (
	NoRail GridRail = iota
	RailLeft
	RailRight
)

// Cell retains the selection marker when colors are stripped.
func (r GridRail) Cell(surface string) string {
	switch r {
	case RailLeft:
		return theme.Render("▌", theme.Accent, surface, false)
	case RailRight:
		return theme.Render("▌", theme.Background, theme.Accent, false)
	default:
		return theme.Render(" ", theme.Accent, surface, false)
	}
}

type gridEdgeKind uint8

const (
	halfEdge gridEdgeKind = iota
	gapEdge
	compactEdge
	fullEdge
)

type GridCorner struct {
	X, Y, Width int
	surface     string
	rail        GridRail
	top, left   bool
	kind        gridEdgeKind
}

// GridEdge fills the half of the padding row next to the card.
func (d *Decorations) GridEdge(width int, surface string, rail GridRail, top bool) string {
	return d.gridEdge(width, surface, rail, top, halfEdge)
}

// GridTop fills the lower half of a node card's top padding row.
func (d *Decorations) GridTop(width int, surface string, rail GridRail) string {
	return d.gridEdge(width, surface, rail, true, gapEdge)
}

// GridRowGap fills the upper half of the bottom padding or compact spacer.
func (d *Decorations) GridRowGap(width int, surface string, rail GridRail) string {
	if rail == RailLeft && d == nil {
		// A left rail shares the cell with the card and the gutter.
		// Only a graphic corner can paint all three colors.
		rail = NoRail
	}
	return d.gridEdge(width, surface, rail, false, gapEdge)
}

// Register the two sides separately so an overlay can clip either.
func (d *Decorations) gridEdge(width int, surface string, rail GridRail, top bool, kind gridEdgeKind) string {
	if width < 1 {
		return ""
	}
	fill, stripe, rightStripe := "▀", "▘", "▝"
	if top {
		fill, stripe, rightStripe = "▄", "▖", "▗"
	}
	start := ""
	if rail != NoRail {
		if rail == RailRight {
			stripe = rightStripe
		}
		start = theme.Render(stripe, theme.Accent, theme.Background, false)
		width--
	}
	bar := func(n int) string {
		if n == 0 {
			return ""
		}
		return theme.Render(strings.Repeat(fill, n), surface, theme.Background, false)
	}
	if d == nil || width < 3 {
		return start + bar(width)
	}
	leftFill, rightFill := 1, 1
	if kind == gapEdge {
		// Terminals distribute spare pixels differently across block glyphs.
		// Draw the entire gutter to avoid a step where it meets the arc.
		leftFill, rightFill = width/2, width-width/2
	}
	leftWidth := leftFill
	if rail != NoRail {
		leftWidth++
	}
	left := d.mark(start+bar(leftFill), func(out *Painted, x, y int) {
		out.Corners = append(out.Corners, GridCorner{X: x, Y: y, Width: leftWidth, surface: surface, rail: rail, top: top, left: true, kind: kind})
	})
	right := d.mark(bar(rightFill), func(out *Painted, x, y int) {
		out.Corners = append(out.Corners, GridCorner{X: x, Y: y, Width: rightFill, surface: surface, top: top, kind: kind})
	})
	return left + bar(width-leftFill-rightFill) + right
}

// GridBottom rounds only the two outermost columns. A scaled block can
// start in the second column, even when the first glyph there is a space.
func (d *Decorations) GridBottom(line string, width int, surface string, rail GridRail) string {
	if d == nil || width < 4 {
		return line
	}
	return d.mark(line, func(out *Painted, x, y int) {
		out.Corners = append(out.Corners,
			GridCorner{X: x, Y: y, Width: 1, surface: surface, rail: rail, left: true, kind: fullEdge},
			GridCorner{X: x + width - 1, Y: y, Width: 1, surface: surface, kind: fullEdge})
	})
}

// CompactGridRow rounds only the rail and the last padding cell. Verify the
// margins before marking, since a very narrow card may need them for text.
func (d *Decorations) CompactGridRow(line, surface string, selected, top bool) string {
	if d == nil {
		return line
	}
	plain := ansi.Strip(line)
	width := ansi.StringWidth(plain)
	if width < 6 || !strings.HasSuffix(plain, " ") {
		return line
	}
	marker, rail := " ", NoRail
	if selected {
		marker, rail = "▌", RailLeft
	}
	if !strings.HasPrefix(plain, marker) {
		return line
	}
	return d.mark(line, func(out *Painted, x, y int) {
		out.Corners = append(out.Corners,
			GridCorner{X: x, Y: y, Width: 1, surface: surface, rail: rail, top: top, left: true, kind: compactEdge},
			GridCorner{X: x + width - 1, Y: y, Width: 1, surface: surface, top: top, kind: compactEdge})
	})
}

// Keep the opposite arc outside the piece, even when the two sides meet.
// Small corners share the same panel size across different card widths.
func (c GridCorner) Image(cell image.Point, profile colorprofile.Profile, light bool) PanelImage {
	p := NewPanelImage(image.Pt(max(4, c.Width+2), 2), cell, c.surface, theme.Background, "", profile, light)
	switch c.kind {
	case compactEdge:
		p.radius *= .72
	case halfEdge, gapEdge:
		// The top half-block owns the extra pixel on odd-height cells.
		// Match the adjacent ▄ and ▀ instead of rounding both ends down.
		p.inset.Y = cell.Y / 2
		if c.top {
			p.inset.Y = cell.Y - p.inset.Y
		}
	}
	p.radius = min(p.radius, float64(cell.Y/2))
	if c.rail != NoRail {
		p = p.WithRail(cell.X/2, theme.ForegroundForProfile(lipgloss.Color(theme.Accent), profile, light))
		if c.rail == RailRight {
			p.inset.X, p.railEnd = p.railEnd, cell.X
			if c.kind == fullEdge || c.kind == gapEdge {
				// Keep both left arcs within the half-column stripe.
				p.radius = min(p.radius, float64(cell.X-p.inset.X))
			}
		}
	}
	x, y := 0, 0
	if !c.left {
		x = p.size.X - c.Width*cell.X
	}
	if !c.top {
		y = cell.Y
	}
	return p.Piece(image.Rect(x, y, x+c.Width*cell.X, y+cell.Y))
}
