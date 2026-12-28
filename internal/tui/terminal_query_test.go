package tui

import (
	"reflect"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
)

func textCapabilities(rounded bool) terminal.Capabilities {
	var caps terminal.Capabilities
	if rounded {
		caps.Probe(tea.EnvMsg{"TERM=xterm-256color"}, terminal.Rounded, false)
	}
	return caps
}

const switchGlyphProbe = "\x1b]7771;?;57526;57524\x1b\\\x1b_25a1;s\x1b\\\x1b[c"
const kittyPlacementProbe = "\x1b_Ga=q,i=7578,e=T,U=1\x1b\\"

// A startup batch can contain an ordered tea.Sequence. Its message is an
// unexported slice of commands, so inspect the order without executing a TUI.
func startupQueries(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	v := reflect.ValueOf(msg)
	if !v.CanConvert(reflect.TypeFor[tea.BatchMsg]()) {
		return []tea.Msg{msg}
	}
	var queries []tea.Msg
	for _, child := range v.Convert(reflect.TypeFor[tea.BatchMsg]()).Interface().(tea.BatchMsg) {
		queries = append(queries, startupQueries(child)...)
	}
	return queries
}

func TestSSHStartupQueriesSynchronizedOutput(t *testing.T) {
	sync := tea.RawMsg{Msg: ansi.RequestModeSynchronizedOutput}
	glyphs := tea.RawMsg{Msg: switchGlyphProbe}
	var features tea.Msg = tea.RawMsg{Msg: kittyPlacementProbe}
	graphics := tea.RequestImageSupport()
	for _, tc := range []struct {
		name string
		env  tea.EnvMsg
		want []tea.Msg
	}{
		{"generic SSH terminal", tea.EnvMsg{"SSH_TTY=/dev/pts/1", "TERM=xterm-256color"}, []tea.Msg{sync, glyphs, graphics}},
		{"Termius via SSH", tea.EnvMsg{"SSH_TTY=/dev/pts/1", "TERM=xterm-256color", "TERM_PROGRAM=Termius"}, []tea.Msg{sync, glyphs, graphics}},
		{"SSH multiplexer", tea.EnvMsg{"SSH_TTY=/dev/pts/1", "TERM=tmux-256color"}, []tea.Msg{sync}},
		{"local terminal", tea.EnvMsg{"TERM=xterm-256color"}, []tea.Msg{glyphs, graphics}},
		{"local Kitty window", tea.EnvMsg{"TERM=xterm-kitty", "KITTY_WINDOW_ID=3"}, []tea.Msg{graphics}},
		{"inherited Kitty TERM", tea.EnvMsg{"TERM=xterm-kitty"}, []tea.Msg{glyphs, graphics}},
		{"Kitty behind tmux", tea.EnvMsg{"TERM=xterm-kitty", "KITTY_WINDOW_ID=3", "TMUX=1"}, nil},
		{"forced capsule", tea.EnvMsg{"TERM=xterm-256color", "LAZYCLASH_SWITCH_STYLE=capsule"}, []tea.Msg{graphics}},
		{"forced pixel", tea.EnvMsg{"TERM=xterm-256color", "LAZYCLASH_SWITCH_STYLE=pixel"}, []tea.Msg{graphics}},
		{"monochrome pixel", tea.EnvMsg{"TERM=xterm-256color", "LAZYCLASH_SWITCH_STYLE=pixel", "NO_COLOR=1"}, nil},
		{"multiplexer with capsule", tea.EnvMsg{"TERM=xterm-256color", "ZELLIJ=1", "LAZYCLASH_SWITCH_STYLE=capsule"}, nil},
		{"console", tea.EnvMsg{"TERM=linux"}, nil},
		{"dumb terminal", tea.EnvMsg{"SSH_TTY=/dev/pts/1", "TERM=dumb"}, nil},
		{"Ghostty already probed", tea.EnvMsg{"SSH_TTY=/dev/pts/1", "TERM=xterm-ghostty"}, []tea.Msg{glyphs, graphics}},
		{"Windows Terminal already probed", tea.EnvMsg{"SSH_TTY=/dev/pts/1", "TERM=xterm-256color", "WT_SESSION="}, []tea.Msg{glyphs, graphics}},
		{"no color over SSH", tea.EnvMsg{"SSH_TTY=/dev/pts/1", "TERM=xterm-256color", "NO_COLOR=1"}, []tea.Msg{sync}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cmd := (Model{}).Update(tc.env)
			want := tc.want
			if i := slices.Index(want, graphics); i >= 0 {
				want = slices.Insert(want, i, features)
			}
			got := startupQueries(cmd)
			if !slices.Equal(got, want) {
				t.Fatalf("startup queries = %#v, want %#v", got, want)
			}
			if len(want) > 1 && want[0] == sync {
				if _, parallel := cmd().(tea.BatchMsg); parallel {
					t.Fatal("the SSH mode query can trail the last discovery reply")
				}
			}
		})
	}
}

func TestKittyGlyphProbeOnlyAfterImageFallback(t *testing.T) {
	env := tea.EnvMsg{"TERM=xterm-kitty", "KITTY_WINDOW_ID=2"}
	kitty := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20}
	missing := uv.UnknownOscEvent("\x1b]7771;!;57526;\x07")
	for _, withImages := range []bool{false, true} {
		var c terminal.Capabilities
		c.Probe(env, terminal.AutoGlyphs, false)
		c.Update(missing)
		if !c.CapsuleGlyphs() || c.CanRenderImages() {
			t.Fatal("unsolicited reply or window id established a capability")
		}
		if withImages {
			for _, msg := range []tea.Msg{kitty, uv.PrimaryDeviceAttributesEvent{}, kitty} {
				if c.Update(msg) != nil || !c.CanRenderImages() {
					t.Fatal("healthy graphics triggered a glyph query")
				}
			}
		}
		queries := startupQueries(c.Update(tea.ImageSupportMsg{}))
		if !slices.Equal(queries, []tea.Msg{tea.RawMsg{Msg: switchGlyphProbe}}) {
			t.Fatalf("missing fallback glyph query: %v", queries)
		}
		c.Update(missing)
		if c.CapsuleGlyphs() || c.CanRenderImages() {
			t.Fatal("missing Powerline half should select pixel fallback")
		}
		if c.Update(kitty) != nil || !c.CanRenderImages() || c.Update(tea.ImageSupportMsg{}) != nil || c.CapsuleGlyphs() {
			t.Fatal("lost cached coverage across graphics recovery")
		}
	}
	for _, mode := range []terminal.GlyphMode{terminal.Rounded, terminal.Square} {
		var c terminal.Capabilities
		c.Probe(env, mode, false)
		if cmd := c.Update(tea.ImageSupportMsg{}); cmd != nil {
			t.Fatalf("forced switch style %v queried glyphs after graphics fallback", mode)
		}
		c.Update(missing)
		if c.CapsuleGlyphs() != (mode == terminal.Rounded) {
			t.Fatal("unsolicited reply changed the forced switch style")
		}
	}
}
