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

func testScrollOutput(t *testing.T) (*OutputPace, *frameRecorder, func(uint64) string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close(); w.Close() })
	p := &OutputPace{input: r}
	rec := new(frameRecorder)
	out := frameOutput{File: rec, pace: p}
	return p, rec, func(id uint64) string {
		t.Helper()
		var v tea.View
		p.TagScroll(&v, id)
		raw := ansi.SetModeSynchronizedOutput + ansi.SetWindowTitle(v.WindowTitle) + "cells" + ansi.ResetModeSynchronizedOutput
		buf := []byte(raw)
		rec.data.Reset()
		if n, err := out.Write(buf); err != nil || n != len(raw) || string(buf) != raw {
			t.Fatalf("frame write = %d/%d, %v", n, len(raw), err)
		}
		return rec.data.String()
	}
}

func TestScrollCatchesUpOnlyWhileDecodingMoreInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, _ := testScrollOutput(t)
		// The decoder combines these fragments into one wheel. The
		// per-read estimates can count the suffix as printable text.
		p.recordRead([]byte("\x1b[<6"))
		p.recordRead([]byte("5;32;16M"))
		p.observeInput(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
		start := time.Now()
		p.InputQueued(time.Time{})
		time.Sleep(time.Second / 60)
		if p.InputQueued(start) {
			t.Fatal("a single split wheel is waiting on stale input")
		}

		p, _, _ = testScrollOutput(t)
		p.scroll.responds = true
		p.scrollFrame(bytes.Repeat([]byte("x"), 36<<10), time.Now())
		p.recordRead([]byte("jjjjq"))
		start = time.Now()
		for range 4 {
			p.observeInput(tea.KeyPressMsg{Code: 'j', Text: "j"})
			if !p.InputQueued(start) {
				t.Fatal("flushed the unseen initial grid ahead of queued keys")
			}
			// A heartbeat and the release can take longer than the
			// timer even though the decoder has the next key ready.
			time.Sleep(400 * time.Millisecond)
			if !p.InputQueued(start) {
				t.Fatal("mistook a complete batch for a split sequence")
			}
		}
		p.observeInput(tea.KeyPressMsg{Code: 'q', Text: "q"})
		if p.InputQueued(start) {
			t.Fatal("held a paint after the batch was consumed")
		}
		time.Sleep(time.Second)
		p.recordRead([]byte("jjj"))
		if p.InputQueued(start) {
			t.Fatal("continuous input postponed the first paint indefinitely")
		}
	})
}

func TestScrollPressUsesReportedFrameInInputOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		if filter(nil, report) != report {
			t.Fatal("swallowed initial capability report")
		}
		frame := ansi.SetModeSynchronizedOutput + "cells" + ansi.ResetModeSynchronizedOutput
		first := p.NextScroll()
		if p.ScrollDelay(first) == 0 {
			t.Fatal("allowed another layout while the renderer was diffing")
		}
		p.NextScroll() // coalesced by the renderer
		last := p.NextScroll()
		for _, number := range []uint64{first, last} {
			want := frame + ansi.RequestModeSynchronizedOutput
			if number == first {
				want = ansi.RequestModeSynchronizedOutput + want
			}
			if got := write(number); got != want {
				t.Fatalf("frame %d leaked a title or queried before display: %q", number, got)
			}
		}
		filter(nil, report) // start of the first frame
		time.Sleep(80 * time.Millisecond)
		if p.ScrollDelay(last) <= 0 {
			t.Error("allowed unbounded output backlog")
		}
		// Both replies and the press can be decoded from a single PTY read.
		p.recordRead([]byte("\x1b[?2026;2$y\x1b[<0;32;16M\x1b[?2026;2$y"))
		if filter(nil, report) != nil {
			t.Fatal("repainted in response to a receipt")
		}
		// The SSH channel may remain blocked for an arbitrary amount of
		// time. That must not count as presenting the next frame.
		time.Sleep(2 * time.Second)
		press := tea.MouseClickMsg{Button: tea.MouseLeft, X: 31, Y: 15}
		p.TrackInput(filter(nil, press))
		if got, _, ok := p.ScrollAtPress(0); !ok || got != first {
			t.Fatalf("press saw frame %d, %t, want %d", got, ok, first)
		}
		filter(nil, report)
		if !p.ScrollDisplayed(last) || p.ScrollDelay(last) != 0 {
			t.Fatal("final frame not released")
		}
		if got := write(0); got != frame {
			t.Fatalf("cleared the user's window title: %q", got)
		}
	})
}

