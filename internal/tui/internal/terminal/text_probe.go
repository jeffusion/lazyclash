package terminal

import (
	"bytes"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TextSizingMsg confirms that the terminal honored both OSC 66 probes.
type TextSizingMsg struct{}

// Probe on the empty alternate screen before any application cells exist.
// Row two avoids the ambiguous CPR / modified F3 replies on row one.
// https://sw.kovidgoyal.net/kitty/text-sizing-protocol/#detecting-if-the-terminal-supports-this-protocol
const textSizeQuery = "\x1b[2;1H" + ansi.RequestCursorPositionReport +
	"\x1b]66;w=2; \x1b\\" + ansi.RequestCursorPositionReport +
	"\x1b]66;s=2:n=1:d=2:v=2:w=1; \x1b\\" + ansi.RequestCursorPositionReport +
	"\x1b[2;1H\x1b[4X\x1b[H"

type textProbe struct {
	sent  atomic.Bool
	reply int // Owned by the input filter.
}

func newTextProbe(env tea.EnvMsg, cols, rows int) *textProbe {
	if cols < 5 || rows < 3 || plainTerminal(env) || multiplexer(env) || env.Getenv("NO_COLOR") != "" {
		return nil
	}
	return &textProbe{}
}

func (p *textProbe) insert(frame []byte) []byte {
	if p.sent.Load() {
		return frame
	}
	i := bytes.Index(frame, []byte(ansi.SetModeAltScreenSaveCursor))
	if i < 0 || p.sent.Swap(true) {
		return frame
	}
	i += len(ansi.SetModeAltScreenSaveCursor)
	data := make([]byte, 0, len(frame)+len(textSizeQuery))
	data = append(data, frame[:i]...)
	data = append(data, textSizeQuery...)
	return append(data, frame[i:]...)
}

func (p *textProbe) filter(next func(tea.Model, tea.Msg) tea.Msg) func(tea.Model, tea.Msg) tea.Msg {
	return func(m tea.Model, msg tea.Msg) tea.Msg {
		if pos, ok := msg.(tea.CursorPositionMsg); ok && p.sent.Load() && p.reply < 3 {
			// A width-only implementation advances one column at the last
			// step. Missing, stale or inconsistent replies never enable it.
			if pos.Y != 1 || pos.X != 2*p.reply {
				p.reply = 3
				return nil
			}
			p.reply++
			if p.reply < 3 {
				return nil
			}
			msg = TextSizingMsg{}
		}
		return next(m, msg)
	}
}
