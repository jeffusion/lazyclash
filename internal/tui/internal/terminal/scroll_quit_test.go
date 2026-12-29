package terminal

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestQuitCoversKeyReleaseWhenSSHSlowsAfterStartup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4"})
		p.keyboard.roundTrip.Store(int64(time.Millisecond))
		filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		filter(nil, report)
		write(p.NextScroll())
		time.Sleep(120 * time.Millisecond)
		filter(nil, report)
		time.Sleep(time.Second)
		filter(nil, report)
		filter(nil, tea.KeyPressMsg{Code: 'q'})
		start := time.Now()
		cmd := filter(nil, tea.Quit()).(tea.BatchMsg)[0]
		done := make(chan tea.Msg, 1)
		go func() { done <- cmd() }()
		time.Sleep(43 * time.Millisecond)
		select {
		case <-done:
			t.Fatal("startup RTT ended the wait before the key release")
		default:
		}
		filter(nil, tea.KeyReleaseMsg{Code: 'q'})
		msg := filter(nil, <-done)
		if _, ok := filter(nil, nextQuitCheck(t, msg)).(tea.QuitMsg); !ok || time.Since(start) != 43*time.Millisecond+quitQuiet {
			t.Fatal("did not stop promptly after the key release")
		}
	})
}

type quitInput struct {
	at  time.Duration
	msg tea.Msg
}

// Match Tea's event loop. Timers and input arrive concurrently
// but only one goroutine dispatches messages to the filter.
func runKittyQuit(t *testing.T, filter func(tea.Model, tea.Msg) tea.Msg, inputs []quitInput) time.Duration {
	t.Helper()
	filter(nil, tea.KeyPressMsg{Code: 'q'})
	start := time.Now()
	msg := filter(nil, tea.Quit())
	events := make(chan tea.Msg, len(inputs)+1)
	for _, event := range inputs {
		time.AfterFunc(event.at, func() { events <- event.msg })
	}
	for range quitChecks + 2 {
		if _, ok := msg.(tea.QuitMsg); ok {
			return time.Since(start)
		}
		cmd := msg.(tea.BatchMsg)[0]
		go func() { events <- cmd() }()
		for {
			msg = filter(nil, <-events)
			// Discovery replies still pass through to Bubble Tea.
			if _, ok := msg.(uv.PrimaryDeviceAttributesEvent); ok || msg == nil {
				continue
			}
			break
		}
	}
	t.Fatal("quit did not finish")
	return 0
}

