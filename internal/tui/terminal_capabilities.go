package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
)

func (m *Model) updateTerminalCapabilities(msg tea.Msg) (cmd tea.Cmd) {
	before, pixel := m.capabilities, m.pixelSwitches
	if env, ok := msg.(tea.EnvMsg); ok {
		mode := terminal.AutoGlyphs
		switch strings.ToLower(env.Getenv("LAZYCLASH_SWITCH_STYLE")) {
		case "capsule":
			mode = terminal.Rounded
		case "pixel":
			mode = terminal.Square
		}
		m.pixelSwitches = mode == terminal.Square
		cmd = m.capabilities.Probe(env, mode, m.noColor)
	} else {
		cmd = m.capabilities.Update(msg)
	}
	if m.about != nil && before != m.capabilities {
		m.about.UseTerminal(m.capabilities)
	}
	// Draw locations and surfaces depend on both glyph coverage and the
	// pixel size, which can change without a resize in terminal cells.
	// A scheduled scroll will rebuild the canvas with these capabilities.
	if m.wheelFrame == nil && m.openingPaint.latest.IsZero() && m.screen != "" && (before != m.capabilities || pixel != m.pixelSwitches) {
		m.renderLayout()
	}
	return cmd
}

func (m *Model) graphicalSwitches() bool {
	return !m.pixelSwitches && !m.lowColor() && m.capabilities.CanRenderImages()
}

// Bubble Tea preserves cell backgrounds under transparent pixels. When
// semicircles are missing, use a plain track on the row's own background
// so the square ends of a colored pixel track cannot show through.
func (m *Model) plainSwitch() bool {
	return m.lowColor() || !m.capabilities.CapsuleGlyphs() && m.graphicalSwitches()
}
