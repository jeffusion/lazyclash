// Package configsearch defines the searchable fields of configuration lists.
package configsearch

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/nelvko/lazyclash/internal/tui/widget"
)

// Row represents a rule (type, payload, policy) or an outbound (type, name,
// empty target). Index is the original zero-based position before filtering.
type Row struct {
	Kind, Value, Target string
	Index               int
}

// Matcher keeps regular expressions within a single field.
func Matcher(query string, options widget.MatchOptions) (func(Row) bool, error) {
	match, err := options.Matcher(query)
	if err != nil {
		return nil, err
	}
	number := indexMatcher(strings.TrimSpace(query), options, match)
	return func(r Row) bool {
		return match(r.Kind) || match(r.Value) || match(r.Target) || number != nil && number(r.Index)
	}, nil
}

// The displayed number starts at one. index:<n> uses Mihomo's zero-based
// position. Don't allocate two strings for every row of a literal search.
func indexMatcher(query string, options widget.MatchOptions, match func(string) bool) func(int) bool {
	if options.Regex || options.WholeWord {
		return func(i int) bool {
			return match("#"+strconv.Itoa(i+1)) || match("index:"+strconv.Itoa(i))
		}
	}
	// Only these ASCII letters and digits can occur in the two labels.
	if strings.TrimLeft(query, "#index:INDEX-0123456789") != "" {
		return nil
	}
	if !options.CaseSensitive {
		query = strings.ToLower(query)
	}
	pattern := []byte(query)
	return func(i int) bool {
		var buf [32]byte
		label := strconv.AppendInt(append(buf[:0], '#'), int64(i+1), 10)
		if bytes.Contains(label, pattern) {
			return true
		}
		label = strconv.AppendInt(append(buf[:0], "index:"...), int64(i), 10)
		return bytes.Contains(label, pattern)
	}
}
