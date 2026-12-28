package overview

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
	"github.com/nelvko/lazyclash/internal/tui/internal/traffic"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

// TrafficPlot is valid for one layout. Bounds is in document cells and
// excludes labels. Rasterization is deferred until the plot is visible.
type TrafficPlot struct {
	Bounds   image.Rectangle
	geometry trafficChartGeometry
	history  []traffic.Point
}

type trafficRaster struct {
	*image.RGBA
	history []traffic.Point
	now     time.Time
	maximum float64
	cell    image.Point
	profile colorprofile.Profile
	light   bool
}

// Raster returns nil to keep the text plot, including waiting and idle labels.
// Reuse the immutable last picture during hover, spinner and switch frames.
// New samples and observations leaving the window take effect immediately.
func (p TrafficPlot) Raster(previous image.Image, cell image.Point, profile colorprofile.Profile, light bool) image.RGBA64Image {
	g := p.geometry
	if profile != colorprofile.Unknown && profile <= colorprofile.ANSI {
		return nil
	}
	size := graphics.PixelSize(image.Pt(g.columns, g.height), cell)
	width, height := size.X, size.Y
	if width < 2 || height < 2 {
		return nil
	}
	points := p.history
	for len(points) > 0 && !g.valid(points[0]) {
		points = points[1:]
	}
	for len(points) > 0 && !g.valid(points[len(points)-1]) {
		points = points[:len(points)-1]
	}
	if !slices.ContainsFunc(points, func(point traffic.Point) bool { return g.valid(point) && (point.Up != 0 || point.Down != 0) }) {
		return nil
	}
	bounds := image.Rect(0, 0, width, height)
	if old, ok := previous.(*trafficRaster); ok && old.Rect == bounds && old.cell == cell && old.maximum == g.scale.maximum &&
		old.profile == profile && old.light == light && g.now.Sub(old.now) >= 0 && g.now.Sub(old.now) < time.Second &&
		slices.Equal(old.history, points) {
		return old
	}
	raster := &trafficRaster{
		RGBA: image.NewRGBA(bounds), history: slices.Clone(points), now: g.now,
		cell: cell, maximum: g.scale.maximum, profile: profile, light: light,
	}
	ink := func(name string) *image.Uniform {
		return image.NewUniform(theme.ForegroundForProfile(lipgloss.Color(name), profile, light))
	}
	draw.Draw(raster.RGBA, bounds, ink(theme.Panel), image.Point{}, draw.Src)
	// Align the upper and lower ticks with the text baseline area while
	// keeping enough height for very compact plots.
	inset := min(cell.Y/2, height/10)
	plot := image.Rect(0, inset, width, height-inset)
	grid := ink(theme.Divider)
	for _, y := range []int{plot.Min.Y, height / 2, plot.Max.Y - 1} {
		draw.Draw(raster.RGBA, image.Rect(0, y, width, y+1), grid, image.Point{}, draw.Src)
	}
	radius := max(.75, float64(cell.Y)/20)
	var strokes [2]*image.Alpha
	colors := [2]*image.Uniform{ink(theme.TrafficDownloadColor), ink(theme.TrafficUploadColor)}
	maskBounds := plot.Sub(plot.Min)
	area := image.NewAlpha(maskBounds)
	for i, paint := range colors {
		strokes[i] = image.NewAlpha(maskBounds)
		clear(area.Pix)
		for segment := range g.segments(points) {
			g.paintSeries(strokes[i], area, segment, i == 1, radius)
		}
		draw.DrawMask(raster.RGBA, plot, paint, image.Point{}, area, image.Point{}, draw.Over)
	}
	// Neither translucent fill should wash out the other direction's line.
	for i, paint := range colors {
		draw.DrawMask(raster.RGBA, plot, paint, image.Point{}, strokes[i], image.Point{}, draw.Over)
	}
	return raster
}

func (g trafficChartGeometry) paintSeries(stroke, area *image.Alpha, segment []traffic.Point, upload bool, radius float64) {
	width, height := stroke.Rect.Dx(), stroke.Rect.Dy()
	x, rates := make([]float64, len(segment)), make([]float64, len(segment))
	for i, p := range segment {
		x[i] = p.At.Sub(g.start).Seconds()
		rates[i] = float64(p.Down)
		if upload {
			rates[i] = float64(p.Up)
		}
	}
	pixelX := func(seconds float64) float64 { return .5 + seconds/traffic.Window.Seconds()*float64(width-1) }
	pixelY := func(rate float64) float64 { return .5 + (1-min(1, rate/g.scale.maximum))*float64(height-1) }
	if len(segment) == 1 && rates[0] > 0 {
		px, py := pixelX(x[0]), pixelY(rates[0])
		graphics.Stroke(stroke, px, py, px, py, radius*1.5)
		return
	}
	curve := newTrafficCurve(x, rates)
	for i := 0; i+1 < len(segment); i++ {
		if rates[i] == 0 && rates[i+1] == 0 {
			continue
		}
		px, py := pixelX(x[i]), pixelY(rates[i])
		endX := pixelX(x[i+1])
		// Evaluate at each pixel center and include both exact observations,
		// even when several samples occupy the same pixel column.
		for col := int(math.Ceil(px - .5)); float64(col)+.5 < endX; col++ {
			nx := float64(col) + .5
			at := float64(col) / float64(width-1) * traffic.Window.Seconds()
			ny := pixelY(curve.evaluate(i, at))
			if nx > px {
				graphics.Stroke(stroke, px, py, nx, ny, radius)
			}
			// A common vertical gradient avoids bands below sharp peaks.
			for y := int(ny); y < height; y++ {
				area.SetAlpha(col, y, color.Alpha{A: uint8(72 * (height - y) / height)})
			}
			px, py = nx, ny
		}
		graphics.Stroke(stroke, px, py, endX, pixelY(rates[i+1]), radius)
	}
}
