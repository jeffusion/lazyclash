package core

import (
	"image"
	"image/draw"
	"slices"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
	"github.com/nelvko/lazyclash/internal/tui/theme"
)

type rateRaster struct {
	*image.RGBA
	samples Rates
	cell    image.Point
	profile colorprofile.Profile
	light   bool
}

// Raster leaves the text plot intact until a real speed is available.
// Unrelated repaints and a frozen failed transfer reuse the previous plot.
func (h Rates) Raster(previous image.Image, size, cell image.Point, profile colorprofile.Profile, light bool) image.RGBA64Image {
	pixels := graphics.PixelSize(size, cell)
	if pixels.X < 2 || pixels.Y < 2 || profile != colorprofile.Unknown && profile <= colorprofile.ANSI ||
		!slices.ContainsFunc(h, func(s Sample) bool { return s.rate > 0 }) {
		return nil
	}
	bounds := image.Rectangle{Max: pixels}
	if old, ok := previous.(*rateRaster); ok && old.Rect == bounds && old.cell == cell && old.profile == profile && old.light == light && slices.Equal(old.samples, h) {
		return old
	}
	raster := &rateRaster{RGBA: image.NewRGBA(bounds), samples: slices.Clone(h), cell: cell, profile: profile, light: light}
	bg := image.NewUniform(theme.BackgroundForProfile(lipgloss.Color(theme.Panel), profile, light))
	fg := image.NewUniform(theme.ForegroundForProfile(lipgloss.Color(chartInk(light)), profile, light))
	draw.Draw(raster.RGBA, bounds, bg, image.Point{}, draw.Src)
	mask := image.NewAlpha(bounds)
	radius := min(max(.85, float64(cell.Y)*.0625), float64(min(pixels.X, pixels.Y))/2)
	x := func(v float64) float64 { return radius + v*(float64(pixels.X)-2*radius) }
	y := func(v float64) float64 { return radius + v*(float64(pixels.Y)-2*radius) }
	h.segments(func(x0, y0, x1, y1 float64) {
		graphics.Stroke(mask, x(x0), y(y0), x(x1), y(y1), radius)
	})
	draw.DrawMask(raster.RGBA, bounds, fg, image.Point{}, mask, image.Point{}, draw.Over)
	return raster
}
