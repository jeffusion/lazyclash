package document

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
)

func numberedDocument(count int) string {
	var b strings.Builder
	for i := range count {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "  - DOMAIN,edge-%04d.example.invalid,DIRECT", i)
	}
	return b.String()
}

func TestBasicHanWidthMatchesGraphemeScanner(t *testing.T) {
	for r := rune(0x4e00); r <= 0x9fff; r++ {
		s := string(r)
		if !startsHan(s) || len(s) != 3 || uniseg.StringWidth(s) != 2 {
			t.Fatalf("unexpected width or encoding for %U", r)
		}
	}
	for _, s := range []string{"", "a", "\xe4\xb8", "\xe4\xb8\x01", "𠮷", "あ", "\u4dff", "\ua000"} {
		if startsHan(s) {
			t.Fatalf("unexpected fast path for %q", s)
		}
	}
}

func TestEditorWindowWrapMatchesTextarea(t *testing.T) {
	m := textarea.New()
	m.Prompt = ""
	m.ShowLineNumbers = false
	for _, width := range []int{1, 2, 3, 5, 8, 13, 15, 24, 80} {
		m.SetWidth(width)
		for _, text := range []string{
			"", "x", strings.Repeat("x", width), strings.Repeat("a ", width),
			"  - DOMAIN-SUFFIX,example.invalid,测试选择", "longword   end   ",
			"  组合 e\u0301 👨‍👩‍👧 📡 🇨🇳\u00a0👋🏾    一二三", "🇺🇸✈️3️⃣\u2009◌\u0301",
			strings.Repeat("a界🇨क्字x", 4), "中\u200a☘क☘漢c一©  X", "x 🇲क字  tail",
			"汉字abc测试 中\u0301文\ufe0f一\U000e0100👋🏾字", "漢A🇨🇳字🇯🇵🇨🇦 \u4e00\u9fff",
		} {
			m.SetValue(text)
			var starts []int
			got := scanWrappedRows(m.Value(), m.Width(), func(b int) { starts = append(starts, b) })
			if want := m.LineInfo().Height; got != want {
				t.Fatalf("%q at width %d: got %d rows, textarea has %d", text, m.Width(), got, want)
			}
			for i, b := range starts {
				want := m.PositionAt(0, i+1-m.ScrollYOffset()).Col
				if col := utf8.RuneCountInString(m.Value()[:b]); col != want {
					t.Fatalf("%q at width %d: row %d starts at %d, want %d", text, m.Width(), i+1, col, want)
				}
			}
		}
	}
}

func TestEditorASCIIWordWrapOffsets(t *testing.T) {
	m := textarea.New()
	m.Prompt = ""
	m.ShowLineNumbers = false
	for _, tc := range []struct {
		width        int
		prefix, tail string
	}{
		{32, "", ""}, // A full final row needs a separate cursor row.
		{12, "key: ", "  end"},
		{16, "- ", "\uFE0F\u20E3 字"}, // The last digit belongs to the keycap.
		{9, " 前缀 ", "\u0301后缀"},
	} {
		text := tc.prefix + strings.Repeat("1", longLineSize) + tc.tail
		m.SetWidth(tc.width)
		m.SetValue(text)
		var offsets []int
		rows := scanWrappedRows(text, m.Width(), func(pos int) { offsets = append(offsets, pos) })
		if rows != m.LineInfo().Height || rows != len(offsets)+1 || wrappedHeight(text, m.Width()) != rows {
			t.Fatalf("width %d: got %d rows and %d breaks, textarea has %d", m.Width(), rows, len(offsets), m.LineInfo().Height)
		}
		for _, i := range []int{0, 1, len(offsets) / 2, len(offsets) - 2, len(offsets) - 1} {
			want := m.PositionAt(0, i+1-m.ScrollYOffset()).Col
			if got := utf8.RuneCountInString(text[:offsets[i]]); got != want {
				t.Fatalf("width %d: row %d starts at %d, want %d", m.Width(), i+1, got, want)
			}
		}
	}
}

