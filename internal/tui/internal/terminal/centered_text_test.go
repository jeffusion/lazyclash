package terminal

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/tui/layout"
)

func TestTextSizingNegotiation(t *testing.T) {
	for _, env := range []tea.EnvMsg{nil, {"TERM=dumb"}, {"TERM=linux"}, {"TERM=screen"},
		{"TERM=xterm-kitty", "TMUX=1"}, {"TERM=xterm", "ZELLIJ=1"}, {"TERM=xterm", "NO_COLOR=1"}} {
		if newTextProbe(env, 80, 24) != nil {
			t.Fatalf("unexpected sizing query in %v", env)
		}
	}
	env := tea.EnvMsg{"TERM=xterm-256color", "SSH_TTY=/dev/pts/1"}
	if newTextProbe(env, 4, 24) != nil || newTextProbe(env, 80, 2) != nil {
		t.Fatal("probe could wrap or scroll")
	}
	for _, tc := range []struct {
		name    string
		columns []int
		ok      bool
	}{
		{"none", nil, false},
		{"ignored", []int{0, 0, 0}, false},
		{"width only", []int{0, 2, 3}, false},
		{"partial", []int{0, 2}, false},
		{"stale", []int{1, 0, 2, 4}, false},
		{"full", []int{0, 2, 4}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTextProbe(env, 80, 24)
			filter := p.filter(ImageSizeFilter())
			var caps Capabilities
			caps.Probe(env, Square, false)
			pos := tea.CursorPositionMsg{Y: 1}
			if filter(nil, pos) != pos || string(p.insert([]byte("shell"))) != "shell" {
				t.Fatal("probe started outside alternate screen")
			}
			const alt = ansi.SetModeAltScreenSaveCursor
			original := []byte("prefix" + alt + "frame")
			if got := string(p.insert(original)); got != "prefix"+alt+textSizeQuery+"frame" || string(p.insert(original)) != "prefix"+alt+"frame" {
				t.Fatalf("incorrect placement or repeated query: %q", got)
			}
			for _, col := range tc.columns {
				if msg := filter(nil, tea.KeyPressMsg{Code: 'k'}); msg == nil {
					t.Fatal("probe swallowed user input")
				}
				pos.X = col
				caps.Update(filter(nil, pos))
			}
			if caps.ScaledText() != tc.ok || caps.CanRenderImages() {
				t.Fatalf("unexpected capabilities: %+v", caps)
			}
			caps.Update(tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 12, CellHeight: 24})
			if caps.ScaledText() != tc.ok || !caps.CanRenderImages() {
				t.Fatal("image reply changed text sizing")
			}
		})
	}
}

func TestCenteredTextThroughRenderer(t *testing.T) {
	var raw bytes.Buffer
	r := uv.NewTerminalRenderer(&raw, []string{"TERM=xterm-256color"})
	r.SetFullscreen(true)
	r.SetWidthMethod(ansi.GraphemeWidth)
	r.SetColorProfile(colorprofile.TrueColor)
	r.Resize(36, 3)
	draw := func(text string) string {
		t.Helper()
		raw.Reset()
		top, bottom := CenteredText(layout.Pad(text, 30))
		prepared := PrepareCenteredText(".." + top + "<>\n.." + bottom + "<>")
		buf := uv.NewScreenBuffer(36, 3)
		buf.Method = ansi.GraphemeWidth
		uv.NewStyledString(prepared).Draw(buf, buf.Bounds())
		for y := range 2 {
			if buf.CellAt(32, y).Content != "<" {
				t.Fatalf("column drifted at row %d: %q", y, prepared)
			}
		}
		r.Render(buf.RenderBuffer)
		if err := r.Flush(); err != nil {
			t.Fatal(err)
		}
		data := string(anchorCells(raw.Bytes(), 0))
		if strings.Contains(data, "LC-") {
			t.Fatalf("marker escaped: %q", data)
		}
		return data
	}
	const osc = "\x1b]66;s=2:n=1:d=2:v=2:w="
	first := draw("🇭🇰 香港E 奶瓶")
	for _, label := range []string{"🇭🇰", "香", "港", "E ", "奶", "瓶"} {
		if !strings.Contains(first, osc+"1;"+label+"\x1b\\") {
			t.Fatalf("missing %q in %q", label, first)
		}
	}
	if got := draw("🇭🇰 香港E 奶瓶"); got != "" {
		t.Fatalf("unchanged content repainted: %q", got)
	}
	if got := draw("🇭🇰 香港F 奶瓶"); !strings.Contains(got, osc+"1;F ") {
		t.Fatalf("lost changed glyph: %q", got)
	}
	mixed := draw(" US2美国加速香港ABCDEFG")
	for _, part := range []string{" U", "S2", "美", "国", "加", "速", "香", "港", "AB", "CD", "EF", "G"} {
		if !strings.Contains(mixed, osc+"1;"+part+"\x1b\\") {
			t.Fatalf("missing separate glyph run %q in %q", part, mixed)
		}
	}
	for _, tc := range []struct{ text, expected string }{
		{"Shadowsocks · UDP", "1;· "}, {"A中B", "2;A中B"}, {"e\u0301c", "1;e\u0301c"}, {"👩‍💻 01", "1;👩‍💻"}, {"ID123", "1;3\x1b\\"},
	} {
		if got := draw(tc.text); !strings.Contains(got, osc+tc.expected) {
			t.Fatalf("missing sized text for %q: %q", tc.text, got)
		}
	}
	if got := draw(""); strings.Contains(got, osc) || got == "" {
		t.Fatalf("did not clear previous blocks: %q", got)
	}
}

func TestCenteredTextClipsBeforeEncoding(t *testing.T) {
	top, bottom := CenteredText("HK 02 ")
	left := top + "\n" + bottom
	if !strings.Contains(PrepareCenteredText(left), cellMark) {
		t.Fatal("visible pair did not render")
	}
	for _, screen := range []string{top, bottom, top + "\n " + bottom, top + "\n" + strings.Repeat("-", 6), layout.Overlay(left, "xx", 1, 1, 6, 2), layout.Overlay(left, "xx", 1, 0, 6, 2)} {
		got := PrepareCenteredText(screen)
		if strings.Contains(got, "LC-") || ansi.Strip(got) != ansi.Strip(screen) {
			t.Fatalf("clipping corrupted neighboring cells: %q -> %q", screen, got)
		}
	}
	prepared := PrepareCenteredText(top + "  " + top + "\n" + bottom + "  ------")
	if !strings.Contains(prepared, cellMark) || !strings.Contains(prepared, "HK 02 ") {
		t.Fatalf("one clipped card affected its neighbor: %q", prepared)
	}
}
