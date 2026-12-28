package tui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func TestDashboardColumnsMatchCellOverlays(t *testing.T) {
	for _, width := range []int{60, 120, 200} {
		for _, dim := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/dim=%t", width, dim), func(t *testing.T) {
				o := dashboardOptions{Page: "rules", Width: width, Height: 32, BodyTopRows: 1,
					Locale: i18n.New(i18n.Chinese), Dim: dim, Scroll: 3, Hover: contentScrollUpID,
					Icons: widget.NerdIcons, tooltips: &tooltipState{}}
				g := dashboardGeometry(o)
				o.Body.Top.Lines = []string{"搜索  👩‍💻"}
				o.Body.Pinned.Lines = []string{"short"}
				for i := range 64 {
					s := fmt.Sprintf("  %d  e\u0301  ", i) + strings.Repeat("宽", width)
					o.Body.Lines = append(o.Body.Lines, theme.Render(s, theme.Foreground, theme.Panel, dim))
				}
				o.Body.Targets = []layout.Region{{ID: "rule.5", X: 4, Y: 5, W: 8, H: 1}}
				blank := theme.Render(strings.Repeat(" ", width), theme.Foreground, theme.Background, dim)
				paint := func(match string) (string, []layout.Region) {
					rows := make([]string, o.Height)
					for i := range rows {
						rows[i] = blank
					}
					var hits []layout.Region
					side, rail := drawDashboardColumns(&o, g, len(o.Body.Lines), "", rows, match,
						func(r layout.Region) { hits = append(hits, r) })
					for y, row := range rows {
						if ansi.StringWidth(row) != width {
							t.Fatalf("row %d lost its width", y)
						}
					}
					return strings.Join(rows, "\n"), append(append(hits, rail...), side...)
				}
				fast, hits := paint(blank)
				slow, expected := paint("") // Force full overlays for every row.
				if len(hits) == 0 || !reflect.DeepEqual(hits, expected) {
					t.Fatal("column assembly changed targets or their order")
				}
				a, b := uv.NewScreenBuffer(width, o.Height), uv.NewScreenBuffer(width, o.Height)
				uv.NewStyledString(fast).Draw(a, a.Bounds())
				uv.NewStyledString(slow).Draw(b, b.Bounds())
				for y := range o.Height {
					for x := range width {
						if !reflect.DeepEqual(a.CellAt(x, y), b.CellAt(x, y)) {
							t.Fatalf("different text or style at %d,%d", x, y)
						}
					}
				}
			})
		}
	}
}