func TestPressStraddlesSynchronizedPaintEnd(t *testing.T) {
	p, _, write := testScrollOutput(t)
	p.scroll.environment(tea.EnvMsg{"SSH_TTY=/dev/pts/4"})
	mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
	p.scroll.reply(mode, time.Now())
	p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
	p.scroll.attributes()
	id := p.NextScroll()
	ending := ansi.RequestPrimaryDeviceAttributes + ansi.ResetModeSynchronizedOutput + ansi.RequestModeSynchronizedOutput
	if !strings.HasSuffix(write(id), ending) {
		t.Fatal("cannot tell when the final mode report is in a separate packet")
	}
	p.scroll.reply(mode, time.Now())
	press := func(want, other uint64) {
		t.Helper()
		p.recordRead([]byte("\x1b[<0;32;16M"))
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft, X: 31, Y: 15})
		shown, previous, ok := p.ScrollAtPress(0)
		if !ok || shown != want || previous != other {
			t.Fatalf("press saw (%d,%d,%t), want (%d,%d,true)", shown, previous, ok, want, other)
		}
	}
	press(0, 0)
	if !p.scroll.attributes() {
		t.Fatal("closing marker went to image discovery")
	}
	press(0, id)
	p.scroll.reply(mode, time.Now())
	press(id, id)
	// Only the mode response commits a layout. Missing the optional
	// marker cannot make a subsequent receipt refer to the wrong grid.
	next := p.NextScroll()
	write(next)
	p.scroll.reply(mode, time.Now()) // first pre-reset mode report
	press(id, next)
	p.scroll.reply(mode, time.Now()) // second pre-reset mode report, DA1 lost
	press(id, next)
	p.scroll.reply(mode, time.Now())
	press(next, next)
	// Do not assume the next close marker will arrive. Return to
	// using the prior grid during transfer once we see it working.
	recovery := p.NextScroll()
	write(recovery)
	press(next, recovery)
	p.scroll.attributes()
	p.scroll.reply(mode, time.Now())
	press(recovery, recovery)
	write(p.NextScroll())
	press(recovery, recovery)
}

func TestRemoteSynchronizedPaintWithoutBoundarySupport(t *testing.T) {
	p, _, write := testScrollOutput(t)
	p.scroll.environment(tea.EnvMsg{"SSH_TTY=/dev/pts/4"})
	mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
	p.scroll.reply(mode, time.Now())
	id := p.NextScroll()
	if strings.Contains(write(id), ansi.RequestPrimaryDeviceAttributes) {
		t.Fatal("queried DA1 without a successful discovery")
	}
	p.scroll.reply(mode, time.Now())
	p.recordRead([]byte("\x1b[<0;32;16M"))
	p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft, X: 31, Y: 15})
	if a, b, ok := p.ScrollAtPress(0); !ok || a != 0 || b != id {
		t.Fatal("didn't account for a split closing query")
	}
	p.scroll.reply(mode, time.Now())
	if a, b, ok := p.ScrollAtPress(0); !ok || a != id || b != id {
		t.Fatal("still guarded after receipt")
	}
}

