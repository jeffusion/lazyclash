package terminal

import (
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestKittySSHSizeDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		local, measured, finished, late bool
	}{
		{name: "local", local: true},
		{name: "known size", measured: true},
		{name: "completed without size", finished: true},
		{name: "timeout then exact size", late: true},
		{name: "silent after graphics reply"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var q kittyProbe
				handle := q.filter(new(tea.Program), ImageSizeFilter())
				if !tc.local {
					handle(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/1"})
				}
				handle(nil, tea.RawMsg{Msg: kittyFeatureQuery})
				var decoder uv.EventDecoder
				_, base := decoder.Decode([]byte("\x1b_Gi=7577;OK\x1b\\"))
				handle(nil, base)
				if tc.measured {
					handle(nil, uv.CellSizeEvent{Width: 10, Height: 20})
				}
				if tc.finished {
					handle(nil, uv.PrimaryDeviceAttributesEvent{62})
				}
				guess := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20}
				got := handle(nil, guess)
				if tc.local || tc.measured || tc.finished {
					if got != guess {
						t.Fatal("delayed an established image size")
					}
					return
				}
				batch, ok := got.(tea.BatchMsg)
				if !ok || len(batch) != 1 {
					t.Fatal("uploaded images before receiving the terminal measurement")
				}
				var fallback tea.Msg = guess
				if tc.late {
					exact := guess
					exact.CellHeight = 19
					if handle(nil, exact) != exact {
						t.Fatal("did not publish the measured size immediately")
					}
					fallback = nil
				}
				if got := handle(nil, batch[0]()); got != fallback {
					t.Fatalf("fallback = %v, want %v", got, fallback)
				}
			})
		})
	}
}

func TestKittyFeatureProbe(t *testing.T) {
	const basic = "i=7577;OK"
	const supported = "U=1,e=T,i=7578;OK"
	const denied = "i=7578,e=T;OK"
	for _, tc := range []struct {
		name, terminal string
		replies        []string
		want           bool
	}{
		{"unknown terminal", "", []string{basic, supported}, true},
		{"feature first", "other", []string{supported, basic}, true},
		{"no base reply", "kitty", []string{supported}, false},
		{"base error", "kitty", []string{supported, "i=7577;EINVAL"}, false},
		{"legacy Rio", "Rio(0.4.0)", []string{basic}, true},
		{"legacy Ghostty", "ghostty 1.0", []string{"i=7578;OK", basic}, true},
		{"legacy Rex", "rex", []string{basic, "i=7578;EINVAL"}, true},
		{"base only", "kitty(0.26.5)", []string{basic}, false},
		{"without placeholders", "kitty(0.27.2)", []string{basic, "i=7578;EINVAL"}, false},
		{"first placeholders", "kitty(0.28.0)", []string{basic}, true},
		{"before feature queries", "kitty(0.41.1)", []string{basic}, true},
		{"backported placeholders", "kitty(0.26.5)", []string{basic, supported}, true},
		{"ambiguous name", "curious", []string{basic}, false},
		{"bare OK", "other", []string{basic, "i=7578;OK"}, false},
		{"negative beats name", "kitty", []string{basic, denied}, false},
		{"negative first", "Rio", []string{denied, basic}, false},
		{"missing action", "other", []string{"i=7578,U=1;OK", basic}, false},
		{"wrong action", "other", []string{"i=7578,e=p,U=1;OK", basic}, false},
		{"wrong id", "other", []string{"i=93,U=1,e=T;OK", "i=7578;OK", basic}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var q kittyProbe
			reader := probeReader{probe: &q}
			handle := q.filter(new(tea.Program), func(_ tea.Model, msg tea.Msg) tea.Msg { return msg })
			handle(nil, tea.EnvMsg{"TERM=xterm-256color"})
			handle(nil, tea.ColorProfileMsg{Profile: colorprofile.ANSI256})
			handle(nil, tea.RawMsg{Msg: kittyFeatureQuery})
			var decoder uv.EventDecoder
			for _, reply := range tc.replies {
				raw := []byte("\x1b_G" + reply + "\x1b\\")
				// Fragment at every byte boundary, as a slow connection may.
				for i := range raw {
					reader.observe(raw[i : i+1])
				}
				_, msg := decoder.Decode(raw)
				handle(nil, msg)
			}
			handle(nil, tea.TerminalVersionMsg{Name: tc.terminal})
			if got := q.protocol() == tea.ImageProtocolKitty; got != tc.want {
				t.Fatalf("Kitty = %v, want %v", got, tc.want)
			}
			handle(nil, tea.ColorProfileMsg{Profile: colorprofile.ANSI})
			if q.protocol() != tea.ImageProtocolAuto {
				t.Fatal("enabled placeholders below 256 colors")
			}
		})
	}
}

