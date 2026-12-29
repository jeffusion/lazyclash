package document

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
)

func TestEditorLongLinePassiveInput(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  tea.Msg
	}{
		{"release", tea.KeyReleaseMsg{Code: 'x', Text: "x"}},
		{"blink", textarea.Blink()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "name: " + strings.Repeat("a", 64<<10)
			e := NewEditor(src)
			e.Focus()
			e.Lines(100, 16)
			e.Handle(tea.KeyPressMsg{Code: 'x', Text: "x"}, src)
			e.Lines(100, 16)
			e.BeginSelection(12, 0)
			e.ExtendSelection(27, 1)
			e.EndSelection()
			lines := slices.Clone(e.Lines(100, 16))
			before, window, sel, top := e.Value(), e.window, e.SelectionState(), e.ScrollYOffset()
			if !window.partial() || !sel.selected {
				t.Fatal("expected a selection in a clipped line")
			}
			if _, failure := e.Handle(tc.msg, before); failure != "" {
				t.Fatal(failure)
			}
			if e.window != window {
				t.Error("passive event expanded the working buffer")
			}
			if e.Value() != before || e.SelectionState() != sel || e.ScrollYOffset() != top || !slices.Equal(e.Lines(100, 16), lines) {
				t.Error("passive event changed the document, selection or visible rows")
			}
		})
	}
}

func TestEditorLongLineRetainsBothEdges(t *testing.T) {
	const row, col = 120, 19003
	prefix := strings.Repeat("# preceding\n", row)
	src := prefix + "  - " + strings.Repeat("x", 38<<10) + "\n# after\n"
	e := NewEditor(src)
	e.Focus()
	e.Lines(72, 12)
	e.placeCaret(src, row, col)
	e.Lines(72, 12)
	if e.window.column == 0 || strings.HasPrefix(e.window.suffix, "\n") || e.window.suffix == "" ||
		e.Line() != row || e.Column() != col || e.PositionAt(0, 0).Row != row {
		t.Fatal("the working buffer must bound both ends and keep full document coordinates")
	}
	e.Handle(tea.KeyPressMsg{Code: '文', Text: "文"}, src)
	e.Lines(72, 12)
	cut := len(prefix) + col
	if e.Value() != src[:cut]+"文"+src[cut:] || e.Column() != col+1 {
		t.Fatal("typing edited the wrong part of a long line")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyBackspace}, e.Value())
	e.Lines(110, 20)
	if e.Value() != src || e.Column() != col || e.Line() != row {
		t.Fatal("deleting and rewrapping changed a hidden part of the scalar")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl}, src)
	e.Lines(110, 20)
	if e.Line() != row+2 || e.Column() != 0 || e.Value() != src {
		t.Fatal("the trailing empty line must still be reachable")
	}
	e.SelectAll()
	if e.SelectedText() != src {
		t.Fatal("select all omitted part of the long line")
	}
	e.Handle(tea.PasteMsg{Content: "new\r\ntext"}, src)
	if e.Value() != "new\ntext" {
		t.Fatal("replacing the entire selection left hidden text")
	}
}

func TestEditorLongLineLocalActionsKeepBothCuts(t *testing.T) {
	const width, height = 72, 12
	src := "key: " + strings.Repeat("x", 24<<10) + "\n# tail"
	e := NewEditor(src)
	e.Focus()
	e.Lines(width, height)
	e.Scroll(160)
	e.Lines(width, height)
	pos := e.PositionAt(26, 3)
	e.BeginSelection(26, 3)
	e.EndSelection()
	check := func(want string) {
		t.Helper()
		e.Lines(width, height)
		if e.window.column == 0 || !e.window.cutEnd() || e.Value() != want {
			t.Fatal("local action reloaded the entire scalar or changed hidden text")
		}
	}
	check(src)
	if pos.Row != 0 || e.Column() != pos.Col {
		t.Fatal("click missed the displayed position")
	}
	before, after := src[:pos.Col], src[pos.Col+1:]
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDelete}, e.Value())
	check(before + after)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyEnter}, e.Value())
	check(before + "\n" + after)
	e.Handle(tea.PasteMsg{Content: "新\r\n行"}, e.Value())
	want := before + "\n新\n行" + after
	check(want)
	e.SelectAll()
	check(want)
	if e.SelectedText() != want {
		t.Fatal("select all omitted text beyond the clipped edges")
	}
	e.Handle(tea.PasteMsg{Content: "mode: rule"}, want)
	if e.Value() != "mode: rule" {
		t.Fatal("paste did not replace the complete selection")
	}
}

