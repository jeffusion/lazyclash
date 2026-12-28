package document

import (
	"iter"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

// Bubbles v2.2.2 moves one grapheme at a time, locating every boundary
// from the start of the line. On long scalars this can take seconds.
// Find the span in one pass, then use the usual textarea selection APIs.
func (e *Editor) handleLongWord(k tea.KeyPressMsg) bool {
	if k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 || len(e.window.local) < 256 {
		return false
	}
	keys := e.KeyMap
	backwards := key.Matches(k, keys.WordBackward, keys.SelectWordBackward, keys.DeleteWordBackward)
	selecting := key.Matches(k, keys.SelectWordForward, keys.SelectWordBackward)
	deleting := key.Matches(k, keys.DeleteWordForward, keys.DeleteWordBackward)
	convert := key.Matches(k, keys.UppercaseWordForward, keys.LowercaseWordForward, keys.CapitalizeWordForward)
	if !backwards && !selecting && !deleting && !convert && !key.Matches(k, keys.WordForward) {
		return false
	}
	if deleting && e.HasSelection() {
		return false
	}
	local := e.Model.Value()
	lines := strings.Split(local, "\n")
	p := textarea.Position{Row: e.Model.Line(), Col: e.Model.Column()}
	dst, wordStart := wordTarget(lines, p, backwards, deleting)
	// Leave short hops and operations such as joining two rows to Bubbles.
	distance := max(dst.Col-p.Col, p.Col-dst.Col)
	if dst == p || dst.Row == p.Row && len(lines[p.Row]) < 2048 && distance < 32 {
		return false
	}
	switch {
	case selecting:
		selectRange(e.Model, selectionAnchor(*e.Model), dst, local)
		// The mouse selection API preserves the previous vertical goal.
		// A horizontal keyboard move resets it, even with Shift held.
		e.Model.SetCursorColumn(dst.Col)
	case deleting:
		selectRange(e.Model, p, dst, local)
		e.Model.DeleteSelection()
	case convert && wordStart < dst.Col:
		word := []rune(lines[dst.Row])[wordStart:dst.Col]
		e.convertWord(k, word)
		// Case commands move the caret without moving an active selection.
		// Simple case mapping leaves both rune offsets valid.
		first, last, selected := e.Model.Selection()
		if selected && selectionAnchor(*e.Model) == last {
			first, last = last, first
		}
		selectRange(e.Model, textarea.Position{Row: dst.Row, Col: wordStart}, dst, local)
		e.Model.DeleteSelection()
		e.Model.InsertString(string(word))
		if selected {
			selectRange(e.Model, first, last, e.Model.Value())
			moveWithSelection(e.Model, dst)
		}
	case convert && e.HasSelection():
		moveWithSelection(e.Model, dst)
	default:
		e.ClearSelection()
		if dst.Row == p.Row {
			e.Model.SetCursorColumn(dst.Col)
		} else {
			caretAt(e.Model, dst.Row, dst.Col, local)
		}
	}
	return true
}

func (e *Editor) convertWord(k tea.KeyPressMsg, word []rune) {
	upper, lower := key.Matches(k, e.KeyMap.UppercaseWordForward), key.Matches(k, e.KeyMap.LowercaseWordForward)
	i := 0
	for part := range wordClusters(string(word)) {
		switch {
		case upper:
			word[i] = unicode.ToUpper(word[i])
		case lower:
			word[i] = unicode.ToLower(word[i])
		case i == 0:
			word[i] = unicode.ToTitle(word[i])
		}
		i += utf8.RuneCountInString(part)
	}
}

// BeginSelection would replace the anchor. Cross logical lines at their
// edges, so a long wrapped scalar only needs a single vertical step.
func moveWithSelection(area *textarea.Model, dst textarea.Position) {
	for range area.Line() - dst.Row {
		area.CursorStart()
		area.CursorUp()
	}
	for range dst.Row - area.Line() {
		area.CursorEnd()
		area.CursorDown()
	}
	area.SetCursorColumn(dst.Col)
}

// Navigation skips blank lines. Deletion stops at the end of the current
// line so a key at its edge can still join adjacent lines in Bubbles.
func wordTarget(lines []string, p textarea.Position, back, erase bool) (textarea.Position, int) {
	for {
		first, last, found := wordRange(lines[p.Row], p.Col, back, erase)
		if back {
			if found || erase || p.Row == 0 {
				p.Col = first
				return p, first
			}
			p.Row--
			p.Col = utf8.RuneCountInString(lines[p.Row])
		} else {
			if found || erase || p.Row+1 == len(lines) {
				p.Col = last
				return p, first
			}
			p.Row++
			p.Col = 0
		}
	}
}

// Reuse the wrap scanner's grapheme boundaries for word commands.
// Word operations inspect the first or last rune of each cluster, so
// the cluster itself is needed even when it occupies just one cell.
func wordClusters(text string) iter.Seq[string] {
	return func(yield func(string) bool) {
		state := -1
		for len(text) > 0 {
			n := 1
			if plainASCII(text) {
				state = -1
			} else {
				_, n, _, state = clusterCells(text, state)
			}
			if !yield(text[:n]) {
				return
			}
			text = text[n:]
		}
	}
}

// Use rune offsets for textarea, but step by grapheme, including a space
// with a combining mark. Backspace tests the previous cluster's first
// rune, while backward motion tests the adjacent rune.
func wordRange(line string, col int, back, erase bool) (first, last int, found bool) {
	start, pos := 0, 0
	for part := range wordClusters(line) {
		r, _ := utf8.DecodeRuneInString(part)
		next := pos + utf8.RuneCountInString(part)
		blank := unicode.IsSpace(r)
		if back {
			if pos >= col {
				break
			}
			if !blank {
				first, last, found = start, next, true
			}
			prev, _ := utf8.DecodeLastRuneInString(part)
			if erase && blank && pos > 0 || !erase && unicode.IsSpace(prev) {
				start = next
			}
		} else if pos >= col {
			if found && blank {
				break
			}
			if !found {
				first = pos
			}
			if !blank {
				found = true
			}
			last = next
		}
		pos = next
	}
	if !back && !found {
		first, last = pos, pos
	}
	return
}

// Bubbles returns normalized selection endpoints, without the original
// direction. A case conversion can move the caret independently of both.
// Extend a copy by one character to identify its fixed endpoint.
func selectionAnchor(area textarea.Model) textarea.Position {
	if !area.HasSelection() {
		return textarea.Position{Row: area.Line(), Col: area.Column()}
	}
	probe, _ := area.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	pos := textarea.Position{Row: probe.Line(), Col: probe.Column()}
	first, last, ok := probe.Selection()
	if !ok {
		return pos
	}
	if first == pos {
		return last
	}
	return first
}
