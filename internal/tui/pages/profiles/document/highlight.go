package document

import (
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/token"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

var (
	KeyStyle        = ansi.NewStyle().ForegroundColor(lipgloss.Color(theme.Accent)).String()
	yamlString      = ansi.NewStyle().ForegroundColor(lipgloss.Color(theme.Success)).String()
	yamlLiteral     = ansi.NewStyle().ForegroundColor(lipgloss.Color(theme.Warning)).String()
	yamlComment     = ansi.NewStyle().ForegroundColor(lipgloss.Color(theme.Muted)).String()
	yamlDoubleQuote = regexp.MustCompile(`(?s)^[ \t\r\n]*"(?:[^"\\]|\\.)*"`)
)

func yamlTokenStyle(t *token.Token) string {
	if t.NextType() == token.MappingValueType {
		return KeyStyle
	}
	switch t.Type {
	case token.StringType, token.SingleQuoteType, token.DoubleQuoteType, token.FoldedType, token.LiteralType:
		return yamlString
	case token.BoolType, token.NullType, token.IntegerType, token.BinaryIntegerType, token.OctetIntegerType,
		token.HexIntegerType, token.FloatType, token.InfinityType, token.NanType:
		return yamlLiteral
	case token.CommentType:
		return yamlComment
	}
	return ""
}

// Color the original, terminal-safe source without reserializing YAML.
func Highlight(source string) string {
	colored, rest, _ := highlightTokens(source, lexer.Tokenize(source), 0)
	return colored + rest // The last token can leave trailing whitespace.
}

// Byte offsets just after two block list markers ("- ") before the
// editable window. The first line provides context for the second.
type blockRestart struct{ first, next int }

// A block list entry outside a flow collection is a safe point to resume
// the YAML lexer. Require the complete prefix through "- " to be unchanged.
// Keep one such boundary, so typing cannot pin successive old documents.
func (e *Editor) refreshHighlights(source string) {
	need := len(source) - len(e.window.suffix)
	before := len(e.window.prefix)
	if at := e.restart; at.first > 0 && at.next <= before && strings.HasPrefix(e.source, source[:at.next]) {
		start := strings.LastIndexByte(source[:at.first], '\n') + 1
		row := strings.Count(source[:start], "\n")
		if e.window.first-row <= windowMargin(e.Height()) {
			tail, _ := e.lexer.highlightPrefix(source[start:], need-start, 0)
			// Leading spaces on the first line can belong to the
			// previous YAML token. This entire row is unchanged.
			keep := row + 1
			e.styled = append(e.styled[:keep:keep], tail[1:]...)
			e.source = source
			return
		}
	}
	e.styled, e.restart = e.lexer.highlightPrefix(source, need, before)
	e.source = source
}

// Scan from the last verified boundary. Grow the scanned prefix
// geometrically while scrolling. A clipped scalar can end the editing
// window in the middle of its last required row.
func (l *editorLexer) highlightPrefix(source string, need, before int) ([]string, blockRestart) {
	if limit := max(8<<10, 2*need); limit < len(source) {
		if n := strings.LastIndexByte(source[:limit], '\n'); n > need {
			if lines, restart := l.completeHighlights(source[:n+1], need, before); lines != nil {
				return lines, restart
			}
		}
	}
	colored, rest, restart := highlightTokens(source, l.tokens(source), before)
	return strings.Split(colored+rest, "\n"), restart
}

// The final token may continue beyond the cutoff, and the preceding
// token's color depends on NextType. Use only whole lines before both.
// Fall back to the whole document if the context is incomplete.
func (l *editorLexer) completeHighlights(sample string, need, before int) ([]string, blockRestart) {
	tokens := l.tokens(sample)
	if len(tokens) <= 2 || tokens.InvalidToken() != nil {
		return nil, blockRestart{}
	}
	colored, rest, restart := highlightTokens(sample, tokens[:len(tokens)-2], before)
	// A token beyond the window can still be on the same logical line.
	// Only return a prefix if it contains that line's terminating newline.
	if strings.LastIndexByte(sample[:len(sample)-len(rest)], '\n') < need {
		return nil, blockRestart{}
	}
	return strings.Split(colored[:strings.LastIndexByte(colored, '\n')], "\n"), restart
}

type flowDepth struct{ maps, sequences int }

func (d *flowDepth) step(kind token.Type) {
	switch kind {
	case token.MappingStartType:
		d.maps++
	case token.MappingEndType:
		d.maps--
	case token.SequenceStartType:
		d.sequences++
	case token.SequenceEndType:
		d.sequences--
	}
}

// Only resume on a real sequence entry at the beginning of a line.
// A lookalike inside a quoted value or block scalar is a different token.
func blockEntry(source, text string, end int) bool {
	if end == 0 || end >= len(source) || source[end-1] != '-' || source[end] != ' ' {
		return false
	}
	start := end - 1
	for start > 0 && source[start-1] == ' ' {
		start--
	}
	return (start == 0 || source[start-1] == '\n') && len(strings.TrimLeft(text, "\n")) <= end-start
}

func highlightTokens(source string, tokens token.Tokens, before int) (string, string, blockRestart) {
	var out strings.Builder
	out.Grow(len(source))
	rest := source
	var restart blockRestart
	var flow flowDepth
	for _, t := range tokens {
		length, ok := yamlOriginLength(rest, t)
		if !ok {
			break
		}
		text := rest[:length]
		rest = rest[length:]
		if end := len(source) - len(rest); end < before {
			flow.step(t.Type)
			switch {
			case t.Type == token.InvalidType || flow.maps < 0 || flow.sequences < 0:
				before = 0 // Context after a malformed token is uncertain.
			case t.Type == token.SequenceEntryType && flow == (flowDepth{}) && blockEntry(source, text, end):
				restart.first, restart.next = restart.next, end+1
			}
		}
		style := yamlTokenStyle(t)
		// Keep incomplete tokens readable while the surrounding YAML stays colored.
		if style == "" || t.Type == token.InvalidType {
			out.WriteString(text)
			continue
		}
		// The viewport can start partway through a multiline scalar. Each
		// line must carry its own style and leave the following line clean.
		for part := range strings.Lines(text) {
			line, newline := strings.CutSuffix(part, "\n")
			if line != "" {
				out.WriteString(style)
				out.WriteString(line)
				out.WriteString(ansi.ResetStyle)
			}
			if newline {
				out.WriteByte('\n')
			}
		}
	}
	return out.String(), rest, restart
}

// The YAML scanner can omit horizontal whitespace, including on blank lines.
// Match its tokens to the original text without changing the editor's content.
func yamlOriginLength(source string, t *token.Token) (int, bool) {
	origin := t.Origin
	if strings.HasPrefix(source, origin) {
		return len(origin), true
	}
	// The scanner recognizes hex escapes but omits their digits from Origin.
	if t.Type == token.DoubleQuoteType {
		if span := yamlDoubleQuote.FindStringIndex(source); span != nil {
			return span[1], true
		}
	}
	sourcePos, originPos := 0, 0
	for sourcePos < len(source) && originPos < len(origin) {
		switch have, want := source[sourcePos], origin[originPos]; {
		case have == want:
			sourcePos++
			originPos++
		case have == ' ' || have == '\t' || have == '\r':
			sourcePos++
		case want == ' ' || want == '\t' || want == '\r':
			originPos++
		default:
			return 0, false
		}
	}
	return sourcePos, strings.Trim(origin[originPos:], " \t\r") == ""
}
