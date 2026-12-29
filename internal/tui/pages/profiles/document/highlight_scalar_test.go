package document

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

func TestEditorLargeScalarKeepsOriginalHighlighting(t *testing.T) {
	payload := strings.Repeat("QWxwLz+abc0=_-", largeScalarSize/12)
	mixed := strings.Repeat("测试日本abc𠮷", largeScalarSize/18)
	emoji := strings.Repeat("🙂a\u0301🇨🇳👩🏻‍💻", largeScalarSize/32+1)
	for _, src := range []string{
		"name: " + payload + "\nnext: true\n",
		"items:\n  - url: \"https://example.invalid/?data=" + payload + "\"\n  - other: 1\n",
		"name: '" + payload + "'\n# next line",
		"name: \"\\x41" + payload + "\"\n",
		"notes: |\n  " + payload + "\n  next\n",
		"short: false\n# " + payload + "\n",
		"key: " + strings.Repeat("9", largeScalarSize) + "\n",
		"name: " + mixed + "\nnext: true\n",
		"name: " + emoji + "\nnext: 123\n",
		"name: '" + emoji + "'\n# another line\n",
		"key: \"" + emoji + "\"\nother: false",
		"key: " + emoji + ": value\n",
		"name: \"" + mixed + "\"\n",
		"key: " + mixed + "\u0301尾\n",
		"open: \"" + payload + "\nlast: false",
	} {
		colored, rest, _ := highlightTokens(src, new(editorLexer).tokens(src), len(src))
		if colored+rest != Highlight(src) {
			t.Fatalf("large scalar changed token colors or source near %.18q", src)
		}
	}
}

func TestEditorLargeScalarCutKeepsWholeRunes(t *testing.T) {
	for _, word := range []string{"汉字", "测试abc", "𠮷文", "한글あ", "🙂a\u0301🇨🇳", "👩🏻‍💻"} {
		text := "key: '" + strings.Repeat(word, largeScalarSize/len(word)+1) + "'\n"
		start, end, ok := new(editorLexer).scalarCut(text)
		if !ok || !utf8.ValidString(text[:start]) || !utf8.ValidString(text[end:]) {
			t.Errorf("cut inside %q at %d and %d, ok=%v", word, start, end, ok)
		}
	}
	for _, separator := range []string{" ", "#", "\t", "\u2028", "\u00a0", "\u3000", "\ufeff", "\xff"} {
		half := strings.Repeat("字", largeScalarSize/5)
		if _, _, ok := new(editorLexer).scalarCut(half + separator + half); ok {
			t.Errorf("cut across %q", separator)
		}
	}
}

func TestEditorLargeScalarInitialWindowAndInputChecks(t *testing.T) {
	src := strings.Repeat("a", longLineSize-1) + "界" + strings.Repeat("z", largeScalarSize) + "\nsecond: true\n"
	e := NewEditor(src)
	if !e.window.partial() || !utf8.ValidString(e.window.local) || e.Value() != src || e.LineCount() != 3 {
		t.Fatal("opening a large first line lost text or split a rune")
	}
	e.Focus()
	e.Lines(110, 20)
	e.Handle(tea.KeyPressMsg{Text: "x", Code: 'x'}, src)
	e.Lines(60, 12)
	if e.Value() != "x"+src || e.Column() != 1 || e.LineCount() != 3 {
		t.Fatal("typing or resizing damaged hidden text")
	}
	e.MoveToEnd()
	e.Lines(60, 12)
	if e.Line() != 2 || e.Column() != 0 {
		t.Fatal("the trailing newline was not reachable")
	}
	e.SelectAll()
	if e.SelectedText() != "x"+src {
		t.Fatal("selection omitted hidden text")
	}
	for _, suffix := range []string{"\t", "\r", "\x00", "\x1b", "\ufffd", "\xff", strings.Repeat("\n", MaxLines)} {
		if initialWindow(src + suffix).clipped() {
			t.Fatal("the first window bypassed textarea sanitization or line limits")
		}
	}
}

func BenchmarkEditorLargeScalar(b *testing.B) {
	for _, size := range []struct {
		name string
		n    int
		word string
	}{
		{"1MiB", 1 << 20, "a"}, {"near8MiB", 8<<20 - 64, "a"},
		{"mixed1MiB", 1 << 20, "测试日本abc"}, {"mixedNear8MiB", 8<<20 - 64, "测试日本abc"},
	} {
		src := "name: " + strings.Repeat(size.word, size.n/len(size.word)) + "\n# end"
		b.Run(size.name+"/open", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				e := NewEditor(src)
				e.Focus()
				e.Lines(100, 19)
				if e.Value() != src {
					b.Fatal("changed text")
				}
			}
		})
		b.Run(size.name+"/edit", func(b *testing.B) {
			e := NewEditor(src)
			e.Focus()
			e.Lines(100, 19)
			add := tea.KeyPressMsg{Code: 'z', Text: "z"}
			remove := tea.KeyPressMsg{Code: tea.KeyBackspace}
			b.ReportAllocs()
			for b.Loop() {
				k := add
				if e.Column() != 0 {
					k = remove
				}
				e.Handle(k, e.Value())
				e.Lines(100, 19)
			}
			if strings.TrimPrefix(e.Value(), "z") != src {
				b.Fatal("edit changed hidden text")
			}
		})
	}
}

func TestEditorLargeScalarChangesAroundReusedText(t *testing.T) {
	var l editorLexer
	const unit = "汉a\u0301🙂"
	half := strings.Repeat(unit, largeScalarSize/(2*len(unit))+1)
	value := half + "a" + half
	check := func(src string) {
		t.Helper()
		colored, rest, _ := highlightTokens(src, l.tokens(src), len(src))
		if colored+rest != Highlight(src) {
			t.Fatalf("large scalar changed highlighting near %.18q", src)
		}
	}
	for _, src := range []string{
		"name: " + value,
		"name: " + value + "   ",
		"name: " + value + ".",
		"name: " + value + "&next=2",
		"name: " + value + " # comment\nnext: true",
		"name: \"" + value + "\"  # quoted",
	} {
		check(src)
		if l.tail == "" {
			t.Fatal("editing a delimiter expanded the whole scalar")
		}
	}
	check("# " + value + "\nnext: 1")
	check(value + ": mapped")
	check("name: " + value)
	// A one-byte change in the middle must invalidate the match.
	check("name: " + half + " " + half)
	if l.tail != "" {
		t.Fatal("accepted a scalar across a new separator")
	}
	check("name: " + value)
	check("now: short")
	if l.tail != "" {
		t.Fatal("small document retained a previous large value")
	}
}
