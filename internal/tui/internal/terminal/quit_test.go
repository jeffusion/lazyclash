package terminal

import (
	"bytes"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func nextQuitCheck(t *testing.T, msg tea.Msg) tea.Msg {
	t.Helper()
	batch, ok := msg.(tea.BatchMsg)
	if !ok || len(batch) != 1 {
		t.Fatalf("expected a single check, got %T", msg)
	}
	return batch[0]()
}

const stopMouse = ansi.ResetModeMouseButtonEvent + ansi.ResetModeMouseAnyEvent + ansi.ResetModeMouseExtSgr

func TestFullKeyboardReportsIgnoreStandaloneModifiers(t *testing.T) {
	var out bytes.Buffer
	filter := drainOnQuit(&out, nil, ImageSizeFilter())
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	for _, code := range []rune{tea.KeyLeftCtrl, tea.KeyRightCtrl, tea.KeyLeftShift, tea.KeyIsoLevel5Shift} {
		if got := filter(nil, tea.KeyPressMsg{Code: code}); got != nil {
			t.Fatalf("modifier %v would interrupt the previous shortcut: %v", code, got)
		}
		filter(nil, tea.KeyReleaseMsg{Code: code})
		if got := filter(nil, ctrlC); got != ctrlC {
			t.Fatalf("lost Ctrl+C after modifier %v: %v", code, got)
		}
	}
}

func TestQuitConsumesTrailingEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		filter := drainOnQuit(&out, nil, ImageSizeFilter())
		press := tea.KeyPressMsg{Code: 'q'}
		release := tea.KeyReleaseMsg{Code: 'q'}
		for _, msg := range []tea.Msg{tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes}, press, release, press} {
			if got := filter(nil, msg); got != msg {
				t.Fatalf("dropped %T while active", msg)
			}
		}
		check := filter(nil, tea.Quit())
		if out.String() != stopMouse+ansi.KittyKeyboard(ansi.KittyReportEventTypes, 3) {
			t.Fatalf("wrong terminal modes: %q", out.String())
		}
		for _, msg := range []tea.Msg{release, press, tea.MouseClickMsg{}, tea.PasteMsg{Content: "ignored"}, uv.UnknownEvent("unknown"), tea.Quit(), tea.BatchMsg{tea.Quit}} {
			if got := filter(nil, msg); got != nil {
				t.Fatalf("forwarded %T after quit", msg)
			}
		}
		if _, ok := filter(nil, uv.PrimaryDeviceAttributesEvent{1}).(uv.PrimaryDeviceAttributesEvent); !ok {
			t.Fatal("lost pending terminal response")
		}
		check = filter(nil, nextQuitCheck(t, check))
		if _, ok := filter(nil, nextQuitCheck(t, check)).(tea.QuitMsg); !ok {
			t.Fatal("did not exit once input was quiet")
		}
		if out.String() != stopMouse+ansi.KittyKeyboard(ansi.KittyReportEventTypes, 3) {
			t.Fatal("keyboard state changed more than once")
		}
	})
}

func TestQuitBoundedWithContinuousMouseInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		filter := drainOnQuit(&out, nil, ImageSizeFilter())
		filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyDisambiguateEscapeCodes})
		if msg := filter(nil, tea.MouseMotionMsg{}); msg == nil || out.Len() != 0 {
			t.Fatal("stopped mouse reporting before quit")
		}

		next := filter(nil, tea.Quit())
		if out.String() != stopMouse {
			t.Fatal("did not stop mouse reporting before draining input")
		}
		for range 16 {
			if filter(nil, tea.MouseMotionMsg{}) != nil {
				t.Fatal("processed mouse input after quit")
			}
			next = filter(nil, nextQuitCheck(t, next))
			if _, done := next.(tea.QuitMsg); done {
				if out.String() != stopMouse {
					t.Fatal("expected only mouse reporting to stop")
				}
				return
			}
		}
		t.Fatal("pointer motion prevented exit")
	})
}

func TestQuitWaitsOnlyForRecentMotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tt := range []struct {
			name                         string
			remote, startup, after, idle bool
			want                         time.Duration
		}{
			{name: "moving", want: quitMotion},
			{name: "first motion after quit", after: true, want: quitMotion},
			{name: "idle", idle: true, want: quitQuiet},
			{name: "startup", startup: true, want: quitQuiet},
			{name: "remote", remote: true, want: 40 * time.Millisecond * 4 / 3},
		} {
			var p OutputPace
			sent := time.Now()
			p.keyboard.sent.Store(&sent)
			filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
			if tt.remote {
				filter(nil, tea.EnvMsg{"SSH_TTY=/dev/pts/1"})
			}
			time.Sleep(40 * time.Millisecond)
			filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
			if !tt.startup {
				time.Sleep(time.Minute)
			}
			if !tt.after {
				filter(nil, tea.MouseMotionMsg{})
			}
			if tt.idle {
				time.Sleep(time.Second)
			}
			filter(nil, tea.KeyPressMsg{Code: 'q'})
			start := time.Now()
			msg := filter(nil, tea.Quit())
			// A key release is not an acknowledgement of the mouse reset.
			filter(nil, tea.KeyReleaseMsg{Code: 'q'})
			if tt.after {
				filter(nil, tea.MouseMotionMsg{})
			}
			for range 2 {
				msg = filter(nil, nextQuitCheck(t, msg))
			}
			if _, done := msg.(tea.QuitMsg); !done || time.Since(start) != tt.want {
				t.Fatalf("%s: got %T after %v, want quit after %v", tt.name, msg, time.Since(start), tt.want)
			}
		}
	})
}

func TestQuitRechecksRemoteMotion(t *testing.T) {
	for _, tc := range []struct {
		name              string
		remote, continued bool
		idle, want        time.Duration
	}{
		{"local", false, false, 60 * time.Millisecond, quitQuiet},
		{"remote idle", true, false, 300 * time.Millisecond, quitQuiet},
		{"remote stopped", true, false, 60 * time.Millisecond, 2 * quitMotion},
		{"remote resumed", true, true, 60 * time.Millisecond, 200 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var p OutputPace
				p.syncMode.roundTrip.Store(int64(150 * time.Millisecond))
				filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
				if tc.remote {
					filter(nil, tea.EnvMsg{"SSH_TTY=/dev/pts/1"})
				}
				filter(nil, tea.MouseMotionMsg{})
				time.Sleep(tc.idle)
				filter(nil, tea.KeyPressMsg{Code: 'q'})
				start := time.Now()
				msg := filter(nil, tea.Quit())
				msg = filter(nil, nextQuitCheck(t, msg))
				if tc.continued {
					if _, done := msg.(tea.QuitMsg); done {
						t.Fatal("quit between motion reports")
					}
					time.Sleep(25 * time.Millisecond)
					filter(nil, tea.MouseMotionMsg{})
				}
				for range 2 {
					if _, done := msg.(tea.QuitMsg); done {
						break
					}
					msg = filter(nil, nextQuitCheck(t, msg))
				}
				if _, ok := msg.(tea.QuitMsg); !ok || time.Since(start) != tc.want {
					t.Fatalf("got %T after %v, want quit after %v", msg, time.Since(start), tc.want)
				}
			})
		})
	}
}

func TestQuitUsesRemoteModeReplyForMotion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			name                         string
			keyboard, split, idle, local bool
			extra                        time.Duration
			want                         time.Duration
		}{
			{name: "no key reports", want: 200 * time.Millisecond},
			{name: "bounded", extra: time.Second, want: 250 * time.Millisecond},
			{name: "split reply", split: true, want: 200 * time.Millisecond},
			{name: "slow keyboard reply", keyboard: true, want: 200 * time.Millisecond},
			{name: "idle", idle: true, want: quitQuiet},
			{name: "local", local: true, want: quitMotion},
		} {
			var p OutputPace
			out := frameOutput{File: new(frameRecorder), pace: &p}
			filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
			if _, err := out.Write([]byte(ansi.RequestModeSynchronizedOutput + ansi.RequestKittyKeyboard)); err != nil {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)
			filter(nil, tea.ModeReportMsg{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeSet})
			time.Sleep(130*time.Millisecond + tc.extra)
			if !tc.split {
				p.recordRead([]byte("\x1b[?2026;2$y"))
				time.Sleep(time.Second)
			}
			filter(nil, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
			if tc.keyboard {
				time.Sleep(time.Second)
				filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
			}
			if !tc.local {
				filter(nil, tea.EnvMsg{"SSH_TTY=/dev/pts/1"})
			}
			time.Sleep(time.Minute)
			if !tc.idle {
				filter(nil, tea.MouseMotionMsg{})
			}
			start := time.Now()
			msg := filter(nil, tea.Quit())
			for range 2 {
				msg = filter(nil, nextQuitCheck(t, msg))
				if _, ok := msg.(tea.QuitMsg); ok {
					break
				}
			}
			if _, done := msg.(tea.QuitMsg); !done || time.Since(start) != tc.want {
				t.Fatalf("%s: got %T after %v, want quit after %v", tc.name, msg, time.Since(start), tc.want)
			}
		}
	})
}