func TestScrollRealignsAfterMissingModeReport(t *testing.T) {
	for lost := range 4 {
		p, _, write := testScrollOutput(t)
		mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		reply := func() { p.scroll.reply(mode, time.Now()) }
		reply()
		discover := func() { p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now()) }
		discover()
		p.scroll.attributes()
		// Several small frames in flight. An unrelated discovery also
		// falls between the second and third updates on the wire.
		var ids [4]uint64
		for i := range ids {
			ids[i] = p.NextScroll()
			write(ids[i])
			if i == 1 {
				discover()
			}
		}
		if lost != 0 {
			reply()
		}
		for i, id := range ids {
			if !p.scroll.attributes() || p.ScrollDisplayed(id) {
				t.Fatalf("lost %d: failed to locate boundary %d", lost, i)
			}
			if lost != i+1 {
				reply()
				if !p.ScrollDisplayed(id) {
					t.Fatalf("lost %d: completion did not match frame %d", lost, i)
				}
			}
			if i == 1 && p.scroll.attributes() {
				t.Fatal("consumed a discovery reply as a boundary")
			}
		}
		if p.ScrollDrained() != nil {
			t.Fatal("waited for a missing reply after a later frame completed")
		}
	}
}

func TestProgressivePaintSurvivesMissingStartReply(t *testing.T) {
	p, _, write := testScrollOutput(t)
	mode := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput}
	reply := func() { p.scroll.reply(mode, time.Now()) }
	reply()
	p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
	p.scroll.attributes()
	var previous uint64
	for _, drop := range []string{"", "mode", "attributes", ""} {
		id := p.NextScroll()
		header := ansi.RequestModeSynchronizedOutput + ansi.RequestPrimaryDeviceAttributes
		if frame := write(id); !strings.HasPrefix(frame, header) || !strings.HasSuffix(frame, ansi.RequestModeSynchronizedOutput) {
			t.Fatal("progressive paint must mark the start before the first cells")
		}
		if drop != "mode" {
			reply()
		}
		if drop != "attributes" && !p.scroll.attributes() {
			t.Fatal("sent an internal boundary to the application")
		}
		p.recordRead([]byte("\x1b[<0;32;16M"))
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		if a, b, ok := p.ScrollAtPress(0); !ok || a != previous || b != id {
			t.Fatalf("lost %q: didn't protect a partially replaced row, got %d/%d, %t", drop, a, b, ok)
		}
		reply()
		if !p.ScrollDisplayed(id) {
			t.Fatalf("lost %q: failed to match completion to frame %d", drop, id)
		}
		previous = id
	}
}

func TestScrollWithoutReportsProtectsQueuedPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		click := tea.MouseClickMsg{Button: tea.MouseLeft}
		p.recordRead([]byte("\x1b[<0;1;1M"))
		id := p.NextScroll()
		if got := write(id); strings.Contains(got, ansi.RequestModeSynchronizedOutput) || strings.Contains(got, scrollTag) {
			t.Fatalf("unexpected output: %q", got)
		}
		p.recordRead([]byte("\x1b[<0;1;1M"))
		p.TrackInput(click)
		if _, _, ok := p.ScrollAtPress(0); ok {
			t.Fatal("redirected queued press to an unseen frame")
		}
		p.TrackInput(click)
		if got, prior, ok := p.ScrollAtPress(0); !ok || got != id || prior != 0 {
			t.Fatal("a successful PTY write cannot confirm a change of nodes")
		}
		time.Sleep(time.Second)
		p.recordRead([]byte("\x1b[<0;1;1M"))
		p.TrackInput(click)
		if got, prior, ok := p.ScrollAtPress(0); !ok || got != id || prior != 0 || p.ScrollReplying() {
			t.Fatal("elapsed time did not establish what was on screen")
		}
	})
}

