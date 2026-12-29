package document

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/lipgloss/v2"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

const TextareaInset = 2

func TextareaLines(area *textarea.Model, background string, width, rows int) []string {
	styleTextarea(area, background, width, area.LineCount(), 0)
	area.SetHeight(rows)
	lines := strings.Split(area.View(), "\n")
	for i, line := range lines {
		lines[i] = textareaLine(line, background)
	}
	return lines
}

func styleTextarea(area *textarea.Model, background string, width, lineCount, first int) {
	base := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.Foreground)).
		Background(lipgloss.Color(background)).Padding(0, TextareaInset)
	muted := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.Muted))
	state := textarea.StyleState{
		Base:             base,
		Placeholder:      muted,
		LineNumber:       muted,
		CursorLineNumber: muted,
		Selection:        lipgloss.NewStyle().Background(lipgloss.Color(theme.SelectionBackground)),
	}
	focused := state
	focused.CursorLineNumber = lipgloss.NewStyle().Foreground(lipgloss.Color(theme.Accent))
	if first != 0 {
		renumber := func(label string) string {
			n, err := strconv.Atoi(strings.TrimSpace(label))
			if err != nil {
				return label
			}
			return fmt.Sprintf(" %*d ", len(label)-2, n+first)
		}
		state.LineNumber = state.LineNumber.Transform(renumber)
		state.CursorLineNumber = state.CursorLineNumber.Transform(renumber)
		focused.LineNumber = state.LineNumber
		focused.CursorLineNumber = focused.CursorLineNumber.Transform(renumber)
	}
	area.SetStyles(textarea.Styles{Focused: focused, Blurred: state, Cursor: textarea.CursorStyle{Color: lipgloss.Color(theme.Focus)}})
	if area.ShowLineNumbers {
		// Bubbles uses MaxHeight for both line-number width and the Enter guard.
		area.MaxHeight = 99
		for lineCount >= area.MaxHeight && area.MaxHeight < MaxLines {
			area.MaxHeight = min(MaxLines, area.MaxHeight*10+9)
		}
	}
	area.SetWidth(width)
}

func textareaLine(line, background string) string {
	// Viewport filler cells after an ANSI reset need the editor's background.
	return theme.Render(line, theme.Foreground, background, false)
}