func TestRemoteKittyReleaseAfterSlowPaint(t *testing.T) {
	const ms = time.Millisecond
	release := tea.KeyReleaseMsg{Code: 'q'}
	attrs := uv.PrimaryDeviceAttributesEvent{62, 22}
	for _, tt := range []struct {
		name    string
		events  []quitInput
		confirm bool
		want    time.Duration
	}{
		{"tap", []quitInput{{19 * ms, release}}, false, 19*ms + quitQuiet},
		{"tap before reset", []quitInput{{110 * ms, release}}, false, 110*ms + quitQuiet},
		{"held", []quitInput{{224 * ms, attrs}}, true, 224 * ms},
		{"late release", []quitInput{{295 * ms, release}, {310 * ms, attrs}}, true, 310*ms + quitQuiet},
		{"stalled emulator", []quitInput{{1200 * ms, release}, {1210 * ms, attrs}}, true, 1210*ms + quitQuiet},
		{"stalled transport", []quitInput{{2250 * ms, release}, {2340 * ms, attrs}}, true, 2340*ms + quitQuiet},
		{"missing reply", nil, true, remoteTap + scrollReplyLimit + scrollSlack},
		{"fast link", nil, false, 80 * ms},
		{"fast tap after stall", []quitInput{{19 * ms, release}}, false, 19*ms + quitQuiet},
		{"fast late release after stall", []quitInput{{69 * ms, release}, {80 * ms, attrs}}, true, 80*ms + quitQuiet},
		{"idle", nil, false, remoteReleaseLimit},
		{"slow idle tap", []quitInput{{19 * ms, release}}, false, 19*ms + quitQuiet},
		{"slow idle release", []quitInput{{350 * ms, release}}, false, 350*ms + quitQuiet},
		{"slow idle held", nil, false, 800 * ms},
		{"slow idle timeout", nil, false, time.Second},
		{"missing boundary", nil, false, remoteReleaseLimit},
		{"discovery in flight", nil, false, remoteReleaseLimit},
		{"selection tap", []quitInput{{19 * ms, release}}, false, 19*ms + quitQuiet},
		{"selection late release", []quitInput{{310 * ms, release}, {315 * ms, attrs}}, true, 315*ms + quitQuiet},
		{"selection stalled", []quitInput{{2800 * ms, release}, {2900 * ms, attrs}}, true, 2900*ms + quitQuiet},
		{"selection missing reply", nil, true, 3 * time.Second},
		{"output in flight", nil, false, remoteReleaseLimit},
		{"multiplexer", nil, false, remoteReleaseLimit},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, _, write := testScrollOutput(t)
				var out bytes.Buffer
				filter := drainOnQuit(&out, p, ImageSizeFilter())
				filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4"})
				startup, header := 110*ms, 150*ms
				if tt.name == "fast link" {
					startup, header = 60*ms, 60*ms
				}
				if strings.HasPrefix(tt.name, "slow idle") {
					header = 600 * ms
					if tt.name == "slow idle timeout" {
						header = 1500 * ms
					}
				}
				recovered := strings.HasSuffix(tt.name, "after stall")
				if recovered {
					startup, header = 24*ms, 30*ms
				}
				p.keyboard.roundTrip.Store(int64(startup))
				filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
				mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
				filter(nil, mode)
				p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
				filter(nil, attrs)
				write(p.NextScroll())
				time.Sleep(header)
				if recovered {
					mode.Value = ansi.ModeSet
				}
				filter(nil, mode)
				filter(nil, mode) // progress inside the first synchronized update
				time.Sleep(240 * ms)
				filter(nil, mode) // both mode queries just before reset
				filter(nil, mode)
				mode.Value = ansi.ModeReset
				if tt.name != "missing boundary" {
					filter(nil, attrs)
				}
				filter(nil, mode)
				if recovered {
					if out.String() != ansi.RequestModeSynchronizedOutput {
						t.Fatal("missing the presentation check")
					}
					out.Reset()
					time.Sleep(125 * ms)
					filter(nil, mode)
				}
				time.Sleep(time.Second)
				switch tt.name {
				case "idle", "slow idle tap", "slow idle release", "slow idle held", "slow idle timeout":
					time.Sleep(scrollMaxWait)
				case "discovery in flight":
					p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
				case "selection tap", "selection late release", "selection stalled", "selection missing reply":
					// The selection redraw follows a confirmed scroll. It
					// doesn't move the cards or carry another scroll tag.
					p.scrollFrame(bytes.Repeat([]byte("x"), 8<<10), time.Now())
					time.Sleep(500 * ms)
				case "output in flight":
					p.scrollFrame(bytes.Repeat([]byte("x"), 16<<10), time.Now())
				case "multiplexer":
					filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4", "TMUX=tmux"})
				}

				got := runKittyQuit(t, filter, tt.events)
				want := stopMouse + ansi.KittyKeyboard(ansi.KittyReportEventTypes, 3)
				if tt.confirm {
					want += ansi.RequestPrimaryDeviceAttributes
				}
				if got != tt.want || out.String() != want {
					t.Fatalf("quit after %v writing %q, want %v and %q", got, out.String(), tt.want, want)
				}
			})
		})
	}
}

func TestQuitConsumesScrollReportsBeforeRestoringTerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		filter(nil, report)
		write(p.NextScroll())
		write(p.NextScroll())
		filter(nil, report) // start of the first frame
		msg := filter(nil, tea.Quit())
		if got := write(p.NextScroll()); strings.Contains(got, ansi.RequestModeSynchronizedOutput) || strings.Contains(got, scrollTag) {
			t.Fatalf("a shutdown frame generated a new query: %q", got)
		}
		msg = filter(nil, nextQuitCheck(t, msg))
		filter(nil, report)
		go func() { time.Sleep(50 * time.Millisecond); filter(nil, report) }()
		start := time.Now()
		if _, ok := filter(nil, nextQuitCheck(t, msg)).(tea.QuitMsg); !ok || time.Since(start) != 50*time.Millisecond {
			t.Fatal("did not finish as soon as the last reply arrived")
		}
	})
}

func TestQuitAllowsOnlyInFlightScrollBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		time.Sleep(time.Second)
		for _, test := range []struct {
			size   int
			primed bool
			want   time.Duration
		}{
			{0, true, time.Second},
			{40 << 10, true, 4500 * time.Millisecond},
			{40 << 10, false, time.Second},
			{1 << 20, true, 5 * time.Second},
		} {
			s := scrollOutput{
				primed:  test.primed,
				pending: []scrollReport{{number: 1, start: start, size: test.size}},
			}
			done, until := s.drain()
			if done == nil || time.Until(until) != test.want {
				t.Fatalf("size=%d, primed=%t, remaining=%v, want %v", test.size, test.primed, time.Until(until), test.want)
			}
			s.reply(tea.ModeReportMsg{}, time.Now())
			select {
			case <-done:
			default:
				t.Fatal("wait continued after the last receipt")
			}
		}
	})
}

