//go:build linux || darwin

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nelvko/lazyclash/internal/diag"
	"golang.org/x/sys/unix"
)

type namespaceQueue struct {
	turn  chan struct{}
	users int
}

var namespaces = struct {
	sync.Mutex
	queues map[string]*namespaceQueue
}{queues: make(map[string]*namespaceQueue)}

// YieldToWriters lets a poll wait behind local and external writers.
// It reports contention, releases any shared lock immediately and never
// creates storage. Callers still need Lock to access the namespace.
func YieldToWriters(ctx context.Context, root string) bool {
	namespaces.Lock()
	q := namespaces.queues[filepath.Clean(root)]
	namespaces.Unlock()
	if q == nil {
		// A foreground command in a second process is not in our
		// channel queue. Let its controller read reach the follow-up
		// ownership check too. Don't create a file or block readers.
		unlock, err := TryReadLock(ctx, root)
		if err == nil {
			unlock()
			return false
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return false
		}
		unlock, err = ReadLock(ctx, root)
		if err != nil {
			return false
		}
		unlock()
		return true
	}
	// A detached queue is safe to use here. Its channel is never closed
	// and a later Lock will always look up the current queue again.
	select {
	case q.turn <- struct{}{}:
		<-q.turn
		return true
	case <-ctx.Done():
		return false
	}
}

// Lock acquires the namespace lock shared with ReadLock. Queue writers in
// this process so a new background check can't repeatedly take the lock
// between a foreground waiter's flock retries. Every holder still takes the
// file lock, including when callers reach the same directory through aliases.
func Lock(ctx context.Context, root string) (func(), error) {
	path := filepath.Clean(root)
	namespaces.Lock()
	q := namespaces.queues[path]
	if q == nil {
		q = &namespaceQueue{turn: make(chan struct{}, 1)}
		namespaces.queues[path] = q
	}
	q.users++
	namespaces.Unlock()

	drop := func() {
		namespaces.Lock()
		q.users--
		if q.users == 0 {
			delete(namespaces.queues, path)
		}
		namespaces.Unlock()
	}
	select {
	case q.turn <- struct{}{}:
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
	unlock, err := LockFile(ctx, root, ".lock")
	if err != nil {
		<-q.turn
		drop()
		return nil, err
	}
	return sync.OnceFunc(func() {
		unlock()
		<-q.turn
		drop()
	}), nil
}

// LockFile acquires an exclusive lock on a named file within root.
// Lock files remain in place so waiters always contend on the same inode.
func LockFile(ctx context.Context, root, basename string) (func(), error) {
	return lockFile(ctx, root, basename, unix.LOCK_EX, true)
}

// TryLockFile takes an exclusive named lock without waiting for existing holders.
func TryLockFile(ctx context.Context, root, basename string) (func(), error) {
	return lockFile(ctx, root, basename, unix.LOCK_EX, false)
}

// TrySharedLockFile allows other shared holders, but never waits for an
// exclusive lock. Like LockFile, it creates a stable lock file if needed.
func TrySharedLockFile(ctx context.Context, root, basename string) (func(), error) {
	return lockFile(ctx, root, basename, unix.LOCK_SH, false)
}

func lockFile(ctx context.Context, root, basename string, mode int, wait bool) (func(), error) {
	if basename == "" || basename == "." || basename == ".." || strings.ContainsRune(basename, filepath.Separator) {
		return nil, os.ErrInvalid
	}
	if err := Dir(root); err != nil {
		return nil, err
	}
	fd, err := unix.Open(filepath.Join(root, basename), unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "lazyclash lock")
	return acquireFileLock(ctx, f, mode, wait)
}

// ReadLock synchronizes observations with managed mutations without creating a
// directory or lock file. An absent namespace has nothing to observe yet.
func ReadLock(ctx context.Context, root string) (func(), error) {
	return readLock(ctx, root, true)
}

// TryReadLock returns immediately when a writer owns the namespace.
func TryReadLock(ctx context.Context, root string) (func(), error) {
	return readLock(ctx, root, false)
}

func readLock(ctx context.Context, root string, wait bool) (func(), error) {
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return func() {}, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, diag.New("diagnostic.store.realDirectory", "application data path must be a real directory")
	}
	fd, err := unix.Open(filepath.Join(root, ".lock"), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return func() {}, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "lazyclash read lock")
	return acquireFileLock(ctx, f, unix.LOCK_SH, wait)
}

func acquireFileLock(ctx context.Context, f *os.File, mode int, wait bool) (func(), error) {
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, diag.New("diagnostic.store.lockFile", "application lock must be a regular file")
	}
	fd := int(f.Fd())
	var tick *time.Ticker
	for {
		if err := ctx.Err(); err != nil {
			f.Close()
			return nil, err
		}
		err := unix.Flock(fd, mode|unix.LOCK_NB)
		if err == nil {
			return func() { _ = unix.Flock(fd, unix.LOCK_UN); _ = f.Close() }, nil
		}
		if !wait || (!errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN)) {
			f.Close()
			return nil, err
		}
		if tick == nil {
			tick = time.NewTicker(25 * time.Millisecond)
			defer tick.Stop()
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}
