package terminal

import (
	"image"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestGraphicsProbePolicy(t *testing.T) {
	for _, env := range []tea.EnvMsg{
		nil, {"TERM=dumb"}, {"TERM=linux"}, {"TERM=xterm-kitty", "NO_COLOR=1"},
		{"TERM=tmux-256color"}, {"TERM=screen"}, {"TERM=xterm-kitty", "TMUX=1"},
		{"TERM=xterm", "ZELLIJ=1"}, {"TERM=xterm", "STY=session"},
	} {
		var c Capabilities
		if c.Probe(env, Rounded, false) != nil {
			t.Errorf("unexpected terminal query in %v", env)
		}
		c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 12, CellHeight: 24})
		if c.CanRenderImages() {
			t.Errorf("unsolicited reply enabled images in %v", env)
		}
	}
}

func TestImagePlacementAndLateReplies(t *testing.T) {
	env := tea.EnvMsg{"TERM=xterm-256color"}
	sync := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
	sixel := tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 12, CellHeight: 24}
	for _, early := range []bool{true, false} {
		var c Capabilities
		if early {
			c.Update(sync)
		}
		c.Probe(env, Square, false)
		c.Update(sixel)
		if !early {
			if c.CanRenderImages() {
				t.Fatal("Sixel enabled before synchronized output")
			}
			c.Update(sync)
		}
		if c.CapsuleGlyphs() || !c.CanRenderAt(4, 5, 10) || c.CanRenderAt(5, 5, 10) {
			t.Fatalf("bad Sixel capabilities: %+v", c)
		}
		c.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 19})
		if c.CellSize() != image.Pt(10, 19) || !c.CanRenderAt(5, 5, 10) || c.CanRenderAt(-1, 3, 10) || c.CanRenderAt(6, 5, 10) || c.CanRenderAt(0, 0, 10) {
			t.Fatalf("bad placement after size change: %+v", c)
		}
		c.Update(tea.ImageSupportMsg{})
		if c.CanRenderImages() {
			t.Fatal("missing protocol kept the previous image capability")
		}
	}
}
