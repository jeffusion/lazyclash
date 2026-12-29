package terminal

import (
	"image"
	"strings"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Capabilities belongs to one Bubble Tea program. Text glyph coverage and
// raster support are independent, including when replies arrive out of order.
type Capabilities struct {
	glyphs       glyphCoverage
	images       tea.ImageSupportMsg
	requested    bool
	synchronized bool
	scaledText   bool
	remote       bool
	reduced      bool
}

// GlyphMode controls the switch text fallback independently of images.
type GlyphMode uint8

const (
	AutoGlyphs GlyphMode = iota
	Square
	Rounded
	ImagesOnly // Standalone views without switches.
)

func plainTerminal(env tea.EnvMsg) bool {
	term := strings.ToLower(env.Getenv("TERM"))
	return term == "" || term == "dumb" || term == "linux"
}

func remoteSession(env tea.EnvMsg) bool {
	return env.Getenv("SSH_TTY") != "" || env.Getenv("SSH_CONNECTION") != "" || env.Getenv("SSH_CLIENT") != "" ||
		env.Getenv("SUDO_UID") != "" && sudoOverSSH()
}

// Multiplexers may consume an APC as a pane title instead of forwarding it.
func multiplexer(env tea.EnvMsg) bool {
	term := strings.ToLower(env.Getenv("TERM"))
	return strings.HasPrefix(term, "tmux") || strings.HasPrefix(term, "screen") ||
		env.Getenv("TMUX") != "" || env.Getenv("STY") != "" || env.Getenv("ZELLIJ") != ""
}

// A local window can be configured to advertise xterm-256color. Require
// the Kitty process hint too in that case, never TERM alone.
func kittyWindow(env tea.EnvMsg) bool {
	if env.Getenv("KITTY_WINDOW_ID") == "" || multiplexer(env) {
		return false
	}
	term := env.Getenv("TERM")
	return term == "xterm-kitty" || term == "xterm-256color" && env.Getenv("KITTY_PID") != ""
}

// Probe starts discovery without waiting for a reply. Keep an early mode
// report: Bubble Tea can query synchronized output before sending EnvMsg.
func (c *Capabilities) Probe(env tea.EnvMsg, mode GlyphMode, noColor bool) tea.Cmd {
	c.images = tea.ImageSupportMsg{}
	c.remote = remoteSession(env)
	c.reduced = env.Getenv("LAZYCLASH_REDUCE_MOTION") == "1"
	noColor = noColor || env.Getenv("NO_COLOR") != ""
	plain, mux := plainTerminal(env), multiplexer(env)
	c.requested = !noColor && !plain && !mux
	if noColor || plain && mode == AutoGlyphs {
		mode = Square
	}
	c.glyphs = glyphCoverage{}
	if mode == AutoGlyphs || mode == Rounded {
		c.glyphs.available = semicircles
	}
	var cmd tea.Cmd
	if c.requested && mode == AutoGlyphs {
		// A local Kitty window normally draws images. Defer glyph
		// queries until the text fallback actually needs them.
		if !c.remote && kittyWindow(env) {
			c.glyphs.probe = probeAfterGraphics
		} else {
			cmd = c.glyphs.query()
		}
	}
	if c.requested {
		// When both probes run at startup, ask about glyphs first.
		// Both use DA1 as a terminator.
		cmd = tea.Sequence(cmd, tea.Raw(kittyFeatureQuery), tea.RequestImageSupport)
	}
	// Keep the SSH mode request ahead of both DA1 terminators. A
	// concurrent request can land behind a full paint and leave its
	// reply in the shell even after discovery has finished.
	return tea.Sequence(querySSHSynchronizedOutput(env), cmd)
}

func (c *Capabilities) Update(msg tea.Msg) tea.Cmd {
	switch v := msg.(type) {
	case TextSizingMsg:
		c.scaledText = true
	case tea.ImageSupportMsg:
		if c.requested {
			c.images = v
			if c.glyphs.probe == probeAfterGraphics && !c.CanRenderImages() {
				return c.glyphs.query()
			}
		}
	case tea.ModeReportMsg:
		if v.Mode == ansi.ModeSynchronizedOutput && v.Value == ansi.ModeReset {
			c.synchronized = true
		}
	default:
		return c.glyphs.update(msg)
	}
	return nil
}

// Remote limits idle animation traffic independently of the image protocol.
func (c Capabilities) Remote() bool { return c.remote }

func (c Capabilities) ReducedMotion() bool { return c.reduced }

// Limit extra pointer and tab frames to local, cell-composited graphics.
func (c Capabilities) AnimateControls() bool {
	return !c.remote && !c.reduced && c.images.Protocol == tea.ImageProtocolKitty && c.CanRenderImages()
}

func (c Capabilities) CapsuleGlyphs() bool { return c.glyphs.available == semicircles }

// ScaledText requires both width and scale support, independently of images.
func (c Capabilities) ScaledText() bool { return c.requested && c.scaledText }

func (c Capabilities) CellSize() image.Point {
	return image.Pt(c.images.CellWidth, c.images.CellHeight)
}

// CanRenderAt checks the full vertical extent in terminal cells. Sixel
// drawing on the last row can scroll the terminal.
func (c Capabilities) CanRenderAt(y, height, rows int) bool {
	return y >= 0 && height > 0 && y <= rows-height &&
		(c.images.Protocol != tea.ImageProtocolSixel || y < rows-height) && c.CanRenderImages()
}

func (c Capabilities) CanRenderImages() bool {
	if !c.requested || !validCellSize(c.images.CellWidth, c.images.CellHeight) {
		return false
	}
	switch c.images.Protocol {
	case tea.ImageProtocolKitty:
		return true // Placeholders are replaced together with the text.
	case tea.ImageProtocolITerm2:
		return c.synchronized // Overlay protocols erase before repainting.
	case tea.ImageProtocolSixel:
		return c.synchronized && c.images.CellHeight%6 == 0 // Only whole six-pixel bands are drawn.
	}
	return false
}

// validCellSize rejects implausible terminal measurements before image allocation.
func validCellSize(width, height int) bool {
	return width > 0 && width <= 128 && height > 0 && height <= 256
}

// Bubble Tea probes named terminals and Windows Terminal over SSH, but
// skips generic TERM values such as xterm-256color. Query the remote PTY once
// at startup so Bubble Tea can enable synchronized output on a positive reply.
func querySSHSynchronizedOutput(env tea.EnvMsg) tea.Cmd {
	if env.Getenv("SSH_TTY") == "" {
		return nil
	}
	termType := env.Getenv("TERM")
	if termType == "" || termType == "dumb" {
		return nil
	}
	if _, ok := env.LookupEnv("WT_SESSION"); ok {
		return nil
	}
	for _, name := range []string{"ghostty", "wezterm", "alacritty", "kitty", "rio"} {
		if strings.Contains(termType, name) {
			return nil
		}
	}
	return tea.Raw(ansi.RequestModeSynchronizedOutput)
}

// ImageSizeFilter checks measurements before Bubble Tea resizes existing
// images. Each program, including standalone About, tracks its own grid.
func ImageSizeFilter() func(tea.Model, tea.Msg) tea.Msg {
	cols, rows := 1, 1
	return func(_ tea.Model, msg tea.Msg) tea.Msg {
		switch v := msg.(type) {
		case tea.WindowSizeMsg:
			cols, rows = max(1, v.Width), max(1, v.Height)
		case uv.CellSizeEvent:
			if !validCellSize(v.Width, v.Height) {
				return nil
			}
		case uv.PixelSizeEvent:
			if !validCellSize(v.Width/cols, v.Height/rows) {
				return nil
			}
		}
		return msg
	}
}
