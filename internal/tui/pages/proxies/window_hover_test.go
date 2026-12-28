package proxies

import (
	"strings"
	"testing"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
)

func TestBodyTargetAtMatchesPaintedRegions(t *testing.T) {
	for _, size := range [][2]int{{28, 16}, {62, 28}, {129, 42}} {
		for _, busy := range []bool{false, true} {
			f := navigationFrame(7)
			f.Width, f.Height, f.BodyWidth = size[0]+25, size[1], size[0]
			f.BodyHeight, f.WideWidth = size[1]-5, 0
			f.Busy, f.DelayBackend = busy, &app.App{}
			group := f.Snapshot.Groups[0]
			f.Snapshot.Proxies = make(map[string]controller.Proxy)
			for _, name := range group.All {
				f.Snapshot.Proxies[name] = controller.Proxy{Name: name, Type: "Socks5"}
			}
			group.All[1] = "SUB"
			f.Snapshot.Groups = append(f.Snapshot.Groups, controller.Group{Name: "SUB", Type: "Selector", Now: group.Now, All: []string{group.Now}})
			body := f.LayoutBody(f.BodyWidth)
			painted := f.PaintBody(body, 0, body.Total)
			var card, delay, reference bool
			for y := range body.Total {
				for x := range body.Width {
					got := f.bodyTargetAt(body, x, y)
					want := targetAt(painted.Targets, x, y)
					if got != want {
						t.Fatalf("size=%v busy=%v (%d,%d): got %q, painted %q", size, busy, x, y, got, want)
					}
					card = card || strings.HasPrefix(got, "node.")
					delay = delay || strings.HasPrefix(got, "proxies.delay.")
					reference = reference || strings.HasPrefix(got, "proxies.reference.")
				}
			}
			if !card || delay == busy || reference == busy {
				t.Fatalf("size=%v busy=%v: card=%v delay=%v reference=%v", size, busy, card, delay, reference)
			}
		}
	}
}