func TestScrollActivationDoesNotQueueASecondLateReply(t *testing.T) {
	for _, quit := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			p, _, write := testScrollOutput(t)
			filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
			report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
			filter(nil, report)
			write(p.NextScroll())
			filter(nil, report) // header arrived, first screen still in transit
			p.scroll.pending[0].size = 32 << 10
			id := p.NextScroll()
			var view tea.View
			p.TagScroll(&view, id)
			cells := ansi.SetModeSynchronizedOutput + strings.Repeat("x", 32<<10) + ansi.ResetModeSynchronizedOutput
			frame := ansi.SetWindowTitle(view.WindowTitle) + cells
			got, tagged := p.scrollFrame([]byte(frame), time.Now())
			if tagged != id || string(got) != cells || len(p.scroll.pending) != 1 {
				t.Fatal("feedback blocked or second query queued behind a slow frame")
			}
			p.scrollWritten(id, time.Now(), time.Now())
			if quit {
				p.scroll.stop()
			}
			time.Sleep(4 * time.Second)
			msg := filter(nil, report)
			if quit {
				if msg != nil || p.ScrollDrained() != nil {
					t.Fatal("shutdown started a fresh query")
				}
				return
			}
			if msg != ScrollRefreshMsg(id) {
				t.Fatalf("missing fresh tag after deferred receipt: %T", msg)
			}
			if _, _, ok := p.ScrollAtPress(0); ok {
				t.Fatal("first reply confirmed the second layout")
			}
			next := p.NextScroll()
			if !strings.HasSuffix(write(next), ansi.RequestModeSynchronizedOutput) || p.ScrollDelay(next) < 4*time.Second {
				t.Fatal("fresh tag did not account for feedback bytes already on the wire")
			}
			filter(nil, report)
			if !p.ScrollDisplayed(next) {
				t.Fatal("fresh receipt failed to restore ordinary input")
			}
		})
	}
}

func TestScrollHeaderArrivesDuringQuit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, _ := testScrollOutput(t)
		start := time.Now()
		p.scroll.pending = []scrollReport{{kind: gridStart, start: start}, {number: 1, start: start, size: 40 << 10}}
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		events := []quitInput{{time.Second, report}, {5 * time.Second, report}}
		if elapsed := runKittyQuit(t, filter, events); elapsed != 5*time.Second {
			t.Fatalf("closed after %v instead of waiting for the final report", elapsed)
		}
	})
}

func TestQuitCanReceiveTheHeaderBehindThePreviousPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, _ := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		filter(nil, report)
		start := time.Now()
		plain := bytes.Repeat([]byte("p"), 22<<10)
		p.scrollFrame(plain, start)
		p.scrollFrame(plain, start)
		var view tea.View
		p.TagScroll(&view, p.NextScroll())
		frame := ansi.SetModeSynchronizedOutput + ansi.SetWindowTitle(view.WindowTitle) +
			strings.Repeat("n", 32<<10) + ansi.ResetModeSynchronizedOutput
		p.scrollFrame([]byte(frame), start)
		events := []quitInput{{5600 * time.Millisecond, report}, {9600 * time.Millisecond, report}}
		if elapsed := runKittyQuit(t, filter, events); elapsed != 9600*time.Millisecond {
			t.Fatalf("handed back the PTY at %v", elapsed)
		}
	})
}

func TestQuitBehindDiscoveryAndFirstScroll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, _ := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4"})
		mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		filter(nil, mode)
		start := time.Now()
		p.scrollFrame([]byte(strings.Repeat("a", 64<<10)+ansi.RequestPrimaryDeviceAttributes), start)
		p.scrollFrame(bytes.Repeat([]byte("b"), 32<<10), start)
		var view tea.View
		p.TagScroll(&view, p.NextScroll())
		grid := ansi.SetModeSynchronizedOutput + ansi.SetWindowTitle(view.WindowTitle) +
			strings.Repeat("n", 32<<10) + ansi.ResetModeSynchronizedOutput
		p.scrollFrame([]byte(grid), start)
		// The first DA1 belongs to startup. It shows progress without
		// confirming the start (or end) of the scroll.
		events := []quitInput{
			{4 * time.Second, uv.PrimaryDeviceAttributesEvent{62, 22}},
			{8 * time.Second, mode},
			{12 * time.Second, mode},
		}
		check := func(model tea.Model, msg tea.Msg) tea.Msg {
			next := filter(model, msg)
			if _, ok := msg.(uv.PrimaryDeviceAttributesEvent); ok && (p.scroll.primed || p.scroll.shown != 0) {
				t.Error("discovery advanced the visible grid")
			}
			return next
		}
		if elapsed := runKittyQuit(t, check, events); elapsed != 12*time.Second {
			t.Fatalf("returned at %v with %d replies missing", elapsed, len(p.scroll.pending))
		}
	})
}