func TestEditorVisibleColorsIncludeOnlyCompleteGlyphs(t *testing.T) {
	// Include a long quoted value, a change of color and wide graphemes.
	text := "key: \"" + strings.Repeat("测试👋🏾e\u0301abc", 80) + "\" # 备注"
	e := NewEditor(text)
	e.Focus()
	e.Lines(33, 3)
	for _, delta := range []int{0, 12, 1000} {
		e.Scroll(delta)
		e.Lines(33, 3)
		first, next := e.PositionAt(0, 0), e.PositionAt(0, 3)
		got := e.visibleColors(0, first.Col, 3)
		full := uv.NewStyledString(Highlight(text)).Lines(ansi.GraphemeWidth)[0]
		var want uv.Line
		offset := 0
		for _, cell := range full {
			if offset >= first.Col && offset < next.Col {
				want = append(want, cell)
			}
			offset += len([]rune(cell.Content))
		}
		if len(want) == 0 || got.Render() != want.Render() {
			t.Fatalf("wrong styles at wrapped offsets %d..%d", first.Col, next.Col)
		}
	}
	// At exactly one line of text the caret has its own empty wrap.
	e = NewEditor("mode: global")
	e.Focus()
	e.MoveToEnd()
	e.Lines(20, 2)
	if colors := e.visibleColors(0, len("mode: global"), 2); len(colors) != 0 {
		t.Fatalf("unexpected cells in the trailing reset: %v", colors)
	}
}

func TestEditorUsesOnlyCompleteHighlightPrefixes(t *testing.T) {
	entries := strings.Repeat("  - {name: 测试, port: 42, enabled: true} # 行尾\n", 700)
	for _, tc := range []struct {
		name, source string
	}{
		{"nodes", "proxies:\n" + entries},
		{"block scalar", "text: |\n" + entries + "mode: rule\n"},
		{"quoted", "text: \"begin\n" + entries + "  end\"\nmode: rule\n"},
		{"unfinished", "text: \"begin\n" + entries},
		{"escapes", "text: \"\\x41\\u8bd5\"\nproxies:\n" + entries},
	} {
		t.Run(tc.name, func(t *testing.T) {
			full := strings.Split(Highlight(tc.source), "\n")
			for _, at := range []int{120, 5200, 12000, len(tc.source)} {
				need := strings.LastIndexByte(tc.source[:at], '\n')
				prefix, _ := new(editorLexer).highlightPrefix(tc.source, need, 0)
				if len(prefix) <= strings.Count(tc.source[:need], "\n") || len(prefix) > len(full) ||
					!slices.Equal(prefix, full[:len(prefix)]) {
					t.Fatalf("different coloring or missing row at byte %d", need)
				}
				if tc.name == "nodes" && at == 120 && len(prefix) == len(full) {
					t.Fatal("highlighted the entire list for the first page")
				}
			}
		})
	}
}

func TestEditorListHighlightRestartsOnlyAtBlockEntries(t *testing.T) {
	for _, tc := range []struct {
		name, header, item string
		reuse              bool
	}{
		{"plain", "rules:\n", "  - DOMAIN,example.invalid,DIRECT\n", true},
		{"nested", "proxies:\n", "  - {name: 线路, port: 80, extra: [1, 2]}\n", true},
		{"multiline", "items:\n", "  - name: 测试\n    value: 42\n", true},
		{"block", "value: |\n", "  - name: 测试\n", false},
		{"quoted", "value: \"begin\n", "  - test\n", false},
		{"flow", "value: [\n", "  - test,\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.header + strings.Repeat(tc.item, 145) + "  - final"
			e := NewEditor(src)
			e.Focus()
			e.Lines(64, 8)
			e.MoveToEnd()
			e.Lines(64, 8)
			// A small document can already have all its lines highlighted.
			// The first edit at EOF records the new window's boundary.
			e.Handle(tea.KeyPressMsg{Code: 'x', Text: "x"}, e.Value())
			e.Lines(64, 8)
			if got := e.restart.first != 0; got != tc.reuse {
				t.Fatalf("block boundary available = %t, want %t", got, tc.reuse)
			}
			for _, text := range []string{": ", "[true, 42]", " # 备注", "\"", "'"} {
				e.Handle(tea.PasteMsg{Content: text}, e.Value())
				e.Lines(64, 8)
				if !slices.Equal(e.styled, strings.Split(Highlight(e.Value()), "\n")) {
					t.Fatalf("partial highlighting differs from a full scan after %q", text)
				}
			}
			e.MoveToBegin()
			e.Handle(tea.KeyPressMsg{Code: '#', Text: "#"}, e.Value())
			e.Lines(64, 8)
			if e.restart.first != 0 || e.styled[0] != strings.Split(Highlight(e.Value()), "\n")[0] {
				t.Fatal("editing above the previous block retained stale highlighting")
			}
		})
	}
}