func TestEditorLongLineSelectAllReplacedWithLocalText(t *testing.T) {
	src := strings.Repeat("x", 24<<10)
	e := NewEditor(src)
	e.Focus()
	e.Lines(72, 12)
	local := e.Model.Value()
	if local == "" || len(local) >= len(src) {
		t.Fatal("fixture needs a clipped scalar")
	}
	e.SelectAll()
	e.Handle(tea.KeyPressMsg{Code: tea.KeyExtended, Text: local}, src)
	if e.Value() != local || e.HasSelection() {
		t.Fatal("text input retained a hidden part of the selection")
	}
}

func TestEditorLongLineDragContinuesAcrossResize(t *testing.T) {
	src := strings.Repeat("0123456789", 1700)
	for _, moved := range []bool{false, true} {
		e := NewEditor(src)
		e.Focus()
		e.Lines(72, 12)
		e.Scroll(139)
		e.Lines(72, 12)
		anchor := e.PositionAt(34, 4)
		e.BeginSelection(34, 4)
		if moved {
			e.ExtendSelection(14, 8)
		}
		e.Lines(59, 15)
		head := e.PositionAt(43, 1)
		e.ExtendSelection(43, 1)
		e.EndSelection()
		start, end, selected := e.Selection()
		if !selected || head.Col >= anchor.Col || start != head || end != anchor ||
			e.SelectedText() != src[head.Col:anchor.Col] {
			t.Fatalf("lost drag after resize (moved=%t): got %v..%v, want %v..%v", moved, start, end, head, anchor)
		}
	}
}

func TestEditorLongLineWheelUsesFullHeight(t *testing.T) {
	src := "key: " + strings.Repeat("x", 24<<10) + "\nlast: true"
	e := NewEditor(src)
	e.Focus()
	e.Lines(72, 12)
	if !e.Scroll(240) || e.ScrollYOffset() != 240 || e.Column() != 0 {
		t.Fatalf("distant scroll stopped at %d, caret %d", e.ScrollYOffset(), e.Column())
	}
	e.Lines(72, 12)
	if !e.window.partial() || e.preview == nil || !e.preview.window.partial() || !e.preview.Focused() {
		t.Fatal("scrolling within the caret line must retain bounded buffers and the active gutter")
	}
	pos := e.PositionAt(21, 5)
	e.BeginSelection(21, 5)
	e.EndSelection()
	e.Handle(tea.KeyPressMsg{Code: '!', Text: "!"}, src)
	if pos.Row != 0 || pos.Col < 10000 || e.Value() != src[:pos.Col]+"!"+src[pos.Col:] {
		t.Fatal("clicking a soft wrap edited the wrong column")
	}
}