func TestQuitDuringBufferedImageDiscovery(t *testing.T) {
	queries := strings.Repeat(ansi.RequestPrimaryDeviceAttributes, 2)
	wire := time.Duration(80<<10+len(queries)) * time.Second / scrollMinRate
	reply := uv.PrimaryDeviceAttributesEvent{62, 22}
	for _, tc := range []struct {
		name   string
		mux    bool
		events []quitInput
		want   time.Duration
	}{
		{"immediate", false, []quitInput{{12 * time.Millisecond, reply}, {20 * time.Millisecond, reply}}, 20 * time.Millisecond},
		{"separate", false, []quitInput{{5 * time.Second, reply}, {7 * time.Second, reply}}, 7 * time.Second},
		{"queued together", false, []quitInput{{9 * time.Second, reply}, {9100 * time.Millisecond, reply}}, 9100 * time.Millisecond},
		{"missing", false, nil, wire + scrollSlack},
		{"multiplexer", true, nil, quitQuiet},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, _, _ := testScrollOutput(t)
				filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
				env := tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4"}
				if tc.mux {
					env = append(env, "TMUX=tmux")
				}
				// The PTY can receive the first paint before Tea sends EnvMsg.
				start := time.Now()
				p.scroll.remote = remoteSession(env)
				p.scrollFrame(bytes.Repeat([]byte("x"), 30<<10), start)
				filter(nil, env)
				filter(nil, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
				for _, size := range []int{30, 20} {
					p.scrollFrame(bytes.Repeat([]byte("x"), size<<10), start)
				}
				// Both probes can be behind the entire opening screen.
				p.scrollFrame([]byte(queries), start)
				if got := runKittyQuit(t, filter, tc.events); got != tc.want {
					t.Fatalf("waited %v, want %v", got, tc.want)
				}
			})
		})
	}
}

func TestProgressAloneDoesNotDelayAnIsolatedFirstScroll(t *testing.T) {
	p, _, write := testScrollOutput(t)
	mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
	p.scroll.reply(mode, time.Now())
	large := bytes.Repeat([]byte("x"), 36<<10)
	for range 2 {
		if data, _ := p.scrollFrame(large, time.Now()); !bytes.Equal(data, large) {
			t.Fatal("queried the terminal outside the remote list")
		}
	}
	p.OpeningGrid(true)
	p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
	if data, _ := p.scrollFrame(large, time.Now()); !bytes.Equal(data, large) {
		t.Fatal("used progress requests before discovery completed")
	}
	p.scroll.attributes()
	if data, _ := p.scrollFrame(large, time.Now()); !bytes.HasPrefix(data, []byte(ansi.RequestPrimaryDeviceAttributes)) {
		t.Fatal("no progress request before a third screen")
	}
	if wait := p.ScrollDelay(0); wait != 0 {
		t.Fatalf("a single new step waited %v for an unrelated reply", wait)
	}
	// Lose just the progress report, then answer both scroll queries.
	// The visible layout must still be usable on the very next click.
	id := p.NextScroll()
	write(id)
	p.scroll.reply(mode, time.Now())
	p.scroll.reply(mode, time.Now())
	if !p.ScrollDisplayed(id) || p.ScrollDelay(id) != 0 {
		t.Fatal("missing progress shifted later replies")
	}
}