func TestEditorResizesDistantPreviewWithoutMovingSelection(t *testing.T) {
	source := numberedDocument(400)
	e := NewEditor(source)
	e.Focus()
	e.Lines(80, 8)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}, source)
	e.Lines(80, 8)
	selection := e.SelectionState()
	e.Scroll(210)
	for _, size := range [][2]int{{80, 8}, {95, 14}, {76, 4}, {80, 8}} {
		lines := e.Lines(size[0], size[1])
		if len(lines) != size[1] || e.ScrollYOffset() != 210 || e.PositionAt(0, 0).Row != 210 ||
			!strings.Contains(ansi.Strip(lines[0]), "edge-0210.") || e.SelectionState() != selection {
			t.Fatalf("resizing to %v lost preview or selection at row %d", size, e.ScrollYOffset())
		}
	}
	e.Scroll(1000)
	e.Lines(80, 16)
	if e.ScrollYOffset() != 384 || e.SelectionState() != selection || e.Value() != source {
		t.Fatal("growing a preview at EOF changed the document or left empty rows")
	}
}

func TestEditorPageKeysAfterDistantRewrap(t *testing.T) {
	source := strings.Repeat("  - DOMAIN,example.com,"+strings.Repeat("x", 28)+"\n", 400)
	e := NewEditor(source)
	e.Focus()
	e.Lines(45, 14)
	e.placeCaret(source, 210, 5)
	e.Lines(45, 14)
	if e.ScrollYOffset() <= 210 {
		t.Fatal("expected wrapped lines above the caret")
	}
	e.Lines(100, 8)
	if e.Line() != 210 || e.ScrollYOffset() != 210 || e.PositionAt(0, 0).Row != 210 {
		t.Fatalf("widening moved caret or viewport to %d, %d", e.Line(), e.ScrollYOffset())
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyPgDown}, source)
	e.Lines(100, 8)
	if e.Line() != 217 || e.Column() != 5 {
		t.Fatalf("page down after widening moved to %d:%d", e.Line(), e.Column())
	}
	e.Lines(45, 14)
	if e.PositionAt(0, 13).Row != 217 || e.Line() != 217 || e.Value() != source {
		t.Fatal("narrowing lost the last visible row or changed the document")
	}
}

func TestEditorPageKeysAfterDistantScroll(t *testing.T) {
	source := numberedDocument(400)
	for _, tc := range []struct {
		row, scroll int
		key         rune
		want        int
	}{
		{0, 200, tea.KeyPgDown, 208},
		{399, -200, tea.KeyPgUp, 191},
		{150, 100, tea.KeyPgUp, 141},
		{150, -100, tea.KeyPgDown, 159},
		{0, 200, tea.KeyPgUp, 0},
		{399, -200, tea.KeyPgDown, 399},
	} {
		e := NewEditor(source)
		e.Focus()
		e.Lines(80, 9)
		e.placeCaret(source, tc.row, 8)
		e.Lines(80, 9)
		if !e.Scroll(tc.scroll) || e.Line() != tc.row {
			t.Fatalf("scrolling moved the caret from %d", tc.row)
		}
		e.Lines(80, 9)
		msg := tea.KeyPressMsg{Code: tc.key}
		e.Handle(msg, source)
		e.Lines(80, 9)
		top := e.ScrollYOffset()
		if e.Line() != tc.want || e.Column() != 8 || e.HasSelection() || tc.want < top || tc.want >= top+9 ||
			e.Model.LineCount() == e.LineCount() || e.Value() != source {
			t.Fatalf("%s after %d + %d: got %d:%d, top %d, want row %d", msg, tc.row, tc.scroll, e.Line(), e.Column(), top, tc.want)
		}
	}
}

