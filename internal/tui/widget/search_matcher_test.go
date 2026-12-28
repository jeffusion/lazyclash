package widget

import (
	"regexp"
	"strings"
	"testing"
)

func TestLiteralMatcherAgreesWithRegexp(t *testing.T) {
	for _, query := range []string{"host", "eDGe", "sK", ".example", "[a]"} {
		match, err := (MatchOptions{}).Matcher(query)
		if err != nil {
			t.Fatal(err)
		}
		re := regexp.MustCompile("(?i)" + regexp.QuoteMeta(query))
		for _, n := range []int{0, 120, 126, 127, 128, 129, 300} {
			for _, suffix := range []string{"HoST", "EDGE", "ſK", ".EXAMPLE", "[A]", "🚀", "\xff"} {
				v := strings.Repeat("A", n) + suffix
				if match(v) != re.MatchString(v) {
					t.Fatalf("%q differs from regexp after %d bytes before %q", query, n, suffix)
				}
			}
		}
	}
}

func TestSearchMatcherModesAndUnicodeWords(t *testing.T) {
	for _, tc := range []struct {
		name, query, value              string
		caseSensitive, wholeWord, regex bool
		want, invalid                   bool
	}{
		{name: "empty query matches empty value", value: "", want: true},
		{name: "whitespace query matches all", query: " \t\n ", value: "event", regex: true, wholeWord: true, want: true},
		{name: "trim query", query: "  alpha ", value: "ALPHA event", want: true},
		{name: "case sensitive", query: "Alpha", value: "alpha event", caseSensitive: true},
		{name: "mixed ASCII case", query: "eDgE", value: "EDGE-01.example", want: true},
		{name: "Unicode simple fold", query: "sk", value: "ſK", want: true},
		{name: "case sensitive fold", query: "sk", value: "ſK", caseSensitive: true},
		{name: "Turkish dotted I", query: "i", value: "İ"},
		{name: "non-ASCII pattern", query: "ſ", value: "S", want: true},
		{name: "invalid UTF-8 query", query: "\xff", value: "\xff", invalid: true},
		{name: "literal punctuation", query: "a.b", value: "a.b", want: true},
		{name: "literal punctuation does not expand", query: "a.b", value: "axb"},
		{name: "literal invalid expression", query: "[", value: "[TCP] event", want: true},
		{name: "regular expression", query: "^a.b$", value: "axb", regex: true, want: true},
		{name: "invalid regular expression", query: "[", regex: true, invalid: true},
		{name: "whole word at newline", query: "Alpha", value: "event\nALPHA\nnext", wholeWord: true, want: true},
		{name: "whole word excludes suffix", query: "alpha", value: "alphabet", wholeWord: true},
		{name: "whole Unicode word", query: "中文", value: "🚀中文.example", wholeWord: true, want: true},
		{name: "whole Unicode word excludes prefix", query: "中文", value: "前中文.example", wholeWord: true},
		{name: "whole Unicode word excludes underscore", query: "中文", value: "中文_1.example", wholeWord: true},
		{name: "whole regex alternatives", query: "a|ab", value: "ab", wholeWord: true, regex: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := MatchOptions{CaseSensitive: tc.caseSensitive, WholeWord: tc.wholeWord, Regex: tc.regex}
			match, err := options.Matcher(tc.query)
			if (err != nil) != tc.invalid {
				t.Fatalf("compile error = %v; invalid = %t", err, tc.invalid)
			}
			if tc.invalid {
				if match != nil {
					t.Fatal("invalid expression returned a matcher")
				}
				return
			}
			if got := match(tc.value); got != tc.want {
				t.Fatalf("query %q matching %q = %t; want %t", tc.query, tc.value, got, tc.want)
			}
		})
	}
}
