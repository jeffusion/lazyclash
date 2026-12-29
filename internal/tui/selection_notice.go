package tui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/widget"
)

// A node switch may span many spinner ticks on a slow host. Between the
// write and its readback, the only activity on the list is the notification.
// Every change of message, layer or layout still takes the full render path.
func (m *Model) advanceSelectionNotice(from string) bool {
	n := &m.notification
	if m.page != "proxies" || n.operation.nodeReadback == nil || !m.busy ||
		n.source != m.notificationSource() || n.layoutPage != m.page || n.layoutWidth != m.width || n.layoutHeight != m.height ||
		len(n.Items) != 1 || n.Items[0].Kind != "working" || len(n.Overlays) != 1 || n.Overlays[0].ItemID != n.Items[0].ID ||
		m.ctrlQuit.waiting || m.wheelFrame != nil || m.inputLayer() != layerPage || m.tooltip.open != "" ||
		m.canvas == nil || m.canvas.key != m.canvasKey(m.screen) {
		return false
	}
	card := n.Overlays[0]
	to := m.spinner.View()
	x, y := card.Bounds.X+card.Spinner.X, card.Bounds.Y+card.Spinner.Y
	body, ok := replaceActivityFrame(card.Content, from, to, card.Spinner.X, card.Spinner.Y)
	if !ok {
		return false
	}
	screen, ok := replaceActivityFrame(m.screen, from, to, x, y)
	if !ok {
		return false
	}
	content, ok := replaceActivityFrame(m.canvas.content(), from, to, x, y)
	if !ok {
		return false
	}
	if m.icons() == widget.GraphicIcons && !m.capabilities.ReducedMotion() {
		i := slices.IndexFunc(m.painted.Icons, func(f widget.IconFace) bool { return f.X == x && f.Y == y })
		if i < 0 {
			return false
		}
		face, ok := m.iconSet.AdvanceSpinner(m.painted.Icons[i], from, to)
		if !ok {
			return false
		}
		m.painted.Icons = slices.Clone(m.painted.Icons)
		m.painted.Icons[i] = face
	}
	n.Overlays = slices.Clone(n.Overlays)
	n.Overlays[0].Content = body
	m.screen = screen
	m.canvas = &preparedCanvas{key: m.canvasKey(screen), content: func() string { return content }}
	return true
}

// MiniDot frames are one-cell glyphs. A coincidental match in a node name
// must never animate. Check the slot in each layer before replacing it.
func replaceActivityFrame(text, from, to string, x, y int) (string, bool) {
	left, right, found := strings.Cut(text, from)
	if !found || strings.Contains(right, from) || strings.Count(left, "\n") != y ||
		ansi.StringWidth(left[strings.LastIndexByte(left, '\n')+1:]) != x {
		return "", false
	}
	return left + to + right, true
}