func TestEditorLongMixedLineUsesFullTextWraps(t *testing.T) {
	const width, height = 73, 11
	src := "tags: [" + strings.Repeat("台北, e\u0301, 🇨🇳, 👨‍👩‍👧, example.invalid, ", 520) + "last]\n# tail"
	e := NewEditor(src)
	e.Focus()
	e.Lines(width, height)
	if !e.window.cutEnd() || !e.Scroll(120) {
		t.Fatal("expected a window on the first part of the mixed line")
	}
	e.Lines(width, height)
	if e.preview == nil || e.preview.window.column == 0 || !e.preview.window.cutEnd() {
		t.Fatal("a distant preview should need only part of the long line")
	}
	full := newEditorArea(src, height)
	styleTextarea(full, "", width, full.LineCount(), 0)
	for y := range height {
		for _, x := range []int{0, 16, 41, width - 1} {
			got := e.PositionAt(x, y)
			want := full.PositionAt(x, 120+y-full.ScrollYOffset())
			if got != want {
				t.Fatalf("click at %d,%d maps to %v, want %v", x, y, got, want)
			}
		}
	}
	pos := e.PositionAt(19, 5)
	e.BeginSelection(19, 5)
	e.EndSelection()
	e.Handle(tea.KeyPressMsg{Code: '字', Text: "字"}, src)
	e.Lines(width, height)
	runes := []rune(src)
	want := string(runes[:pos.Col]) + "字" + string(runes[pos.Col:])
	if e.Value() != want || !utf8.ValidString(e.Value()) || e.Column() != pos.Col+1 ||
		e.window.column == 0 || !e.window.cutEnd() {
		t.Fatal("editing the preview changed hidden text or expanded the complete line")
	}
	e.Lines(52, height)
	if e.Column() != pos.Col+1 || e.Value() != want || !e.window.partial() {
		t.Fatal("rewrapping moved the caret or lost text")
	}
}

func TestEditorLongLineHomeFromEarlierPreview(t *testing.T) {
	const width, rows = 57, 9
	line := "key: " + strings.Repeat("香港, example.invalid, ", 820)
	src := line + "\n" + line
	e := NewEditor(src)
	e.Focus()
	e.Lines(width, rows)
	e.placeCaret(src, 1, 8000)
	e.Lines(width, rows)
	start := wrappedHeight(line, e.Width())
	e.Scroll(start - 50 - e.ScrollYOffset())
	e.Lines(width, rows)
	if e.preview == nil || e.window.column == 0 || e.PositionAt(0, 0).Row != 0 {
		t.Fatal("expected to be viewing the previous line with a distant caret")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyHome}, src)
	e.Lines(width, rows)
	if e.Line() != 1 || e.Column() != 0 || e.ScrollYOffset() != start-rows+1 {
		t.Fatalf("Home should reveal the caret at the bottom of the viewport, got %d,%d at top %d", e.Line(), e.Column(), e.ScrollYOffset())
	}
}

func TestEditorLongLineJumpsKeepSmallWindows(t *testing.T) {
	src := "key: " + strings.Repeat("x", 64<<10)
	e := NewEditor(src)
	e.Focus()
	e.Lines(72, 12)
	for _, step := range []struct {
		key tea.KeyPressMsg
		col int
	}{
		{tea.KeyPressMsg{Code: tea.KeyEnd}, len(src)},
		{tea.KeyPressMsg{Code: tea.KeyHome}, 0},
		{tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl}, 4},
		{tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl}, len(src)},
		{tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl}, 5},
	} {
		e.Handle(step.key, src)
		if !e.window.partial() {
			t.Fatalf("%s expanded the entire line", step.key)
		}
		e.Lines(72, 12)
		if e.Column() != step.col || e.Line() != 0 || e.Value() != src || e.HasSelection() {
			t.Fatalf("%s moved to %d, want %d on the unchanged line", step.key, e.Column(), step.col)
		}
		if top, y := e.ScrollYOffset(), e.caretY(); y < top || y >= top+e.Height() {
			t.Fatalf("%s left the caret at %d outside the page starting at %d", step.key, y, top)
		}
	}
}

func TestEditorHighlightAfterClippedPrefix(t *testing.T) {
	// Include resets and several tokens before the window starts.
	text := "items: [1, 中文, 'e\u0301🇨🇳', true, 3, 另一个值, 42] # tail"
	styled := Highlight(text)
	if !strings.Contains(styled, "\x1b") {
		t.Fatal("missing YAML colors")
	}
	for cut := range text {
		hidden := utf8.RuneCountInString(text[:cut])
		for _, start := range []int{0, 1, 5} {
			for _, clip := range []bool{true, false} {
				want := styledRunes(styled, 0, hidden+start, hidden+start+8, clip)
				if got := styledRunes(styled, cut, start, start+8, clip); got != want {
					t.Fatalf("wrong color or text at byte %d + %d runes (clip %t)", cut, start, clip)
				}
			}
		}
	}
}