func TestEditorWindowMaintainsLogicalLinesAndSelection(t *testing.T) {
	source := numberedDocument(360)
	e := NewEditor(source)
	e.Focus()
	const width, height = 74, 9
	e.Lines(width, height)
	if e.Model.LineCount() >= e.LineCount() {
		t.Fatal("the entire document was loaded in the viewport")
	}
	if !e.Scroll(200) || e.Line() != 0 || e.ScrollYOffset() != 200 {
		t.Fatal("distant browsing moved the caret")
	}
	if first := ansi.Strip(e.Lines(width, height)[0]); !strings.Contains(first, "201│ ") || !strings.Contains(first, "edge-0200.") {
		t.Fatalf("wrong numbered viewport: %q", first)
	}
	e.BeginSelection(0, 0)
	e.ExtendSelection(0, 2)
	e.EndSelection()
	want := strings.Join(strings.Split(source, "\n")[200:202], "\n") + "\n"
	if e.SelectedText() != want || e.Line() != 202 || e.Column() != 0 {
		t.Fatal("selection was not relative to the displayed rows")
	}
	e.Lines(width, height)
	if !e.Scroll(-100) || e.SelectedText() != want {
		t.Fatal("browsing discarded the offscreen selection")
	}
	if _, failure := e.Handle(tea.PasteMsg{Content: "# 替换\r\n"}, e.Value()); failure != "" {
		t.Fatal(failure)
	}
	e.Lines(width, height)
	wantText := strings.Replace(source, want, "# 替换\n", 1)
	if e.Value() != wantText || e.LineCount() != 359 || e.Line() != 201 {
		t.Fatal("replacement changed the hidden prefix or suffix")
	}
	e.SelectAll()
	if e.SelectedText() != wantText {
		t.Fatal("select all was limited to the active block")
	}
}

func TestEditorWindowKeepsPreferredColumnAndRevealsRewrappedCaret(t *testing.T) {
	source := strings.Repeat("这是较长的一行 long text long text long text long text long text\n#\n#\n", 100)
	e := NewEditor(source)
	e.SetVirtualCursor(false)
	e.Focus()
	e.Lines(90, 10)
	e.SetCursorColumn(20)
	for range 81 {
		e.Handle(tea.KeyPressMsg{Code: tea.KeyDown}, e.Value())
		e.Lines(90, 10)
	}
	if e.Line() != 81 || e.Column() != 20 {
		t.Fatalf("preferred column lost at %d:%d", e.Line(), e.Column())
	}
	e.Lines(29, 6)
	if caret := e.Cursor(); caret == nil || caret.Position.Y < 0 || caret.Position.Y >= 6 {
		t.Fatalf("offscreen cursor after narrowing: %v", caret)
	}
	if e.Value() != source {
		t.Fatal("wrapping modified the document")
	}
}

func TestEditorShiftKeepsColumnAcrossWindowChange(t *testing.T) {
	for _, held := range []bool{false, true} {
		const width, height = 70, 8
		rows := strings.Split(numberedDocument(140), "\n")
		// Moving onto this short line recenters the editing window.
		rows[24] = "#"
		rows[25] = "香港节点 example.invalid"
		source := strings.Join(rows, "\n")
		e := NewEditor(source)
		e.Focus()
		e.Lines(width, height)
		e.SetCursorColumn(15)
		step := func(code rune, shift bool) {
			k := tea.KeyPressMsg{Code: code}
			if shift {
				k.Mod = tea.ModShift
			}
			e.Handle(k, source)
			e.Lines(width, height)
		}
		for range 24 {
			step(tea.KeyDown, held)
		}
		if e.Line() != 24 || e.Column() != 1 {
			t.Fatalf("wrong short line %d:%d", e.Line(), e.Column())
		}
		before := e.SelectedText()
		if held != (before != "") {
			t.Fatalf("Shift held=%t, unexpected selection at short line", held)
		}
		step(tea.KeyDown, true)
		want := before + "\n香港节点 exampl"
		if e.Line() != 25 || e.Column() != 11 || e.SelectedText() != want {
			t.Fatalf("Shift held=%t, got %d:%d, %d selected bytes, want %d", held, e.Line(), e.Column(), len(e.SelectedText()), len(want))
		}
		step(tea.KeyUp, true)
		if e.SelectedText() != before || e.Line() != 24 || e.Column() != 1 || e.Value() != source {
			t.Fatalf("Shift held=%t, reversing the selection did not return to its previous state", held)
		}
	}
}

