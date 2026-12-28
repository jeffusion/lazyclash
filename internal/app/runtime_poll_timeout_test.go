package app

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nelvko/lazyclash/internal/service"
)

func TestRuntimePollDeadline(t *testing.T) {
	for _, tc := range []struct {
		name       string
		read, want time.Duration
	}{
		{"fast", 20 * time.Millisecond, 8 * time.Second},
		{"threshold", time.Second, 8 * time.Second},
		{"slow", 2200 * time.Millisecond, 10200 * time.Millisecond},
		{"slow manager bound", 7600 * time.Millisecond, 12 * time.Second},
		{"slow files", 12300 * time.Millisecond, 14300 * time.Millisecond},
		{"bounded", 15 * time.Second, 16 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				time.Sleep(30 * time.Second)
				files := runtimeFiles{started: time.Now()}
				time.Sleep(tc.read)
				if got := files.pollDeadline().Sub(files.started); got != tc.want {
					t.Fatalf("deadline = %v, want %v", got, tc.want)
				}
			})
		})
	}
}

func TestRuntimePollManagerDeadline(t *testing.T) {
	for _, operation := range []string{"fast", "slow", "late", "stalled", "cancel"} {
		t.Run(operation, func(t *testing.T) {
			a, svc := runningApp(t)
			a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
				if operation == "slow" || operation == "late" {
					select {
					case <-time.After(850 * time.Millisecond):
						return service.Status{State: "active", Active: true, PID: 101}, nil
					case <-ctx.Done():
						return service.Status{}, ctx.Err()
					}
				}
				<-ctx.Done()
				return service.Status{}, ctx.Err()
			}}
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				start := time.Now()
				if operation == "fast" {
					got := a.inspectRuntimeSession(ctx, runtimeVersionCheck{}, 2*time.Second)
					if got.snapshot.State != "unavailable" || !errors.Is(got.snapshot.Diagnostic, context.DeadlineExceeded) || time.Since(start) != 8*time.Second {
						t.Fatalf("stalled manager: %s, %v after %v", got.snapshot.State, got.snapshot.Diagnostic, time.Since(start))
					}
					return
				}
				var got RuntimeSnapshot
				err := a.locked(ctx, func() error {
					files := a.runtimeFilesLocked(ctx)
					if files.err != nil {
						return files.err
					}
					if operation == "late" {
						// File checks can take longer than the usual 12 s
						// while a lightly loaded manager still responds.
						time.Sleep(12300 * time.Millisecond)
					} else {
						time.Sleep(7600 * time.Millisecond)
					}
					check, cancel := context.WithDeadline(ctx, files.pollDeadline())
					defer cancel()
					if operation == "cancel" {
						time.AfterFunc(100*time.Millisecond, cancel)
					}
					var err error
					got, _, _, err = a.inspectRuntimeFilesLocked(check, files)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				switch operation {
				case "slow", "late":
					if got.State != "ready" || got.ObservedAt != start {
						t.Fatalf("late status: %s, %v", got.State, got.Diagnostic)
					}
				case "cancel":
					if got.State != "unavailable" || !errors.Is(got.Diagnostic, context.Canceled) || time.Since(start) != 7700*time.Millisecond {
						t.Fatalf("cancel: %s, %v after %v", got.State, got.Diagnostic, time.Since(start))
					}
				case "stalled":
					if got.State != "unavailable" || !errors.Is(got.Diagnostic, context.DeadlineExceeded) || time.Since(start) != 12*time.Second {
						t.Fatalf("deadline: %s, %v after %v", got.State, got.Diagnostic, time.Since(start))
					}
				}
			})
		})
	}
}
