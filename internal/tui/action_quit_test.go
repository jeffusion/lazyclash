package tui

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/app"
)

type pendingNodeRead struct {
	*fakeBackend
	blockWrite bool
	delay      time.Duration
	applied    bool
	cleaned    bool
	reads      int
}

func (b *pendingNodeRead) SelectObserved(ctx context.Context, _ app.ProxySelection) error {
	if b.blockWrite {
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		b.cleaned = true
		return ctx.Err()
	}
	b.applied = true
	b.snapshot.Generation = "confirmed"
	return nil
}

func (b *pendingNodeRead) Snapshot(ctx context.Context) (app.Snapshot, error) {
	b.reads++
	select {
	case <-ctx.Done():
		return app.Snapshot{}, ctx.Err()
	case <-time.After(max(5*time.Second, b.delay)):
		return b.snapshot, nil
	}
}

func TestNodeActionQuitWaitsForWriteCleanupOnly(t *testing.T) {
	for _, step := range []string{"during write", "during refresh", "cancel while staying"} {
		t.Run(step, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := proxyHoverModel(t, 48)
				m.snapshot.LocalVerification = 4 * time.Second
				backend := &pendingNodeRead{fakeBackend: &fakeBackend{snapshot: m.snapshot}, blockWrite: step == "during write"}
				m.backend = backend
				run := actionCmd(t, m.submitProxyMember(m.snapshot.Groups[0], "节点 008"))
				done := make(chan tea.Msg, 1)
				go func() { done <- run() }()
				synctest.Wait()
				if checking := m.notificationSource().message == m.tr("proxies.checking_selection"); checking == backend.blockWrite {
					t.Fatal("node readback progress must follow a successful write")
				}
				quitting := step != "cancel while staying"
				start := time.Now()
				if quitting {
					var cmd tea.Cmd
					m, cmd = update(m, key("q"))
					if cmd == nil || !m.busy || !m.quitting {
						t.Fatal("quit bypassed the active job")
					}
				} else {
					m.cancelTask(false)
				}
				if m.notificationSource().message == m.tr("proxies.checking_selection") {
					t.Fatal("readback progress hid cancellation")
				}
				result := (<-done).(resultMsg)
				elapsed := time.Since(start)
				switch step {
				case "during write":
					if !backend.cleaned || backend.reads != 0 || elapsed != 50*time.Millisecond {
						t.Fatalf("write cleanup %v, follow-up reads %d, waited %v", backend.cleaned, backend.reads, elapsed)
					}
				case "during refresh":
					if !backend.applied || !result.actionSucceeded || result.err != nil || result.hasSnapshot || backend.reads != 1 || elapsed != 0 {
						t.Fatalf("read after committed selection kept quit waiting for %v", elapsed)
					}
				default:
					if !result.actionSucceeded || !result.hasSnapshot || result.snapshot.Generation != "confirmed" || elapsed != 5*time.Second {
						t.Fatal("ordinary cancellation discarded the post-write state")
					}
				}
				if quitting {
					_, cmd := update(m, result)
					expectQuit(t, cmd)
				}
			})
		})
	}
}

func TestActionRefreshAllowsForLocalVerification(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		verification, delay, want time.Duration
		operation                 string
	}{
		{"fast disk", 20 * time.Millisecond, 30 * time.Second, stateRefreshTimeout, "node"},
		{"two source checks and a queued poll", 4 * time.Second, 14 * time.Second, 14 * time.Second, "node"},
		{"still bounded", 20 * time.Second, 40 * time.Second, 4 * stateRefreshTimeout, "node"},
		{"initialize Plasma", 4 * time.Second, 14 * time.Second, 14 * time.Second, "system-proxy:initialize"},
		{"desktop toggle", 4 * time.Second, 14 * time.Second, 14 * time.Second, "system-proxy:enable"},
		{"other action", 4 * time.Second, 14 * time.Second, stateRefreshTimeout, "action"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := proxyHoverModel(t, 48)
				m.snapshot.LocalVerification = tc.verification
				backend := &pendingNodeRead{fakeBackend: &fakeBackend{snapshot: m.snapshot}, delay: tc.delay}
				m.backend = backend
				var cmd tea.Cmd
				if tc.operation == "node" {
					cmd = m.submitProxyMember(m.snapshot.Groups[0], "节点 008")
				} else {
					cmd = m.begin("save", "saved", func(context.Context) error { return nil }, notificationOperation{Key: tc.operation})
				}
				start := time.Now()
				result := actionCmd(t, cmd)().(resultMsg)
				if elapsed := time.Since(start); elapsed != tc.want || result.hasSnapshot != (tc.delay == tc.want) || backend.reads != 1 {
					t.Fatalf("read for %v, snapshot %v, reads %d, error %v", elapsed, result.hasSnapshot, backend.reads, result.err)
				}
			})
		})
	}
}

func TestCoreStatusRecoveryAllowsForLocalVerification(t *testing.T) {
	for _, tc := range []struct {
		name               string
		check, delay, want time.Duration
	}{
		{"normal", time.Second, 12 * time.Second, stateRefreshTimeout},
		{"slow source checks", 8 * time.Second, 19 * time.Second, 19 * time.Second},
		{"bounded", 14 * time.Second, 40 * time.Second, 4 * stateRefreshTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := proxyHoverModel(t, 48)
				m.snapshot.LocalVerification = tc.check
				backend := &pendingNodeRead{fakeBackend: &fakeBackend{snapshot: m.snapshot}, delay: tc.delay}
				m.backend = backend
				start := time.Now()
				result := m.refreshCoreStatus()().(coreStatusMsg)
				if elapsed := time.Since(start); elapsed != tc.want || (result.err == nil) != (tc.delay == tc.want) || backend.reads != 1 {
					t.Fatalf("read for %v, reads %d, error %v", elapsed, backend.reads, result.err)
				}
			})
		})
	}
}