func TestEditorNewlineResetsPreferredColumn(t *testing.T) {
	for _, extra := range []int{0, 240} {
		for _, shift := range []bool{false, true} {
			t.Run(fmt.Sprintf("extra=%d/shift=%t", extra, shift), func(t *testing.T) {
				text := "dns:\n  #\n  enable: true\n" + strings.Repeat("# keep\n", extra)
				e := NewEditor(text)
				e.Focus()
				e.Lines(60, 6)
				press := func(k tea.KeyPressMsg) {
					e.Handle(k, e.Value())
					e.Lines(60, 6)
				}
				press(tea.KeyPressMsg{Code: tea.KeyEnd})
				press(tea.KeyPressMsg{Code: tea.KeyDown})
				press(tea.KeyPressMsg{Code: tea.KeyEnter})
				if e.Line() != 2 || e.Column() != 0 {
					t.Fatalf("newline ended at %d:%d", e.Line(), e.Column())
				}
				move := tea.KeyPressMsg{Code: tea.KeyDown}
				want := ""
				if shift {
					move.Mod = tea.ModShift
					want = "\n"
				}
				press(move)
				if e.Line() != 3 || e.Column() != 0 || e.SelectedText() != want {
					t.Fatalf("down from newline at %d:%d selected %q", e.Line(), e.Column(), e.SelectedText())
				}
				if shift {
					press(tea.KeyPressMsg{Code: tea.KeyBackspace})
					if e.Value() != text {
						t.Error("deleting the selected newline also changed the next setting")
					}
				}
			})
		}
	}
}

func TestEditorClickResetsPreferredColumn(t *testing.T) {
	const width, height = 72, 8
	source := numberedDocument(250)
	for _, scroll := range []int{0, 130} {
		for _, shift := range []bool{false, true} {
			t.Run(fmt.Sprintf("scroll=%d/shift=%t", scroll, shift), func(t *testing.T) {
				e := NewEditor(source)
				e.Focus()
				e.Lines(width, height)
				e.SetCursorColumn(21)
				down := tea.KeyPressMsg{Code: tea.KeyDown}
				e.Handle(down, source)
				e.Lines(width, height)
				if scroll > 0 {
					e.Scroll(scroll)
					e.Lines(width, height)
				}
				e.BeginSelection(9, 2)
				e.EndSelection()
				e.Lines(width, height)
				row, col := e.Line(), e.Column()
				if row != scroll+2 || col <= 0 || col >= 21 {
					t.Fatalf("unexpected click position %d:%d", row, col)
				}
				if shift {
					down.Mod = tea.ModShift
				}
				e.Handle(down, source)
				e.Lines(width, height)
				if e.Line() != row+1 || e.Column() != col || e.Value() != source {
					t.Fatalf("down from %d:%d landed at %d:%d", row, col, e.Line(), e.Column())
				}
				want := ""
				if shift {
					lines := strings.Split(source, "\n")
					want = lines[row][col:] + "\n" + lines[row+1][:col]
				}
				if e.SelectedText() != want {
					t.Fatalf("selected %q, want %q", e.SelectedText(), want)
				}
			})
		}
	}
}

func TestEditorWindowEnforcesCompleteLineLimit(t *testing.T) {
	source := strings.Repeat("#\n", MaxLines-1) + "end"
	e := NewEditor(source)
	e.Focus()
	e.Lines(80, 8)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyEnter}, e.Value())
	if _, failure := e.Handle(tea.PasteMsg{Content: "test\n"}, e.Value()); failure == "" || e.Value() != source {
		t.Fatal("accepted an edit exceeding the document line limit")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl}, e.Value())
	e.Lines(80, 8)
	if e.Line() != MaxLines-1 || e.Column() != 3 || e.ScrollYOffset() != MaxLines-8 {
		t.Fatalf("wrong EOF position: %d:%d top=%d", e.Line(), e.Column(), e.ScrollYOffset())
	}
	e.Handle(tea.KeyPressMsg{Code: '!', Text: "!"}, e.Value())
	if e.Value() != source+"!" {
		t.Fatal("last-line edit was truncated")
	}
}

