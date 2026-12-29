package document

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func TestWordClustersMatchGraphemes(t *testing.T) {
	parts := []string{"a", "  ", "中", "文\uFE00", "e\u0301", "\u0308", "\u0600", "1️⃣", "👩🏻‍💻", "🇨", "🇳", "\u200d", "क्", "ষ", "\x00", "\u200b", "\u1cf5क", "\U00011a3a\U00011a0b"}
	for _, a := range parts {
		for _, b := range parts {
			text := "a界" + a + b + "字x"
			var want []string
			g := uniseg.NewGraphemes(text)
			for g.Next() {
				want = append(want, g.Str())
			}
			if got := slices.Collect(wordClusters(text)); !slices.Equal(got, want) {
				t.Fatalf("text %q: got %q, want %q", text, got, want)
			}
		}
	}
}

func TestEditorClippedWordCommands(t *testing.T) {
	const prefix = "name: "
	const tail = " tail"
	left := strings.Repeat("b界", 2300) + "e\u0301"
	right := "x" + strings.Repeat("a汉e\u0301", 1400)
	col := utf8.RuneCountInString(prefix + left)
	text := prefix + left + right + tail
	for _, test := range []struct {
		key    tea.KeyPressMsg
		line   string
		column int
	}{
		{tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}, prefix + right + tail, len(prefix)},
		{tea.KeyPressMsg{Code: tea.KeyDelete, Mod: tea.ModCtrl}, prefix + left + tail, col},
		{tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}, right + tail, 0},
		{tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}, prefix + left, col},
		{tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, prefix + strings.TrimSuffix(left, "e\u0301") + "xe\u0301" + right[1:] + tail, col + 1},
		{tea.KeyPressMsg{Code: 'u', Mod: tea.ModAlt}, prefix + left + strings.ToUpper(right) + tail, col + utf8.RuneCountInString(right)},
	} {
		t.Run(test.key.String(), func(t *testing.T) {
			const before = "start: 1\n"
			const after = "\nend: 2\n"
			src := before + text + after
			e := NewEditor(src)
			e.Focus()
			e.Lines(64, 8)
			e.placeCaret(src, 1, col)
			e.Lines(64, 8)
			if e.window.column == 0 || !e.window.cutEnd() {
				t.Fatal("both ends should be clipped")
			}
			e.Handle(test.key, src)
			if e.Line() != 1 || e.Column() != test.column || e.HasSelection() || e.Value() != before+test.line+after {
				t.Fatalf("unexpected edit at %d:%d", e.Line(), e.Column())
			}
			e.Lines(64, 8)
			e.Handle(tea.KeyPressMsg{Code: '!', Text: "!"}, e.Value())
			if e.Column() != test.column+1 || e.Line() != 1 {
				t.Fatal("could not continue typing at the edited position")
			}
		})
	}
}

func TestEditorClippedWordSelection(t *testing.T) {
	const mid = 16 << 10
	src := strings.Repeat("a", mid*2)
	e := NewEditor(src)
	e.Focus()
	e.Lines(72, 8)
	e.placeCaret(src, 0, mid)
	e.Lines(72, 8)
	e.Scroll(10000)
	e.Lines(72, 8)
	endTop := e.ScrollYOffset()
	e.Handle(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl | tea.ModShift}, src)
	e.Lines(72, 8)
	if e.ScrollYOffset() != endTop || e.SelectedText() != src[mid:] || !e.window.partial() {
		t.Fatal("selection moved an already visible end or lost the hidden anchor")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}, src)
	e.Lines(72, 8)
	e.Scroll(-80)
	for _, w := range []int{72, 67, 72} {
		lines := e.Lines(w, 8)
		cells := uv.NewStyledString(lines[4]).Lines(ansi.GraphemeWidth)[0]
		if !e.window.partial() || e.SelectedText() != src[mid:len(src)-1] || cells[20].Style.Bg != lipgloss.Color(theme.SelectionBackground) {
			t.Fatalf("selection not preserved in preview at width %d", w)
		}
	}
	if _, problem := e.Handle(tea.PasteMsg{Content: strings.Repeat("\n", MaxLines)}, src); problem == "" || e.SelectedText() != src[mid:len(src)-1] {
		t.Fatal("rejected paste consumed the selection")
	}
	e.Handle(tea.PasteMsg{Content: "变更"}, src)
	e.Lines(72, 8)
	if e.Value() != src[:mid]+"变更a" || e.Column() != mid+2 || e.HasSelection() {
		t.Fatal("paste did not replace exactly the selected word")
	}
}

func TestEditorClippedWordReplacementViewport(t *testing.T) {
	const width, rows = 38, 7
	word := strings.Repeat("a", 20<<10)
	e := NewEditor("")
	e.Focus()
	e.Lines(width, rows)
	left := strings.Repeat("x", 48*e.Width()-2) + " "
	rest := strings.Repeat("\n# after", 16)
	src := left + word + rest
	e.SetValue(src)
	e.MoveToBegin()
	e.Lines(width, rows)
	e.placeCaret(src, 0, len(left)+len(word))
	e.Lines(width, rows)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModCtrl | tea.ModShift}, src)
	e.Lines(width, rows)
	e.Handle(tea.KeyPressMsg{Code: '字', Text: "字"}, src)
	e.Lines(width, rows)
	if e.Value() != left+"字"+rest || e.ScrollYOffset() != 48 || e.Column() != len(left)+1 {
		t.Fatalf("replacement scroll=%d, column=%d", e.ScrollYOffset(), e.Column())
	}
}