func TestScrollUsesDeviceAttributesOnlyAfterDiscovery(t *testing.T) {
	for _, replies := range []int{0, 1, 2} {
		p, rec, write := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		out := frameOutput{File: rec, pace: p}
		const da1 = ansi.RequestPrimaryDeviceAttributes
		if _, err := out.Write([]byte(da1 + da1)); err != nil {
			t.Fatal(err)
		}
		reply := uv.PrimaryDeviceAttributesEvent{62, 22}
		for range replies {
			if filter(nil, reply) == nil {
				t.Fatal("lost a discovery reply")
			}
		}
		id := p.NextScroll()
		sent := write(id)
		if replies < 2 {
			if strings.Contains(sent, da1) {
				t.Fatal("interleaved DA1 with an outstanding query")
			}
			for i := replies; i < 2; i++ {
				if filter(nil, reply) == nil {
					t.Fatal("lost a late discovery reply")
				}
			}
			if _, _, ok := p.ScrollAtPress(0); ok {
				t.Fatal("late discovery confirmed an untagged grid")
			}
			id = p.NextScroll()
			sent = write(id)
		}
		if !strings.HasPrefix(sent, da1) || !strings.HasSuffix(sent, da1) {
			t.Fatal("missing progressive paint boundaries")
		}
		if filter(nil, reply) != nil || p.ScrollDisplayed(id) || filter(nil, reply) != nil || !p.ScrollDisplayed(id) {
			t.Fatal("did not match DA1 replies to their own scroll")
		}
		if filter(nil, reply) == nil {
			t.Fatal("swallowed an unrelated reply")
		}
	}
}

func TestScrollDoesNotTrustServerMultiplexerReplies(t *testing.T) {
	for _, session := range []string{"TMUX=/tmp/session", "STY=session", "ZELLIJ=1", ""} {
		p, rec, write := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		out := frameOutput{File: rec, pace: p}
		if _, err := out.Write([]byte(ansi.RequestPrimaryDeviceAttributes)); err != nil {
			t.Fatal(err)
		}
		filter(nil, uv.PrimaryDeviceAttributesEvent{1, 2})
		filter(nil, tea.EnvMsg{"TERM=screen-256color", "SSH_TTY=/dev/pts/3", session})
		filter(nil, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
		sent := write(p.NextScroll())
		want := session == ""
		queried := strings.Contains(sent, ansi.RequestModeSynchronizedOutput) || strings.Contains(sent, ansi.RequestPrimaryDeviceAttributes)
		if p.ScrollReplying() != want || queried != want {
			t.Fatalf("session %q: output tracking did not match the SSH endpoint", session)
		}
	}
}

func TestScrollPacesByTransferCostOnDistantTerminal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		reply := func() { p.scroll.reply(report, time.Now()) }
		reply()
		write(p.NextScroll())
		time.Sleep(166 * time.Millisecond)
		reply() // header
		time.Sleep(6 * time.Millisecond)
		reply() // body
		var id uint64
		for i := range 6 {
			id = p.NextScroll()
			write(id)
			if p.ScrollDelay(id) == 0 {
				t.Fatal("unpaced output")
			}
			time.Sleep(20 * time.Millisecond)
			if delayed := p.ScrollDelay(id) > 0; delayed != (i == 5) {
				t.Fatalf("after %d queued frame(s), delayed=%t", i+1, delayed)
			}
		}
		time.Sleep(300 * time.Millisecond)
		reply()
		if p.ScrollDelay(id) == 0 {
			t.Fatal("kept sending frames after a slowdown")
		}
		for range 5 {
			reply()
		}
		if p.ScrollDelay(id) != 0 || !p.ScrollDisplayed(id) {
			t.Fatal("failed to resume when output caught up")
		}
	})
}