func TestEditorWindowLoadsAndRestoresFormattedDraft(t *testing.T) {
	source := "rules:" + strings.Repeat("\n    - DOMAIN,测试.invalid,DIRECT", 400)
	e := NewEditor("")
	e.Focus()
	e.SetValue(source)
	e.MoveToBegin()
	if e.Line() != 0 || e.Column() != 0 || e.Model.LineCount() >= e.LineCount() {
		t.Fatal("loading the incremental editor laid out the whole document")
	}
	e.Lines(80, 10)
	for _, row := range []int{210, 400} {
		e.placeCaret(source, row, 12)
		e.Lines(80, 10)
		if changed, failure := e.Format(); !changed || failure != "" {
			t.Fatalf("format failed: %q", failure)
		}
		if e.Model.LineCount() >= e.LineCount() || e.Line() != row || e.Column() != 10 {
			t.Fatalf("wrong formatted window at %d:%d", e.Line(), e.Column())
		}
		e.Lines(80, 10)
		e.Handle(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl}, e.Value())
		e.Lines(80, 10)
		if e.Value() != source || e.Line() != row || e.Column() != 12 ||
			e.ScrollYOffset() > row || e.ScrollYOffset()+e.Height() <= row {
			t.Fatalf("undo lost the draft or caret at row %d", row)
		}
	}
}

func TestEditorSelectionSpansWindowsInBothDirections(t *testing.T) {
	source := numberedDocument(280)
	lines := strings.Split(source, "\n")
	e := NewEditor(source)
	e.Focus()
	e.Lines(80, 9)
	for i := 1; i <= 68; i++ {
		e.Handle(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModShift}, e.Value())
		e.Lines(80, 9)
		if e.Line() != i || e.SelectedText() != strings.Join(lines[:i], "\n")+"\n" ||
			e.Model.LineCount() == e.LineCount() {
			t.Fatalf("incorrect selection or full layout at line %d", i)
		}
	}
	if !e.Scroll(140) || e.Line() != 68 || e.Model.LineCount() == e.LineCount() {
		t.Fatal("browsing moved the selection or loaded the entire draft")
	}
	e.Lines(80, 9)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}, e.Value())
	e.Lines(80, 9)
	if e.SelectedText() != strings.Join(lines[:67], "\n")+"\n" || e.Line() != 67 {
		t.Fatal("the selection anchor changed after browsing")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl}, e.Value())
	e.Lines(80, 9)
	for range 44 {
		e.Handle(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}, e.Value())
		e.Lines(80, 9)
	}
	if e.Line() != 235 || e.SelectedText() != "\n"+strings.Join(lines[236:], "\n") {
		t.Fatal("backward selection lost its anchor")
	}
}

func TestEditorSelectAllCoversHiddenText(t *testing.T) {
	source := numberedDocument(200) + "\n结尾"
	selectAll := tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}
	for _, tc := range []struct {
		name string
		msg  tea.Msg
		want string
	}{
		{"type", tea.KeyPressMsg{Code: '#', Text: "#"}, "#"},
		{"delete", tea.KeyPressMsg{Code: tea.KeyBackspace}, ""},
		{"line", tea.KeyPressMsg{Code: tea.KeyEnter}, "\n"},
		{"cancel", tea.KeyPressMsg{Code: tea.KeyLeft}, source},
		{"paste", tea.PasteMsg{Content: "a: 1\r\n"}, "a: 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor(source)
			e.Focus()
			e.Lines(80, 9)
			e.MoveToEnd()
			e.Lines(80, 9)
			e.Handle(selectAll, e.Value())
			e.Lines(80, 9)
			start, end, ok := e.Selection()
			if !ok || start.Row != 0 || start.Col != 0 || end.Row != 200 || end.Col != 2 ||
				e.SelectedText() != source || e.Model.LineCount() == e.LineCount() {
				t.Fatal("Select All did not cover the complete file in a bounded viewport")
			}
			if _, failure := e.Handle(tea.PasteMsg{Content: strings.Repeat("\n", MaxLines)}, source); failure == "" ||
				e.SelectedText() != source || e.Value() != source {
				t.Fatal("oversize paste consumed the selection")
			}
			e.Scroll(-120)
			e.Lines(80, 9)
			e.Handle(tc.msg, source)
			e.Lines(80, 9)
			if e.Value() != tc.want || e.HasSelection() {
				t.Fatalf("unexpected result after %s: %d bytes", tc.name, len(e.Value()))
			}
		})
	}
	e := NewEditor(source)
	e.Focus()
	e.Lines(80, 9)
	local := e.Model.Value()
	e.SelectAll()
	e.Handle(tea.PasteMsg{Content: local}, source)
	if e.Value() != local {
		t.Fatal("pasting a copy of the visible block retained the hidden suffix")
	}
}

