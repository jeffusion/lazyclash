package proxies

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func TestGridJoinsAlignedCardsAndPartialLastRow(t *testing.T) {
	const width = 61
	m := navigationFrame(3)
	m.Snapshot.Groups[0].All[1] = "节点 e\u0301"
	grid := m.Grid(width)
	if grid.Columns != 2 {
		t.Fatalf("want two columns, got %d", grid.Columns)
	}
	first := m.Node(0, 0, grid.CardWidth)
	second := m.Node(0, 1, grid.CardWidth)
	last := m.Node(0, 2, grid.CardWidth)
	indent := theme.Render(strings.Repeat(" ", grid.Indent), theme.Foreground, theme.Background, false)
	gap := theme.Render(strings.Repeat(" ", ColumnGap), theme.Foreground, theme.Background, false)
	rows := m.groupRows(0, width, grid, []int{0, 1, 2}, 0, 2)
	if got, want := len(rows.Lines), len(first.Lines)+grid.RowGap+len(last.Lines); got != want {
		t.Fatalf("got %d lines, want %d", got, want)
	}
	for y := range first.Lines {
		if rows.Lines[y] != indent+first.Lines[y]+gap+second.Lines[y] {
			t.Errorf("first row changed at line %d", y)
		}
		if rows.Lines[grid.stride()+y] != indent+last.Lines[y] {
			t.Errorf("partial row changed at line %d", y)
		}
	}
}

func TestGridHalfGapClipsWithItsCardWithoutBecomingATarget(t *testing.T) {
	const width = 61
	m := navigationFrame(5)
	m.Height = 24
	body := BodyLayout{Width: width, Grid: m.Grid(width)}
	body.appendGrid(0, []int{0, 1, 2, 3, 4}, layout.Block{})
	if body.Total != 8 {
		t.Fatalf("three rows with two spacers took %d lines", body.Total)
	}
	for _, graphics := range []bool{false, true} {
		if graphics {
			m.Shape.Decorations = &widget.Decorations{}
		}
		full := m.PaintBody(body, 0, body.Total)
		for y, line := range full.Lines {
			clipped := m.PaintBody(body, y, y+1)
			text, marks := m.Shape.Decorations.Resolve(clipped.Lines[0])
			want, _ := m.Shape.Decorations.Resolve(line)
			if text != want {
				t.Fatalf("graphics=%t clipping row %d changed its face: got %q, want %q", graphics, y, text, want)
			}
			gap := y == 2 || y == 5
			if strings.Contains(ansi.Strip(text), "▀") != gap {
				t.Fatalf("row %d has the wrong edge: %q", y, ansi.Strip(text))
			}
			if gap && (len(clipped.Targets) != 0 || m.bodyTargetAt(body, body.Grid.Indent, y) != "") {
				t.Fatalf("gap row %d became interactive", y)
			}
			if graphics {
				// Round the bottom of the spacer, or the metadata itself on the last row.
				if want := []int{4, 0, 4, 4, 0, 4, 2, 2}[y]; len(marks.Corners) != want {
					t.Fatalf("row %d has %d rounded corners, want %d", y, len(marks.Corners), want)
				}
			}
		}
	}
}

func TestProxyGridUsesMinimumCardWidth(t *testing.T) {
	for _, test := range []struct {
		width, indent, columns, cardWidth int
	}{
		{0, 0, 1, 1}, {28, 0, 1, 28}, {29, 0, 1, 29},
		{58, 0, 1, 58}, {59, 0, 2, 29},
		{88, 0, 2, 43}, {89, 0, 3, 29},
		{118, 0, 3, 38}, {119, 0, 4, 29},
		{60, 2, 1, 58}, {61, 2, 2, 29},
		{91, 2, 3, 29}, {121, 2, 4, 29},
		{175, 2, 4, 42}, {375, 2, 4, 92},
	} {
		t.Run(fmt.Sprint(test.width, "/", test.indent), func(t *testing.T) {
			grid := layoutGrid(test.width, test.indent)
			if grid.Columns != test.columns || grid.CardWidth != test.cardWidth || grid.Indent != test.indent {
				t.Fatalf("unexpected grid: %+v", grid)
			}
			available := max(1, test.width-test.indent)
			used := grid.Columns*grid.CardWidth + (grid.Columns-1)*ColumnGap
			if used > available || available-used >= grid.Columns || grid.Columns > 1 && grid.CardWidth < nodeMinWidth {
				t.Fatalf("grid overflowed, wasted a full column of cells or made cards too narrow: %+v available=%d", grid, available)
			}
		})
	}
}