func TestProgressiveScrollDistinguishesOldMixedAndCompleteRows(t *testing.T) {
	p, rec, _ := testScrollOutput(t)
	out := frameOutput{File: rec, pace: p}
	filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
	reply := func() {
		p.recordRead([]byte("\x1b[?2026;0$y"))
		filter(nil, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput})
	}
	press := func(want, other uint64) {
		t.Helper()
		p.recordRead([]byte("\x1b[<0;32;16M"))
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		if id, earlier, ok := p.ScrollAtPress(0); !ok || id != want || earlier != other {
			t.Fatalf("got %d/%d, valid=%v, want %d/%d", id, earlier, ok, want, other)
		}
	}
	reply()
	var last uint64
	for range 2 {
		next := p.NextScroll()
		var view tea.View
		p.TagScroll(&view, next)
		rec.data.Reset()
		if _, err := out.Write([]byte(ansi.SetWindowTitle(view.WindowTitle) + "rows")); err != nil {
			t.Fatal(err)
		}
		if got := rec.data.String(); got != ansi.RequestModeSynchronizedOutput+"rows"+ansi.RequestModeSynchronizedOutput {
			t.Fatalf("missing progressive paint boundaries: %q", got)
		}
		if last > 0 {
			press(last, last)
		}
		reply()
		press(last, next)
		reply()
		press(next, next)
		last = next
	}
}

func TestMissingScrollReportsDoNotAccumulate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		filter(nil, tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset})
		first := p.NextScroll()
		write(first)
		time.Sleep(scrollReplyLimit)
		last := p.NextScroll()
		if got := write(last); strings.Contains(got, ansi.RequestModeSynchronizedOutput) || p.ScrollDelay(last) > 0 {
			t.Fatal("continued to ask an unresponsive terminal to acknowledge frames")
		}
		p.recordRead([]byte("\x1b[<0;32;16M"))
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		if _, _, ok := p.ScrollAtPress(0); ok {
			t.Fatal("timed out and redirected the press")
		}
		time.Sleep(75 * time.Millisecond)
		p.recordRead([]byte("\x1b[<0;32;16M"))
		time.Sleep(scrollReplyLimit)
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		if _, _, ok := p.ScrollAtPress(0); ok {
			t.Fatal("treated a queued double click as an intentional retry")
		}
		p.recordRead([]byte("\x1b[<0;32;16M"))
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		if _, _, ok := p.ScrollAtPress(0); ok || p.ScrollReplying() {
			t.Fatal("retry on an unconfirmed frame requires a visible notice")
		}
		if done, _ := p.scroll.drain(); done != nil {
			t.Fatal("charged another full timeout at shutdown")
		}
	})
}

func TestLateScrollRepliesRequireAFreshConfirmedLayout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		reply := func() { p.scroll.reply(report, time.Now()) }
		press := func() (uint64, uint64, bool) {
			p.recordRead([]byte("\x1b[<0;32;16M"))
			p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
			return p.ScrollAtPress(0)
		}
		reply()
		write(p.NextScroll())
		time.Sleep(scrollReplyLimit)
		write(p.NextScroll()) // a paint without a matching request
		reply()
		if p.ScrollReplying() {
			t.Fatal("resumed before the last outstanding reply")
		}
		reply()
		if _, _, ok := press(); ok {
			t.Fatal("a late report confirmed an unrelated layout")
		}
		id := p.NextScroll()
		if got := strings.Count(write(id), ansi.RequestModeSynchronizedOutput); got != 2 {
			t.Fatalf("expected fresh start and end requests after recovery, got %d", got)
		}
		reply()
		if _, _, ok := press(); ok {
			t.Fatal("the new header cannot identify the screen before the gap")
		}
		reply()
		if shown, prior, ok := press(); !ok || shown != id || prior != id || !p.ScrollDisplayed(id) {
			t.Fatal("a recovered connection still requires a manual confirmation")
		}
	})
}

func TestScrollBeforeInitialModeReportCanRecover(t *testing.T) {
	p, _, write := testScrollOutput(t)
	report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
	write(p.NextScroll())
	if p.scroll.reply(report, time.Now()) || !p.ScrollReplying() {
		t.Fatal("a late startup reply must reach the renderer and enable future reports")
	}
	if _, _, ok := p.ScrollAtPress(0); ok {
		t.Fatal("startup discovery does not confirm previous scrolls")
	}
	id := p.NextScroll()
	if strings.Count(write(id), ansi.RequestModeSynchronizedOutput) != 2 {
		t.Fatal("missing first confirmed frame after startup")
	}
	for range 2 {
		p.scroll.reply(report, time.Now())
	}
	if !p.ScrollDisplayed(id) {
		t.Fatal("the terminal did not recover after a late startup reply")
	}
}

