package widget

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MatchOptions is comparable so page caches can include every matching mode.
type MatchOptions struct {
	CaseSensitive, WholeWord, Regex bool
}

func (o *MatchOptions) Toggle(prefix, id string) bool {
	switch id {
	case prefix + ".case":
		o.CaseSensitive = !o.CaseSensitive
	case prefix + ".word":
		o.WholeWord = !o.WholeWord
	case prefix + ".regex":
		o.Regex = !o.Regex
	default:
		return false
	}
	return true
}

func (o MatchOptions) Matcher(query string) (func(string) bool, error) {
	pattern := strings.TrimSpace(query)
	if pattern == "" {
		return func(string) bool { return true }, nil
	}
	literal := pattern
	if !o.Regex {
		pattern = regexp.QuoteMeta(pattern)
	}
	if o.WholeWord {
		// Boundaries belong to the expression so alternatives can satisfy them:
		// a|ab must still match the complete word "ab". Go's \b is ASCII-only.
		pattern = `(?:^|[^\p{L}\p{N}_])(?:` + pattern + `)(?:$|[^\p{L}\p{N}_])`
	}
	if !o.CaseSensitive {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	if o.Regex || o.WholeWord || !asciiOnly(literal) {
		return re.MatchString, nil
	}
	folded := strings.ToLower(literal)
	return func(value string) bool {
		if len(value) < len(literal) {
			return false
		}
		if hit := strings.Contains(value, literal); hit || o.CaseSensitive {
			return hit
		}
		return containsFold(value, folded, re)
	}, nil
}

// Most fields are short hostnames, rule types or policy names. Fold them
// without allocating a new string for every candidate. Unicode simple
// folding also matches e.g. "s" with "ſ", so defer those cases to regexp.
func containsFold(value, folded string, re *regexp.Regexp) bool {
	var buf [128]byte
	if len(value) > len(buf) {
		if !asciiOnly(value) {
			return re.MatchString(value)
		}
		return strings.Contains(strings.ToLower(value), folded)
	}
	for i := range len(value) {
		c := value[i]
		if c >= utf8.RuneSelf {
			return re.MatchString(value)
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return bytes.Contains(buf[:len(value)], []byte(folded))
}

func asciiOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