func TestEditorReturnToCroppedPreview(t *testing.T) {
	// A newline before the long line must not count towards its byte offset.
	const width, height = 87, 10
	src := "first: 一\nname: " + strings.Repeat("中🧑🏿‍💻e\u0301xyz", 1800) + "\n# tail"
	e := NewEditor(src)
	e.Focus()
	e.Lines(width, height)
	e.Scroll(93)
	before := e.Lines(width, height)
	if e.preview == nil || e.preview.window.first != 1 || e.preview.window.column == 0 {
		t.Fatal("expected a clipped preview on the second line")
	}
	e.Scroll(48)
	e.Lines(width, height)
	e.Scroll(-48)
	if got := e.Lines(width, height); !slices.Equal(before, got) {
		t.Fatal("returning to a distant preview changed its colors")
	}
	p := e.PositionAt(19, 5)
	e.BeginSelection(19, 5)
	e.EndSelection()
	if e.Line() != p.Row || e.Column() != p.Col {
		t.Fatal("click moved across a hidden prefix")
	}
	// A click also highlights the current line. Compare the active
	// presentation only with another view of that same caret.
	before = e.Lines(width, height)
	e.Handle(tea.KeyPressMsg{Code: '字', Text: "字"}, src)
	e.Lines(width, height)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyBackspace}, e.Value())
	e.Lines(width, height)
	if e.Value() != src || e.Column() != p.Col {
		t.Fatal("editing changed the hidden text or caret")
	}
	e.Scroll(48)
	e.Lines(width, height)
	e.Scroll(93 - e.ScrollYOffset())
	if got := e.Lines(width, height); !slices.Equal(got, before) {
		t.Fatal("returning to the same wraps changed their colors")
	}
}

func TestEditorLongLineHighlightIncludesClippedRow(t *testing.T) {
	for _, prefix := range []string{"", "mode: rule\n"} {
		// The window ends inside the first item. The tokenizer can consume
		// it without reaching the closing bracket and newline.
		src := prefix + "items: [" + strings.Repeat("x", 24000) + ", 2]\n# " + strings.Repeat("z", 16000)
		e := NewEditor(src)
		e.Focus()
		e.Lines(128, 26)
		row := strings.Count(prefix, "\n")
		if !e.window.partial() || len(e.styled) <= row || e.styled[row] != strings.Split(Highlight(src), "\n")[row] {
			t.Fatal("highlighting omitted all or part of the clipped line")
		}
	}
}

func TestEditorDeleteKeepsNewlineAfterLastGrapheme(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyDelete}, {Code: 'd', Mod: tea.ModCtrl}} {
		for _, last := range []string{"1", "界", "e\u0301", "👨‍👩‍👧"} {
			e := NewEditor("a: " + last + "\nb: 2")
			e.Focus()
			e.Lines(48, 5)
			e.SetCursorColumn(3)
			e.Handle(key, e.Value())
			if e.Value() != "a: \nb: 2" || e.Line() != 0 || e.Column() != 3 {
				t.Fatalf("deleting %q with %s produced %q at %d:%d", last, key, e.Value(), e.Line(), e.Column())
			}
			e.Handle(key, e.Value())
			if e.Value() != "a: b: 2" {
				t.Fatalf("delete at the newline did not join the lines: %q", e.Value())
			}
		}
	}
}

func TestEditorForwardDeleteSelectionAndEmptyLine(t *testing.T) {
	e := NewEditor("abc\n\ndef")
	e.Focus()
	e.Lines(48, 5)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDelete}, e.Value())
	e.Handle(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}, e.Value())
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDelete}, e.Value())
	if e.Value() != "c\n\ndef" || e.HasSelection() {
		t.Fatalf("delete in a line or over a selection produced %q", e.Value())
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDown}, e.Value())
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDelete}, e.Value())
	if e.Value() != "c\ndef" {
		t.Fatalf("delete on an empty line produced %q", e.Value())
	}
}

