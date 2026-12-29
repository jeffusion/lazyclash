package tui

import (
	"image"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

// pageBackdrop is frame-local. The dialog owns the actual controls and hit
// targets. The underlying targets are used only to locate scrollbar rails.
type pageBackdrop struct {
	screen   string
	images   []tea.Image
	controls widget.Painted
	targets  []layout.Region
	shade    bool
	parent   *dialogBackdrop
}

// A guide can float above an editor which itself floats over the page.
// Keep the two outlines distinct, even when their union fills the screen.
type dialogBackdrop struct {
	screen        string
	controls      widget.Painted
	bounds, front layout.Region
}

// Resolve the theme before applying the veil, then quantize the result
// once. Quantizing first leaves visible seams in 256-color terminals.
func (m *Model) pageImageProfile() colorprofile.Profile {
	if m.dashboardDimmed() {
		return colorprofile.TrueColor
	}
	return m.colorProfile
}

func (p *surfacePainter) backdrop(b pageBackdrop) []tea.Image {
	p.images = p.m.capabilities.AppendRaster(p.images, p.m.chartImage)
	if b.parent != nil {
		// The editor and the exposed page share the same veil. Pass the
		// uncluttered pieces on to the next layer before shading either.
		return p.underDialog(b.controls, b.parent.bounds, false)
	}
	return p.underDialog(b.controls, p.m.dialogBounds, b.shade)
}

func (p *surfacePainter) underDialog(controls widget.Painted, box layout.Region, shade bool) []tea.Image {
	m := p.m
	layer := m.appendControls(p.images, controls, m.pageImageProfile(), p.light, m.modalHeight(), nil)
	covers := []image.Rectangle{regionBox(box)}
	if m.modalHeight() < m.height {
		covers = append(covers, image.Rect(0, m.modalHeight(), m.width, m.height))
	}
	visible := make([]tea.Image, 0, len(layer))
	p.corners = widget.CornerPixels{}
	for _, img := range layer {
		if shade {
			img.Image = theme.ShadeImage(img.Image, m.colorProfile, p.light)
		}
		p.sampleCorners(&p.corners, covers[0], img)
		visible = terminal.AppendVisible(visible, img, covers...)
	}
	return visible
}

// A clipped image no longer owns the cells behind rounded corners. Retain
// the source just for pixels outside the outline in each of those cells.
func (p *surfacePainter) sampleCorners(corners *widget.CornerPixels, box image.Rectangle, img tea.Image) {
	visible := terminal.VisibleBounds(img)
	if !visible.Overlaps(box) {
		return
	}
	src, ok := img.Image.(image.RGBA64Image)
	if !ok {
		return
	}
	offset := src.Bounds().Min.Add(image.Pt((box.Min.X-img.X)*p.cell.X, (box.Min.Y-img.Y)*p.cell.Y))
	for i, pt := range [...]image.Point{
		box.Min, {X: box.Max.X - 1, Y: box.Min.Y}, {X: box.Min.X, Y: box.Max.Y - 1}, box.Max.Sub(image.Pt(1, 1)),
	} {
		if pt.In(visible) {
			corners[i].Image, corners[i].Offset = src, offset
		}
	}
}

// Control images are placed after layout and under transient notices. The
// image capability is independent of Powerline coverage and switch style.
func (m *Model) appendGraphics(images []tea.Image, light bool, bottom int) []tea.Image {
	if m.lowColor() || !m.capabilities.CanRenderImages() {
		return images
	}
	for _, img := range m.surfaces {
		if img.Y+img.Height <= bottom {
			images = append(images, img)
		} else if img.Y < bottom {
			images = terminal.AppendVisible(images, img, image.Rect(0, bottom, m.width, m.height))
		}
	}
	var covers []image.Rectangle
	if len(m.painted.Meters) > 0 || m.chartImage.Image != nil {
		covers = slices.Collect(m.overlayBounds)
	}
	images = m.appendControls(images, m.controlMotion.frame(m.painted), m.colorProfile, light, bottom, covers)
	if img := m.chartImage; img.Image != nil && !m.dialogLayerOpen() {
		img.Clip.Max.Y = min(img.Clip.Max.Y, bottom)
		images = m.capabilities.AppendRaster(images, img, covers...)
	}
	return images
}

func (m *Model) appendControls(images []tea.Image, controls widget.Painted, profile colorprofile.Profile, light bool, bottom int, overlays []image.Rectangle) []tea.Image {
	cell := m.capabilities.CellSize()
	for _, icon := range controls.Icons {
		if icon.X >= 0 && icon.X+icon.Width <= m.width && icon.Y+icon.Height() <= bottom && m.capabilities.CanRenderAt(icon.Y, icon.Height(), m.height) {
			images = append(images, icon.Image(cell, profile, light))
		}
	}
	if m.graphicalSwitches() {
		for _, track := range controls.Switches {
			if track.Y >= bottom || !m.capabilities.CanRenderAt(track.Y, 1, m.height) {
				continue
			}
			img := track.CapsuleImage(track.Position, cell, profile, light, track.Hovered)
			img.X, img.Y = track.X, track.Y
			if img.X >= 0 && img.X+img.Width <= m.width {
				images = append(images, img)
			}
		}
	}
	for _, face := range controls.Faces {
		if face.X < 0 || face.X+face.Width > m.width || face.Y >= bottom || !m.capabilities.CanRenderAt(face.Y, 1, m.height) {
			continue
		}
		if face.Padding != nil && (face.Y+1 >= bottom || !m.capabilities.CanRenderAt(face.Y-1, 3, m.height)) {
			face.Padding = nil
		}
		images = face.AppendImages(images, cell, profile, light)
	}
	for _, meter := range controls.Meters {
		if meter.Y >= bottom || meter.X < 0 || meter.X+meter.Width > m.width || !m.capabilities.CanRenderAt(meter.Y, 1, m.height) {
			continue
		}
		r := image.Rect(meter.X, meter.Y, meter.X+meter.Width, meter.Y+1)
		images = m.capabilities.AppendRaster(images, terminal.Raster{Image: meter.Image(cell, profile, light), Bounds: r, Clip: r}, overlays...)
	}
	return images
}
