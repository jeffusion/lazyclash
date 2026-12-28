package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/nelvko/lazyclash/internal/prefs"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

// A transition reuses the two resolved sets of placements. Ticks update
// just the raster interpolation, never the page layout or input targets.
type controlMotion struct {
	from           widget.Painted
	start, due     time.Time
	pointer, light bool
	fraction       float64
}

type controlTick struct{ due, at time.Time }

func (m *Model) canMoveControls() bool {
	return !m.blurred && !m.quitting && !m.busy && m.about == nil && !m.menu.IsOpen() &&
		!m.noColor && m.colorProfile == colorprofile.TrueColor && m.capabilities.AnimateControls()
}

func (s controlMotion) frame(p widget.Painted) widget.Painted {
	if s.due.IsZero() {
		return p
	}
	current, _ := p.Transition(s.from, s.fraction, s.pointer, s.light)
	return current
}

func (m *Model) syncControlMotion(msg tea.Msg, before widget.Painted, sameLayer, hoverChanged bool) tea.Cmd {
	s := &m.controlMotion
	if !sameLayer || !m.canMoveControls() {
		*s = controlMotion{}
		return nil
	}
	pointer := false
	switch msg.(type) {
	case tea.WindowSizeMsg, tea.MouseWheelMsg, tea.ImageSupportMsg, tea.EnvMsg, tea.ColorProfileMsg:
		*s = controlMotion{}
		return nil
	case tea.MouseMotionMsg:
		if !hoverChanged {
			return nil
		}
		pointer = true
	case tea.KeyPressMsg, tea.MouseClickMsg:
	default:
		return nil
	}
	// Reversals start at the current visual position, not at the last goal.
	before = s.frame(before)
	light := m.effectiveTheme() == prefs.ThemeLight
	if _, changed := m.painted.Transition(before, 0, pointer, light); !changed {
		return nil
	}
	now := time.Now()
	*s = controlMotion{from: before, start: now, pointer: pointer, light: light}
	return s.next(now)
}

func (s *controlMotion) next(now time.Time) tea.Cmd {
	// A handful of frames gives a short ease-out without queuing a
	// backlog when the terminal is busy. Use elapsed time on late frames.
	duration := 140 * time.Millisecond
	if s.pointer {
		duration = 100 * time.Millisecond
	}
	t := float64(now.Sub(s.start)) / float64(duration)
	if t >= 1 {
		*s = controlMotion{}
		return nil
	}
	// Give the very first pointer frame visible feedback as well.
	s.fraction = 1 - (1-t)*(1-t)
	if s.pointer {
		s.fraction = .2 + .8*s.fraction
	}
	due := now.Add(min(time.Second/40, duration-now.Sub(s.start)))
	s.due = due
	return tea.Tick(time.Until(due), func(time.Time) tea.Msg {
		return controlTick{due: due, at: time.Now()}
	})
}
