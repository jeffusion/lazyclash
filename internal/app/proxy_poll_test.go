package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/testutil"
)

// Only the two full service observations should pay the simulated
// installation cost. The final process check has its own short deadline.
type selectionPollService struct{ monitorService }

func (s selectionPollService) InspectProcess(ctx context.Context) (service.Status, error) {
	return service.Status{State: "active", Active: true, PID: 42, StartTimestampMonotonic: 500}, ctx.Err()
}

func TestSlowPollYieldsToNodeReadback(t *testing.T) {
	for _, when := range []string{"prepare", "commit", "after", "reading"} {
		t.Run(when, func(t *testing.T) {
			a, svc := installedApp(t)
			const cost = 8500 * time.Millisecond
			const lookup = 700 * time.Millisecond
			var slow bool
			var checks int
			a.Service = selectionPollService{monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
				if slow {
					checks++
					select {
					case <-time.After(cost):
					case <-ctx.Done():
						return service.Status{}, ctx.Err()
					}
				}
				return service.Status{State: "active", Active: true, PID: 42, StartTimestampMonotonic: 500}, ctx.Err()
			}}}
			serveConfigReadback(a, `{"mode":"rule","tun":{"enable":false},"mixed-port":18789}`)
			original := a.HTTP.Transport
			now := "First"
			a.HTTP.Transport = fixtureTransport(func(req *http.Request) (*http.Response, error) {
				switch req.Method + " " + req.URL.Path {
				case "GET /proxies":
					if slow {
						time.Sleep(lookup)
					}
					return proxyTestResponse(req, fmt.Sprintf(`{"proxies":{"Choice":{"type":"Selector","now":"%s","all":["First","Next"]},"First":{"type":"Direct"},"Next":{"type":"Direct"}}}`, now)), nil
				case "PUT /proxies/Choice":
					now = "Next"
					return proxyTestResponse(req, ""), nil
				}
				return original.RoundTrip(req)
			})
			before, err := a.Snapshot(t.Context())
			testutil.NoError(t, err)
			selection := before.ProxySelection("Choice", "Next")
			slow = true
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				poll := make(chan error, 1)
				var started time.Time
				var attempts int
				start := time.Now()
				run := func() {
					poll <- a.lockedRuntimePoll(ctx, 2*time.Second, func(checkCtx context.Context) error {
						attempts++
						started = time.Now()
						select {
						case <-time.After(cost):
						case <-checkCtx.Done():
							return checkCtx.Err()
						}
						return nil
					})
				}
				if when == "reading" {
					go run()
					time.Sleep(750 * time.Millisecond)
					start = time.Now()
				} else if when != "after" {
					go func() {
						delay := time.Second
						if when == "commit" {
							delay += cost
						}
						time.Sleep(delay)
						run()
					}()
				}
				testutil.NoError(t, a.SelectObserved(ctx, selection))
				committed := time.Now()
				if when == "after" {
					go run()
					time.Sleep(10 * time.Millisecond)
				}
				check, cancel := context.WithTimeout(ctx, 24*time.Second)
				defer cancel()
				snapshot, err := a.Snapshot(check)
				done := time.Now()
				testutil.NoError(t, <-poll)

				if when == "reading" && (attempts != 2 || committed.Sub(start) != 2*cost+2*lookup) {
					t.Errorf("commit after %v with %d poll attempts, want two checks and two lookups with one poll restart", committed.Sub(start), attempts)
				}
				if err != nil || len(snapshot.Groups) == 0 || snapshot.Groups[0].Now != "Next" || started.Before(done) || checks < 4 {
					t.Fatalf("readback %v, %d checks; commit at %v, snapshot at %v, poll at %v", err, checks, committed.Sub(start), done.Sub(start), started.Sub(start))
				}
			})
		})
	}
}

func TestNodeReadbackPollBound(t *testing.T) {
	for _, mode := range []string{"cancel", "no read", "continuous", "fast"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := installedApp(t)
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				wait := 2 * time.Second
				if mode == "fast" {
					wait = 0
				}
				if mode == "cancel" {
					time.AfterFunc(25*time.Millisecond, cancel)
				}
				start := time.Now()
				a.nodeReadUntil = start.Add(100 * time.Millisecond)
				var called int
				if mode == "continuous" {
					pending := a.beginRecheck()
					defer a.finishRecheck(pending)
					time.AfterFunc(2050*time.Millisecond, func() {
						_ = a.locked(ctx, func() error {
							a.nodeReadUntil = time.Now().Add(100 * time.Millisecond)
							return nil
						})
					})
				}
				err := a.lockedRuntimePoll(ctx, wait, func(context.Context) error { called++; return nil })
				spent := time.Since(start)
				if mode == "cancel" {
					if err != context.Canceled || called != 0 || spent != 25*time.Millisecond {
						t.Fatalf("cancellation: %v, called %d after %v", err, called, spent)
					}
					return
				}
				testutil.NoError(t, err)
				want := map[string]time.Duration{"no read": 100 * time.Millisecond, "continuous": 2100 * time.Millisecond, "fast": 0}[mode]
				if called != 1 || spent != want {
					t.Fatalf("poll ran %d times after %v, want once after %v", called, spent, want)
				}
			})
		})
	}
}

func TestOnlySlowBackgroundVerificationCanRestart(t *testing.T) {
	for _, mode := range []string{"yield", "cancel", "file error", "finished", "fast"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := installedApp(t)
			synctest.Test(t, func(t *testing.T) {
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				wait := 2 * time.Second
				if mode == "fast" {
					wait = 0
				}
				fileErr := errors.New("file changed")
				calls := 0
				err := a.lockedRuntimePoll(ctx, wait, func(read context.Context) error {
					calls++
					cancel := a.cancelPollRead.Load()
					if calls > 1 || mode == "fast" {
						if cancel != nil || read.Err() != nil {
							t.Fatal("fast or restarted check can be preempted")
						}
						return nil
					}
					if cancel == nil {
						t.Fatal("missing verification cancellation")
					}
					(*cancel)()
					switch mode {
					case "cancel":
						stop()
					case "file error":
						return fileErr
					case "finished":
						return nil
					}
					return read.Err()
				})
				wantCalls := 1
				var want error
				switch mode {
				case "yield":
					wantCalls = 2
				case "cancel":
					want = context.Canceled
				case "file error":
					want = fileErr
				}
				if calls != wantCalls || err != want || a.cancelPollRead.Load() != nil {
					t.Fatalf("%d attempts, result %v, want %d and %v", calls, err, wantCalls, want)
				}
			})
		})
	}
}
