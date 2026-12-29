package layout

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestSlicePreservesClippedGlyphBackground(t *testing.T) {
	const text = "\x1b[48;5;25m中文\x1b[0mX\x1b[48;5;26m🐱字\x1b[0m"
	for _, tc := range []struct {
		start, end int
		want       string
	}{
		{0, 1, " "}, {1, 3, "  "}, {1, 6, " 文X "}, {3, 7, " X🐱"},
		{4, 8, "X🐱 "}, {6, 10, " 字 "}, {9, 11, "  "},
	} {
		got := Slice(text, tc.start, tc.end)
		if plain := ansi.Strip(got); plain != tc.want {
			t.Fatalf("[%d,%d) got %q, want %q", tc.start, tc.end, plain, tc.want)
		}
		row := uv.NewScreenBuffer(tc.end-tc.start, 1)
		uv.NewStyledString(got).Draw(row, row.Bounds())
		for x := tc.start; x < tc.end && x < 9; x++ {
			cell := row.CellAt(x-tc.start, 0)
			if cell.Content != " " {
				continue
			}
			want := ansi.IndexedColor(25)
			if x > 4 {
				want = 26
			}
			if cell.Style.Bg != want {
				t.Fatalf("[%d,%d) clipped glyph at %d has background %v, want %v", tc.start, tc.end, x, cell.Style.Bg, want)
			}
		}
	}
}
