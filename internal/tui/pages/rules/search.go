package rules

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/tui/internal/configsearch"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

type ruleSearch struct {
	query string
	widget.MatchOptions
}

// Only accepted data and the matching options change the ordered list. Each
// result is read-only so copies of Model can safely share it.
type List struct {
	first       *controller.Rule
	count       int
	ready       bool
	search      ruleSearch
	Rows        []*controller.Rule
	positions   map[int]int
	NumberWidth int
	MatchErr    error
}

func (m *Model) ready(idle bool) bool {
	return m.Received && m.Snapshot.State == "ready" && !idle
}

func (m *Model) List(idle bool) *List {
	source := m.Snapshot.Rules
	var first *controller.Rule
	if len(source) > 0 {
		first = &source[0]
	}
	search := ruleSearch{strings.TrimSpace(m.Search.Value()), m.MatchOptions}
	ready := m.ready(idle)
	if list := m.list; list != nil && list.first == first && list.count == len(source) && list.ready == ready && list.search == search {
		return list
	}

	list := &List{first: first, count: len(source), ready: ready, search: search, NumberWidth: 1}
	match, err := configsearch.Matcher(search.query, search.MatchOptions)
	list.MatchErr = err
	if ready && err == nil {
		maxIndex := 0
		for i := range source {
			rule := &source[i]
			maxIndex = max(maxIndex, rule.Index)
			if search.query != "" {
				row := configsearch.Row{Kind: rule.Type, Value: rule.Payload, Target: rule.Proxy, Index: rule.Index}
				if !match(row) {
					continue
				}
			}
			// Keep the snapshot immutable. A result only needs one pointer
			// per match, even when most of a large ruleset matches.
			if list.Rows == nil {
				list.Rows = make([]*controller.Rule, 0, len(source))
			}
			list.Rows = append(list.Rows, rule)
		}
		list.NumberWidth = len(strconv.Itoa(maxIndex + 1))
		// In effective order even a sparse filter can use binary search.
		// Only an out-of-order response needs a separate index.
		if !slices.IsSortedFunc(list.Rows, func(a, b *controller.Rule) int { return cmp.Compare(a.Index, b.Index) }) {
			list.positions = make(map[int]int, len(list.Rows))
			for i, rule := range list.Rows {
				list.positions[rule.Index] = i
			}
		}
	}
	m.compact = compactRuleRows{}
	m.list = list
	return list
}

func ID(rule controller.Rule) string {
	return "rule." + strconv.Itoa(rule.Index)
}

func (list *List) position(index string) (int, bool) {
	n, err := strconv.Atoi(index)
	if err != nil || strconv.Itoa(n) != index {
		return 0, false
	}
	if list.positions != nil {
		i, found := list.positions[n]
		return i, found
	}
	return slices.BinarySearchFunc(list.Rows, n, func(rule *controller.Rule, n int) int { return cmp.Compare(rule.Index, n) })
}

func (list *List) targetPosition(id string) (int, bool) {
	index, ok := strings.CutPrefix(id, "rule.")
	if !ok {
		return 0, false
	}
	return list.position(index)
}

func (list *List) Position(identity string) (int, bool) {
	if identity == "" {
		return 0, false
	}
	index, _, _ := strings.Cut(identity, "\x00")
	position, found := list.position(index)
	if !found || Identity(*list.Rows[position]) != identity {
		return 0, false
	}
	return position, true
}
