package widget

import (
	"math"
	"slices"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/internal/graphics"
)

// Spinner upgrades only an explicitly reserved activity slot. The Bubbles
// model owns the clock, including the last frame and cancellation. Padding
// within the slot can be used without moving the adjacent label or hit box.
func (d *Decorations) Spinner(slot, ink string) string {
	if d == nil || d.Icons == nil {
		return slot
	}
	return d.activity(strings.TrimSpace(ansi.Strip(slot)), slot, ink)
}

// SpinnerPrefix is for a known, already measured activity label. Use at
// most one existing padding cell on each side, never a status or value.
func (d *Decorations) SpinnerPrefix(line, frame, ink string) string {
	if d == nil || d.Icons == nil || frame == "" {
		return line
	}
	label := strings.TrimLeft(line, " ")
	if !strings.HasPrefix(label, frame) {
		return line
	}
	start := len(line) - len(label)
	end := start + len(frame)
	if end < len(line) && line[end] == ' ' {
		end++
	}
	start = max(0, start-1)
	return line[:start] + d.activity(frame, line[start:end], ink) + line[end:]
}

func (d *Decorations) activity(frame, slot, ink string) string {
	if d == nil || d.Icons == nil {
		return slot
	}
	frames := spinner.MiniDot.Frames
	i := slices.Index(frames, frame)
	if i < 0 {
		return slot
	}
	if d.ReducedMotion {
		return d.Icon(IconWaiting, slot, ink)
	}
	// One immutable mask per phase and size. All simultaneous tests with
	// the same ink share a single terminal image, including in large grids.
	return d.vector(frames[i], slot, ink, true, spinnerPath(i))
}

func spinnerPath(i int) func(*graphics.Pen) {
	return func(p *graphics.Pen) {
		head := -90 + 360*float64(i)/float64(len(spinner.MiniDot.Frames))
		const radius = 8.5
		p.Arc(12, 12, radius, radius, head-212, head)
		for j, size := range [...]float64{1.25, 1, .75} {
			a := (head - 243 - 30*float64(j)) * math.Pi / 180
			p.Dot(12+radius*math.Cos(a), 12+radius*math.Sin(a), size)
		}
	}
}

// AdvanceSpinner reuses the original slot and tint only if the expected
// activity mask survived clipping and overlays. Do not edit published faces.
func (s *IconSet) AdvanceSpinner(f IconFace, previous, next string) (IconFace, bool) {
	i := slices.Index(spinner.MiniDot.Frames, next)
	if s == nil || i < 0 || f.mask == nil {
		return f, false
	}
	key := iconKey{previous, min(f.Width*s.cell.X, iconSize(s.cell)), true}
	if s.masks[key] != f.mask {
		return f, false
	}
	key.name = next
	f.mask = s.mask(key, spinnerPath(i))
	return f, true
}
