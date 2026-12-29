package tui

import (
	"github.com/nelvko/lazyclash/internal/tui/pages/rules"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func searchClearID(id string) string {
	switch id {
	case "proxies.search":
		return "proxies.clear"
	case "conn.search":
		return "conn.clear"
	case "rules.search":
		return "rules.clear"
	case "logs.search":
		return "logs.reset-search"
	}
	return ""
}

func (m *Model) filterToolbarRows(width int) int {
	if m.page == "logs" {
		return m.logs.ToolbarRows(width, m.logControls())
	}
	// Measurement needs only the search state and count. Building the
	// proxy link resolver here would capture the entire root model on View.
	return (rules.View{Model: &m.rules, Idle: m.coreListIdle()}).ToolbarRows(width)
}

func (m *Model) searchControls() widget.ControlState {
	return widget.ControlState{Decorations: m.decorations, Icons: m.icons(), PointerFocus: m.pagePointer, Focus: m.focus, Hover: m.hover, Plain: m.lowColor(), Dim: m.dimPageControls(), Disabled: m.busy || m.quitting}
}