func TestSlowScrollKeepsPacingAcrossLargeFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, rec, write := testScrollOutput(t)
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		p.scroll.reply(report, time.Now())
		id := p.NextScroll()
		var v tea.View
		p.TagScroll(&v, id)
		out := frameOutput{File: rec, pace: p}
		if _, err := out.Write([]byte(ansi.SetModeSynchronizedOutput + ansi.SetWindowTitle(v.WindowTitle) +
			strings.Repeat("x", 40<<10) + ansi.ResetModeSynchronizedOutput)); err != nil {
			t.Fatal(err)
		}
		wake := p.ScrollDrained()
		if wake == nil || p.ScrollDelay(id) < time.Second {
			t.Fatal("waiting for the terminal should not poll for each display frame")
		}
		p.scroll.reply(report, time.Now())
		time.Sleep(3 * time.Second)
		select {
		case <-wake:
			t.Fatal("the frame header woke the painter before the cells arrived")
		default:
		}
		if !p.ScrollReplying() || p.ScrollDelay(id) < 2*time.Second {
			t.Fatal("a slow transfer should not disable pacing")
		}
		p.recordRead([]byte("\x1b[<0;12;6M"))
		p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
		if shown, other, ok := p.ScrollAtPress(0); !ok || shown != 0 || other != id {
			t.Fatal("synchronized paint can expire before a slow frame finishes")
		}
		time.Sleep(2 * time.Second)
		p.scroll.reply(report, time.Now())
		select {
		case <-wake:
		default:
			t.Fatal("the frame report should immediately release the next paint")
		}
		if !p.ScrollDisplayed(id) || p.ScrollDelay(id) != 0 || !strings.Contains(write(p.NextScroll()), ansi.RequestModeSynchronizedOutput) {
			t.Fatal("did not resume on receipt")
		}
	})
}

func TestKittyScrollPressUsesReadTimesAcrossPaint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/2"})
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
		filter(nil, uv.PrimaryDeviceAttributesEvent{62, 22})
		receipt := func() {
			p.recordRead([]byte("\x1b[?2026;2$y"))
			filter(nil, report)
		}
		click := tea.MouseClickMsg{Button: tea.MouseLeft}
		press := func() { p.recordRead([]byte("\x1b[<0;12;6M")) }
		check := func(want, earlier uint64, valid bool) {
			t.Helper()
			p.TrackInput(filter(nil, click))
			if got, prior, ok := p.ScrollAtPress(0); got != want || prior != earlier || ok != valid {
				t.Fatalf("got layouts %d/%d, valid=%v, want %d/%d, valid=%v", got, prior, ok, want, earlier, valid)
			}
		}
		receipt()
		id := p.NextScroll()
		write(id)
		receipt() // The scroll has started, but the original list is still visible.
		press()
		check(0, 0, true)
		time.Sleep(380 * time.Millisecond)
		filter(nil, uv.PrimaryDeviceAttributesEvent{62, 22})
		receipt()
		time.Sleep(120 * time.Millisecond)
		press()
		time.Sleep(time.Second) // A blocked event loop can't make the click newer.
		if p.ScrollDisplayed(id) {
			t.Fatal("forgot the old target before dispatching the queued click")
		}
		check(id, 0, true)
		press()
		check(id, id, true)
		if !p.ScrollDisplayed(id) {
			t.Fatal("kept guarding after paint")
		}
		write(p.NextScroll())
		time.Sleep(3 * time.Second)
		press()
		check(0, 0, false) // A dropped report cannot authorize an old action.
	})
}