func TestQuitUsesFirstKeyboardReplyWhileKeyDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p OutputPace
		out := frameOutput{File: new(frameRecorder), pace: &p}
		var control bytes.Buffer
		filter := drainOnQuit(&control, &p, ImageSizeFilter())
		filter(nil, tea.EnvMsg{"SSH_TTY=/dev/pts/1"})
		if _, err := out.Write([]byte(ansi.RequestKittyKeyboard)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(75 * time.Millisecond)
		supports := tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes}
		filter(nil, supports)
		// The renderer may send a new probe on resuming after a subprocess.
		time.Sleep(time.Minute)
		filter(nil, supports)
		filter(nil, tea.KeyPressMsg{Code: 'q'})
		start := time.Now()
		msg := filter(nil, tea.Quit())
		batch := msg.(tea.BatchMsg)
		done := make(chan tea.Msg, 1)
		go func() { done <- batch[0]() }()
		time.Sleep(35 * time.Millisecond)
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("quit before the estimated round trip")
		}
		if filter(nil, tea.KeyReleaseMsg{Code: 'q'}) != nil {
			t.Fatal("let an in-flight release reach the model")
		}
		msg = filter(nil, <-done)
		if _, ok := filter(nil, nextQuitCheck(t, msg)).(tea.QuitMsg); !ok {
			t.Fatal("did not exit once the key was released")
		}
		if elapsed := time.Since(start); elapsed != 35*time.Millisecond+quitQuiet {
			t.Fatalf("did not stop promptly after release: %v", elapsed)
		}
	})
}

func TestQuitAllowsOneSlowSSHRoundTrip(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, held := range []bool{false, true} {
			var p OutputPace
			sent := time.Now()
			p.keyboard.sent.Store(&sent)
			time.Sleep(166 * time.Millisecond)
			filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
			filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
			// The environment can arrive after the first keyboard reply.
			filter(nil, tea.EnvMsg{"SSH_CONNECTION=remote"})
			time.Sleep(time.Second)
			filter(nil, tea.KeyPressMsg{Code: 'q'})
			start := time.Now()
			msg := filter(nil, tea.Quit())
			done := make(chan tea.Msg, 1)
			go func() { done <- msg.(tea.BatchMsg)[0]() }()
			time.Sleep(140 * time.Millisecond)
			synctest.Wait()
			if len(done) != 0 {
				t.Fatal("quit with a key release still in transit")
			}
			want := 180 * time.Millisecond
			if !held {
				filter(nil, tea.KeyReleaseMsg{Code: 'q'})
				want = 140*time.Millisecond + quitQuiet
			}
			next := filter(nil, <-done)
			if !held {
				next = filter(nil, nextQuitCheck(t, next))
			}
			if _, ok := next.(tea.QuitMsg); !ok || time.Since(start) != want {
				t.Fatalf("held=%v: got %T after %v, want quit after %v", held, next, time.Since(start), want)
			}
		}
	})
}

func TestQuitWaitsOnlyForPendingInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tt := range []struct {
			name                   string
			reports, down, partial bool
			minWait, maxWait       time.Duration
		}{
			{"plain", false, true, false, 0, 5 * time.Millisecond},
			{"released", true, false, false, 0, 5 * time.Millisecond},
			{"held", true, true, false, 12 * time.Millisecond, 120 * time.Millisecond},
			{"incomplete", false, true, true, uv.DefaultEscTimeout, uv.DefaultEscTimeout + 10*time.Millisecond},
		} {
			var out bytes.Buffer
			var p OutputPace
			at := time.Now()
			if !tt.partial {
				at = at.Add(-time.Minute)
			}
			p.reads.Store(2)
			p.partialRead.Store(&partialRead{at: at, order: 1})
			filter := drainOnQuit(&out, &p, ImageSizeFilter())
			if tt.reports {
				filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
			}
			filter(nil, tea.KeyPressMsg{Code: 'q'})
			if !tt.down {
				filter(nil, tea.KeyReleaseMsg{Code: 'q'})
			}
			start := time.Now()
			msg := filter(nil, tea.Quit())
			for range 12 {
				if _, done := msg.(tea.QuitMsg); done {
					break
				}
				msg = filter(nil, nextQuitCheck(t, msg))
			}
			elapsed := time.Since(start)
			if _, done := msg.(tea.QuitMsg); !done || elapsed < tt.minWait || elapsed > tt.maxWait {
				t.Fatalf("%s: %T after %v", tt.name, msg, elapsed)
			}
		}
	})
}