func TestKittyVersionOverridesTERM(t *testing.T) {
	for _, when := range []string{"before RGB", "after RGB", "after timeout", "before features"} {
		t.Run(when, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var q kittyProbe
				handle := q.filter(new(tea.Program), func(_ tea.Model, msg tea.Msg) tea.Msg { return msg })
				handle(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/1"})
				handle(nil, tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
				handle(nil, tea.RawMsg{Msg: kittyFeatureQuery})
				var decoder uv.EventDecoder
				_, base := decoder.Decode([]byte("\x1b_Gi=7577;OK\x1b\\"))
				version := tea.TerminalVersionMsg{Name: "kitty(0.26.5)"}
				size := tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 19}
				if when == "before RGB" {
					handle(nil, version)
				}
				handle(nil, base)
				var fallback tea.Cmd
				if when == "after timeout" {
					fallback = handle(nil, size).(tea.BatchMsg)[0]
				}
				if when != "before RGB" {
					handle(nil, version)
				}
				if q.protocol() != tea.ImageProtocolAuto {
					t.Fatal("accepted placeholders from TERM despite an incompatible Kitty version")
				}
				if when == "before features" {
					raw := []byte("\x1b_Gi=7578,e=T,U=1;OK\x1b\\")
					reader := probeReader{probe: &q}
					reader.observe(raw)
					_, supported := decoder.Decode(raw)
					handle(nil, supported)
					if q.protocol() != tea.ImageProtocolKitty {
						t.Fatal("explicit feature support must override the version")
					}
					return
				}
				var msg tea.Msg = size // A queued size from before XTVERSION.
				if fallback != nil {
					msg = fallback()
				}
				size.Protocol = tea.ImageProtocolHalfBlocks
				if got := handle(nil, msg); got != size {
					t.Fatalf("stale capability survived the version reply: %v", got)
				}
			})
		})
	}
}

func TestKittyProbeWindow(t *testing.T) {
	var q kittyProbe
	handle := q.filter(new(tea.Program), func(_ tea.Model, msg tea.Msg) tea.Msg { return msg })
	var decoder uv.EventDecoder
	_, basic := decoder.Decode([]byte("\x1b_Gi=7577;OK\x1b\\"))
	if handle(nil, basic) != nil {
		t.Fatal("unsolicited base reply reached the renderer")
	}
	handle(nil, tea.RawMsg{Msg: kittyFeatureQuery})
	handle(nil, tea.ImageSupportMsg{Protocol: tea.ImageProtocolHalfBlocks})
	if q.active.Load() || handle(nil, basic) != nil {
		t.Fatal("late base reply re-opened a completed probe")
	}
	_, other := decoder.Decode([]byte("\x1b_Gi=45;OK\x1b\\"))
	if handle(nil, other) == nil {
		t.Fatal("swallowed an unrelated graphics response")
	}
}

func TestKittyProbeCoalescedReplies(t *testing.T) {
	var q kittyProbe
	handle := q.filter(new(tea.Program), func(_ tea.Model, msg tea.Msg) tea.Msg { return msg })
	handle(nil, tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	handle(nil, tea.RawMsg{Msg: kittyFeatureQuery})
	raw := []byte("\x1b_Gi=7577;OK\x1b\\\x1b_Gi=7578;OK\x1b\\\x1b_Gi=7578,e=T,U=1;OK\x1b\\")
	reader := probeReader{probe: &q}
	reader.observe(raw)
	var decoder uv.EventDecoder
	for len(raw) > 0 {
		n, msg := decoder.Decode(raw)
		if n <= 0 {
			t.Fatal("failed to decode probe response")
		}
		raw = raw[n:]
		handle(nil, msg)
		if (q.protocol() == tea.ImageProtocolKitty) != (len(raw) == 0) {
			t.Fatal("feature result was paired with the wrong graphics event")
		}
	}
}
