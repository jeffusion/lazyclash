package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/store"
)

type RuntimeSource string

const (
	RuntimeStatus      RuntimeSource = "status"
	RuntimeVersion     RuntimeSource = "version"
	RuntimeTraffic     RuntimeSource = "traffic"
	RuntimeMemory      RuntimeSource = "memory"
	RuntimeConnections RuntimeSource = "connections"
	RuntimeLogs        RuntimeSource = "logs"
)

// RuntimeEvent is one independently observed source. A source error makes that
// source unavailable without replacing the other sources. Instance changes
// invalidate all values from the previous owned core; Source identifies which
// payload is present. ObservedAt is the local frame receipt time.
type RuntimeEvent struct {
	Source       RuntimeSource
	Instance     uint64
	Installation string
	Connected    bool
	ObservedAt   time.Time
	Snapshot     RuntimeSnapshot
	Traffic      *controller.Traffic
	Memory       *uint64
	Connections  *controller.ConnectionSnapshot
	Log          *controller.LogEntry
	Err          error
}

// ConfigSource is meaningful for ready status events. Metric streams remain
// attached to the process across configuration changes.
func (e RuntimeEvent) ConfigSource() ConfigSource {
	return processIdentity(e.Installation, e.Snapshot.Service).config(e.Snapshot.Generation)
}

type runtimeInspection struct {
	snapshot RuntimeSnapshot
	client   controller.Client
	identity runtimeIdentity
}

// A version response needs an ownership check before it can establish that
// the core has run. Use it as the next heartbeat instead of starting a
// competing periodic inspection while that verification is still running.
type runtimeVersionCheck struct {
	expected runtimeIdentity
	result   chan error
}

type runtimeStreams struct {
	cancel context.CancelFunc
	done   <-chan struct{}
}

func (s *runtimeStreams) stop() {
	if s == nil {
		return
	}
	s.cancel()
	<-s.done
}

func runtimeRetryDelay(attempt int) time.Duration {
	return min(30*time.Second, time.Second<<min(5, max(0, attempt)))
}

// StreamRuntime owns one shared WebSocket per realtime endpoint and one service
// watcher. Each source reconnects independently, while an ownership, listener or
// PID change closes and joins every old reader before publishing the new
// instance. Version is cached for that instance rather than requested per frame.
//
// emit is called serially and must return promptly. The bounded queue applies
// backpressure rather than discarding traffic frames needed by chart history.
// Cancelling ctx releases readers, reconnect delays and the service watcher.
func (a *App) StreamRuntime(ctx context.Context, emit func(RuntimeEvent)) error {
	if emit == nil {
		return diag.New("diagnostic.runtime.consumer", "a runtime consumer is required")
	}
	updates := make(chan RuntimeEvent, 64)
	watchCtx, stopWatcher := context.WithCancel(ctx)
	checks := make(chan runtimeInspection, 1)
	versions := make(chan runtimeVersionCheck)
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		a.watchRuntime(watchCtx, checks, versions)
	}()
	var streams *runtimeStreams
	defer func() {
		stopWatcher()
		streams.stop()
		<-watcherDone
	}()
	var identity runtimeIdentity
	var snapshot RuntimeSnapshot
	var instance uint64
	first := true
	inspect := func(check runtimeInspection) {
		current, client, currentID := check.snapshot, check.client, check.identity
		changed := first || currentID != identity
		if changed {
			streams.stop()
			streams = nil
			instance++
			identity = currentID
		} else {
			current.RunningVersion = snapshot.RunningVersion
		}
		// Publish each completed inspection as an authority heartbeat. The TUI
		// can recover an inconclusive foreground read without restarting healthy
		// subscriptions or requesting another full application snapshot.
		snapshot = current
		emit(RuntimeEvent{Source: RuntimeStatus, Instance: instance, Installation: identity.installation, ObservedAt: current.ObservedAt, Snapshot: current})
		if changed && current.State == "ready" {
			streams = a.startRuntimeStreams(ctx, client, current, currentID, instance, updates, versions)
		}
		first = false
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case check := <-checks:
			inspect(check)
		case event := <-updates:
			if event.Instance != instance || snapshot.State != "ready" {
				continue
			}
			if event.Source == RuntimeVersion && event.Err == nil {
				snapshot.RunningVersion = event.Snapshot.RunningVersion
			}
			event.Snapshot = snapshot
			event.Installation = identity.installation
			event.Snapshot.ObservedAt = event.ObservedAt
			emit(event)
		}
	}
}