func TestEditorClippedWordDeletionGutter(t *testing.T) {
	const width, rows = 64, 8
	src := strings.Repeat("a", 32<<10)
	e := NewEditor(src)
	e.Focus()
	e.Lines(width, rows)
	anchor := len(src) - 32*e.Width()
	e.placeCaret(src, 0, anchor)
	e.Lines(width, rows)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl | tea.ModShift}, src)
	e.Lines(width, rows)
	e.Handle(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}, src)
	lines := e.Lines(width, rows)
	if e.Value() != src[:anchor] || e.Column() != anchor || strings.Contains(ansi.Strip(lines[0]), "1") {
		t.Fatal("a continuation at the clipped edge acquired a line number")
	}
}

func TestEditorClippedWordIndependentCaret(t *testing.T) {
	word := strings.Repeat("a", longLineSize+1)
	src := "header: 1\n" + word + " more"
	e := NewEditor(src)
	e.Focus()
	e.Lines(84, 8)
	e.placeCaret(src, 1, 8000)
	e.Lines(84, 8)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl | tea.ModShift}, src)
	e.Lines(84, 8)
	e.Handle(tea.KeyPressMsg{Code: 'u', Mod: tea.ModAlt}, src)
	e.Lines(84, 8)
	if e.SelectedText() != word[8000:] || e.Column() != len(word)+len(" more") || !strings.HasSuffix(e.Value(), " MORE") {
		t.Fatal("case conversion should move the caret without moving the selection")
	}
}

func TestEditorSelectAllAndResizeKeepPreview(t *testing.T) {
	src := numberedDocument(200)
	e := NewEditor(src)
	e.Focus()
	e.Lines(86, 8)
	e.Scroll(130)
	e.Lines(86, 8)
	e.Handle(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}, src)
	e.Lines(86, 8)
	if e.ScrollYOffset() != 130 || e.SelectedText() != src || e.Line() != 0 {
		t.Fatal("select all reset the distant preview")
	}
	e.ClearSelection()
	e.MoveToEnd()
	e.Lines(86, 8)
	e.Scroll(-2)
	e.Lines(86, 8)
	e.Lines(86, 20)
	e.Lines(86, 6)
	if e.ScrollYOffset() != 180 || e.Line() != 199 {
		t.Fatalf("second resize jumped back to caret at %d", e.ScrollYOffset())
	}
}

func TestEditorAdjustSelectAllInLongLine(t *testing.T) {
	const width, height = 76, 9
	const mid = 12000
	first := strings.Repeat("a", 24000)
	for _, tail := range []string{"", "\nnext: value\n"} {
		src := first + tail
		e := NewEditor(src)
		e.Focus()
		e.Lines(width, height)
		e.placeCaret(src, 0, mid)
		e.Lines(width, height)
		e.Handle(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}, src)
		e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}, src)
		e.Lines(width, height)
		if !e.window.partial() || e.SelectedText() != first[:mid-1] || e.Column() != mid-1 {
			t.Fatal("Shift must keep the original anchor without loading the full first line")
		}
		e.Handle(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}, src)
		e.Lines(width, height)
		end := e.Column()
		if !e.window.partial() || end >= mid-1 || e.SelectedText() != first[:end] {
			t.Fatal("upward selection lost the hidden prefix")
		}
		e.Handle(tea.PasteMsg{Content: "代替"}, src)
		e.Lines(width, height)
		if e.Value() != "代替"+src[end:] || e.Column() != 2 || e.HasSelection() {
			t.Fatal("paste must keep the unselected suffix and any following lines")
		}
	}
}

func TestEditorSelectAllAtClippedEndKeepsHighlight(t *testing.T) {
	src := strings.Repeat("Xyz汉ä ", 4200)
	e := NewEditor(src)
	e.Focus()
	e.Lines(80, 9)
	e.MoveToEnd()
	e.Lines(80, 9)
	e.SelectAll()
	e.Scroll(-100)
	e.Lines(80, 9)
	top := e.ScrollYOffset()
	if e.preview == nil {
		t.Fatal("expected a viewport outside the editable block")
	}
	e.Handle(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl | tea.ModShift}, src)
	lines := e.Lines(80, 9)
	cells := uv.NewStyledString(lines[3]).Lines(ansi.GraphemeWidth)[0]
	if !e.window.partial() || e.ScrollYOffset() != top || e.SelectedText() != src || cells[20].Style.Bg != lipgloss.Color(theme.SelectionBackground) {
		t.Fatal("a stationary caret at the end must keep the distant highlight")
	}
}

func TestEditorSelectAllCaseConversionPreservesSelection(t *testing.T) {
	src := strings.Repeat("abc", 9000)
	e := NewEditor(src)
	e.Focus()
	e.Lines(80, 10)
	e.SelectAll()
	e.Handle(tea.KeyPressMsg{Code: 'u', Mod: tea.ModAlt}, src)
	e.Lines(80, 10)
	if !e.window.partial() || e.Value() != strings.ToUpper(src) || e.SelectedText() != e.Value() || e.Column() != len(src) {
		t.Fatal("case conversion must keep the full selection and move the caret")
	}
}
