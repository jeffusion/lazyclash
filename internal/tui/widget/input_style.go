package widget

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"

	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

// StyleInput replaces Bubbles' independent default palette, including its
// placeholder, suggestion and cursor styles. Input geometry stays unchanged.
func StyleInput(input *textinput.Model, background string, invalid bool) {
	style := func(fg string) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(background))
	}
	s := textinput.Styles{}
	s.Blurred = textinput.StyleState{Text: style(theme.Foreground), Placeholder: style(theme.Muted), Suggestion: style(theme.Muted), Prompt: style(theme.Muted)}
	s.Focused = s.Blurred
	s.Focused.Prompt = style(theme.Focus)
	if invalid {
		s.Focused.Prompt, s.Blurred.Prompt = style(theme.Error), style(theme.Error)
	}
	s.Cursor = textinput.CursorStyle{Color: lipgloss.Color(theme.Focus), Blink: true}
	input.SetStyles(s)
}

// FieldFrame reserves only the border cells. The text editor, selection,
// cursor, trailing actions and their hit regions stay in the text layer.
type FieldFrame struct {
	X, Y, Width, Height int
	Surface, Edge       string
}

// Mark only the top rule. This avoids nesting layout marks around the
// editing row, which may contain other controls.
func (d *Decorations) InputFrame(lines []string, width int, edge, surface string) []string {
	rows := InputFrame(lines, width, edge, surface)
	if d != nil && width >= 4 && len(rows) >= 3 {
		h := len(rows)
		rows[0] = d.mark(rows[0], func(out *Painted, x, y int) {
			out.Frames = append(out.Frames, FieldFrame{x, y, width, h, surface, edge})
		})
	}
	return rows
}

func InputFrame(lines []string, width int, edge, surface string) []string {
	if width < 4 {
		var out []string
		for _, line := range lines {
			out = append(out, layout.Crop(line, width))
		}
		return out
	}
	rows := []string{theme.Render("╭"+strings.Repeat("─", width-2)+"╮", edge, surface, false)}
	for _, line := range lines {
		rows = append(rows, theme.Render("│ "+layout.Pad(line, width-4)+" │", edge, surface, false))
	}
	return append(rows, theme.Render("╰"+strings.Repeat("─", width-2)+"╯", edge, surface, false))
}

// NewTextInput creates a single-line address or version editor whose cursor
// is positioned by the terminal program.
func NewTextInput(placeholder string) textinput.Model {
	v := textinput.New()
	v.SetVirtualCursor(false)
	v.CharLimit = 8192
	StyleInput(&v, theme.InputBackground, false)
	v.Placeholder = placeholder
	return v
}
