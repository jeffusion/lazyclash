package tui

import (
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

// Only a rendered remote picker records hit regions. A burst may start
// while the cursor is still moving within the first page of options.
func (m *Model) trackMemberScroll() bool {
	return m.routeMembers != nil && m.routeMembers.choices != nil
}

// The overview member picker can switch the same proxies as the grid.
// A cursor step inside its visible rows does not move the mouse actions.
// Retain just those rows when the list scrolls, resizes or is filtered.
func (m *Model) trackMemberChoices(base string) string {
	r := m.routeMembers
	options := m.menu.OptionTargets()
	h := m.proxyScroll
	if r.choices == nil || !slices.Equal(r.choices.targets, options) || h != nil && h.last == 0 {
		before := r.choices
		r.choices = &proxyClickView{targets: options, directory: m.clickDirectory()}
		r.retry, r.offerAck = false, false
		if before != nil {
			if h == nil {
				m.proxyScroll = &proxyScrollViews{initial: before}
			}
			m.rememberProxyScroll()
		}
	}
	r.ack = layout.Region{}
	if !r.retry {
		return base
	}

	// Menus obscure notifications. Keep the retry hint beside the
	// options without moving any rows or hiding the search field.
	b := m.menu.Bounds()
	message := m.tr("proxies.menu_changed")
	manual := h != nil && (r.offerAck || !m.outputPace.ScrollReplying())
	if manual {
		message = m.tr("proxies.menu_unconfirmed")
	}
	line := layout.Crop(" "+message+" ", m.width)
	width := min(m.width, max(b.W, ansi.StringWidth(line)))
	x, y := min(b.X, m.width-width), b.Y+b.H
	if b.Y > 0 && (y >= m.height || y == m.menu.Anchor().Y) {
		y = b.Y - 1
	}
	if y >= m.height {
		return base
	}
	fg, bg := theme.Foreground, theme.Raised
	if manual {
		fg, bg = theme.Panel, theme.Accent
		r.ack = layout.Region{X: x, Y: y, W: width, H: 1}
	}
	return layout.Overlay(base, theme.Render(layout.Pad(line, width), fg, bg, false), x, y, m.width, m.height)
}

func (m *Model) memberClick(k tea.MouseClickMsg) widget.MenuResult {
	r, h := m.routeMembers, m.proxyScroll
	if r.ack.Contains(k.X, k.Y) {
		r.retry, r.offerAck = false, false
		m.clearProxyScroll()
		return widget.MenuResult{}
	}
	if h == nil || targetIDAtPoint(r.choices.targets, k.X, k.Y) == "" {
		return m.menu.Mouse(k)
	}
	id, other, ok := m.outputPace.ScrollAtPress(h.retryFrame)
	if shown := h.visible(id); ok && shown != nil {
		action := targetIDAtPoint(shown.targets, k.X, k.Y)
		if other == id || h.sameHit(m, k, action, other, id) {
			if result := m.menu.ChooseID(action); result.Closed {
				return result
			}
		}
	}
	if !r.retry {
		r.retry = true
		m.proxyScroll = &proxyScrollViews{}
		m.rememberProxyScroll()
		m.proxyScroll.retryFrame = m.proxyScroll.last
	} else {
		// A terminal can stop responding after discovery. Offer a
		// separate acknowledgement on an unsuccessful retry, without
		// waiting for the link to time out. Never count a double click.
		r.offerAck = true
	}
	return widget.MenuResult{}
}
