package terminal

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func issuedKittyMarker(t *testing.T, output string) string {
	t.Helper()
	_, body, ok := strings.Cut(output, "\x1b_G")
	if !ok {
		if f, err := os.CreateTemp("/dev/shm", "lazyclash-test-*"); err != nil {
			t.Skip("POSIX shared memory unavailable")
		} else {
			f.Close()
			os.Remove(f.Name())
		}
		t.Fatal("missing local marker")
	}
	options, payload, _ := strings.Cut(body, ";")
	for _, option := range []string{"a=q", "t=s", "q=2", "s=1", "v=1"} {
		if !strings.Contains(","+options+",", ","+option+",") {
			t.Fatalf("missing %s in %s", option, options)
		}
	}
	name, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(payload, "\x1b\\"))
	if err != nil || !strings.HasPrefix(string(name), "/lazyclash-kitty-") || filepath.Dir(string(name)) != "/" {
		t.Fatal("invalid shared memory name")
	}
	path := filepath.Join("/dev/shm", filepath.Base(string(name)))
	t.Cleanup(func() { os.Remove(path) })
	if info, err := os.Stat(path); err != nil || info.Size() != 4 || info.Mode().Perm()&0077 != 0 {
		t.Fatalf("expected a private four-byte marker, got %v (%v)", info, err)
	}
	return path
}

func TestKittyQuitWaitsForResetWithoutSendingReplies(t *testing.T) {
	for _, tc := range []struct {
		name        string
		delay, late time.Duration
	}{
		{"ready", quitQuiet, 0},
		{"suspended", 310 * time.Millisecond, 0},
		{"queued release", 180 * time.Millisecond, 11 * time.Millisecond},
		{"lost", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var out bytes.Buffer
				filter := drainOnQuit(&out, new(OutputPace), ImageSizeFilter())
				filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
				filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "KITTY_WINDOW_ID=2", "NO_COLOR=1"})
				if err := os.Remove(issuedKittyMarker(t, out.String())); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				out.Reset()
				filter(nil, tea.MouseMotionMsg{})
				filter(nil, tea.KeyPressMsg{Code: 'q'})
				start := time.Now()
				msg := filter(nil, tea.Quit())
				reset := stopMouse + ansi.KittyKeyboard(ansi.KittyReportEventTypes, 3)
				if !strings.HasPrefix(out.String(), reset) || strings.Contains(out.String(), ansi.RequestKittyKeyboard) {
					t.Fatal("the marker must follow both resets and produce no input")
				}
				marker := issuedKittyMarker(t, out.String())
				if tc.delay > 0 {
					time.AfterFunc(tc.delay, func() { _ = os.Remove(marker) })
				}
				if tc.late > 0 {
					// As in Bubble Tea, run only the command concurrently.
					// The event loop dispatches both messages serially.
					done := make(chan tea.Msg, 1)
					cmd := msg.(tea.BatchMsg)[0]
					go func() { done <- cmd() }()
					time.Sleep(tc.delay + tc.late)
					select {
					case <-done:
						t.Fatal("reset completed before a queued release")
					default:
					}
					filter(nil, tea.KeyReleaseMsg{Code: 'q'})
					msg = filter(nil, <-done)
				}
				for i := 0; i < quitChecks; i++ {
					if _, done := msg.(tea.QuitMsg); done {
						break
					}
					msg = filter(nil, nextQuitCheck(t, msg))
				}
				if _, ok := msg.(tea.QuitMsg); !ok {
					t.Fatal("did not finish quitting")
				}
				elapsed := time.Since(start)
				want := tc.delay
				switch {
				case want == 0:
					want = time.Second
				case tc.late > 0:
					want += tc.late
				case want >= quitMotion:
					want += quitMotion
				}
				if elapsed < want || elapsed > want+3*quitQuiet {
					t.Fatalf("reset after %s: waited %s", tc.delay, elapsed)
				}
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Fatal("left shared memory behind")
				}
			})
		})
	}
}

func TestKittyQuitFallsBackOutsideSharedNamespace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		filter := drainOnQuit(&out, new(OutputPace), ImageSizeFilter())
		filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "KITTY_WINDOW_ID=2"})
		filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
		filter(nil, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty})
		marker := issuedKittyMarker(t, out.String())
		time.Sleep(time.Second)
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("unclaimed marker not cleaned up")
		}
		out.Reset()
		filter(nil, tea.KeyPressMsg{Code: 'q'})
		start := time.Now()
		msg := filter(nil, tea.Quit())
		filter(nil, nextQuitCheck(t, msg))
		if strings.Contains(out.String(), "\x1b_G") || time.Since(start) != 50*time.Millisecond {
			t.Fatal("failed probe changed normal exit")
		}
	})
}

func TestKittyQuitWithGenericTERM(t *testing.T) {
	for _, tc := range []struct {
		hints tea.EnvMsg
		want  bool
	}{
		{nil, false},
		{tea.EnvMsg{"KITTY_WINDOW_ID=2"}, false},
		{tea.EnvMsg{"KITTY_PID=64"}, false},
		{tea.EnvMsg{"KITTY_WINDOW_ID=2", "KITTY_PID=64"}, true},
		{tea.EnvMsg{"KITTY_WINDOW_ID=2", "KITTY_PID=64", "SSH_TTY=/dev/pts/1"}, false},
		{tea.EnvMsg{"KITTY_WINDOW_ID=2", "KITTY_PID=64", "TMUX=session"}, false},
	} {
		synctest.Test(t, func(t *testing.T) {
			env := append(tea.EnvMsg{"TERM=xterm-256color", "NO_COLOR=1"}, tc.hints...)
			var out bytes.Buffer
			filter := drainOnQuit(&out, new(OutputPace), ImageSizeFilter())
			filter(nil, env)
			filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
			if tc.want {
				issuedKittyMarker(t, out.String())
				filter(nil, tea.InterruptMsg{})
			} else if out.Len() != 0 {
				t.Fatalf("sent a marker for %q", env)
			}
		})
	}
}

func TestKittyQuitRequiresDirectLocalWindow(t *testing.T) {
	for _, extra := range []string{"SSH_TTY=/dev/pts/7", "STY=session", "TMUX=test", "ZELLIJ=1", "KITTY_WINDOW_ID="} {
		env := tea.EnvMsg{"TERM=xterm-kitty", extra}
		if !strings.HasPrefix(extra, "KITTY_") {
			env = append(env, "KITTY_WINDOW_ID=2")
		}
		var out bytes.Buffer
		filter := drainOnQuit(&out, new(OutputPace), ImageSizeFilter())
		filter(nil, env)
		filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
		filter(nil, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty})
		if out.Len() != 0 {
			t.Fatalf("sent a marker for %q", extra)
		}
	}
}

func TestKittyInterruptReclaimsOutstandingProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		filter := drainOnQuit(&out, new(OutputPace), ImageSizeFilter())
		filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "KITTY_WINDOW_ID=2"})
		filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
		marker := issuedKittyMarker(t, out.String())
		if _, ok := filter(nil, tea.InterruptMsg{}).(tea.InterruptMsg); !ok {
			t.Fatal("swallowed interrupt")
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("interrupt left startup marker behind")
		}
	})
}
