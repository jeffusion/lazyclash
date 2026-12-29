package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// SSH can still be transferring the overview when a wheel gesture, the
// first graphics reply and quit arrive together. Hold one timer. Input
// continues to use the displayed targets until the next layout.
type openingPaint struct {
	tick   *openingTick
	latest time.Time
	images *tea.ImageSupportMsg
}

type openingTick struct {
	start      time.Time
	imagesOnly bool
}

func (t *openingTick) after(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return t })
}

func (f *openingPaint) painted() {
	f.latest = time.Time{}
	if f.images == nil {
		f.tick = nil
	}
}

// The latest image size supersedes any pending one. Once scheduled,
// coalesce movements and the capability reply under the same timer.
func (m *Model) holdOpening(images *tea.ImageSupportMsg) (tea.Cmd, bool) {
	f := &m.openingPaint
	if images != nil && (images.Protocol != tea.ImageProtocolKitty || m.capabilities.CanRenderImages() || f.images != nil) {
		f.images = nil
		if f.latest.IsZero() {
			f.tick = nil
		}
		return nil, false
	}
	// Keep the graphics deadline even while the wheel is still moving.
	if f.tick != nil && f.tick.imagesOnly {
		return nil, false
	}
	if m.page != "overview" || m.busy || m.sidebarOpen || m.about != nil || m.ctrlQuit.waiting || m.inputLayer() != layerPage ||
		m.overview.Dragging() || m.notification.NeedsMouseUpdate() || m.tooltip.open != "" {
		return nil, false
	}
	var cmd tea.Cmd
	if f.tick == nil {
		wait := m.outputPace.OpeningDelay(images != nil)
		if wait <= 0 {
			return nil, false
		}
		f.tick = &openingTick{start: time.Now()}
		cmd = f.tick.after(wait)
	}
	if images != nil {
		f.images = images
	} else {
		f.latest = time.Now()
	}
	return cmd, true
}

func (m *Model) holdOverviewWheel(wheel tea.MouseWheelMsg) (tea.Cmd, bool) {
	g := m.viewport()
	if wheel.X < g.X || wheel.X >= g.X+g.Width || wheel.Y < g.Y || wheel.Y >= g.Y+g.Height {
		return nil, false
	}
	cmd, held := m.holdOpening(nil)
	if held {
		m.scroll = min(m.scroll, max(0, m.total-g.Height))
	}
	return cmd, held
}

func (m *Model) finishOpening(tick *openingTick) (*tea.ImageSupportMsg, tea.Cmd) {
	f := &m.openingPaint
	if f.tick != tick {
		return nil, nil
	}
	if !f.latest.IsZero() {
		// A brief reversal can cancel the entire paint. Bound both a
		// single gesture and a continuous stream on a busy connection.
		if wait := min(time.Second/15-time.Since(f.latest), time.Second-time.Since(tick.start)); wait > 0 &&
			(f.images != nil && time.Since(tick.start) < time.Second/4 || m.outputPace.OpeningDelay(false) > 0) {
			return nil, tick.after(wait)
		}
		m.layout()
		if f.images != nil {
			// Let the text scroll before adding a large graphics upload.
			f.tick = &openingTick{imagesOnly: true}
			return nil, f.tick.after(time.Second / 30)
		}
		return nil, nil
	}
	images := f.images
	*f = openingPaint{}
	return images, nil
}
