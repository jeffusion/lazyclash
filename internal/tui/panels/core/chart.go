package core

import (
	"math"
	"strings"
	"time"

	"github.com/nelvko/lazyclash/internal/download"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

// Keep the last eight seconds of the current archive attempt. Progress is
// normally reported at 10 Hz. An interrupted transfer freezes this trace.
const (
	rateWindow = 8 * time.Second
	rateGap    = 2 * time.Second
)

type Sample struct {
	At    time.Time
	bytes int64
	rate  float64
}

type Rates []Sample

func (h Rates) observe(p download.Progress, now time.Time) Rates {
	next := Sample{At: now, bytes: p.Downloaded, rate: p.BytesPerSecond}
	if next.rate < 0 || math.IsInf(next.rate, 0) || math.IsNaN(next.rate) {
		next.rate = 0
	}
	if len(h) > 0 {
		last := h[len(h)-1]
		delta := now.Sub(last.At)
		switch {
		case p.Downloaded < last.bytes:
			h = nil // The server restarted the download.
		case delta < 50*time.Millisecond || p.Downloaded == last.bytes:
			return h
		case delta > rateGap:
			next.rate = 0 // Resume sampling after the gap.
		default:
			next.rate = float64(p.Downloaded-last.bytes) / delta.Seconds()
		}
	}
	for len(h) != 0 && now.Sub(h[0].At) > rateWindow {
		h = h[1:]
	}
	// Earlier progress messages can still be on screen or in the queue.
	return append(h[:len(h):len(h)], next)
}

// Each segment uses the same normalized time and rate in both renderers.
// A resumed offset is only a baseline. Never connect across a missing rate.
func (h Rates) segments(draw func(x0, y0, x1, y1 float64)) {
	var peak float64
	for _, p := range h {
		peak = max(peak, p.rate)
	}
	if peak <= 0 {
		return
	}
	end := h[len(h)-1].At
	span := max(time.Second, end.Sub(h[0].At))
	var prevX, prevY float64
	for i, p := range h {
		if p.rate <= 0 {
			continue
		}
		x := 1 - float64(end.Sub(p.At))/float64(span)
		y := 1 - .92*p.rate/peak
		if i == 0 || h[i-1].rate <= 0 {
			prevX, prevY = x, y
		}
		draw(prevX, prevY, x, y)
		prevX, prevY = x, y
	}
}

func (h Rates) plot(width, height int) []byte {
	cells := make([]byte, width*height)
	if width == 0 || height == 0 {
		return cells
	}
	plot := func(x, y int) {
		cells[y/4*width+x/2] |= layout.BrailleBit(x, y)
	}
	col := func(x float64) int { return int(math.Round(x * float64(width*2-1))) }
	row := func(y float64) int { return int(math.Round(y * float64(height*4-1))) }
	h.segments(func(x0, y0, x1, y1 float64) {
		layout.RasterLine(col(x0), row(y0), col(x1), row(y1), plot)
	})
	return cells
}

func chartInk(day bool) string {
	if day {
		return "#0a438d"
	}
	return "#c4cfff"
}

func (h Rates) chart(width, height int, day bool) string {
	if width < 3 || height <= 0 {
		return ""
	}
	ink := chartInk(day)
	var chart strings.Builder
	cells := h.plot(width, height)
	for y := range height {
		if y > 0 {
			chart.WriteByte('\n')
		}
		var line strings.Builder
		for _, bits := range cells[y*width : (y+1)*width] {
			if bits == 0 {
				line.WriteByte(' ')
			} else {
				line.WriteRune(0x2800 + rune(bits))
			}
		}
		chart.WriteString(theme.Render(line.String(), ink, theme.Panel, false))
	}
	return chart.String()
}
