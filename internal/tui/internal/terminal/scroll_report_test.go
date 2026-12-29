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

func sshScrollTest(t *testing.T, term string) (*OutputPace, func(uint64) string) {
	t.Helper()
	p, _, write := testScrollOutput(t)
	p.scroll.environment(tea.EnvMsg{"TERM=" + term, "SSH_TTY=/dev/pts/4"})
	p.scroll.reply(tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}, time.Now())
	p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
	p.scroll.attributes()
	return p, write
}

func TestDeferredScrollCannotHideAnIntermediateGrid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, write := sshScrollTest(t, "xterm")
		// Scroll down and back. The initial and final layouts agree,
		// but the same coordinates select a different node in between.
		for range 2 {
			id := p.NextScroll()
			var v tea.View
			p.TagScroll(&v, id)
			cells := strings.Repeat("\x1b[34mABCDE", 3200)
			raw := ansi.SetModeSynchronizedOutput + ansi.SetWindowTitle(v.WindowTitle) + cells + ansi.ResetModeSynchronizedOutput
			_, got := p.scrollFrame([]byte(raw), time.Now())
			p.scrollWritten(got, time.Now(), time.Now())
		}
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeSet}
		p.scroll.reply(report, time.Now()) // first header
		p.scroll.reply(report, time.Now()) // midway through the first grid
		p.scroll.reply(report, time.Now()) // both mode queries just before reset
		p.scroll.reply(report, time.Now())
		p.scroll.attributes()
		if p.scroll.deferred == 0 || len(p.scroll.pending) != 1 || !p.scroll.pending[0].marked {
			t.Fatal("expected the first grid boundary and a deferred second query")
		}
		// The first reset has displayed the intermediate grid, but
		// its closing report hasn't reached the application yet.
		p.recordRead([]byte("\x1b[<0;32;16M"))
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		if shown, other, ok := p.ScrollAtPress(0); ok {
			t.Fatalf("accepted layouts %d and %d while grid 1 could be visible", shown, other)
		}

		report.Value = ansi.ModeReset
		p.scroll.reply(report, time.Now())
		if msg := p.refresh(new(bytes.Buffer)); msg != ScrollRefreshMsg(2) {
			t.Fatalf("expected a fresh tag, got %v", msg)
		}
		next := p.NextScroll()
		write(next)
		p.scroll.attributes()
		p.scroll.reply(report, time.Now())
		if !p.ScrollDisplayed(next) {
			t.Fatal("fresh receipt did not restore the final grid")
		}
	})
}

func TestScrollBoundaryAndClickShareAnAlreadyPendingRead(t *testing.T) {
	for _, discovery := range []bool{true, false} {
		p, _, write := testScrollOutput(t)
		p.scroll.environment(tea.EnvMsg{"TERM=xterm", "SSH_TTY=/dev/pts/4"})
		p.scroll.reply(tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}, time.Now())
		if discovery {
			p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
			p.scroll.attributes()
		}
		// A motion made the terminal readable before the write. The
		// reader resumes after reset and drains the motion, replies and
		// a press against the new grid together.
		p.started.Store(1)
		id := p.NextScroll()
		body, _, _ := strings.Cut(write(id), ansi.ResetModeSynchronizedOutput)
		modes := strings.Count(body, ansi.RequestModeSynchronizedOutput)
		if discovery {
			modes-- // Lose the last pre-reset mode reply and the adjacent DA1.
		}
		if modes < 1 {
			t.Fatalf("missing header in %q", body)
		}
		p.recordRead([]byte("\x1b[<35;16;22M" + strings.Repeat("\x1b[?2026;1$y", modes) + "\x1b[<0;32;16M"))
		for range modes {
			p.scroll.reply(tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeSet}, time.Now())
		}
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		if shown, other, ok := p.ScrollAtPress(0); ok && shown != id && other != id {
			t.Errorf("discovery=%t: accepted layouts %d and %d after the terminal displayed %d", discovery, shown, other, id)
		}
	}
}

