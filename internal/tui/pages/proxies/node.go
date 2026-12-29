package proxies

import (
	"fmt"
	"image"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func (m *Frame) DelayLabel(group, node string) (label, foreground string, testIcon bool) {
	return m.delayLabel(m.Testable(group, node), m.NodeTestState(group, node), m.Delay(group, node))
}

// CachedDelayLabel returns existing measurements only. A read-only picker
// never offers a test action, nor needs to resolve testability for every row.
func (m *Frame) CachedDelayLabel(group, node string) string {
	if m.Model.Latency.Obsolete {
		return ""
	}
	sample := m.Delay(group, node)
	if sample.Result.State == "" {
		return ""
	}
	label, _, _ := m.delayLabel(true, "", sample)
	return label
}

func (m *Frame) delayLabel(testable bool, state string, sample Measurement) (label, foreground string, testIcon bool) {
	if !testable {
		return "—", theme.Muted, false
	}
	switch state {
	case "testing", "queued":
		label, foreground := IconDelayQueued, theme.Muted
		if state == "testing" {
			label, foreground = m.Spinner, theme.ProxyNodeEmphasizedBlue
		}
		if sample.Last.Delay > 0 {
			label += " " + strconv.Itoa(sample.Last.Delay)
		}
		return label, foreground, false
	}
	r := sample.Result
	switch r.State {
	case "success":
		return strconv.Itoa(r.Delay), delayValueColor(r.Delay), false
	case "timeout":
		return m.tr("proxies.timeout"), theme.Error, false
	case "failed":
		return m.tr("proxies.test_failed"), theme.Error, false
	case "error":
		return m.tr("proxies.test_error"), theme.Warning, false
	default:
		return m.Icons.Glyph(widget.IconTest), theme.Muted, true
	}
}

func delayValueColor(ms int) string {
	if ms >= widget.SlowLatencyMS {
		return theme.Warning
	}
	return theme.Success
}

func proxyNodeForeground(foreground string, emphasized bool) string {
	if emphasized {
		switch foreground {
		case theme.Muted:
			return theme.ProxyNodeEmphasizedMeta
		case theme.ProxyCurrentMember:
			return theme.Foreground
		case theme.Accent:
			return theme.ProxyNodeEmphasizedBlue
		case theme.Error:
			return theme.ProxyNodeEmphasizedError
		case theme.Success:
			return theme.ProxyNodeEmphasizedFast
		case theme.Warning:
			return theme.ProxyNodeEmphasizedSlow
		}
	}
	return foreground
}

func (m *Frame) delayHistoryTooltip(history widget.LatencyHistory) string {
	return history.Tooltip(m.tr("tooltip.latencyHistory"), m.tr("proxies.timeout"), m.tr("proxies.test_failed"), m.Monochrome, func(ms int) string {
		color := theme.Error
		if ms > 0 {
			color = delayValueColor(ms)
		}
		return proxyNodeForeground(color, m.Theme == prefs.ThemeDark)
	})
}

type nodeLayout struct {
	history                        widget.LatencyHistory
	card, delay, reference         layout.Region
	delayLabel, delayColor         string
	referenceLabel                 string
	titleWidth, metaWidth          int
	delayEnabled, referenceEnabled bool
	testIcon, delayPending         bool
}

const NodeInset = 2 // The rail and keyboard focus marker occupy the left inset.

func (m *Frame) layoutNode(gi, ni, width, padding int) nodeLayout {
	const gap = 1
	group := m.Snapshot.Groups[gi]
	node := group.All[ni]
	rightPad := min(NodeInset, max(0, width-NodeInset))
	right := width - rightPad
	contentWidth := max(0, right-NodeInset)
	nodeLayout := nodeLayout{
		card:       layout.Region{ID: fmt.Sprintf("node.%d.%d", gi, ni), W: width, H: CardHeight(padding), TitleRow: uint8(padding + 1)},
		titleWidth: contentWidth, metaWidth: contentWidth,
	}
	if contentWidth < 2 {
		return nodeLayout
	}

	// Both rows end at the same inset. Keep the last five cells clickable
	// even for a single digit, without overlapping the name or metadata.
	layoutAction := func(label string) (padded string, textWidth, hitX int) {
		const actionWidth = 5
		label = layout.Crop(label, contentWidth/2)
		labelX := right - ansi.StringWidth(label)
		hitX = max(NodeInset, min(labelX, width-actionWidth))
		textEnd := min(labelX-gap, hitX)
		return strings.Repeat(" ", labelX-textEnd) + label, textEnd - NodeInset, hitX
	}

	testable := m.Testable(group.Name, node)
	sample := m.Delay(group.Name, node)
	state := m.NodeTestState(group.Name, node)
	nodeLayout.delayPending = state != ""
	value, color, testIcon := m.delayLabel(testable, state, sample)
	switching := m.Busy && m.Model.PendingGroup == group.Name && m.Model.PendingNode == node
	if switching {
		value, color, testIcon = m.tr("proxies.switching"), theme.Accent, false
	}
	if testIcon && ansi.StringWidth(value) > contentWidth/2 {
		value, testIcon = "", false
	}
	nodeLayout.testIcon = testIcon
	nodeLayout.delayColor = color
	half := padding + 1
	var start int
	nodeLayout.delayLabel, nodeLayout.titleWidth, start = layoutAction(value)
	nodeLayout.delay = layout.Region{
		ID: fmt.Sprintf("proxies.delay.%d.%d", gi, ni), X: start, W: width - start,
		H: half, TitleRow: uint8(half),
	}
	if nodeLayout.testIcon {
		nodeLayout.delay = nodeLayout.delay.WithTooltip("proxies.untested")
		nodeLayout.delay.Tooltip.Owner = nodeLayout.card.ID
	} else if state == "" && sample.History.Len() >= 2 {
		nodeLayout.history = sample.History
	}
	nodeLayout.card.W = nodeLayout.delay.X

	ready := m.Ready() && !m.Busy && !m.Quitting
	delaySupported := m.DelayBackend != nil
	nodeLayout.delayEnabled = ready && delaySupported && testable
	if m.canBrowseReference(group.Name, node) {
		nodeLayout.referenceLabel, nodeLayout.metaWidth, start = layoutAction(m.Icons.Glyph(IconEnterGroup))
		nodeLayout.reference = layout.Region{
			ID: fmt.Sprintf("proxies.reference.%d.%d", gi, ni), X: start, Y: half,
			W: width - start, H: half, TitleRow: 1,
		}
		nodeLayout.reference = nodeLayout.reference.WithTooltip("tooltip.openGroup")
		nodeLayout.referenceEnabled = ready
		nodeLayout.card.W = min(nodeLayout.card.W, nodeLayout.reference.X)
	}
	return nodeLayout
}

func (n *nodeLayout) title(name, groupType, metaColor, surface string) string {
	const gap = "  "
	nameWidth := n.titleWidth
	suffix := ""
	if groupType != "" {
		// Keep the type whole when at least four cells (or the full short
		// name) remain. A very narrow card gives the name priority.
		room := nameWidth - len(gap) - ansi.StringWidth(groupType)
		if room >= min(4, ansi.StringWidth(name)) {
			nameWidth = room
			suffix = theme.Render(gap+groupType, metaColor, surface, false)
		}
	}
	shown := layout.Crop(name, nameWidth)
	if shown != "" && shown != name {
		y := int(n.card.TitleRow) - 1
		n.card.Tooltip = layout.Tooltip{
			Owner: n.card.ID, Text: name,
			TextAnchor: image.Rect(NodeInset, y, NodeInset+ansi.StringWidth(shown), y+1),
		}
	}
	label := lipgloss.NewStyle().Bold(true).Render(shown) + suffix
	return theme.Render(layout.Pad(label, n.titleWidth), theme.Foreground, surface, false)
}

func (m *Frame) Node(gi, ni, width int) layout.Block {
	return m.node(gi, ni, width, false)
}

// A bottom edge in the shared spacer is decorative. Keep the hit regions
// and both text rows inside the original card.
func (m *Frame) node(gi, ni, width int, extendBottom bool) layout.Block {
	padding := m.CardPadding()
	g := m.Snapshot.Groups[gi]
	node := g.All[ni]
	nodeLayout := m.layoutNode(gi, ni, width, padding)
	id := nodeLayout.card.ID
	if nodeLayout.delayEnabled && nodeLayout.history.Len() > 0 {
		nodeLayout.delay.Tooltip = layout.Tooltip{Owner: id, Text: m.delayHistoryTooltip(nodeLayout.history)}
	}
	selected := g.Now == node && g.Type != "LoadBalance" && g.Type != "Relay"
	bodyHovered := m.Hover == id
	// Both inline actions count as card hover without raising the surface.
	cardHovered := CardFocus(m.Hover) == id
	focused := CardFocus(m.PointerFocus.Keyboard(m.Focus)) == id
	dark := m.Theme == prefs.ThemeDark
	surface := theme.GridCardBackground
	if selected {
		surface = theme.ProxyNodeSelectedBackground
	} else if bodyHovered {
		surface = theme.Raised
		if !dark {
			surface = theme.ButtonHoverBackground
		}
	}
	emphasized := dark && (selected || bodyHovered)
	prefix := proxyFocusMarker(focused)
	centered := padding > 0 && m.ScaledText && !m.Dim
	rail := widget.NoRail
	if selected {
		rail = widget.RailLeft
		// A right rail can end in a quadrant without needing a third
		// color in the compact grid's half-row spacer.
		textOnly := m.Shape.Decorations == nil && !m.Plain && !m.Dim
		if padding > 0 || (textOnly && m.Height > denseMaxHeight) {
			rail = widget.RailRight
		}
	}
	edge := rail.Cell(surface)
	delayColor := proxyNodeForeground(nodeLayout.delayColor, emphasized)
	if !nodeLayout.testIcon && nodeLayout.delayEnabled && !nodeLayout.delayPending && m.Hover == nodeLayout.delay.ID && !m.Plain && !m.Dim {
		nodeLayout.delayLabel = lipgloss.NewStyle().Bold(true).Render(nodeLayout.delayLabel)
	}
	metaColor := proxyNodeForeground(theme.Muted, emphasized)
	groupType, detail, isMember := m.nodeMeta(g.Name, node)
	line := edge + theme.Render(prefix, theme.Focus, surface, false) + nodeLayout.title(layout.Clean(node), groupType, metaColor, surface)
	if nodeLayout.testIcon {
		if focused || cardHovered {
			color := theme.Muted
			if nodeLayout.delayEnabled && m.Hover == nodeLayout.delay.ID {
				color = theme.Accent
			}
			slot := layout.Pad(nodeLayout.delayLabel, nodeLayout.delay.W)
			icon := m.Shape.Decorations.Icon(strings.TrimSpace(nodeLayout.delayLabel), slot, color)
			line += theme.Render(icon, color, surface, false)
		}
	} else if nodeLayout.delayLabel != "" {
		label := nodeLayout.delayLabel
		if nodeLayout.delayPending {
			label = m.Shape.Decorations.SpinnerPrefix(label, m.Spinner, delayColor)
		}
		line += theme.Render(label, delayColor, surface, false)
	}
	if isMember {
		metaColor = proxyNodeForeground(theme.ProxyCurrentMember, emphasized)
	}
	arrowColor := theme.ProxyReferenceArrow
	switch {
	case nodeLayout.referenceEnabled && m.Hover == nodeLayout.reference.ID:
		arrowColor = theme.Accent
	case nodeLayout.referenceEnabled && focused:
		arrowColor = theme.Foreground
	case cardHovered:
		arrowColor = theme.Muted
	}
	meta, foot := nodeLayout.metadata(m.Shape.Decorations, detail, metaColor, arrowColor, surface, centered)
	height := CardHeight(padding)
	if extendBottom {
		height++
	}
	b := layout.Block{Lines: make([]string, height)}
	b.Lines[padding] = theme.Render(layout.Pad(line, width), theme.Foreground, surface, false)
	b.Lines[padding+1] = theme.Render(layout.Pad(edge+meta, width), theme.Foreground, surface, false)
	switch {
	case padding > 0 && m.Dim:
		// The monochrome backdrop turns block characters into solid text.
		blank := strings.Repeat(" ", width)
		b.Lines[0], b.Lines[len(b.Lines)-1] = blank, blank
	case padding > 0:
		b.Lines[0] = m.Shape.Decorations.GridTop(width, surface, rail)
		if centered {
			// OSC 66 moves the second line halfway into the last row.
			last := theme.Render(layout.Pad(edge+foot, width), theme.Foreground, surface, false)
			b.Lines[padding+2] = m.Shape.Decorations.GridBottom(last, width, surface, rail)
		} else {
			b.Lines[padding+2] = m.Shape.Decorations.GridRowGap(width, surface, rail)
		}
	case !m.Dim && !m.Plain:
		b.Lines[0] = m.Shape.Decorations.CompactGridRow(b.Lines[0], surface, selected, true)
		if extendBottom {
			b.Lines[2] = m.Shape.Decorations.GridRowGap(width, surface, rail)
		} else {
			b.Lines[1] = m.Shape.Decorations.CompactGridRow(b.Lines[1], surface, selected, false)
		}
	}
	b.Targets = nodeLayout.targets(width)
	return b
}

// The last two rows remain one interaction area. Include the insets so
// odd-length runs can use a spare column without shifting the text or icon.
func (n *nodeLayout) metadata(d *widget.Decorations, detail, color, arrowColor, surface string, centered bool) (string, string) {
	label := " " + layout.Pad(layout.Clean(detail), n.metaWidth)
	slot := layout.Pad(n.referenceLabel, n.reference.W)
	var foot string
	if centered {
		if slot == "" {
			label += " "
		} else if len(slot) >= 3 && slot[0] == ' ' && slot[len(slot)-1] == ' ' {
			// Keep the arrow centered in its original five-column target.
			label += " "
			slot = slot[1 : len(slot)-1]
		}
		label, foot = terminal.CenteredText(label)
	}
	meta := theme.Render(label, color, surface, false)
	if slot != "" {
		glyph := strings.TrimSpace(n.referenceLabel)
		if centered {
			top, bottom := terminal.CenteredText(slot)
			top, bottom = d.CenteredIcon(glyph, top, bottom, arrowColor)
			slot, foot = top, foot+bottom
		} else {
			slot = d.Icon(glyph, slot, arrowColor)
		}
		meta += theme.Render(slot, arrowColor, surface, false)
	}
	return meta, foot
}

func (n *nodeLayout) targets(width int) []layout.Region {
	// Keep the primary region first for keyboard navigation. The remaining
	// cells select the card, except for the two inline actions.
	targets := make([]layout.Region, 1, 4)
	targets[0] = n.card
	// The lower right remains selectable on ordinary nodes. An unavailable
	// action keeps its own cells inert instead of falling through to selection.
	half := n.card.H / 2
	addAction := func(action layout.Region, y int, enabled bool) {
		end := width
		if action.W > 0 {
			end = action.X
		}
		if x := n.card.W; x < end {
			targets = append(targets, layout.Region{ID: n.card.ID, X: x, Y: y, W: end - x, H: half, PointerOnly: true})
		}
		if enabled {
			targets = append(targets, action)
		}
	}
	addAction(n.delay, 0, n.delayEnabled)
	addAction(n.reference, half, n.referenceEnabled)
	return targets
}