func TestQuitWaitsForOverlappingReleases(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			name                          string
			remote, early, reverse, later bool
			gap                           time.Duration
		}{
			{name: "first release before quit", early: true},
			{name: "first release after quit"},
			{name: "exit key released first", gap: 30 * time.Millisecond, reverse: true},
			{name: "both in transit on SSH", remote: true},
			{name: "second press after quit", later: true},
			{name: "exit key released before second key", remote: true, later: true, reverse: true},
			{name: "pause before quitting", gap: 285 * time.Millisecond},
			{name: "reverse after pause", gap: 500 * time.Millisecond, reverse: true, remote: true},
		} {
			var p OutputPace
			filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
			sent := time.Now()
			p.keyboard.sent.Store(&sent)
			delay := 35 * time.Millisecond
			if tc.remote {
				filter(nil, tea.EnvMsg{"SSH_CONNECTION=remote"})
				time.Sleep(90 * time.Millisecond)
				delay = 76 * time.Millisecond
			}
			filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
			time.Sleep(time.Second)
			if !tc.later {
				filter(nil, tea.KeyPressMsg{Code: '1'})
				time.Sleep(tc.gap)
			}
			filter(nil, tea.KeyPressMsg{Code: 'q'})
			first, last := '1', 'q'
			if tc.reverse {
				first, last = last, first
			}
			if tc.early {
				filter(nil, tea.KeyReleaseMsg{Code: first})
			}
			start := time.Now()
			msg := filter(nil, tea.Quit())
			done := make(chan tea.Msg, 1)
			go func() { done <- msg.(tea.BatchMsg)[0]() }()
			if tc.later {
				time.Sleep(4 * time.Millisecond)
				filter(nil, tea.KeyPressMsg{Code: '1'})
			}
			if !tc.early {
				time.Sleep(5 * time.Millisecond)
				filter(nil, tea.KeyReleaseMsg{Code: first})
			}
			time.Sleep(delay - time.Since(start))
			synctest.Wait()
			if len(done) > 0 {
				t.Fatalf("%s: quit while a release was still in flight", tc.name)
			}
			filter(nil, tea.KeyReleaseMsg{Code: last})
			check := filter(nil, <-done)
			got := filter(nil, nextQuitCheck(t, check))
			if _, ok := got.(tea.QuitMsg); !ok || time.Since(start) != delay+quitQuiet {
				t.Fatalf("%s: got %T after %v", tc.name, got, time.Since(start))
			}
		}
	})
}

func TestQuitBoundsMissingKeyReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			rtt        time.Duration
			blur, held bool
			want       time.Duration
		}{
			{name: "old unmatched press", rtt: 3 * time.Millisecond, want: quitQuiet},
			{name: "lost focus", rtt: 3 * time.Millisecond, blur: true, want: quitQuiet},
			{name: "held after fast startup", rtt: 3 * time.Millisecond, held: true, want: 50 * time.Millisecond},
			{name: "held after slow startup", rtt: time.Second, held: true, want: 70 * time.Millisecond},
		} {
			var p OutputPace
			sent := time.Now()
			p.keyboard.sent.Store(&sent)
			filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
			time.Sleep(tc.rtt)
			filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
			time.Sleep(time.Second)
			filter(nil, tea.KeyPressMsg{Code: '1'})
			if tc.blur {
				filter(nil, tea.BlurMsg{})
			} else {
				time.Sleep(time.Second)
			}
			filter(nil, tea.KeyPressMsg{Code: 'q'})
			filter(nil, tea.KeyPressMsg{Code: 'q', IsRepeat: true})
			start := time.Now()
			msg := filter(nil, tea.Quit())
			if !tc.held {
				filter(nil, tea.KeyPressMsg{Code: 'q', IsRepeat: true})
				filter(nil, tea.KeyReleaseMsg{Code: 'q'})
			}
			for range 2 {
				msg = filter(nil, nextQuitCheck(t, msg))
				if _, ok := msg.(tea.QuitMsg); ok {
					break
				}
			}
			if _, ok := msg.(tea.QuitMsg); !ok || time.Since(start) != tc.want {
				t.Fatalf("%s: got %T after %v, want %v", tc.name, msg, time.Since(start), tc.want)
			}
		}
	})
}

