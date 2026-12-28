package document

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/token"
)

const largeScalarSize = 128 << 10

// Remember only an uninterrupted run in the most recently highlighted
// text. It carries no token type, style, or YAML context.
type editorLexer struct {
	tail string
}

// The lexer builds multiple growing rune buffers for a scalar. For display,
// a long uninterrupted word within a line can be scanned with its
// middle omitted. Retain both ends and all whitespace and YAML punctuation.
// Only the type, next type and exact origin are used to paint the editor.
// Parsing, formatting and saving always operate on the complete document.
func (l *editorLexer) tokens(source string) token.Tokens {
	if len(source) >= largeScalarSize {
		offset := 0
		for line := range strings.Lines(source) {
			if len(line) >= largeScalarSize {
				if start, end, ok := l.scalarCut(line); ok {
					if tokens := shortenedTokens(source, offset+start, offset+end); tokens != nil {
						return tokens
					}
					break
				}
			}
			offset += len(line)
		}
	}
	l.tail = ""
	return lexer.Tokenize(source)
}

// Keep YAML punctuation, whitespace and at least 64 bytes on each side.
// Printable non-ASCII runes and the emoji joiner cannot end a scalar.
// Only the lexer sees the cut. The editor still paints the original text.
func (l *editorLexer) scalarCut(line string) (int, int, bool) {
	end := len(strings.TrimRight(line, " \t\r\n\"'"))
	start := end
	// A local edit can leave megabytes of the same scalar after the
	// caret. Only skip bytes already checked, with an exact suffix
	// match. Re-tokenize both ends in the new context on every edit.
	if l.tail != "" && strings.HasSuffix(line[:end], l.tail) {
		start -= len(l.tail)
	}
	for start > 0 {
		if scalarByte(line[start-1]) {
			start--
			continue
		}
		r, n := utf8.DecodeLastRuneInString(line[:start])
		if r >= utf8.RuneSelf && r != utf8.RuneError &&
			(basicHan(r) || r == '\u200d' || !unicode.In(r, unicode.C, unicode.Z)) {
			start -= n
			continue
		}
		if end-start >= largeScalarSize || start <= largeScalarSize {
			break
		}
		// Preserve trailing punctuation and comments in the sample.
		// Look for a longer run on the other side of this separator.
		start -= n
		end = start
	}
	if end-start < largeScalarSize {
		return 0, 0, false
	}
	const keep = 64
	start += keep
	for !utf8.RuneStart(line[start]) {
		start++
	}
	l.tail = line[start:end]
	end -= keep
	for !utf8.RuneStart(line[end]) {
		end--
	}
	return start, end, true
}

func scalarByte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
		c == '_' || c == '-' || c == '+' || c == '/' || c == '='
}

func shortenedTokens(source string, start, end int) token.Tokens {
	sample := source[:start] + source[end:]
	tokens := lexer.Tokenize(sample)
	pos := 0
	for _, t := range tokens {
		// Escapes and omitted whitespace can make offsets ambiguous.
		if !strings.HasPrefix(sample[pos:], t.Origin) {
			return nil
		}
		next := pos + len(t.Origin)
		if next > start {
			if pos >= start || t.NextType() == token.MappingValueType {
				return nil
			}
			switch t.Type {
			case token.StringType:
				// A long word beginning with a letter or a non-ASCII symbol
				// cannot become a numeric or reserved literal when expanded.
				word := strings.TrimLeft(t.Origin, " \t\r\n")
				first, _ := utf8.DecodeRuneInString(word)
				symbol := first >= utf8.RuneSelf && unicode.IsSymbol(first)
				if len(word) < 64 || !unicode.IsLetter(first) && !symbol {
					return nil
				}
			case token.DoubleQuoteType, token.SingleQuoteType:
			default:
				return nil
			}
			t.Origin = source[pos : next+end-start]
			return tokens
		}
		pos = next
	}
	return nil
}
