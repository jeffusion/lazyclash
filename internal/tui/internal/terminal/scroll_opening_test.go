package terminal

import (
	"os"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestSlowKittyOpeningWindow(t *testing.T) {
	for _, remote := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			p := &OutputPace{input: os.Stdin}
			env := tea.EnvMsg{"TERM=xterm-kitty"}
			if remote {
				env = append(env, "SSH_TTY=/dev/pts/4")
			}
			s := &p.scroll
			s.environment(env)
			now := time.Now()
			p.keyboard.sent.Store(&now)
			s.discovery = now
			s.askedDA1 = 2
			s.ahead = now.Add(2 * time.Second)
			time.Sleep(166 * time.Millisecond)
			p.keyboard.reply()
			if (p.OpeningDelay(false) > 0) != remote || p.OpeningDelay(true) != 0 {
				t.Fatal("unexpected delay on the first replies")
			}
			s.answeredDA1 = 2
			if p.OpeningDelay(false) != 0 {
				t.Fatal("completed discovery held the next wheel")
			}
			time.Sleep(200 * time.Millisecond)
			if (p.OpeningDelay(true) > 0) != remote {
				t.Fatal("did not isolate a slow image reply")
			}
			s.serverMux = true
			if p.OpeningDelay(true) != 0 {
				t.Fatal("delayed multiplexer input")
			}
			s.serverMux = false
			time.Sleep(time.Second)
			if p.OpeningDelay(true) != 0 || p.OpeningDelay(false) != 0 {
				t.Fatal("held a later event")
			}
		})
	}
}