func TestQuitRecognizesTruncatedInput(t *testing.T) {
	for _, in := range []string{"q\x1b", "q\x1bx1", "q\x1bx\x1b[A", "q\x1b[", "q\x1b[113;1:3", "q\x1b[<65;21;", "q\xe4\xbd", "q\ufffd", "q\ufffd1", "q\xff1"} {
		if !inspectRead([]byte(in)).incomplete {
			t.Errorf("missed decoder timeout for %q", in)
		}
	}
	for _, in := range []string{"", "q", "\x03", "q\x1b[A", "q\x1b[A1", "q\x1b[113;1:3u2", "q\x1b[<65;21;3M4", "q\x1b[113;1:3u", "q\x1b[<65;21;3M", "q你", "q你1", "q👋🏽"} {
		if inspectRead([]byte(in)).incomplete {
			t.Errorf("delayed complete input %q", in)
		}
	}
}

func TestQuitAllowsDecoderToCatchUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p OutputPace
		filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
		msg := filter(nil, tea.Quit())
		// The reader may be preempted after consuming input but
		// before reporting the read or queuing the decoded events.
		p.started.Store(1)
		msg = filter(nil, nextQuitCheck(t, msg))
		p.reads.Add(1)
		msg = filter(nil, nextQuitCheck(t, msg))
		batch := inspectRead([]byte("\x1b[<35;3;2M\x1b[<65;1;1M"))
		if batch.queued != 2 || batch.incomplete {
			t.Fatal("miscounted complete mouse input")
		}
		p.queuedInput.add(p.reads.Load(), batch.queued)
		msg = filter(nil, nextQuitCheck(t, msg))
		for _, m := range []tea.Msg{tea.MouseMotionMsg{}, tea.MouseWheelMsg{}} {
			if filter(nil, m) != nil {
				t.Fatalf("forwarded %T after quitting", m)
			}
			msg = filter(nil, nextQuitCheck(t, msg))
		}
		if _, ok := filter(nil, nextQuitCheck(t, msg)).(tea.QuitMsg); !ok || p.queuedInput.first(p.reads.Load(), 0).order != 0 {
			t.Fatal("kept waiting after dispatch")
		}
	})
}

func TestQuitPartialReadBeforeDecoderStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p OutputPace
		p.reads.Store(1)
		p.partialRead.Store(&partialRead{at: time.Now(), order: 1})
		time.Sleep(2 * uv.DefaultEscTimeout)
		filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
		start := time.Now()
		msg := filter(nil, tea.Quit())
		for range 3 {
			msg = filter(nil, nextQuitCheck(t, msg))
		}
		if _, ok := msg.(tea.QuitMsg); !ok || time.Since(start) != uv.DefaultEscTimeout+2*quitQuiet {
			t.Fatalf("expected one decoder flush, got %T after %v", msg, time.Since(start))
		}
	})
}

func TestQuitPasteClearsMouseHints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p OutputPace
		filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
		p.recordRead([]byte("\x1b[200~\x1b[<35;3;2M\x1b[201~"))
		paste := tea.PasteMsg{Content: "\x1b[<35;3;2M"}
		if got := filter(nil, paste); got != paste {
			t.Fatal("changed pasted input")
		}
		msg := filter(nil, tea.Quit())
		if _, ok := filter(nil, nextQuitCheck(t, msg)).(tea.QuitMsg); !ok {
			t.Fatal("waited for a pasted mouse sequence")
		}
	})
}

func TestQuitDoesNotWaitForHeldKeyDuringStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p OutputPace
		sent := time.Now()
		p.keyboard.sent.Store(&sent)
		filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
		time.Sleep(80 * time.Millisecond)
		filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
		filter(nil, tea.KeyPressMsg{Code: 'q'})
		now := time.Now()
		msg := filter(nil, tea.Quit())
		if _, ok := filter(nil, nextQuitCheck(t, msg)).(tea.QuitMsg); !ok || time.Since(now) > 10*time.Millisecond {
			t.Fatal("held key delayed local exit within the terminal reply window")
		}
	})
}

func TestQuitWaitsForTypedTextInSameRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p OutputPace
		filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
		p.recordRead([]byte("q" + strings.Repeat("1", 3900) + "你👋🏽"))
		filter(nil, tea.KeyPressMsg{Code: 'q', Text: "q"})
		next := filter(nil, tea.Quit())
		// The event loop can run a timer before the very next key is
		// dispatched, or partway through dispatching a single large read.
		next = filter(nil, nextQuitCheck(t, next))
		for i := range 3900 {
			if got := filter(nil, tea.KeyPressMsg{Code: '1', Text: "1"}); got != nil {
				t.Fatal("executed a trailing key")
			}
			// Even a slow decoder can keep making progress past eight ticks.
			if i%96 == 0 {
				next = filter(nil, nextQuitCheck(t, next))
			}
		}
		for _, text := range []string{"你", "👋🏽"} {
			filter(nil, tea.KeyPressMsg{Text: text})
		}
		next = filter(nil, nextQuitCheck(t, next))
		if _, ok := filter(nil, nextQuitCheck(t, next)).(tea.QuitMsg); !ok {
			t.Fatal("kept waiting for text already delivered")
		}
	})
}

func TestQuitBoundsStalledAndContinuousReads(t *testing.T) {
	for _, continuous := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			var p OutputPace
			filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
			p.recordRead([]byte("q12345"))
			filter(nil, tea.KeyPressMsg{Code: 'q', Text: "q"})
			start := time.Now()
			next := filter(nil, tea.Quit())
			for range quitChecks {
				if continuous {
					p.recordRead([]byte("11"))
					filter(nil, tea.KeyPressMsg{Code: '1', Text: "1"})
				}
				next = filter(nil, nextQuitCheck(t, next))
			}
			if _, ok := next.(tea.QuitMsg); !ok || time.Since(start) != quitChecks*quitQuiet {
				t.Fatalf("kept waiting on unrelated input (continuous=%t)", continuous)
			}
		})
	}
}

func TestQuitHandlesSplitUTF8AcrossDecoderTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, late := range []bool{false, true} {
			var p OutputPace
			filter := drainOnQuit(new(bytes.Buffer), &p, ImageSizeFilter())
			p.recordRead([]byte("q\xe4\xbd"))
			filter(nil, tea.KeyPressMsg{Code: 'q', Text: "q"})
			start := time.Now()
			next := filter(nil, tea.Quit())
			next = filter(nil, nextQuitCheck(t, next))
			wait := uv.DefaultEscTimeout + 2*quitQuiet
			if late {
				// Once the first two bytes expire, a final continuation
				// byte needs its own decoder timeout.
				tick := nextQuitCheck(t, next)
				filter(nil, uv.UnknownEvent("\xe4"))
				filter(nil, uv.UnknownEvent("\xbd"))
				p.recordRead([]byte{0xa0})
				next = filter(nil, tick)
				wait += uv.DefaultEscTimeout
				tick = nextQuitCheck(t, next)
				filter(nil, uv.UnknownEvent("\xa0"))
				next = filter(nil, tick)
			} else {
				time.Sleep(20 * time.Millisecond)
				p.recordRead([]byte{0xa0})
				filter(nil, tea.KeyPressMsg{Code: '你', Text: "你"})
				next = filter(nil, nextQuitCheck(t, next))
			}
			last := filter(nil, nextQuitCheck(t, next))
			if _, ok := last.(tea.QuitMsg); !ok || time.Since(start) != wait {
				t.Fatalf("late=%t got %T after %v, want quit after %v", late, last, time.Since(start), wait)
			}
		}
	})
}

func TestQuitMeasuresKeyboardAtReadTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var p OutputPace
		sent := time.Now()
		p.keyboard.sent.Store(&sent)
		time.Sleep(16 * time.Millisecond)
		p.recordRead([]byte("\x1b[?3u"))
		// A slow model update delays delivery to the filter. Further
		// protocol reports need not correspond to the first probe.
		time.Sleep(90 * time.Millisecond)
		p.recordRead([]byte("\x1b[?3u"))
		if got := time.Duration(p.keyboard.roundTrip.Load()); got != 16*time.Millisecond {
			t.Fatalf("keyboard estimate includes event loop delay: %v", got)
		}
	})
}

func TestQuitExpiresOldInputHints(t *testing.T) {
	var p OutputPace
	// Bytes that resemble keys may actually be part of a split reply.
	p.recordRead([]byte("113;3u"))
	for range 3 {
		p.recordRead([]byte("\x1b[?3u"))
	}
	if p.queuedInput.first(p.reads.Load(), 0).order != 0 {
		t.Fatal("retained input hints from beyond the reader pipeline")
	}
}
