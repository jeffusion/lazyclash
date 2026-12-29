package widget

import (
	"cmp"

	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func GridDragDirection(from, to, columns int) string {
	dx, dy := cmp.Compare(to%columns, from%columns), cmp.Compare(to/columns, from/columns)
	arrows := [3][3]string{
		{"↖", "↑", "↗"},
		{"←", "", "→"},
		{"↙", "↓", "↘"},
	}
	return arrows[dy+1][dx+1]
}

// DragGripWidth is the title inset occupied by the grip and its trailing
// spacer. Keep it at two cells in every icon mode so a title never shifts when
// the icon family changes.
func (icons Icons) DragGripWidth() int {
	return max(2, icons.SlotWidth(IconGrip))
}

func (icons Icons) DragGrip(d *Decorations, width int, active, hovered bool, background string, dim bool) string {
	if !active && !hovered {
		return ""
	}
	color := theme.Muted
	if active {
		color = theme.Accent
	}
	// A profile may use the second grip cell for its keyboard marker.
	// Fit the text first so the narrower graphic is still a complete mark.
	slot := ansi.Truncate(icons.Slot(IconGrip), width, "")
	return theme.Render(d.Icon(IconGrip, slot, color), color, background, dim)
}

// Paint the arrow in the existing gap on the side the pointer enters from.
// The target starts at its title and extends through the last content row.
func (s ControlState) PaintGridDropArrow(block *layout.Block, width int, target layout.Region, dropID, direction string) {
	if target.W == 0 {
		return
	}
	mark := s.Icons.Glyph(direction)
	drop := layout.Region{ID: dropID, Y: target.Y, W: 1, H: 1}
	diagonal := false
	switch direction {
	case "→":
		drop.X, drop.W, mark = target.X-2, 2, mark+" "
	case "←":
		drop.X, drop.W, mark = target.X+target.W, 2, " "+mark
	case "↓":
		drop.X, drop.Y = target.X+(target.W-1)/2, target.Y-1
	case "↑":
		drop.X, drop.Y = target.X+(target.W-1)/2, target.Y+target.H
	case "↙", "↘", "↖", "↗":
		diagonal = true
		drop.Y = target.Y - 1
		if direction == "↖" || direction == "↗" {
			drop.Y = target.Y + target.H
		}
		if direction == "↙" || direction == "↖" {
			drop.X = target.X + target.W
		} else {
			drop.X = target.X - 1
		}
	default:
		return
	}
	if drop.X < 0 || drop.X+drop.W > width || drop.Y < 0 || drop.Y >= len(block.Lines) {
		return
	}
	line := layout.Pad(block.Lines[drop.Y], width)
	mark = s.Decorations.Icon(direction, mark, theme.Focus)
	block.Lines[drop.Y] = ansi.Cut(line, 0, drop.X) + theme.Render(mark, theme.Focus, s.Surface, s.Dim) + ansi.Cut(line, drop.X+drop.W, width)
	if direction == "↑" {
		// Keep the last target row and the arrow reachable.
		drop.Y--
		drop.H++
	}
	if diagonal {
		// A pointer can approach a corner horizontally or vertically first.
		// Keep the two columns straddling the target edge active up to the arrow.
		drop.X = min(drop.X, target.X+target.W-1)
		drop.W = 2
		top := min(target.Y, drop.Y)
		drop.H, drop.Y = max(target.Y, drop.Y)-top+1, top
	}
	block.Targets = append(block.Targets, drop)
}