func TestEditorClearsEmptyAnchorBeforeJoiningLines(t *testing.T) {
	e := NewEditor("alpha\n")
	e.Focus()
	e.Lines(48, 5)
	e.MoveToEnd()
	for _, msg := range []tea.KeyPressMsg{
		{Code: tea.KeyRight, Mod: tea.ModCtrl | tea.ModShift},
		{Code: tea.KeyBackspace, Mod: tea.ModCtrl},
		{Code: tea.KeyLeft, Mod: tea.ModCtrl | tea.ModShift},
	} {
		e.Handle(msg, e.Value())
		e.Lines(48, 5)
	}
	if _, end, ok := e.Selection(); !ok || end.Row != 0 || end.Col != 5 {
		t.Fatalf("invalid selection after joining lines: %+v", e.SelectionState())
	}
	e.Handle(tea.PasteMsg{Content: "beta"}, e.Value())
	if e.Value() != "beta" {
		t.Fatal("the replacement must cover the merged line")
	}
}

func TestEditorLongWordKeysMatchTextarea(t *testing.T) {
	right := tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl}
	selectLeft := tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl | tea.ModShift}
	selectRight := tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl | tea.ModShift}
	for _, tc := range []struct {
		name, text string
		keys       []tea.KeyPressMsg
	}{
		{"selection direction", strings.Repeat("ab", 135) + " end", []tea.KeyPressMsg{
			right, selectLeft, {Code: 'u', Mod: tea.ModAlt}, selectLeft, selectRight,
		}},
		{"whitespace cluster", "  \u0301" + strings.Repeat("aB", 135), []tea.KeyPressMsg{
			{Code: 'l', Mod: tea.ModAlt}, {Code: tea.KeyBackspace, Mod: tea.ModCtrl},
		}},
		{"cross lines", "one\n  \n" + strings.Repeat("汉e\u0301", 56), []tea.KeyPressMsg{
			right, selectRight, selectLeft, {Code: tea.KeyDelete, Mod: tea.ModCtrl},
		}},
		{"vertical after word selection", strings.Repeat("x", 36) + "\n" + strings.Repeat("y", 280), []tea.KeyPressMsg{
			{Code: tea.KeyEnd}, {Code: tea.KeyDown}, selectLeft, {Code: tea.KeyDown, Mod: tea.ModShift},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, want := NewEditor(tc.text), NewEditor(tc.text)
			for _, e := range []*Editor{&got, &want} {
				e.Focus()
				e.Lines(56, 5)
			}
			for i, k := range tc.keys {
				got.Handle(k, got.Value())
				*want.Model, _ = want.Model.Update(k)
				if !slices.Equal(got.Lines(56, 5), want.Lines(56, 5)) || got.Value() != want.Value() ||
					got.SelectionState() != want.SelectionState() || got.ScrollYOffset() != want.ScrollYOffset() {
					t.Fatalf("step %d (%s) at %v, want %v", i, k, got.SelectionState(), want.SelectionState())
				}
			}
		})
	}
}

func BenchmarkEditorDeepScroll(b *testing.B) {
	for _, sample := range []struct{ name, word string }{
		{"ascii", "payload"}, {"mixed", "测试日本abc"}, {"emoji", "a\u0301🙂🇨🇳Z"},
	} {
		b.Run(sample.name, func(b *testing.B) {
			src := "name: " + strings.Repeat(sample.word, (8<<20-128)/len(sample.word)) + "\n# end"
			e := NewEditor(src)
			e.Focus()
			e.Lines(100, 19)
			start := e.indexRows().top(e.LineCount()) * 92 / 100
			e.Scroll(start)
			e.Lines(100, 19)
			delta := 3
			b.ReportAllocs()
			for b.Loop() {
				top := e.ScrollYOffset()
				if top >= start+126 {
					delta = -3
				} else if top <= start {
					delta = 3
				}
				e.Scroll(delta)
				e.Lines(100, 19)
				if e.ScrollYOffset() != top+delta {
					b.Fatal("lost scroll position")
				}
			}
			if e.Value() != src || e.Line() != 0 || e.Column() != 0 || e.HasSelection() {
				b.Fatal("scrolling changed the draft or caret")
			}
		})
	}
}