func TestSSHClickWithMissingHeaderAndPendingRead(t *testing.T) {
	for _, completed := range []bool{true, false} {
		p, _, write := testScrollOutput(t)
		p.scroll.environment(tea.EnvMsg{"TERM=xterm", "SSH_TTY=/dev/pts/4"})
		p.scroll.reply(tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}, time.Now())
		// Without DA1 the only marker before reset is the header.
		// Drop it. Only the motion may have arrived before the write.
		batch := []byte("\x1b[<35;16;22M\x1b[<0;32;16M")
		p.started.Store(1)
		if completed {
			p.recordRead(batch)
		}
		write(p.NextScroll())
		if !completed {
			p.recordRead(batch)
		}
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		shown, other, ok := p.ScrollAtPress(0)
		if old := ok && shown == 0 && other == 0; old != completed {
			t.Fatalf("completed before write=%t: got %d/%d, valid=%t", completed, shown, other, ok)
		}
	}
}

func TestProgressiveSSHClickAfterLosingAllStartReplies(t *testing.T) {
	for _, protocol := range []string{"mode", "attributes", "both"} {
		t.Run(protocol, func(t *testing.T) {
			p, _, write := testScrollOutput(t)
			p.scroll.environment(tea.EnvMsg{"TERM=xterm", "SSH_TTY=/dev/pts/4"})
			mode := func() { p.scroll.reply(tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput}, time.Now()) }
			if protocol != "attributes" {
				mode()
			}
			if protocol != "mode" {
				p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
				p.scroll.attributes()
			}
			reply := mode
			if protocol == "attributes" {
				reply = func() { p.scroll.attributes() }
			}
			first := p.NextScroll()
			write(first)
			reply()
			if protocol == "both" {
				p.scroll.attributes()
			}
			reply()
			if !p.ScrollDisplayed(first) {
				t.Fatal("missing first grid")
			}
			next := p.NextScroll()
			write(next)
			// The second update has replaced the row under the pointer.
			// Its header replies were lost and the end is still in flight.
			p.recordRead([]byte("\x1b[<0;32;16M"))
			p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
			if a, b, ok := p.ScrollAtPress(0); !ok || a != first || b != next {
				t.Fatalf("expected both possible grids, got %d/%d, valid=%t", a, b, ok)
			}
		})
	}
}

func TestLostAdjacentScrollReplies(t *testing.T) {
	// H is a mode report inside a synchronized update, A the DA1
	// boundary, M the mode report immediately after the reset.
	const sequence = "HHHHAMHHHAMHHHAM"
	for _, reportSet := range []bool{true, false} {
		for skip := 0; skip <= 2; skip++ {
			for start := 0; start <= len(sequence)-skip; start++ {
				if skip == 0 && start != 0 {
					break
				}
				synctest.Test(t, func(t *testing.T) {
					p, write := sshScrollTest(t, "xterm")
					const query = ansi.RequestModeSynchronizedOutput
					for i := range 3 {
						frame := write(p.NextScroll())
						body, tail, found := strings.Cut(frame, ansi.RequestPrimaryDeviceAttributes)
						if !found || !strings.HasPrefix(body, ansi.SetModeSynchronizedOutput) ||
							tail != ansi.ResetModeSynchronizedOutput+query || strings.Count(body, query) != max(3, 4-i) {
							t.Fatalf("unexpected frame %d: %q", i, frame)
						}
					}
					var visible uint64
					check := func(i int) {
						t.Helper()
						p.recordRead([]byte("\x1b[<0;32;16M"))
						p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
						a, b, ok := p.ScrollAtPress(0)
						if ok && a == b && a != visible {
							t.Fatalf("lost %q at %d, press after %d saw %d, want %d or a retry", sequence[start:start+skip], start, i, a, visible)
						}
					}
					for i, r := range sequence {
						time.Sleep(20 * time.Millisecond)
						if r == 'M' {
							visible++
							// The press can follow reset but precede the
							// closing mode reply, even after two lost replies.
							check(i)
						}
						if i >= start && i < start+skip {
							continue
						}
						report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
						switch r {
						case 'A':
							p.scroll.attributes()
						case 'H':
							if reportSet {
								report.Value = ansi.ModeSet
							}
							p.scroll.reply(report, time.Now())
						case 'M':
							p.scroll.reply(report, time.Now())
						}
						check(i)
					}
					time.Sleep(time.Second)
					check(len(sequence))
					if start+skip <= len(sequence)-3 && !p.ScrollDisplayed(3) {
						t.Fatalf("did not recover at the next complete update after losing %q at %d", sequence[start:start+skip], start)
					}
				})
			}
		}
	}
}

func TestSlowOpeningScrollProgressAndLostBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := sshScrollTest(t, "xterm")
		frame := func() uint64 {
			id := p.NextScroll()
			var view tea.View
			p.TagScroll(&view, id)
			cells := strings.Repeat("\x1b[31m节点", 3200)
			data := ansi.SetModeSynchronizedOutput + ansi.SetWindowTitle(view.WindowTitle) + cells + ansi.ResetModeSynchronizedOutput
			sent, got := p.scrollFrame([]byte(data), time.Now())
			content := strings.ReplaceAll(string(sent), ansi.RequestModeSynchronizedOutput, "")
			if got != id || content != ansi.SetModeSynchronizedOutput+cells+ansi.RequestPrimaryDeviceAttributes+ansi.ResetModeSynchronizedOutput {
				t.Fatal("a late report prevented a fresh confirmation or changed the cells")
			}
			return id
		}
		mode := func(set bool) {
			v := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
			if set {
				v.Value = ansi.ModeSet
			}
			p.scroll.reply(v, time.Now())
		}
		press := func() (uint64, uint64, bool) {
			p.recordRead([]byte("\x1b[<0;32;16M"))
			p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
			return p.ScrollAtPress(0)
		}
		frame()
		time.Sleep(170 * time.Millisecond)
		mode(true)
		time.Sleep(510 * time.Millisecond)
		mode(true)
		time.Sleep(410 * time.Millisecond)
		if a, b, ok := press(); !ok || a != 0 || b != 0 {
			t.Fatal("a large first update is still arriving")
		}
		time.Sleep(time.Second)
		if a, b, ok := press(); ok && a == b {
			t.Fatal("a silent terminal authorized the old grid")
		}
		wake := p.ScrollDrained()
		p.scroll.attributes() // The old grid arrived but its closing mode reply is lost.
		select {
		case <-wake:
		default:
			t.Fatal("did not recheck the transfer after DA1")
		}
		time.Sleep(50 * time.Millisecond)
		if p.ScrollDelay(p.scroll.sent) > 0 {
			t.Fatal("the next grid is still blocked on the missing reply")
		}
		next := frame()
		mode(true)
		p.scroll.attributes()
		mode(false)
		if a, b, ok := press(); !ok || a != next || b != next {
			t.Fatal("the next full update could not restore normal clicks")
		}
	})
}

func TestRemoteKittyDelayedPresentation(t *testing.T) {
	for _, name := range []string{"slow", "responsive", "fast link", "fast after burst", "more input", "queued key", "queued click", "quit", "late quit reply"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, write := sshScrollTest(t, "xterm-kitty")
				var out bytes.Buffer
				filter := drainOnQuit(&out, p, ImageSizeFilter())
				mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeSet}
				if name == "fast after burst" {
					// A busy client can deliver multiple wheel reports in a
					// single read, then answer the last query before repaint.
					p.recordRead([]byte("\x1b[<65;32;16M\x1b[<65;32;16M"))
					for range 2 {
						filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
					}
					time.Sleep(350 * time.Millisecond)
				}
				id := p.NextScroll()
				write(id)
				delay := 150 * time.Millisecond
				if name == "fast link" || name == "fast after burst" {
					delay = 10 * time.Millisecond
				}
				time.Sleep(delay)
				filter(nil, mode)
				filter(nil, mode)
				time.Sleep(delay)
				if name == "more input" {
					p.recordRead([]byte("\x1b[<65;32;16M"))
					filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
				}
				filter(nil, uv.PrimaryDeviceAttributesEvent{62, 22})
				mode.Value = ansi.ModeReset
				switch name {
				case "queued key":
					p.recordRead([]byte("\x1b[?2026;2$y\x1b[113;5u"))
				case "queued click":
					p.recordRead([]byte("\x1b[?2026;2$y\x1b[<0;32;16M"))
				}
				filter(nil, mode)
				if name == "fast link" || name == "more input" || name == "queued key" {
					if out.Len() != 0 {
						t.Fatal("unnecessary check during ordinary scrolling")
					}
					return
				}
				if out.String() != ansi.RequestModeSynchronizedOutput || p.ScrollDelay(id) != 0 {
					t.Fatal("a presentation check must leave scrolling available")
				}
				if name == "queued click" {
					p.TrackInput(filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft}))
					if a, b, ok := p.ScrollAtPress(0); ok && a == b {
						t.Fatal("queued press bypassed the presentation check")
					}
					return
				}
				if name == "quit" || name == "late quit reply" {
					lag := 75 * time.Millisecond
					if name == "late quit reply" {
						lag = 2300 * time.Millisecond
					}
					msg := filter(nil, tea.Quit())
					msg = filter(nil, nextQuitCheck(t, msg))
					go func() { time.Sleep(lag); filter(nil, mode) }()
					start := time.Now()
					if _, ok := filter(nil, nextQuitCheck(t, msg)).(tea.QuitMsg); !ok || time.Since(start) != lag {
						t.Fatal("did not finish with the pending reply")
					}
					return
				}
				press := func(fresh bool) {
					t.Helper()
					p.recordRead([]byte("\x1b[<0;32;16M"))
					p.TrackInput(filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft}))
					a, b, ok := p.ScrollAtPress(0)
					if current := ok && a == id && b == id; current != fresh {
						t.Fatalf("got %d/%d valid=%v, want fresh=%v", a, b, ok, fresh)
					}
				}
				if name == "responsive" {
					time.Sleep(115 * time.Millisecond)
					filter(nil, mode)
					time.Sleep(140 * time.Millisecond)
				} else {
					time.Sleep(480 * time.Millisecond)
					press(false)
					time.Sleep(55 * time.Millisecond)
					filter(nil, mode)
					press(false)
					time.Sleep(60 * time.Millisecond)
				}
				press(true)
				if out.String() != ansi.RequestModeSynchronizedOutput {
					t.Fatal("a check triggered another check")
				}
			})
		})
	}
}