func (a *App) watchRuntime(ctx context.Context, checks chan<- runtimeInspection, versions <-chan runtimeVersionCheck) {
	var version runtimeVersionCheck
	var readWait time.Duration
	for ctx.Err() == nil {
		current := a.inspectRuntimeSession(ctx, version, readWait)
		readWait = 0
		// On a slow disk a stopped core's binary verification can hold
		// the lock longer than the polling interval. Leave at least as
		// much time for foreground work, capped to keep restart detection
		// responsive. ObservedAt excludes time spent waiting for the lock.
		delay := time.Second
		s := &current.snapshot
		inspection := time.Since(s.ObservedAt)
		inactive := s.State == "stopped" && s.Service.State == "inactive" && serviceStopped(s.Service)
		if inactive {
			delay = min(3*time.Second, max(delay, inspection))
		}
		select {
		case checks <- current:
		case <-ctx.Done():
			return
		}
		select {
		case version = <-versions:
		case <-time.After(delay):
			version = runtimeVersionCheck{}
		case <-ctx.Done():
			return
		}
		// A slow version confirmation can queue between two foreground
		// ownership checks just like a timer-driven poll. Give both
		// paths the same opportunity to yield before taking the lock.
		switch {
		case (inactive || s.State == "ready" || s.State == "unavailable") && inspection > time.Second:
			// The same slow read can also time out. A recovery snapshot
			// needs the same chance to reacquire the lock as a selection.
			// A write may have started a previously stopped service.
			// A snapshot or selection must recheck ownership
			// after talking to the controller. Bound that extra wait.
			readWait = min(inspection, 2*time.Second)
			a.yieldRuntimePoll(ctx)
		case s.State == "uninstalled":
			a.yieldRuntimePoll(ctx)
		}
	}
}

// Let another command start its follow-up read.
func (a *App) yieldRuntimePoll(ctx context.Context) {
	// The optional probe can open the existing instance lock. The
	// authoritative inspection below still checks the path itself.
	if a.systemService() != nil && trustedRootAncestors(a.Home) != nil {
		return
	}
	// Allow for a write followed by its read, or preparation followed
	// by installation. Stop at the first empty queue.
	for range 2 {
		queued := store.YieldToWriters(ctx, a.Home)
		if !queued || a.sourceRecheck.Load() != nil {
			return
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return
		}
	}
}

// One scheduling opportunity to acquire the lock. This is never a
// sleep in the foreground or a replacement for a source check.
const nodeHandoff = 100 * time.Millisecond