func BenchmarkEditorLongScalar(b *testing.B) {
	plain := "key: " + strings.Repeat("x", 64<<10)
	for _, at := range []string{"start", "end", "jump", "paste", "mixed"} {
		b.Run(at, func(b *testing.B) {
			src := plain
			if at == "mixed" {
				const item = "香港, e\u0301, 🇨🇳, example.invalid, "
				src = "tags: [" + strings.Repeat(item, (64<<10)/len(item)) + "last]"
			}
			e := NewEditor(src)
			e.Focus()
			e.Lines(72, 12)
			if at == "end" {
				e.MoveToEnd()
				e.Lines(72, 12)
			}
			if at == "mixed" {
				e.Scroll(200)
				e.Lines(72, 12)
				e.BeginSelection(12, 5)
				e.EndSelection()
			}
			input := []tea.Msg{tea.KeyPressMsg{Code: 'y', Text: "y"}, tea.KeyPressMsg{Code: tea.KeyBackspace}}
			switch at {
			case "jump":
				input = []tea.Msg{tea.KeyPressMsg{Code: tea.KeyEnd}, tea.KeyPressMsg{Code: tea.KeyHome}}
			case "paste":
				input[0] = tea.PasteMsg{Content: "y"}
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				e.Handle(input[i%2], e.Value())
				e.Lines(72, 12)
				i++
			}
		})
	}
}

func TestEditorLongLinePageFromPreview(t *testing.T) {
	const width, rows = 72, 8
	src := strings.Repeat("x", 32<<10)
	for _, direction := range []int{-1, 1} {
		e := NewEditor(src)
		e.Focus()
		e.Lines(width, rows)
		e.Scroll(85)
		e.Lines(width, rows)
		e.BeginSelection(36, 4)
		e.EndSelection()
		e.Lines(width, rows)
		old := e.Column()
		if e.window.column == 0 || !e.Scroll(-direction*54) || e.preview == nil {
			t.Fatal("expected a distant preview from a clipped caret line")
		}
		e.Lines(width, rows)
		k := tea.KeyPressMsg{Code: tea.KeyPgDown}
		if direction < 0 {
			k.Code = tea.KeyPgUp
		}
		e.Handle(k, src)
		after := e.Lines(width, rows)
		want := old + direction*rows*e.Width()
		y := 0
		if direction > 0 {
			y = rows - 1
		}
		if len(after) != rows || e.Value() != src || e.Column() != want || e.PositionAt(36, y).Col != want || e.HasSelection() {
			t.Fatalf("page away from preview: %v at %d, want %d, visible %d", k, e.Column(), want, e.PositionAt(36, y).Col)
		}
	}
}

