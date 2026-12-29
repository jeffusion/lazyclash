package connections

import (
	"fmt"
	"testing"
	"time"

	"github.com/nelvko/lazyclash/internal/mihomo/controller"
)

func BenchmarkConnectionHistory5000(b *testing.B) {
	for _, change := range []string{"Stable", "Partial", "Replace", "CloseAndReopen"} {
		b.Run(change, func(b *testing.B) {
			at := time.Unix(1000, 0)
			var samples [2][]controller.Connection
			for version := range samples {
				if change == "CloseAndReopen" && version == 1 {
					continue
				}
				rows := make([]controller.Connection, 5000)
				for i := range rows {
					id := fmt.Sprintf("row-%05d", i)
					if version == 1 && (change == "Replace" || change == "Partial" && i%20 == 0) {
						id = "new-" + id
					}
					rows[i] = controller.Connection{
						ID: id, Start: at, Upload: int64(i), Download: int64(i * 10),
						Chains: []string{fmt.Sprintf("node-%d", i%20), "PROXY"},
					}
				}
				samples[version] = rows
			}
			var history History
			history.Observe(historySnapshot(at, samples[0]...), at, "installation")
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				i++
				at = at.Add(time.Second)
				history.Observe(historySnapshot(at, samples[i%2]...), at, "installation")
			}
		})
	}
}