func TestRemoteKittySingleWheel(t *testing.T) {
	const (
		ms    = time.Millisecond
		wheel = "\x1b[<65;32;16M"
		down  = "\x1b[<0;32;16M"
		click = down + "\x1b[<0;32;16m"
	)
	for _, tt := range []struct {
		name                 string
		prepare, check, wait time.Duration
		input                string
		fresh                bool
	}{
		{"fast wire, pressed on old pixels", 0, 0, 160 * ms, down, false},
		{"fast wire, stalled", 0, 0, 320 * ms, down, false},
		{"fast wire, stable", 0, 5 * ms, 70 * ms, down, true},
		{"fast wire, paired", 0, 5 * ms, 110 * ms, click, true},
		{"slow layout, check outstanding", 260 * ms, 0, 280 * ms, down, false},
		{"stalled beyond burst window", 260 * ms, 0, 1520 * ms, down, false},
		{"stalled beyond timeout", 260 * ms, 0, 2360 * ms, click, false},
		{"long stall ending with a press", 260 * ms, 1550 * ms, 0, down, false},
		{"long stall ending with a tap", 260 * ms, 1550 * ms, 20 * ms, click, false},
		{"recovered after a long stall", 260 * ms, 1550 * ms, 145 * ms, down, true},
		{"press delivered with check", 260 * ms, 135 * ms, 0, down, false},
		{"responsive after check", 260 * ms, 135 * ms, 65 * ms, down, true},
		{"paired too soon", 260 * ms, 135 * ms, 65 * ms, click, false},
		{"paired after check", 260 * ms, 135 * ms, 110 * ms, click, true},
		{"double after check", 260 * ms, 135 * ms, 210 * ms, click + click, false},
		{"mixed after check", 260 * ms, 135 * ms, 210 * ms, wheel + click, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, write := sshScrollTest(t, "xterm-kitty")
				var out bytes.Buffer
				filter := drainOnQuit(&out, p, ImageSizeFilter())
				p.recordRead([]byte(wheel))
				filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
				time.Sleep(tt.prepare)
				id := p.NextScroll()
				write(id)
				mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeSet}
				time.Sleep(15 * ms)
				filter(nil, mode)
				filter(nil, mode)
				filter(nil, uv.PrimaryDeviceAttributesEvent{62, 22})
				mode.Value = ansi.ModeReset
				filter(nil, mode)
				if out.String() != ansi.RequestModeSynchronizedOutput || p.ScrollDelay(id) != 0 {
					t.Fatalf("unexpected query or blocked wheel after %v: %q", tt.prepare, out.String())
				}
				if tt.check != 0 {
					time.Sleep(tt.check)
					filter(nil, mode)
				}
				time.Sleep(tt.wait)
				p.recordRead([]byte(tt.input))
				if strings.HasPrefix(tt.input, wheel) {
					filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
				}
				if p.ScrollDisplayed(id) && !tt.fresh {
					t.Fatal("discarded the old pixels before dispatch")
				}
				p.TrackInput(filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft}))
				a, b, ok := p.ScrollAtPress(0)
				if fresh := ok && a == id && b == id; fresh != tt.fresh {
					t.Fatalf("layouts %d/%d valid=%v, want fresh=%v", a, b, ok, tt.fresh)
				}
				if tt.fresh && tt.input == click {
					filter(nil, tea.MouseReleaseMsg{Button: tea.MouseLeft})
					// The old check is now well past its guard, but the
					// next wheel step hasn't had its own check.
					p.recordRead([]byte(wheel))
					filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
					next := p.NextScroll()
					write(next)
					time.Sleep(15 * ms)
					filter(nil, uv.PrimaryDeviceAttributesEvent{62, 22})
					filter(nil, mode)
					if out.String() != ansi.RequestModeSynchronizedOutput || p.ScrollDelay(next) != 0 {
						t.Fatal("redundant query or blocked scrolling on a fast link")
					}
					time.Sleep(260 * ms)
					p.recordRead([]byte(click))
					p.TrackInput(filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft}))
					if a, b, ok := p.ScrollAtPress(0); ok && a == next && b == next {
						t.Fatal("a check of the previous frame authorized a later click")
					}
				}
			})
		})
	}
}

