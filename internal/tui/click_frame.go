package tui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/tui/internal/notice"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/pages/proxies"
)

// A narrow mode button can turn into a navigation link after resize,
// or a sort button into a node's latency action. Keep the old hit regions
// only for clicks that were already read when the new frame went out.
type proxyClickView struct {
	scroll    int
	targets   []layout.Region
	directory *proxyClickDirectory
	tip       layout.Region
	cards     []notice.Overlay
}

func (m *Model) rememberProxyLayout(v tea.WindowSizeMsg) {
	if !m.arrival.sized || (m.width == v.Width && m.height == v.Height) ||
		m.page != "proxies" || m.inputLayer() != layerPage || m.about != nil {
		return
	}
	if m.outputPace.BeginResize() {
		m.proxyClick = m.proxyClickLayout()
		if m.proxyScroll != nil {
			// A resize can overtake an unconfirmed scroll. Its most
			// recent node indexes aren't safe to relocate by position.
			m.proxyClick.directory = nil
		}
	}
}

func (m *Model) proxyClickLayout() *proxyClickView {
	if r := m.routeMembers; r != nil && r.choices != nil {
		return r.choices
	}
	return &proxyClickView{
		scroll:    m.scroll,
		targets:   m.targets,
		directory: m.clickDirectory(),
		tip:       m.tooltip.bounds, cards: m.notification.Overlays,
	}
}

func targetIDAtPoint(hits []layout.Region, x, y int) string {
	for _, r := range hits {
		if r.Contains(x, y) {
			return r.ID
		}
	}
	return ""
}

// All pending views share the identity of their directory. Only an
// authoritative refresh needs to compare the underlying members.
type proxyClickDirectory struct {
	groups []controller.Group
	source app.ConfigSource
}

func (d *proxyClickDirectory) current(m *Model) bool {
	groups := m.snapshot.Groups
	return d != nil && d.source == m.snapshot.Source && len(d.groups) == len(groups) &&
		(len(groups) == 0 || &d.groups[0] == &groups[0])
}

func (m *Model) clickDirectory() *proxyClickDirectory {
	if !m.proxyDirectory.current(m) {
		m.proxyDirectory = &proxyClickDirectory{groups: m.snapshot.Groups, source: m.snapshot.Source}
	}
	return m.proxyDirectory
}

func (m *Model) refreshClickDirectory(next *app.Snapshot) {
	if d := m.proxyDirectory; d != nil {
		if (m.page == "proxies" || m.routeMembers != nil) && d.current(m) && m.snapshot.SameProxyTargets(next) {
			// A change to Now or latency doesn't invalidate an earlier press.
			d.groups = next.Groups
		} else {
			m.proxyDirectory = nil
		}
	}
}

func (shown *proxyClickView) sameDirectory(m *Model) bool {
	return shown.directory == m.proxyDirectory && shown.directory.current(m) && len(shown.directory.groups) != 0
}

// Sorting and filtering can exchange visible cards without changing the
// directory or scroll offset. Compare just the primary card positions.
// Hover controls and a sort that leaves the order intact need no receipt.
func (shown *proxyClickView) cardsMoved(m *Model) bool {
	next := func(hits []layout.Region) []layout.Region {
		for i := range hits {
			if !hits[i].PointerOnly && strings.HasPrefix(hits[i].ID, "node.") {
				return hits[i:]
			}
		}
		return nil
	}
	left, right := next(shown.targets), next(m.targets)
	for len(left) > 0 && len(right) > 0 {
		a, b := &left[0], &right[0]
		if a.ID != b.ID || a.X != b.X || a.Y != b.Y {
			return true
		}
		left, right = next(left[1:]), next(right[1:])
	}
	// Expanding the last visible group with members can leave every
	// existing card in place. Only track the newly revealed cards if
	// they would turn a pending header click into a node activation.
	for ; len(right) > 0; right = next(right[1:]) {
		for _, header := range shown.targets {
			if strings.HasPrefix(header.ID, "group.") && layout.Overlap(header, right[0]) {
				return true
			}
		}
	}
	return false
}

// A card can move between frames. A press on it must not reach a node
// underneath it, even if that node has the same position in both frames.
func (shown *proxyClickView) overlayClick(m *Model, k tea.MouseClickMsg) (covered, allowed bool) {
	if shown.tip.Contains(k.X, k.Y) {
		return true, false
	}
	for _, card := range shown.cards {
		if card.Bounds.Contains(k.X, k.Y) {
			current := m.notification.CardAt(k.X, k.Y)
			return true, current != nil && card.ItemID == current.ItemID &&
				targetIDAtPoint(card.Targets, k.X, k.Y) == targetIDAtPoint(current.Targets, k.X, k.Y)
		}
	}
	return false, false
}

