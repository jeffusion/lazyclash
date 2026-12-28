package widget

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

const TooltipIcon = "ⓘ"

func (s ControlState) TooltipLabel(b layout.Tooltip, label string, width int, interactive bool) layout.Block {
	width = max(1, width)
	icon := ansi.Truncate(s.Icons.Slot(TooltipIcon), width, "")
	iconWidth := ansi.StringWidth(icon)
	// Reflow only the final line if its label and help slot cannot fit
	// together. Earlier lines can still use the full width.
	lines := strings.Split(lipgloss.Wrap(label, width, "/"), "\n")
	last := len(lines) - 1
	if room := width - 1 - iconWidth; ansi.StringWidth(lines[last]) > room {
		if room >= 2 {
			tail := lipgloss.Wrap(lines[last], room, "/")
			lines = append(lines[:last], strings.Split(tail, "\n")...)
		} else {
			// A wide character, space and icon cannot share this line.
			lines = append(lines, "")
		}
		last = len(lines) - 1
	}
	x := ansi.StringWidth(lines[last])
	if x > 0 {
		lines[last] += " "
		x++
	}
	iconColor := theme.Muted
	if s.Hover == b.ID() {
		iconColor = theme.Accent
	}
	if !s.Dim && !s.Plain && iconWidth == s.Icons.SlotWidth(TooltipIcon) {
		icon = s.Decorations.Icon(TooltipIcon, icon, iconColor)
	}
	lines[last] += theme.Render(icon, iconColor, s.Surface, s.Dim)
	for y, line := range lines {
		lines[y] = theme.Render(line, theme.Foreground, s.Surface, s.Dim)
	}
	block := layout.Block{Lines: lines}
	// Only the screen layout collects pointer targets. Keyboard navigation
	// measures the same labels without adding a stop for the icon.
	if interactive {
		block.Targets = []layout.Region{{ID: b.ID(), Tooltip: b, X: x, Y: last, W: iconWidth, H: 1}}
	}
	return block
}
