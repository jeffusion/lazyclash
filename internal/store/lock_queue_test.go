package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func TestNamespaceQueueDropsFailedAndReleasedLocks(t *testing.T) {
	root := t.TempDir()
	empty := func() {
		t.Helper()
		namespaces.Lock()
		defer namespaces.Unlock()
		if _, ok := namespaces.queues[root]; ok {
			t.Error("unused namespace queue retained")
		}
	}
	name := filepath.Join(root, ".lock")
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	if release, err := Lock(t.Context(), root); err == nil {
		release()
		t.Fatal("namespace with a directory as its lock was accepted")
	}
	empty()
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	release, err := Lock(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if bypass, err := TryLockFile(t.Context(), root, ".lock"); err == nil {
		bypass()
		t.Error("local handoff bypassed the underlying file lock")
	}
	release()
	empty()
}

func TestNamespaceLockHandsOffWithoutPolling(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		hold, err := Lock(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		turns := make(chan int, 3)
		wait := func(id int) {
			go func() {
				release, err := Lock(t.Context(), root)
				if err != nil {
					t.Error(err)
					return
				}
				defer release()
				turns <- id
			}()
			synctest.Wait()
		}
		wait(1)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			release, err := Lock(ctx, root)
			if release != nil {
				release()
			}
			done <- err
		}()
		synctest.Wait()
		wait(2)
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled waiter: %v", err)
		}
		if release, err := Lock(t.Context(), other); err != nil {
			t.Fatal(err)
		} else {
			release()
		}
		hold()
		// A new watcher must not jump ahead of waiting foreground work.
		wait(3)
		for i := 1; i <= 3; i++ {
			if turn := <-turns; turn != i {
				t.Errorf("got waiter %d, want %d", turn, i)
			}
		}
		if d := time.Since(start); d != 0 {
			t.Fatalf("in-process handoff waited for a poll: %v", d)
		}
	})
}

func TestNamespaceTimeoutBehindFileLockReleasesQueue(t *testing.T) {
	root := t.TempDir()
	// A holder outside the queue behaves like another process.
	release, err := LockFile(t.Context(), root, ".lock")
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
		defer cancel()
		if unlock, err := Lock(ctx, root); !errors.Is(err, context.DeadlineExceeded) {
			if unlock != nil {
				unlock()
			}
			t.Errorf("expected deadline while waiting for file lock, got %v", err)
		}
	})
	release()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	unlock, err := Lock(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestNamespaceYieldWaitsForWritersInSameDirectory(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		hold, err := Lock(t.Context(), root)
		if err != nil {
			t.Fatal(err)
		}
		if YieldToWriters(t.Context(), other) {
			t.Fatal("unrelated namespace appeared busy")
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if YieldToWriters(ctx, root) || ctx.Err() != context.DeadlineExceeded {
			t.Fatal("waiter did not respect its deadline")
		}
		done := make(chan bool, 1)
		go func() { done <- YieldToWriters(t.Context(), root+"/.") }()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("waiter bypassed writer")
		default:
		}
		hold()
		if !<-done || YieldToWriters(t.Context(), root) {
			t.Fatal("waiter did not leave the queue")
		}
	})
}

func TestYieldToWritersLeavesNamespaceAlone(t *testing.T) {
	ctx := t.Context()
	home := filepath.Join(t.TempDir(), "absent")
	if YieldToWriters(ctx, home) {
		t.Fatal("reported a writer in an absent namespace")
	}
	if _, err := os.Lstat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created the namespace")
	}
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	if YieldToWriters(ctx, home) {
		t.Fatal("reported a writer before the first lock")
	}
	if _, err := os.Lstat(filepath.Join(home, ".lock")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a lock file")
	}

	// The independent lock bypasses the process-local writer queue.
	release, err := TrySharedLockFile(ctx, home, ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if YieldToWriters(ctx, home) {
		t.Error("treated a reader as a writer")
	}
	release()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		release, err := LockFile(ctx, home, ".lock")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan bool, 1)
		go func() { done <- YieldToWriters(ctx, home) }()
		synctest.Wait()
		select {
		case <-done:
			release()
			t.Fatal("missed independent writer")
		default:
		}
		release()
		if !<-done {
			t.Fatal("did not report waiting for the writer")
		}
		unlock, err := TryLockFile(ctx, home, ".lock")
		if err != nil {
			t.Fatalf("left a file lock held: %v", err)
		}
		unlock()
	})
}