func TestKittyPresentationWithoutImageProbes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		var out bytes.Buffer
		filter := drainOnQuit(&out, p, ImageSizeFilter())
		filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4", "NO_COLOR=1"})
		mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		filter(nil, mode)
		p.recordRead([]byte("\x1b[<65;32;16M"))
		filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
		id := p.NextScroll()
		data := write(id)
		const query = ansi.RequestModeSynchronizedOutput
		if !strings.HasPrefix(data, ansi.SetModeSynchronizedOutput+query) || !strings.HasSuffix(data, ansi.ResetModeSynchronizedOutput+query) ||
			strings.Count(data, query) != 2 || strings.Contains(data, ansi.RequestPrimaryDeviceAttributes) {
			t.Fatalf("missing or unexpected report in %q", data)
		}
		time.Sleep(90 * time.Millisecond)
		mode.Value = ansi.ModeSet
		filter(nil, mode)
		time.Sleep(300 * time.Millisecond)
		mode.Value = ansi.ModeReset
		filter(nil, mode)
		if out.String() != query || p.scroll.resetBudget(time.Now()) != 0 {
			t.Fatalf("expected a presentation check without enabling DA1: %q", out.String())
		}
		time.Sleep(90 * time.Millisecond)
		filter(nil, mode)
		time.Sleep(350 * time.Millisecond)
		// The client may send a tap as one input read even after the
		// additional presentation check reached the terminal.
		p.recordRead([]byte("\x1b[<0;32;16M\x1b[<0;32;16m"))
		filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft})
		if a, b, ok := p.ScrollAtPress(0); !ok || a != id || b != id {
			t.Fatalf("refused a confirmed monochrome frame: %d, %d, %v", a, b, ok)
		}
	})
}

func TestKittyChecksLastFrameAfterFastBurst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		var out bytes.Buffer
		filter := drainOnQuit(&out, p, ImageSizeFilter())
		filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/4", "NO_COLOR=1"})
		mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		filter(nil, mode)
		p.recordRead([]byte(strings.Repeat("\x1b[<65;32;16M", 3)))
		var checks []tea.Cmd
		var id uint64
		for i := range 3 {
			filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
			id = p.NextScroll()
			write(id)
			time.Sleep(5 * time.Millisecond)
			if i == 0 {
				filter(nil, tea.ModeReportMsg{Mode: mode.Mode, Value: ansi.ModeSet})
			}
			if batch, ok := filter(nil, mode).(tea.BatchMsg); ok {
				checks = append(checks, batch...)
			}
			if out.Len() != 0 || p.ScrollDelay(id) > 0 {
				t.Fatal("queried or delayed an intermediate frame")
			}
		}
		if len(checks) == 0 {
			t.Fatal("no presentation check scheduled after the burst")
		}
		for _, check := range checks {
			filter(nil, check())
		}
		if out.String() != ansi.RequestModeSynchronizedOutput {
			t.Fatalf("want one check after the last wheel, got %q", out.String())
		}
		filter(nil, mode)
		time.Sleep(150 * time.Millisecond)
		p.recordRead([]byte("\x1b[<0;32;16M\x1b[<0;32;16m"))
		p.TrackInput(filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft}))
		if a, b, ok := p.ScrollAtPress(0); !ok || a != id || b != id {
			t.Fatalf("required a retry on the confirmed final frame: %d/%d, %v", a, b, ok)
		}
	})
}