func TestEditorLongLineNavigateAndExtendSelection(t *testing.T) {
	const width, rows = 72, 8
	src := strings.Repeat("0123456789", 4000)
	e := NewEditor(src)
	e.Focus()
	e.Lines(width, rows)
	press := func(k tea.KeyPressMsg) {
		t.Helper()
		e.Handle(k, src)
		if !e.window.partial() {
			t.Fatalf("%v expanded the entire scalar", k)
		}
		e.Lines(width, rows)
	}
	e.Scroll(80)
	e.Lines(width, rows)
	for range 5 {
		press(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	anchor := e.Column()
	if anchor != ((80+rows-1)+4*rows)*e.Width() {
		t.Fatalf("pages stopped at %d", anchor)
	}
	for _, d := range []int{1, -1} {
		k := tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}
		if d < 0 {
			k.Code = tea.KeyUp
		}
		for range 30 {
			press(k)
		}
		if d > 0 {
			end := anchor + 30*e.Width()
			if e.Column() != end || e.SelectedText() != src[anchor:end] {
				t.Fatalf("selection from %d stopped at %d, expected %d", anchor, e.Column(), end)
			}
		}
	}
	if e.Column() != anchor || e.HasSelection() || e.Value() != src {
		t.Fatal("reversing the movement lost the original position")
	}
}

func TestEditorLongLineSelectionWhileBrowsing(t *testing.T) {
	const width, rows = 72, 8
	src := strings.Repeat("0123456789", 4000)
	e := NewEditor(src)
	e.Focus()
	e.Lines(width, rows)
	e.Scroll(85)
	e.Lines(width, rows)
	e.BeginSelection(14, 2)
	e.ExtendSelection(36, 4)
	e.EndSelection()
	lines := e.Lines(width, rows)
	start, end, ok := e.Selection()
	if !ok || e.window.column == 0 {
		t.Fatal("expected a selection in a clipped line")
	}
	sel := src[start.Col:end.Col]
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyLeftShift, Mod: tea.ModShift}, {Code: tea.KeyRightCtrl, Mod: tea.ModCtrl}} {
		e.Handle(key, src)
		if !e.window.partial() || e.SelectedText() != sel {
			t.Fatalf("modifier %v disturbed the selection", key)
		}
	}
	for _, top := range []int{86, 176, 24, 85} {
		e.Scroll(top - e.ScrollYOffset())
		e.Lines(width, rows)
		e.Handle(textarea.Blink(), src)
		view := e.Lines(width, rows)
		if e.ScrollYOffset() != top || e.SelectedText() != sel || e.Value() != src || !e.window.partial() {
			t.Fatalf("selection changed or the full line loaded at %d, now at %d", top, e.ScrollYOffset())
		}
		if top == 85 && !slices.Equal(lines, view) {
			t.Fatal("selection highlight lost on return")
		}
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModShift}, src)
	if e.Value() != src[:start.Col]+src[end.Col:] || e.HasSelection() || e.Column() != start.Col || !e.window.partial() {
		t.Fatal("replacement lost hidden text or expanded the line")
	}
}

func TestEditorWordSelectionNearNewline(t *testing.T) {
	const width, rows = 87, 12
	const left, right = "e\u0301 ", " 👩🏻‍💻"
	word := strings.Repeat("ĒβXYZ台北3", 2400)
	line := left + word + right
	src := "one\n" + line + "\nthree"
	start := utf8.RuneCountInString(left) + utf8.RuneCountInString(word)/2
	for _, tc := range []struct {
		name             string
		code             rune
		afterSpace, edge int
		next             textarea.Position
	}{
		{"backward", tea.KeyLeft, 2, 0, textarea.Position{Row: 0, Col: 3}},
		{"forward", tea.KeyRight, utf8.RuneCountInString(left+word) + 1, utf8.RuneCountInString(line), textarea.Position{Row: 2, Col: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor(src)
			e.Focus()
			e.Lines(width, rows)
			e.placeCaret(src, 1, start)
			e.Lines(width, rows)
			e.Handle(tea.KeyPressMsg{Code: tc.code, Mod: tea.ModCtrl | tea.ModShift}, src)
			e.Lines(width, rows)
			if e.lineAnchor == nil {
				t.Fatal("expected an offscreen word selection anchor")
			}
			for i, want := range []textarea.Position{{Row: 1, Col: tc.afterSpace}, {Row: 1, Col: tc.edge}, tc.next} {
				e.Handle(tea.KeyPressMsg{Code: tc.code, Mod: tea.ModShift}, src)
				if !e.window.partial() {
					t.Errorf("step %d loaded the entire line while extending a remote selection", i)
				}
				e.Lines(width, rows)
				a, b, ok := e.Selection()
				anchor := textarea.Position{Row: 1, Col: start}
				if tc.code == tea.KeyLeft {
					a, b = b, a
				}
				if !ok || a != anchor || b != want || e.Line() != want.Row || e.Column() != want.Col || e.Value() != src {
					t.Fatalf("step %d selection %v to %v, caret %d:%d, want %v to %v", i, a, b, e.Line(), e.Column(), anchor, want)
				}
			}
			prefix, suffix := string([]rune(line)[:start]), string([]rune(line)[start:])
			selected, replaced := suffix+"\n", "one\n"+prefix+"!three"
			if tc.code == tea.KeyLeft {
				selected, replaced = "\n"+prefix, "one!"+suffix+"\nthree"
			}
			e.Lines(49, 6)
			if e.SelectedText() != selected {
				t.Fatal("resize changed the text to copy")
			}
			e.Handle(tea.PasteMsg{Content: "!"}, src)
			if e.Value() != replaced || e.HasSelection() {
				t.Fatal("paste did not replace the entire selected range")
			}
		})
	}
}

