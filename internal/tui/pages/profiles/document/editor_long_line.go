package document

import (
	"sort"
	"strings"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

const longLineSize = 16 << 10

// A single scalar can occupy thousands of soft wraps. Keep enough context
// for local edits on either side. Restore complete lines when another
// operation needs their boundaries.
func (w editorWindow) partial() bool { return w.column != 0 || w.cutEnd() }

func (w editorWindow) cutEnd() bool { return w.suffix != "" && w.suffix[0] != '\n' }

func (e *Editor) revealCaret(previousTop int) {
	y := e.caretY()
	e.scrollTo(max(e.window.visual, y-e.Height()+1, min(y, previousTop)))
}

func (e *Editor) caretY() int {
	y := e.window.visual
	if e.Model.Line() != 0 {
		y = e.indexRows().top(e.Line())
	}
	return y + e.LineInfo().RowOffset
}

// Exclude the first clipped wrap so it cannot display a spurious line
// number. Keep the last clipped wrap out of the viewport as well.
func (w editorWindow) covers(idx *rowIndex, top, rows int) bool {
	if top < w.visual || w.column != 0 && top == w.visual {
		return false
	}
	end := len(idx.starts) - w.trailing
	if !w.cutEnd() {
		return top+rows <= idx.top(end)
	}
	last := w.local[strings.LastIndexByte(w.local, '\n')+1:]
	y := max(w.visual, idx.top(end-1))
	// Leave the incomplete word and its preceding soft wrap off screen.
	return top+rows+2 <= y+idx.tailHeight(last)
}

// Select All keeps the caret where it was. Shift then extends from
// the start of the draft. While the caret is still on the first line,
// project that range like any other selection across hidden wraps.
func (e *Editor) projectFromStart() {
	e.ClearSelection()
	anchor, head := textarea.Position{}, textarea.Position{Col: e.Column()}
	if e.window.projectSelection(e.Model, anchor, head) {
		e.lineAnchor = &anchor
	}
	// At a boundary the caret may stay put, leaving a distant preview
	// visible. It must show the new range at the original scroll offset.
	if p := e.preview; p != nil {
		top := p.ScrollYOffset()
		p.window.projectSelection(p.Model, anchor, head)
		p.scrollTo(top)
	}
}

// Keep Bubbles on the loaded text for local commands. Only operations
// that depend on a hidden boundary need a jump or a complete line.
func (e *Editor) prepareLocalEdit(k tea.KeyPressMsg) bool {
	if k.Text != "" && k.Mod&^tea.ModShift == 0 {
		return true
	}
	keys, w := e.KeyMap, e.window
	if e.wholeSelection && e.Line() == 0 && e.Focused() && !e.dragging && e.extendsSelection(k) {
		e.projectFromStart()
	}
	if e.lineAnchor != nil && key.Matches(k, keys.TransposeCharacterBackward) {
		// A transpose can move the caret independently of both endpoints.
		return false
	}
	switch {
	case key.Matches(k, keys.LineStart):
		return w.column == 0 || e.Model.Line() != 0
	case key.Matches(k, keys.LineEnd):
		return !w.cutEnd() || e.Model.Line()+1 < e.Model.LineCount()
	case key.Matches(k, keys.DeleteBeforeCursor, keys.DeleteWordBackward):
		return e.HasSelection() || w.column == 0 || e.Model.Line() != 0
	case key.Matches(k, keys.DeleteAfterCursor, keys.DeleteWordForward):
		return e.HasSelection() || !w.cutEnd() || e.Model.Line()+1 < e.Model.LineCount()
	case key.Matches(k, keys.WordForward, keys.WordBackward, keys.SelectWordForward, keys.SelectWordBackward,
		keys.LowercaseWordForward, keys.UppercaseWordForward, keys.CapitalizeWordForward):
		return false
	}
	if e.HasSelection() && key.Matches(k, keys.DeleteCharacterBackward, keys.DeleteCharacterForward) {
		return true
	}
	towardStart := key.Matches(k, keys.CharacterBackward, keys.LinePrevious, keys.SelectCharacterBackward, keys.SelectLineUp,
		keys.PageUp, keys.DeleteCharacterBackward)
	if !towardStart && !key.Matches(k, keys.CharacterForward, keys.LineNext, keys.SelectCharacterForward, keys.SelectLineDown,
		keys.PageDown, keys.DeleteCharacterForward, keys.TransposeCharacterBackward) {
		// Inserting text, modifier keys and keys without a binding
		// never need to inspect the hidden ends of a line.
		return true
	}
	if e.wholeSelection && k.Mod&tea.ModShift != 0 {
		return false
	}
	if e.moveFits(towardStart) {
		return true
	}
	if e.wholeSelection || e.dragging || e.browsing || !e.Focused() {
		return false
	}
	e.recenterMove()
	return !e.window.partial() || e.moveFits(towardStart)
}

// A page key can move a whole screen before the next paint. Leave at
// least another page between the new caret and a clipped edge.
func (e *Editor) moveFits(towardStart bool) bool {
	w := e.window
	// Count visual rows. A wide glyph can occupy two cells and a
	// combining sequence can have many runes but only one cell.
	guard := e.Height() + 3
	if w.column > 0 {
		if e.Model.Line() == 0 && e.LineInfo().RowOffset <= guard {
			return false
		}
	} else if w.first > 0 && e.Model.Line() <= e.Height() {
		return false
	}
	if towardStart || e.Model.Line()+1 < e.Model.LineCount() || w.suffix == "" {
		return true
	}
	info := e.LineInfo()
	return info.Height-info.RowOffset > guard
}

// An arrow or page key can reach a clipped edge without needing the
// whole line. Keep the original anchor when extending a selection.
func (e *Editor) recenterMove() {
	w := e.indexRows().caretWindow(e.Line(), e.Column(), e.Height())
	if e.HasSelection() && e.lineAnchor == nil {
		old := e.window
		if len(old.prefix) < len(w.prefix) {
			w.prefix, w.first, w.visual, w.column = old.prefix, old.first, old.visual, old.column
		}
		if len(old.suffix) < len(w.suffix) {
			w.suffix, w.trailing = old.suffix, old.trailing
		}
		w.local = w.value[len(w.prefix) : len(w.value)-len(w.suffix)]
	}
	e.remount(w)
}

func (e *Editor) completeLine() {
	first, end := e.window.first, e.LineCount()-e.window.trailing
	if anchor := e.lineAnchor; anchor != nil {
		first, end = min(first, anchor.Row), max(end, anchor.Row+1)
	}
	if e.window.partial() || e.lineAnchor != nil {
		e.mount(first, end)
	}
}

// Commands that depend on a hidden boundary use the full source to find
// their range. Only load the wraps around the resulting caret. Deletion
// never crosses a newline here. Bubbles handles line joins.
func (e *Editor) handleClippedLine(k tea.KeyPressMsg) bool {
	if !e.Focused() {
		return false
	}
	keys := e.KeyMap
	selecting := key.Matches(k, keys.SelectWordBackward, keys.SelectWordForward)
	back := key.Matches(k, keys.WordBackward, keys.DeleteWordBackward, keys.SelectWordBackward)
	erase := key.Matches(k, keys.DeleteBeforeCursor, keys.DeleteAfterCursor, keys.DeleteWordBackward, keys.DeleteWordForward)
	convert := key.Matches(k, keys.LowercaseWordForward, keys.UppercaseWordForward, keys.CapitalizeWordForward)
	if !back && !selecting && !erase && !convert && !key.Matches(k, keys.WordForward, keys.LineStart, keys.LineEnd) {
		return false
	}
	// Case conversion moves the caret, but keeps a whole-file selection.
	keepAll := convert && e.wholeSelection
	if (erase || convert) && (e.dragging || e.HasSelection() && !keepAll) {
		return false
	}
	source := e.Value()
	lines := strings.Split(source, "\n")
	pos := textarea.Position{Row: e.Line(), Col: e.Column()}
	target, first := pos, 0
	switch {
	case key.Matches(k, keys.LineEnd, keys.DeleteAfterCursor):
		target.Col = utf8.RuneCountInString(lines[pos.Row])
	case key.Matches(k, keys.LineStart, keys.DeleteBeforeCursor):
		target.Col = 0
	default:
		target, first = wordTarget(lines, pos, back, erase)
	}
	if selecting {
		return e.selectWordTo(pos, target)
	}
	if erase {
		if target == pos {
			return false
		}
		if target.Col < pos.Col {
			pos, target = target, pos
		}
		e.removeRange(pos, target)
		return true
	} else if convert && first < target.Col {
		line := []rune(lines[target.Row])
		e.convertWord(k, line[first:target.Col])
		lines[target.Row] = string(line)
		source = strings.Join(lines, "\n")
	}
	if target == pos {
		e.ClearSelection()
		e.preferred = 0
	} else {
		e.moveClipped(source, target)
	}
	if keepAll {
		e.SelectAll()
	}
	return true
}

// A selection can keep its fixed endpoint outside the loaded text even
// as the moving end crosses a newline. Only the caret needs a window.
func (e *Editor) selectWordTo(pos, target textarea.Position) bool {
	if e.dragging || e.wholeSelection {
		return false
	}
	anchor := pos
	if a, b, ok := e.Selection(); ok {
		if a != pos && b != pos {
			return false
		}
		anchor = a
		if pos == a {
			anchor = b
		}
	}
	e.preferred = 0
	if target != pos {
		e.moveClipped(e.Value(), target)
		if target != anchor && e.window.projectSelection(e.Model, anchor, target) {
			e.lineAnchor = &anchor
		}
	}
	return true
}

func (e *Editor) moveClipped(source string, target textarea.Position) {
	e.ClearSelection()
	e.preferred = 0
	top := e.ScrollYOffset()
	e.preview, e.browsing = nil, false
	e.placeCaret(source, target.Row, target.Col)
	e.revealCaret(top)
}

// Clip the selected range to the window. A preview may contain neither
// endpoint. The editable window always contains the moving endpoint.
func (w editorWindow) projectSelection(area *textarea.Model, anchor, head textarea.Position) bool {
	end := textarea.Position{
		Row: area.LineCount() - 1,
		Col: utf8.RuneCountInString(w.local[strings.LastIndexByte(w.local, '\n')+1:]),
	}
	local := func(p textarea.Position) (textarea.Position, bool) {
		p.Row -= w.first
		if p.Row == 0 {
			p.Col -= w.column
		}
		if p.Row < 0 || p.Col < 0 {
			return textarea.Position{}, true
		}
		if p.Row > end.Row || p.Row == end.Row && p.Col > end.Col {
			return end, true
		}
		return p, false
	}
	a, hidden := local(anchor)
	b, _ := local(head)
	if a != b {
		selectRange(area, a, b, w.local)
		area.SetCursorColumn(b.Col)
	}
	return hidden
}

func (e *Editor) rangeBounds(from, to textarea.Position) (int, int) {
	idx := e.indexRows()
	start, end := idx.starts[from.Row], idx.starts[to.Row]
	lo := start + columnByte(idx.value[start:], from.Col)
	if from.Row == to.Row {
		return lo, lo + columnByte(idx.value[lo:], to.Col-from.Col)
	}
	return lo, end + columnByte(idx.value[end:], to.Col)
}

func (e *Editor) removeRange(from, to textarea.Position) {
	lo, hi := e.rangeBounds(from, to)
	text := e.Value()
	e.moveClipped(text[:lo]+text[hi:], from)
}

func columnByte(line string, col int) int {
	at := 0
	for i := 0; i < col && at < len(line); i++ {
		_, size := utf8.DecodeRuneInString(line[at:])
		at += size
	}
	return at
}

// Recompute both cuts at the new width on resize. Reuse the existing
// margins while typing so that edits do not reset the widget each time.
func (e *Editor) trimLongLine(rows int, resize bool) {
	w := e.window
	if w.partial() {
		if !resize {
			return
		}
		if e.dragging || e.HasSelection() && !e.wholeSelection && e.lineAnchor == nil {
			e.completeLine()
			return
		}
		margin := windowMargin(rows)
		w = e.indexRows().part(max(0, e.Line()-margin), min(e.LineCount(), e.Line()+margin+1))
	} else if len(w.local) < longLineSize || e.HasSelection() || e.dragging || e.browsing {
		return
	}
	w = e.indexRows().cropLongLines(w, e.Line(), e.Column(), rows)
	if w.prefix == e.window.prefix && w.suffix == e.window.suffix {
		e.window.visual = w.visual
		return
	}
	e.remount(w)
}

// Crop only at soft wraps computed with the same word and grapheme
// boundaries as the editor. No hidden text is passed to the textarea.
func (idx *rowIndex) cropLongLines(w editorWindow, row, col, rows int) editorWindow {
	if len(w.local) < longLineSize {
		return w
	}
	idx.top(row + 1)
	center := 0
	if starts := idx.wraps[row]; len(starts) != 0 {
		at := columnByte(idx.value[idx.starts[row]:], col)
		center = sort.SearchInts(starts, at+1) - 1
	}
	return idx.cropAroundWrap(w, row, center, rows)
}

// Both the caret and a wheel preview need the same context. For a
// preview the top wrap is known, even in a line with wide characters.
func (idx *rowIndex) cropAroundWrap(w editorWindow, row, wrap, rows int) editorWindow {
	if len(w.local) < longLineSize {
		return w
	}
	margin := windowMargin(rows) + 4
	offset, index := len(w.prefix), w.first
	for line := range strings.SplitSeq(w.local, "\n") {
		if len(line) >= longLineSize {
			idx.top(index + 1)
			starts := idx.wraps[index]
			center := 0
			if index < row {
				center = len(starts) - 1
			} else if index == row {
				center = wrap
			}
			if first := center - margin; first > 0 {
				cut := starts[first]
				w.first, w.column = index, utf8.RuneCountInString(line[:cut])
				w.prefix = w.value[:offset+cut]
				w.visual = idx.top(index) + first
			}
			if end := center + margin + 1; end < len(starts) && starts[end] < len(line) {
				w.suffix = w.value[offset+starts[end]:]
				w.trailing = strings.Count(w.suffix, "\n")
				break
			}
		}
		index++
		offset += len(line) + 1
	}
	w.local = w.value[len(w.prefix) : len(w.value)-len(w.suffix)]
	return w
}