func TestProgressDoesNotTakeDiscoveryReplies(t *testing.T) {
	p, _, _ := testScrollOutput(t)
	p.OpeningGrid(true)
	p.scroll.reply(tea.ModeReportMsg{Value: ansi.ModeReset}, time.Now())
	query := []byte(ansi.RequestPrimaryDeviceAttributes)
	p.scrollFrame(query, time.Now())
	p.scroll.attributes()
	// A slow image query can straddle a second upload of the icons.
	// Put another unrelated DA1 in the same write, after the marker.
	large := bytes.Repeat([]byte("i"), 37<<10)
	p.scrollFrame(large, time.Now())
	p.scrollFrame(query, time.Now())
	data := append(large, query...)
	sent, _ := p.scrollFrame(data, time.Now())
	if !bytes.Equal(sent, append(bytes.Clone(query), data...)) {
		t.Fatal("lost the progress request between the two uploads")
	}
	for i, want := range []bool{false, true, false} {
		if p.scroll.attributes() != want {
			t.Fatalf("wrong recipient for DA1 reply %d", i+1)
		}
	}
	if p.ScrollDrained() != nil {
		t.Fatal("progress request still pending")
	}
}

func TestQuitDuringOversizedOpeningGrid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := sshScrollTest(t, "xterm-kitty")
		p.OpeningGrid(true)
		start := time.Now()
		p.scrollFrame(bytes.Repeat([]byte("o"), 35<<10), start)
		// At 8 KiB/s the first icon upload alone took 6.3 seconds.
		// A query before the following hover would outlive the reader.
		head := ansi.SetModeSynchronizedOutput + strings.Repeat("中", 8500)
		tail := "\x1b[0m" + strings.Repeat("n", 25<<10) + ansi.ResetModeSynchronizedOutput
		frame, _ := p.scrollFrame([]byte(head+tail), start)
		hover := bytes.Repeat([]byte("h"), 5<<10)
		next, _ := p.scrollFrame(hover, start)
		const query = ansi.RequestPrimaryDeviceAttributes
		if string(frame) != query+head+query+tail || !bytes.Equal(next, hover) {
			t.Fatal("expected the second marker on the CSI boundary within the large grid, before the next paint")
		}
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		attrs := uv.PrimaryDeviceAttributesEvent{62, 22}
		events := []quitInput{{400 * time.Millisecond, attrs}, {3600 * time.Millisecond, attrs}}
		if elapsed := runKittyQuit(t, filter, events); elapsed != 3600*time.Millisecond {
			t.Fatalf("returned in %v instead of after the progress reply", elapsed)
		}
	})
}

func TestOpeningProgressLeavesRoomForHover(t *testing.T) {
	p, _ := sshScrollTest(t, "xterm-kitty")
	p.OpeningGrid(true)
	start := time.Now()
	p.scrollFrame(bytes.Repeat([]byte("o"), 35<<10), start)
	// A 65 KiB upload and its 5 KiB hover update fit in two parts.
	// Marking the first possible boundary at 23 KiB would force a
	// third request after another 42 KiB, too late on a slow link.
	head := strings.Repeat("i", 23<<10) + "\x1b[0m" + strings.Repeat("n", 10<<10)
	tail := "\x1b[1;1H" + strings.Repeat("n", 32<<10)
	frame, _ := p.scrollFrame([]byte(head+tail), start)
	hover := bytes.Repeat([]byte("h"), 5<<10)
	next, _ := p.scrollFrame(hover, start)
	const query = ansi.RequestPrimaryDeviceAttributes
	if string(frame) != query+head+query+tail || !bytes.Equal(next, hover) {
		t.Fatal("expected balanced progress within the upload and no trailing request")
	}
}

func TestOpeningProgressInsideGridRespectsDiscovery(t *testing.T) {
	p, _ := sshScrollTest(t, "xterm-kitty")
	p.OpeningGrid(true)
	const query = ansi.RequestPrimaryDeviceAttributes
	head := query + strings.Repeat("a", 24<<10)
	tail := "\x1b[1;1H" + strings.Repeat("b", 26<<10) + query
	original := []byte(head + tail)
	frame, _ := p.scrollFrame(original, time.Now())
	if string(frame) != head+query+tail || string(original) != head+tail {
		t.Fatal("progress marker damaged the rendered frame")
	}
	for i, progress := range []bool{false, true, false} {
		if p.scroll.attributes() != progress {
			t.Fatalf("misdirected reply %d within a large frame", i+1)
		}
	}
	if p.ScrollDrained() != nil {
		t.Fatal("still waiting after the last discovery reply")
	}
}