// A periodic inspection can queue during either half of a selection.
// Give each controller read one bounded chance to recheck its source.
// One committed selection can hand off to the dashboard. Further writes
// cannot keep the same poll from running, and all waits release the lock.
func (a *App) lockedRuntimePoll(ctx context.Context, wait time.Duration, inspect func(context.Context) error) error {
	if wait == 0 {
		return a.locked(ctx, func() error { return inspect(ctx) })
	}
	var waited, handedOff, interrupted bool
	for {
		var delay time.Duration
		var done <-chan struct{}
		err := a.locked(ctx, func() error {
			if gap := time.Until(a.nodeReadUntil); !handedOff && gap > 0 {
				handedOff, waited = true, false
				delay = gap
				return nil
			}
			// Publish before checking the pending operation to avoid a gap
			// between the lock acquisition and the first file read.
			verify := ctx
			if !interrupted && !waited {
				read, cancel := context.WithCancel(ctx)
				defer cancel()
				a.cancelPollRead.Store(&cancel)
				defer a.cancelPollRead.Store(nil)
				verify = read
			}
			if pending := a.sourceRecheck.Load(); !waited && pending != nil {
				waited = true
				done, delay = pending.done, wait
				return nil
			}
			err := inspect(verify)
			if err == context.Canceled && verify.Err() == context.Canceled && ctx.Err() == nil {
				// Let the selector acquire the lock for its first check.
				// On the next attempt allow the normal bounded wait for its
				// controller request, but do not interrupt verification again.
				interrupted = true
				delay = min(wait, nodeHandoff)
				return nil
			}
			return err
		})
		if err != nil || delay == 0 {
			return err
		}
		select {
		case <-done:
		case <-time.After(delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

const (
	runtimePollTimeout   = 8 * time.Second
	runtimeFileAllowance = 4 * time.Second
	runtimePollLimit     = 2 * runtimePollTimeout
)

// A slow local read can use most of the inspection budget before the first
// manager command. Credit only time actually spent on that read. Neither
// the lock wait nor a slow manager can buy another extension.
func (files runtimeFiles) pollDeadline() time.Time {
	end := files.started.Add(runtimePollTimeout)
	if cost := time.Since(files.started); cost > time.Second {
		// Ordinarily add at most four seconds. If verification alone
		// would exhaust that budget, leave up to two seconds for the
		// service to reply, still within the hard limit.
		budget := runtimePollTimeout + min(cost, runtimeFileAllowance)
		budget = max(budget, cost+2*time.Second)
		end = files.started.Add(min(budget, runtimePollLimit))
	}
	return end
}

// inspectRuntimeSession is the only periodic service inspection for all four
// readers. No controller response or WebSocket read happens under the lock.
func (a *App) inspectRuntimeSession(ctx context.Context, version runtimeVersionCheck, readWait time.Duration) runtimeInspection {
	var current runtimeInspection
	var versionErr error
	err := a.lockedRuntimePoll(ctx, readWait, func(verify context.Context) error {
		// A foreground operation can legitimately hold the application lock
		// longer than an inspection timeout. Waiting for it does not invalidate
		// the independently flowing subscriptions. Bound only the inspection
		// itself; session cancellation still interrupts the lock wait.
		fileCtx, stop := context.WithTimeout(verify, runtimePollLimit)
		files := a.runtimeFilesLocked(fileCtx)
		stop()
		checkCtx, cancel := context.WithDeadline(ctx, files.pollDeadline())
		defer cancel()
		var err error
		current.snapshot, current.client, current.identity, err = a.inspectRuntimeFilesLocked(checkCtx, files)
		if err == nil && version.result != nil {
			if current.snapshot.State != "ready" || current.identity != version.expected {
				versionErr = diag.New("diagnostic.runtime.changed", "Core changed while observing runtime; reconnecting")
			} else {
				// A preference write failure belongs to the version worker.
				// The independently verified service can still be healthy.
				versionErr = a.markHasRunLocked(checkCtx)
			}
		}
		return err
	})
	if err != nil {
		// Account for time spent on a failed check too. If acquiring
		// the lock failed, no observation has started yet.
		at := current.snapshot.ObservedAt
		if at.IsZero() {
			at = time.Now()
		}
		current.snapshot = RuntimeSnapshot{State: "unavailable", ObservedAt: at,
			Error: "Managed service ownership is unavailable; retrying runtime monitoring", Diagnostic: err}
		versionErr = err
	}
	if version.result != nil {
		version.result <- versionErr
	}
	if current.snapshot.State != "ready" {
		return runtimeInspection{snapshot: current.snapshot}
	}
	return current
}

func confirmRuntimeVersion(ctx context.Context, versions chan<- runtimeVersionCheck, expected runtimeIdentity) error {
	// A process change cancels and joins old readers. Neither side may have
	// to wait for that reader to receive a reply after cancellation.
	req := runtimeVersionCheck{expected: expected, result: make(chan error, 1)}
	select {
	case versions <- req:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-req.result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *App) startRuntimeStreams(ctx context.Context, client controller.Client, snapshot RuntimeSnapshot, identity runtimeIdentity, instance uint64, updates chan<- RuntimeEvent, versions chan<- runtimeVersionCheck) *runtimeStreams {
	streamCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var wg sync.WaitGroup
	send := func(event RuntimeEvent) {
		event.Instance = instance
		event.ObservedAt = time.Now()
		event.Snapshot = snapshot
		select {
		case updates <- event:
		case <-streamCtx.Done():
		}
	}
	start := func(source RuntimeSource, read func(context.Context, controller.Client, func(RuntimeEvent)) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			attempt := 0
			for streamCtx.Err() == nil {
				connection := client
				var connectedAt time.Time
				connection.StreamReady = func() {
					connectedAt = time.Now()
					send(RuntimeEvent{Source: source, Connected: true})
				}
				err := read(streamCtx, connection, func(event RuntimeEvent) {
					attempt = 0
					send(event)
				})
				if streamCtx.Err() != nil {
					return
				}
				// A quiet log stream can be healthy without producing records. A
				// short accept/close loop still keeps its exponential backoff.
				if !connectedAt.IsZero() && time.Since(connectedAt) >= 30*time.Second {
					attempt = 0
				}
				if err == nil {
					err = errors.New("Mihomo runtime stream ended; reconnecting")
				}
				send(RuntimeEvent{Source: source, Err: err})
				timer := time.NewTimer(runtimeRetryDelay(attempt))
				attempt = min(5, attempt+1)
				select {
				case <-streamCtx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}
	start(RuntimeTraffic, func(ctx context.Context, client controller.Client, emit func(RuntimeEvent)) error {
		return client.StreamTraffic(ctx, func(value controller.Traffic) { emit(RuntimeEvent{Source: RuntimeTraffic, Traffic: &value}) })
	})
	start(RuntimeMemory, func(ctx context.Context, client controller.Client, emit func(RuntimeEvent)) error {
		return client.StreamMemory(ctx, func(value uint64) { emit(RuntimeEvent{Source: RuntimeMemory, Memory: &value}) })
	})
	start(RuntimeConnections, func(ctx context.Context, client controller.Client, emit func(RuntimeEvent)) error {
		return client.StreamConnections(ctx, func(value controller.ConnectionSnapshot) {
			emit(RuntimeEvent{Source: RuntimeConnections, Connections: &value})
		})
	})
	start(RuntimeLogs, func(ctx context.Context, client controller.Client, emit func(RuntimeEvent)) error {
		return client.StreamLogs(ctx, func(value controller.LogEntry) { emit(RuntimeEvent{Source: RuntimeLogs, Log: &value}) })
	})
	// This worker retries failed version handshakes, then stays finished for the
	// lifetime of the core instance. It never gates the metric readers.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for attempt := 0; streamCtx.Err() == nil; attempt++ {
			version, err := client.Version(streamCtx)
			if err == nil {
				err = confirmRuntimeVersion(streamCtx, versions, identity)
			}
			if streamCtx.Err() != nil {
				return
			}
			event := RuntimeEvent{Source: RuntimeVersion, Instance: instance, ObservedAt: time.Now(), Snapshot: snapshot, Err: err}
			event.Snapshot.RunningVersion = version
			select {
			case updates <- event:
			case <-streamCtx.Done():
				return
			}
			if err == nil {
				return
			}
			timer := time.NewTimer(runtimeRetryDelay(attempt))
			select {
			case <-streamCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
	go func() { wg.Wait(); close(done) }()
	return &runtimeStreams{cancel: cancel, done: done}
}
