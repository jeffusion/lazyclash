package overview

import (
	"image"
	"image/color"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/internal/traffic"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

func TestTrafficImageGapsAndGradient(t *testing.T) {
	now := trafficChartTestNow()
	start := now.Add(-traffic.Window)
	// Each second spans ten pixels, and each B/s spans one pixel.
	g := newTrafficChartGeometry(613, 5, trafficChartFixedScale(100), now)
	sample := func(second int, up, down int64) traffic.Point {
		return traffic.Point{At: start.Add(time.Duration(second) * time.Second), Up: up, Down: down, Valid: true}
	}
	missing := sample(4, 1, 2)
	missing.Valid = false
	p := TrafficPlot{geometry: g, history: []traffic.Point{
		sample(0, 25, 80), sample(3, 25, 80), missing, sample(5, 25, 80),
		sample(9, 25, 80), sample(10, 0, 0), sample(11, 0, 0), sample(12, 25, 80),
		sample(16, 0, 40),
	}}
	for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
		for _, light := range []bool{true, false} {
			ink := func(name string) color.RGBA {
				return color.RGBAModel.Convert(theme.ForegroundForProfile(lipgloss.Color(name), profile, light)).(color.RGBA)
			}
			bg, grid, up, down := ink(theme.Panel), ink(theme.Divider), ink(theme.TrafficUploadColor), ink(theme.TrafficDownloadColor)
			img := p.Raster(nil, image.Pt(1, 25), profile, light)
			if img == nil || img.Bounds().Size() != image.Pt(601, 125) {
				t.Fatalf("invalid canvas %v", img)
			}
			// The top and bottom labels each have a 12-pixel inset.
			at := func(x, y int) color.RGBA { return color.RGBAModel.Convert(img.At(x, y+12)).(color.RGBA) }
			if at(12, 75) != up || at(12, 20) != down || at(160, 60) != down || at(12, 10) != bg {
				t.Fatalf("profile=%v light=%v: incorrect sampled colors or lost isolated point", profile, light)
			}
			if at(12, 30) == bg || at(12, 30) == at(12, 45) || at(12, 45) == down {
				t.Fatal("expected a translucent gradient under the line")
			}
			for _, x := range []int{40, 70, 140, 200, 600} {
				for y := range 101 {
					want := bg
					if y%50 == 0 {
						want = grid
					}
					if got := at(x, y); got != want {
						t.Fatalf("data bled across a gap at (%d,%d): %v, want %v", x, y, got, want)
					}
				}
			}
		}
	}
}

func TestTrafficRasterCacheAndFallback(t *testing.T) {
	now := trafficChartTestNow()
	p := TrafficPlot{geometry: newTrafficChartGeometry(100, 6, trafficChartFixedScale(100), now)}
	cell := image.Pt(10, 20)
	draw := func(previous image.Image) image.Image { return p.Raster(previous, cell, colorprofile.TrueColor, false) }
	if draw(nil) != nil {
		t.Fatal("picture hides the waiting label")
	}
	p.history = []traffic.Point{{At: now.Add(-time.Second), Valid: true}, {At: now, Valid: true}}
	if draw(nil) != nil {
		t.Fatal("picture hides idle label")
	}
	p.history[0].Up = 73
	first := draw(nil)
	if first == nil {
		t.Fatal("valid traffic has no image")
	}
	for _, profile := range []colorprofile.Profile{colorprofile.NoTTY, colorprofile.ASCII, colorprofile.ANSI} {
		if p.Raster(first, cell, profile, false) != nil {
			t.Fatalf("low-color profile %v did not keep the text plot", profile)
		}
	}
	p.geometry.now = p.geometry.now.Add(50 * time.Millisecond)
	p.geometry.start = p.geometry.now.Add(-traffic.Window)
	if draw(first) != first {
		t.Fatal("unrelated frame uploaded the same plot")
	}
	if p.Raster(first, cell, colorprofile.TrueColor, true) == first || p.Raster(first, cell, colorprofile.ANSI256, false) == first {
		t.Fatal("old palette survived a theme or color change")
	}
	p.history[0].Up = 55
	if draw(first) == first {
		t.Fatal("cached history aliased the live buffer")
	}
	p.history[0].Up = 73
	p.geometry.now = p.geometry.now.Add(time.Second)
	p.geometry.start = p.geometry.now.Add(-traffic.Window)
	if draw(first) == first {
		t.Fatal("a stopped series did not move with the window")
	}
	p.history[0].At = p.geometry.start.Add(-time.Nanosecond)
	if draw(first) != nil {
		t.Fatal("expired observation left stale pixels")
	}
	p.history[0].At = now.Add(-time.Second)
	for _, size := range []image.Point{{}, {-1, 2}, {128, 256}, {1 << 28, 1 << 28}} {
		if p.Raster(first, size, colorprofile.TrueColor, false) != nil {
			t.Fatalf("unexpected allocation for cell %v", size)
		}
	}
}

func BenchmarkTrafficRaster(b *testing.B) {
	now := trafficChartTestNow()
	p := TrafficPlot{geometry: newTrafficChartGeometry(131, 7, trafficChartFixedScale(100), now)}
	for i := range 61 {
		p.history = append(p.history, traffic.Point{At: now.Add(time.Duration(i-60) * time.Second), Up: int64(i * 7 % 40), Down: int64(i * 19 % 90), Valid: true})
	}
	for _, reuse := range []bool{false, true} {
		b.Run(map[bool]string{false: "sample", true: "hover"}[reuse], func(b *testing.B) {
			cell := image.Pt(12, 24)
			var prev image.Image
			if reuse {
				prev = p.Raster(nil, cell, colorprofile.TrueColor, false)
			}
			b.ReportAllocs()
			for b.Loop() {
				_ = p.Raster(prev, cell, colorprofile.TrueColor, false)
			}
		})
	}
}