func TestRemoteGridOpensBehindSeveralBufferedScreens(t *testing.T) {
	for _, replies := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			p, _, write := testScrollOutput(t)
			filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
			report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
			filter(nil, report)
			attrs := uv.PrimaryDeviceAttributesEvent{62, 22}
			p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
			filter(nil, attrs)
			start := time.Now()
			// The page shortcut, expansion and navigation overtake
			// the icons and the two grids that precede the first scroll.
			p.recordRead([]byte("j"))
			p.scrollFrame(bytes.Repeat([]byte("i"), 36<<10), start)
			p.OpeningGrid(true)
			for _, size := range []int{19, 40} {
				data := bytes.Repeat([]byte("n"), size<<10)
				sent, _ := p.scrollFrame(data, start)
				if !bytes.Equal(sent, append([]byte(ansi.RequestPrimaryDeviceAttributes), data...)) {
					t.Fatal("missing progress request before the next large write")
				}
			}
			filter(nil, tea.KeyPressMsg{Code: 'j', Text: "j"})
			if p.ScrollDelay(0) <= 0 {
				t.Fatal("started another paint before the queued screens")
			}
			// A focus change followed by a full grid can overtake the
			// timers. Both receipts are behind the same opening screens.
			if strings.Count(write(p.NextScroll()), ansi.RequestModeSynchronizedOutput) != 2 {
				t.Fatal("progress was confused with the first scroll header")
			}
			var view tea.View
			p.TagScroll(&view, p.NextScroll())
			frame := ansi.SetModeSynchronizedOutput + ansi.SetWindowTitle(view.WindowTitle) +
				strings.Repeat("n", 36<<10) + ansi.ResetModeSynchronizedOutput
			data, _ := p.scrollFrame([]byte(frame), start)
			if bytes.Count(data, []byte(ansi.RequestModeSynchronizedOutput)) != 1 {
				t.Fatal("missing completion query for the large grid")
			}
			var events []quitInput
			want := scrollMaxWait
			if replies {
				want = 16850 * time.Millisecond
				for _, ms := range []int{4600, 7000} {
					events = append(events, quitInput{time.Duration(ms) * time.Millisecond, attrs})
				}
				for _, ms := range []int{12000, 12350, 16850} {
					events = append(events, quitInput{time.Duration(ms) * time.Millisecond, report})
				}
			}
			if elapsed := runKittyQuit(t, filter, events); elapsed != want {
				t.Fatalf("replies %v: quit at %v, want %v", replies, elapsed, want)
			}
		})
	}
}

func TestRemoteEarlyQuitLeavesFinalReplyForBubbleTea(t *testing.T) {
	for _, name := range []string{"discovery", "keyboard only", "mode only", "keyboard before discovery", "no response"} {
		t.Run(name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			p := &OutputPace{input: r}
			out := frameOutput{File: new(frameRecorder), pace: p}
			write := func(s string) {
				t.Helper()
				if n, err := out.Write([]byte(s)); err != nil || n != len(s) {
					t.Fatalf("write = %d/%d, %v", n, len(s), err)
				}
			}
			p.scroll.environment(tea.EnvMsg{"SSH_TTY=/dev/pts/1", "TERM=xterm-kitty"})
			replies := 1
			switch name {
			case "discovery":
				write(ansi.RequestPrimaryDeviceAttributes)
				p.scroll.attributes()
			case "keyboard only", "keyboard before discovery":
				if name == "keyboard before discovery" {
					write(strings.Repeat(ansi.RequestPrimaryDeviceAttributes, 2))
					replies += 2
				}
				write(ansi.RequestKittyKeyboard)
				p.keyboard.reply()
			case "mode only":
				write(ansi.RequestModeSynchronizedOutput)
				p.syncMode.reply()
			}
			p.scroll.stop()
			// The forced final renderer flush may itself be the large write.
			write(strings.Repeat("n", 32<<10))
			write(ansi.ResetModeAltScreenSaveCursor)
			const release, reply = "\x1b[113;1:3u", "\x1b[?62;22c"
			if _, err = w.WriteString(release); err != nil {
				t.Fatal(err)
			}
			write(ansi.RequestPrimaryDeviceAttributes)
			if !p.inputWaiting() {
				t.Fatal("consumed Bubble Tea's input while writing")
			}
			if name == "no response" {
				if p.scroll.final.Load() != nil {
					t.Fatal("extended final read on an unresponsive terminal")
				}
				return
			}
			want := strings.Repeat(reply, replies)
			timer := time.AfterFunc(20*time.Millisecond, func() { _, _ = w.WriteString(want) })
			defer timer.Stop()
			in := inputReader{File: r, pace: p}
			buf := make([]byte, 128)
			n, err := in.Read(buf)
			if err != nil || string(buf[:n]) != release+want {
				t.Fatalf("last read = %q, %v", buf[:n], err)
			}
		})
	}
}