func TestEditorWordSelectionAcrossWindows(t *testing.T) {
	const width, rows = 72, 5
	word := strings.Repeat("x", 36<<10)
	src := word + "\n" + strings.Repeat("abc\n", 90)
	start := len(word) / 2
	e := NewEditor(src)
	e.Focus()
	e.Lines(width, rows)
	e.placeCaret(src, 0, start)
	e.Lines(width, rows)
	selectMore := func(code rune, mod tea.KeyMod) {
		t.Helper()
		e.Handle(tea.KeyPressMsg{Code: code, Mod: tea.ModShift | mod}, src)
		e.Lines(width, rows)
		if len(e.window.local) >= longLineSize {
			t.Fatalf("loaded the entire word at %d:%d", e.Line(), e.Column())
		}
	}
	selectMore(tea.KeyRight, tea.ModCtrl)
	selectMore(tea.KeyRight, 0)
	for range 70 {
		selectMore(tea.KeyDown, 0)
	}
	if e.Line() != 71 || e.Column() != 0 || e.SelectedText() != word[start:]+"\n"+strings.Repeat("abc\n", 70) {
		t.Fatal("selection changed after both ends of the long line left the screen")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyBackspace}, src)
	if e.Value() != word[:start]+strings.Repeat("abc\n", 20) || e.Line() != 0 || e.Column() != start || e.HasSelection() {
		t.Fatal("deletion did not restore the hidden anchor")
	}
}

func TestEditorWordSelectionResizeBeforeDelete(t *testing.T) {
	const margin = "e\u0301 "
	word := strings.Repeat("ĒβXYZ台北3", 1300)
	src := "a: object\nb: other\n" + margin + word + " end\nc: after\nd: last"
	e := NewEditor(src)
	e.Focus()
	e.Lines(87, 12)
	e.placeCaret(src, 2, utf8.RuneCountInString(margin)+utf8.RuneCountInString(word)/2)
	e.Lines(87, 12)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl | tea.ModShift}, src)
	for range 3 {
		e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}, src)
	}
	e.Lines(87, 12)
	if e.lineAnchor == nil || e.ScrollYOffset() != 1 {
		t.Fatalf("expected a hidden anchor and second line at top, got %v at %d", e.lineAnchor, e.ScrollYOffset())
	}
	e.Lines(120, 33)
	if e.lineAnchor != nil || !e.window.partial() || e.ScrollYOffset() != 1 {
		t.Fatalf("expected to see both endpoints after widening, got %v at %d", e.lineAnchor, e.ScrollYOffset())
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDelete}, src)
	e.Lines(120, 33)
	if e.Line() != 1 || e.Column() != 8 || e.ScrollYOffset() != 1 || e.Value() != "a: object\nb: other"+word[len(word)/2:]+" end\nc: after\nd: last" {
		t.Fatalf("deleting mixed-width text moved the view to %d:%d@%d", e.Line(), e.Column(), e.ScrollYOffset())
	}
}
