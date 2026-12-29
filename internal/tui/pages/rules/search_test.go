package rules

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
)

func BenchmarkRuleSearch50000(b *testing.B) {
	m := New(i18n.New(i18n.English))
	m.Received, m.Snapshot.State = true, "ready"
	for i := range 50000 {
		host := "edge"
		if i%5 == 0 {
			host = "region"
		}
		m.Snapshot.Rules = append(m.Snapshot.Rules, controller.Rule{
			Index: i, Type: "DomainSuffix", Payload: fmt.Sprintf("%s-%05d.example.invalid", host, i), Proxy: "DIRECT",
		})
	}
	for _, query := range []string{"example", "edge", "region", "0099", "missing", "index:2222"} {
		b.Run(query, func(b *testing.B) {
			m.Search.SetValue(query)
			b.ReportAllocs()
			for b.Loop() {
				m.list = nil
				m.List(false)
			}
			b.ReportMetric(float64(len(m.List(false).Rows)), "matched")
		})
	}
}

func TestRuleSearchMatchesOriginalNumbersAndSeparateFields(t *testing.T) {
	m := New(i18n.New(i18n.English))
	m.Received, m.Snapshot.State = true, "ready"
	m.Snapshot.Rules = []controller.Rule{
		{Index: 0, Type: "DOMAIN", Payload: "one.example", Proxy: "DIRECT"},
		{Index: 9, Type: "DOMAIN", Payload: "ten.example", Proxy: "REJECT"},
	}
	for _, tc := range []struct {
		query string
		regex bool
		want  []int
	}{
		{"#1", false, []int{0, 9}},
		{"index:0", false, []int{0}},
		{"^#1$", true, []int{0}},
		{"^index:9$", true, []int{9}},
		{"^REJECT$", true, []int{9}},
		{"^DOMAIN.*one", true, nil},
	} {
		m.Search.SetValue(tc.query)
		m.Regex = tc.regex
		list := m.List(false)
		var got []int
		for _, row := range list.Rows {
			got = append(got, row.Index)
		}
		if list.MatchErr != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%q regex=%v: got %v, err %v, want %v", tc.query, tc.regex, got, list.MatchErr, tc.want)
		}
	}
}

func TestRuleFieldBoundariesAndOriginalIndex(t *testing.T) {
	m := New(i18n.New(i18n.English))
	m.Received, m.Snapshot.State = true, "ready"
	m.Snapshot.Rules = []controller.Rule{
		{Index: 8, Type: "DomainSuffix", Payload: "Alpha.example", Proxy: "PROXY", Size: -1},
		{Index: 2, Type: "Domain", Payload: "alpha.example", Proxy: "DIRECT", Size: -1},
	}
	for _, test := range []struct {
		name, query   string
		word, regular bool
		want          []int
	}{
		{name: "proxy field", query: "^direct$", regular: true, want: []int{2}},
		{name: "one based order", query: "#9", word: true, want: []int{8}},
		{name: "API index", query: "index:8", word: true, want: []int{8}},
		{name: "independent fields", query: "Alpha.example DomainSuffix", want: nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			m.Search.SetValue(test.query)
			m.WholeWord, m.Regex = test.word, test.regular
			list := m.List(false)
			var got []int
			for _, row := range list.Rows {
				got = append(got, row.Index)
			}
			if list.MatchErr != nil || !slices.Equal(got, test.want) {
				t.Fatalf("filter %q: got %v err=%v; want %v", test.query, got, list.MatchErr, test.want)
			}
		})
	}
}

func TestFilteredRuleTargetsKeepOriginalIndicesAndSource(t *testing.T) {
	for _, indices := range [][]int{{0, 1, 2, 999}, {999, 2, 1, 0}} {
		m := New(i18n.New(i18n.English))
		m.Received, m.Snapshot.State = true, "ready"
		for i, n := range indices {
			payload := "keep"
			if i == 1 {
				payload = "discard"
			}
			m.Snapshot.Rules = append(m.Snapshot.Rules, controller.Rule{Index: n, Payload: payload})
		}
		before := slices.Clone(m.Snapshot.Rules)
		m.Search.SetValue("keep")
		list := m.List(false)
		if got := len(list.Rows); got != 3 || !slices.Equal(before, m.Snapshot.Rules) || list.NumberWidth != 4 {
			t.Fatal("filter mutated the source or changed its number width")
		}
		for i, row := range list.Rows {
			if idx, ok := list.targetPosition(ID(*row)); !ok || idx != i {
				t.Fatalf("target %q returned %d, %t", ID(*row), idx, ok)
			}
			if idx, ok := list.Position(Identity(*row)); !ok || idx != i {
				t.Fatalf("identity returned %d, %t", idx, ok)
			}
		}
		for _, id := range []string{ID(before[1]), "rule.00", "rule.+0", "0", "rule.", "rule.123456"} {
			if _, ok := list.targetPosition(id); ok {
				t.Errorf("invalid target %q resolved", id)
			}
		}
	}
}