func TestFinalReadIncludesDiscoveryAndTaggedFlush(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	p := &OutputPace{input: r}
	out := frameOutput{File: new(frameRecorder), pace: p}
	write := func(s string) {
		t.Helper()
		if n, err := out.Write([]byte(s)); err != nil || n != len(s) {
			t.Fatalf("write = %d, %v", n, err)
		}
	}
	p.scroll.environment(tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/1"})
	write(ansi.RequestPrimaryDeviceAttributes)
	p.scroll.attributes()
	write(ansi.RequestPrimaryDeviceAttributes)
	first := time.Now()
	write(strings.Repeat("n", 32<<10))
	// Small changes to the header and icons precede restoration too.
	for range 4 {
		write(strings.Repeat("h", 2<<10))
	}
	p.scroll.stop()
	// The renderer had already prepared a titled scroll when quit
	// stopped new queries. Its bytes still precede the final DA1.
	write(ansi.SetWindowTitle(scrollTag+"1") + strings.Repeat("n", 40<<10))
	write(ansi.ResetModeAltScreenSaveCursor)
	const reply = "\x1b[?62;22c"
	if _, err := w.WriteString(reply + reply[:4]); err != nil {
		t.Fatal(err)
	}
	write(ansi.RequestPrimaryDeviceAttributes)
	// At 8 KiB/s both writes are still ahead of the last query.
	if final := p.scroll.final.Load(); final == nil || final.until.Sub(first) < 10*time.Second {
		t.Fatalf("final read does not cover both paints: %v", final)
	}
	timer := time.AfterFunc(20*time.Millisecond, func() { _, _ = w.WriteString(reply[4:]) })
	defer timer.Stop()
	buf := make([]byte, 128)
	n, err := (inputReader{File: r, pace: p}).Read(buf)
	if err != nil || string(buf[:n]) != reply+reply {
		t.Fatalf("last read = %q, %v", buf[:n], err)
	}
}

func TestQuitReleaseBehindOpeningProgress(t *testing.T) {
	// The opening DA1 goes *before* the large grid. At 8 KiB/s the
	// terminal can still send releases for several seconds after it.
	const ms = time.Millisecond
	for _, tc := range []struct {
		name          string
		release, want time.Duration
	}{
		{"early release", 45 * ms, 1350*ms + quitQuiet},
		{"pressed through progress", 2100 * ms, 2100*ms + quitQuiet},
		{"never released", 0, 1350*ms + scrollSlack + 4*time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, _ := sshScrollTest(t, "xterm-kitty")
				var out bytes.Buffer
				filter := drainOnQuit(&out, p, ImageSizeFilter())
				filter(nil, tea.KeyboardEnhancementsMsg{Flags: ansi.KittyReportEventTypes})
				start := time.Now()
				p.scrollFrame(bytes.Repeat([]byte("o"), 16<<10), start)
				p.OpeningGrid(true)
				p.scrollFrame(bytes.Repeat([]byte("g"), 32<<10), start)
				events := []quitInput{{1350 * ms, uv.PrimaryDeviceAttributesEvent{62, 22}}}
				if tc.release > 0 {
					events = append(events, quitInput{tc.release, tea.KeyReleaseMsg{Code: 'q'}})
				}
				if elapsed := runKittyQuit(t, filter, events); elapsed != tc.want {
					t.Fatalf("returned in %v, want %v", elapsed, tc.want)
				}
				if out.String() != stopMouse+ansi.KittyKeyboard(ansi.KittyReportEventTypes, 3) {
					t.Fatal("queued another reply behind the opening screen")
				}
			})
		})
	}
}

func TestSlowOpeningCoalescesScrollUntilProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := sshScrollTest(t, "xterm-kitty")
		p.OpeningGrid(true)
		start := time.Now()
		// The SSH writer accepted a large upload, but its first
		// packet can take two seconds to reach the slow hop.
		head := strings.Repeat("i", 28<<10)
		tail := "\x1b[0m" + strings.Repeat("n", 5<<10) + "\x1b[0m" + strings.Repeat("n", 32<<10)
		b, _ := p.scrollFrame([]byte(head+tail), start)
		const query = ansi.RequestPrimaryDeviceAttributes
		if string(b) != head+query+tail {
			t.Error("no progress before the first transfer window expired")
		}
		time.Sleep(time.Second)
		if p.ScrollDelay(0) <= 0 {
			t.Error("queued another full grid behind the stalled opening paint")
		}
		drained := p.ScrollDrained()
		if !p.scroll.attributes() || p.ScrollDelay(0) != 0 {
			t.Fatal("scroll did not resume with the receipt")
		}
		select {
		case <-drained:
		default:
			t.Fatal("did not wake the pending wheel timer")
		}
	})
}