func (m *Model) proxyResizeClick(k tea.MouseClickMsg) (tea.MouseClickMsg, bool) {
	shown := m.proxyClick
	if m.page != "proxies" || m.inputLayer() != layerPage || m.about != nil {
		return k, false
	}
	if covered, allowed := shown.overlayClick(m, k); covered {
		return k, allowed
	}
	id := targetIDAtPoint(shown.targets, k.X, k.Y)
	if id == "" {
		return k, false
	}
	// Group and node IDs contain indexes. A refresh can reuse the same
	// index for a different node.
	group := proxies.IsGroupFocus(id)
	if group && !shown.sameDirectory(m) {
		return k, false
	}
	if targetIDAtPoint(m.targets, k.X, k.Y) == id {
		return k, !m.notification.Covers(k.X, k.Y)
	}
	// Only relocate actions whose meaning is independent of the click
	// position. Scrollbars and text fields need the original coordinates.
	if !group && !strings.HasPrefix(id, "mode.") {
		return k, false
	}
	target, ok := layout.Find(m.targets, id)
	if !ok || target.PointerOnly {
		return k, false
	}
	k.X, k.Y = target.X+target.W/2, target.Y+target.H/2
	return k, targetIDAtPoint(m.targets, k.X, k.Y) == id &&
		!m.notification.Covers(k.X, k.Y) && !m.tooltip.covers(k.X, k.Y)
}

// Keep only hit regions, not rendered screens. A long backlog can evict
// an old layout. Never substitute a newer action in that case.
type proxyScrollViews struct {
	initial                     *proxyClickView
	first, last                 uint64
	views                       [32]*proxyClickView
	noticeID                    uint64
	retryFrame                  uint64
	selectedGroup, selectedNode string
}

const scrollNoticeKey = "proxies.list_changed"

func (m *Model) scrollNoticeIndex() int {
	return slices.IndexFunc(m.notification.Items, func(item notice.Item) bool { return item.Key == scrollNoticeKey })
}

func (h *proxyScrollViews) awaitingRetry() bool {
	return h.initial == nil && h.first == h.last
}

func (m *Model) dismissScrollNotice() bool {
	h := m.proxyScroll
	if h == nil || h.noticeID == 0 {
		return false
	}
	m.dismissNotificationID(h.noticeID)
	h.noticeID = 0
	return true
}

func (m *Model) clearProxyScroll() {
	m.dismissScrollNotice()
	m.proxyScroll = nil
}

func (m *Model) trackProxyScroll() bool {
	return m.page == "proxies" && m.capabilities.Remote() && m.outputPace.TrackScroll() &&
		m.inputLayer() == layerPage && m.about == nil
}

// The first few cursor steps can queue a screenful of focus changes
// before the viewport starts moving. Pace them from the first node.
func (m *Model) finishProxyInput(before *proxyClickView, stepped bool) {
	if m.routeMembers != nil || before == nil && m.proxyScroll == nil {
		return
	}
	if m.page != "proxies" || m.inputLayer() != layerPage || m.about != nil {
		m.clearProxyScroll()
		return
	}
	if m.wheelFrame != nil {
		return
	}
	if before != nil && (before.scroll != m.scroll ||
		stepped && proxies.IsGroupFocus(m.focus) && m.outputPace.ScrollReplying() ||
		before.directory != m.clickDirectory() || before.cardsMoved(m)) {
		if m.proxyScroll == nil {
			m.proxyScroll = &proxyScrollViews{initial: before}
		}
		if m.dismissScrollNotice() {
			m.renderLayout()
		}
		m.rememberProxyScroll()
	}
}

func (h *proxyScrollViews) visible(id uint64) *proxyClickView {
	if h.last == 0 || id < h.first {
		return h.initial
	}
	if id > h.last || h.last-id >= uint64(len(h.views)) {
		return nil
	}
	return h.views[id%uint64(len(h.views))]
}

func (h *proxyScrollViews) sameHit(m *Model, k tea.MouseClickMsg, target string, other, shown uint64) bool {
	matches := func(v *proxyClickView) bool {
		if v == nil || !v.sameDirectory(m) || targetIDAtPoint(v.targets, k.X, k.Y) != target {
			return false
		}
		covered, _ := v.overlayClick(m, k)
		return !covered
	}
	if !matches(h.visible(other)) {
		return false
	}
	// No replies: a scroll and its reversal can end where they
	// started while the terminal is still showing a different card.
	if other == 0 && h.first != 0 {
		for i := h.first; i < shown; i++ {
			if !matches(h.visible(i)) {
				return false
			}
		}
	}
	return true
}

