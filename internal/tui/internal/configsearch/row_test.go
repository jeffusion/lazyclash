package configsearch

import (
	"math"
	"strconv"
	"testing"

	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func TestIndexMatcherUsesTheDisplayedAndOriginalNumbers(t *testing.T) {
	for _, opts := range []widget.MatchOptions{{}, {CaseSensitive: true}, {WholeWord: true}, {Regex: true}} {
		for _, query := range []string{"", "  #1 ", ":1", "EX:2", "index:", "ind", "İ", "X", "xx", "-1", "00", "001", "2x", "测试", "^#3$", "^index:0$"} {
			match, err := Matcher(query, opts)
			if err != nil {
				t.Fatal(err)
			}
			field, _ := opts.Matcher(query)
			for _, n := range []int{-1, 0, 1, 2, 21, 99, 1000, math.MaxInt} {
				want := field("") || field("#"+strconv.Itoa(n+1)) || field("index:"+strconv.Itoa(n))
				if match(Row{Index: n}) != want {
					t.Fatalf("%+v %q at index %d, want %t", opts, query, n, want)
				}
			}
		}
	}
}