func TestFinalReadIncludesPaintsAfterLastScrollReport(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	p := &OutputPace{input: r}
	out := frameOutput{File: new(frameRecorder), pace: p}
	s := &p.scroll
	s.environment(tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/1"})
	mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
	s.reply(mode, time.Now())
	p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
	// Startup capabilities can interrupt a wheel batch. Only the
	// first of three rapid paints fits within the reply window.
	for i := range 3 {
		var v tea.View
		p.TagScroll(&v, p.NextScroll())
		frame := ansi.SetModeSynchronizedOutput + ansi.SetWindowTitle(v.WindowTitle) +
			strings.Repeat("n", 26<<10) + ansi.ResetModeSynchronizedOutput
		buf, _ := p.scrollFrame([]byte(frame), time.Now())
		if bytes.Contains(buf, []byte(ansi.RequestModeSynchronizedOutput)) != (i == 0) {
			t.Fatalf("unexpected query count at paint %d", i)
		}
	}
	s.attributes()
	s.reply(tea.ModeReportMsg{Mode: mode.Mode, Value: ansi.ModeSet}, time.Now())
	s.stop()
	at := time.Now()
	s.reply(mode, at)
	if p.ScrollDrained() != nil {
		t.Fatal("waited for a scroll report that was never requested")
	}
	// Bubble Tea can still send a final DA1 after restoration.
	if _, err := w.WriteString("\x1b[113;1:3u"); err != nil {
		t.Fatal(err)
	}
	for _, seq := range []string{ansi.ResetModeAltScreenSaveCursor, ansi.RequestPrimaryDeviceAttributes} {
		if _, err := out.Write([]byte(seq)); err != nil {
			t.Fatal(err)
		}
	}
	if final := s.final.Load(); final == nil || final.until.Sub(at) < 6500*time.Millisecond {
		t.Fatalf("final read excluded the two unmarked paints: %v", final)
	}
}

func TestFirstWheelWhileSecondOpeningSectionIsInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := sshScrollTest(t, "xterm-kitty")
		p.OpeningGrid(true)
		start := time.Now()
		p.scrollFrame(bytes.Repeat([]byte("o"), 35<<10), start)
		frame := strings.Repeat("i", 28<<10) + "\x1b[0m" + strings.Repeat("n", 37<<10)
		p.scrollFrame([]byte(frame), start)
		if !p.scroll.attributes() {
			t.Fatal("missing first opening boundary")
		}
		// The first reply came from the beginning of the upload.
		// Another full grid here would cost six seconds on a slow link.
		time.Sleep(280 * time.Millisecond)
		if p.ScrollDelay(0) == 0 || !p.scroll.attributes() || p.ScrollDelay(0) != 0 {
			t.Fatal("did not pace the first step by the in-frame progress reply")
		}
	})
}

func TestQuitWithFirstProgressBehindDiscoveryBacklog(t *testing.T) {
	for _, reply := range []time.Duration{50 * time.Millisecond, 6700 * time.Millisecond, 0} {
		synctest.Test(t, func(t *testing.T) {
			p, _, _ := testScrollOutput(t)
			filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
			filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4"})
			filter(nil, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
			p.OpeningGrid(true)
			start := time.Now()
			p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), start)
			// Until the discovery reply arrives, the two directions of
			// a wheel gesture can push the first marker beyond six seconds.
			p.scrollFrame(bytes.Repeat([]byte("a"), 28<<10), start)
			p.scrollFrame(bytes.Repeat([]byte("b"), 28<<10), start)
			time.Sleep(400 * time.Millisecond)
			attrs := uv.PrimaryDeviceAttributesEvent{62, 22}
			filter(nil, attrs)
			sent, _ := p.scrollFrame(bytes.Repeat([]byte("i"), 37<<10), time.Now())
			if !bytes.HasPrefix(sent, []byte(ansi.RequestPrimaryDeviceAttributes)) {
				t.Fatal("missing progress request")
			}
			time.Sleep(300 * time.Millisecond)
			var events []quitInput
			want := reply
			if reply != 0 {
				events = []quitInput{{reply, attrs}}
			} else {
				want = 6800 * time.Millisecond
			}
			if elapsed := runKittyQuit(t, filter, events); elapsed < want || elapsed > want+time.Millisecond {
				t.Fatalf("reply after %v: quit at %v, want %v", reply, elapsed, want)
			}
		})
	}
}