func (m *Model) rememberProxyScroll() {
	h := m.proxyScroll
	if h == nil {
		return
	}
	h.last = m.outputPace.NextScroll()
	h.retryFrame = 0
	if h.first == 0 {
		h.first = h.last
	}
	h.views[h.last%uint64(len(h.views))] = m.proxyClickLayout()
}

// A press takes precedence over wheel deltas that the client hasn't
// seen yet. Only restore a matching action in the same proxy directory.
// Normal click handling still checks fragments, permissions and busy state.
func (m *Model) proxyScrollClick(k tea.MouseClickMsg) bool {
	if m.page != "proxies" || m.inputLayer() != layerPage || m.about != nil {
		return true
	}
	g := m.viewport()
	if k.X < g.X || k.X >= g.X+g.Width || k.Y < g.Y || k.Y >= g.Y+g.Height {
		return true
	}
	if id := m.proxyScroll.noticeID; id != 0 {
		if card := m.notification.CardAt(k.X, k.Y); card != nil && card.ItemID == id {
			return true // The notice itself can be dismissed without a report.
		}
	}
	// After an uncertain hit, a second click may still precede the
	// notice. A frame from before the notice must not count as a retry.
	id, before, ok := m.outputPace.ScrollAtPress(m.proxyScroll.retryFrame)
	shown := m.proxyScroll.visible(id)
	if !ok || shown == nil {
		m.flushWheel()
		return !proxies.IsGroupFocus(targetIDAtPoint(m.targets, k.X, k.Y))
	}
	if covered, allowed := shown.overlayClick(m, k); covered {
		return allowed
	}
	old := targetIDAtPoint(shown.targets, k.X, k.Y)
	if before != id && !m.proxyScroll.sameHit(m, k, old, before, id) {
		return false
	}
	if !proxies.IsGroupFocus(old) {
		m.flushWheel()
		return !proxies.IsGroupFocus(targetIDAtPoint(m.targets, k.X, k.Y))
	}
	if !shown.sameDirectory(m) || m.notification.Covers(k.X, k.Y) || m.tooltip.covers(k.X, k.Y) {
		return false
	}
	if shown.scroll == m.scroll && m.wheelFrame == nil {
		return old == targetIDAtPoint(m.targets, k.X, k.Y)
	}
	// Don't build the queued layout just to throw it away. The pending
	// timer is invalidated only after verifying the displayed action.
	next := m.scroll
	m.scroll = shown.scroll
	m.renderLayout()
	if targetIDAtPoint(m.targets, k.X, k.Y) == old && !m.notification.Covers(k.X, k.Y) && !m.tooltip.covers(k.X, k.Y) {
		m.wheelFrame = nil
		m.rememberProxyScroll()
		return true
	}
	m.scroll = next
	m.renderLayout()
	return false
}

// A double-click can straddle both the selection refresh and an
// unacknowledged repaint. Keep blocking the second press, but don't
// ask the user to switch to the very node they have just selected.
func (m *Model) repeatedSelection(k tea.MouseClickMsg) bool {
	h := m.proxyScroll
	if h.selectedNode == "" || !strings.HasPrefix(m.focus, "node.") || targetIDAtPoint(m.targets, k.X, k.Y) != m.focus {
		return false
	}
	_, group, node, ok := m.proxyFrame().AtFocus()
	return ok && group.Name == h.selectedGroup && node == h.selectedNode && group.Now == node
}

func (m *Model) proxyScrollMiss(k tea.MouseClickMsg) tea.Cmd {
	if m.busy || m.quitting || m.repeatedSelection(k) {
		return nil
	}
	n := &m.notification
	index := m.scrollNoticeIndex()
	manual := !m.outputPace.ScrollReplying()
	if h := m.proxyScroll; h.awaitingRetry() && index >= 0 && (!manual || h.noticeID != 0) {
		return nil
	}
	// Pointer motion and repeated presses can all precede the notice on a
	// buffered link. Without reports, use its close button as a visible
	// acknowledgement. Closing it never activates the underlying card.
	m.proxyScroll = &proxyScrollViews{}
	n.nextOperation++
	item := notice.Item{
		Operation: n.nextOperation, Key: scrollNoticeKey, Page: "proxies", Kind: "info",
		Message: m.tr(scrollNoticeKey), Remaining: notice.InfoDuration,
	}
	if manual {
		item.Message = m.tr("proxies.list_unconfirmed")
		item.Remaining = 0
	}
	n.Publish(item, index)
	if manual {
		m.proxyScroll.noticeID = n.Items[len(n.Items)-1].ID
	}
	m.renderLayout()
	m.rememberProxyScroll()
	if !manual {
		m.proxyScroll.retryFrame = m.proxyScroll.last
	}
	return m.syncNotificationTimers(time.Now())
}