func TestEditorWordMovementSkipsBlankWindows(t *testing.T) {
	source := "first" + strings.Repeat("\n", 100) + "last"
	e := NewEditor(source)
	e.Focus()
	e.Lines(60, 6)
	e.SetCursorColumn(5)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl}, source)
	e.Lines(60, 6)
	if e.Line() != 100 || e.Column() != 4 {
		t.Fatal("word movement stopped inside a run of blank lines")
	}
}

func TestEditorPaintCacheFollowsFocusAndSelection(t *testing.T) {
	e := NewEditor(numberedDocument(200))
	e.Focus()
	a := e.Lines(74, 6)
	b := e.Lines(74, 6)
	b[0] = "changed by caller"
	if !slices.Equal(a, e.Lines(74, 6)) {
		t.Fatal("caller overwrote the cached lines")
	}
	e.Blur()
	if slices.Equal(a, e.Lines(74, 6)) {
		t.Fatal("stale focused caret")
	}
	e.Focus()
	e.BeginSelection(0, 0)
	e.ExtendSelection(0, 1)
	e.EndSelection()
	if slices.Equal(a, e.Lines(74, 6)) {
		t.Fatal("stale selection")
	}
}

func BenchmarkYAMLEditor5000(b *testing.B) {
	src := numberedDocument(5000)
	for _, scenario := range []string{"start", "end", "browse", "idle"} {
		b.Run(scenario, func(b *testing.B) {
			e := NewEditor(src)
			e.Focus()
			e.Lines(90, 18)
			if scenario == "end" {
				e.MoveToEnd()
				e.Lines(90, 18)
			}
			if scenario == "browse" {
				e.Scroll(3000)
				e.Lines(90, 18)
			}
			input := [2]tea.KeyPressMsg{{Code: '#', Text: "#"}, {Code: tea.KeyBackspace}}
			i := 0
			b.ReportAllocs()
			for b.Loop() {
				switch scenario {
				case "browse":
					e.Scroll(3 - 6*(i%2))
				case "start", "end":
					e.Handle(input[i%2], e.Value())
				}
				e.Lines(90, 18)
				i++
			}
		})
	}
}

func TestEditorVerticalMoveAtWrappedWideEnd(t *testing.T) {
	const w, h = 72, 8
	// With 64 cells of text, the wide character fills the end of
	// the second soft wrap. Advancing past it starts the third row.
	src := strings.Repeat("a", 126) + "界" + strings.Repeat("b", 130)
	e := NewEditor(src)
	e.Focus()
	e.Lines(w, h)
	e.SetCursorColumn(63)
	if e.Width() != 64 || e.LineInfo().CharOffset != 63 {
		t.Fatal("expected cursor on the last cell")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDown}, src)
	if e.Column() != 127 || e.LineInfo().CharOffset != 0 {
		t.Fatalf("cursor moved again after crossing a wide character at the line break: column %d, offset %d", e.Column(), e.LineInfo().CharOffset)
	}
}

func TestEditorRepaintsChangedRows(t *testing.T) {
	document := "body: |\n  title: true\n  a: 42\n  key: 中文👩‍💻\nnext: true\n" + numberedDocument(30)
	cached, fresh := NewEditor(document), NewEditor(document)
	for _, e := range []*Editor{&cached, &fresh} {
		e.Focus()
	}
	check := func(width int) []string {
		t.Helper()
		fresh.lineKeys, fresh.lines = nil, nil
		got, want := cached.Lines(width, 9), fresh.Lines(width, 9)
		if !slices.Equal(got, want) {
			t.Fatal("cached painting differs from a full repaint")
		}
		return got
	}
	first := check(68)
	for _, e := range []*Editor{&cached, &fresh} {
		e.SetCursorColumn(len("body: |"))
		e.Handle(tea.KeyPressMsg{Code: tea.KeyBackspace}, e.Value())
	}
	if next := check(68); next[1] == first[1] {
		t.Fatal("removing a literal indicator should recolor the next row")
	}
	for _, e := range []*Editor{&cached, &fresh} {
		e.BeginSelection(0, 1)
		e.ExtendSelection(3, 3)
		e.EndSelection()
	}
	check(68)
	check(23)
	for _, e := range []*Editor{&cached, &fresh} {
		e.Blur()
	}
	check(23)
	check(68)
}