func TestKittyScrollBatchedClickAfterStalledPaint(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _, write := testScrollOutput(t)
		filter := drainOnQuit(new(bytes.Buffer), p, ImageSizeFilter())
		filter(nil, tea.EnvMsg{"TERM=xterm-kitty", "SSH_TTY=/dev/pts/2"})
		report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
		p.scrollFrame([]byte(ansi.RequestPrimaryDeviceAttributes), time.Now())
		filter(nil, uv.PrimaryDeviceAttributesEvent{62, 22})
		filter(nil, report)
		id := p.NextScroll()
		write(id)
		filter(nil, report) // before the cells
		time.Sleep(540 * time.Millisecond)
		filter(nil, uv.PrimaryDeviceAttributesEvent{62, 22})
		filter(nil, report) // after the cells, before Kitty presents them
		time.Sleep(750 * time.Millisecond)
		const wheel = "\x1b[<65;12;6M"
		const click = "\x1b[<0;12;6M\x1b[<0;12;6m"
		p.recordRead([]byte(wheel + click))
		filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
		if p.ScrollDisplayed(id) {
			t.Fatal("forgot the prior pixels before a stalled click")
		}
		p.TrackInput(filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft}))
		if got, prior, ok := p.ScrollAtPress(0); !ok || got != id || prior != 0 {
			t.Fatal("a burst reported after a stall cannot confirm the new node")
		}
		filter(nil, tea.MouseReleaseMsg{Button: tea.MouseLeft})
		time.Sleep(70 * time.Millisecond)
		p.recordRead([]byte(click))
		p.TrackInput(filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft}))
		if got, prior, ok := p.ScrollAtPress(0); !ok || got != id || prior != id {
			t.Fatal("independent input did not release the displayed layout")
		}
		filter(nil, tea.MouseReleaseMsg{Button: tea.MouseLeft})
		write(p.NextScroll())
		time.Sleep(1300 * time.Millisecond)
		p.recordRead([]byte(wheel + click + "\x1b[?2026;2$y"))
		filter(nil, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
		p.TrackInput(filter(nil, tea.MouseClickMsg{Button: tea.MouseLeft}))
		if got, prior, ok := p.ScrollAtPress(0); !ok || got != id || prior != 0 {
			t.Fatal("a delayed burst before the next report can still refer to earlier pixels")
		}
	})
}

func TestKittyRetryAcceptsAnIsolatedPressAndReleaseOnThePrompt(t *testing.T) {
	const press = "\x1b[<0;12;6M"
	const release = "\x1b[<0;12;6m"
	for _, tc := range []struct {
		name, input    string
		delay          time.Duration
		pending, fresh bool
	}{
		{"paired", press + release, 750 * time.Millisecond, false, true},
		{"early", press + release, 230 * time.Millisecond, false, false},
		{"wheel", "\x1b[<65;12;6M" + press + release, 750 * time.Millisecond, false, false},
		{"double", press + release + press + release, 750 * time.Millisecond, false, false},
		{"next frame", press + release, 750 * time.Millisecond, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, _, write := testScrollOutput(t)
				p.scroll.environment(tea.EnvMsg{"TERM=xterm-kitty"})
				report := tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}
				p.scroll.reply(report, time.Now())
				id := p.NextScroll()
				write(id)
				p.scroll.reply(report, time.Now())
				time.Sleep(540 * time.Millisecond)
				p.scroll.reply(report, time.Now())
				if tc.pending {
					write(p.NextScroll())
				}
				time.Sleep(tc.delay)
				p.recordRead([]byte(tc.input))
				p.TrackInput(tea.MouseClickMsg{Button: tea.MouseLeft})
				if _, prior, _ := p.ScrollAtPress(0); prior == id {
					t.Fatal("a regular scroll lost its late burst protection")
				}
				shown, prior, ok := p.ScrollAtPress(id)
				if fresh := ok && shown == id && prior == id; fresh != tc.fresh {
					t.Fatalf("got layouts %d/%d, valid=%v, want fresh=%v", shown, prior, ok, tc.fresh)
				}
			})
		})
	}
}
