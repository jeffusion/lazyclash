package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/store"
	"github.com/nelvko/lazyclash/internal/testutil"
)

func runtimeWebSocket(t *testing.T, w http.ResponseWriter, r *http.Request) *websocket.Conn {
	t.Helper()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		t.Error(err)
		return nil
	}
	return conn
}

func writeRuntimeWebSocket(t *testing.T, conn *websocket.Conn, value any) bool {
	t.Helper()
	raw, err := json.Marshal(value)
	testutil.NoError(t, err)
	return conn.Write(context.Background(), websocket.MessageText, raw) == nil
}

func readRuntimeEvent(t *testing.T, events <-chan RuntimeEvent) RuntimeEvent {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(4 * time.Second):
		t.Fatal("runtime event did not arrive")
		return RuntimeEvent{}
	}
}

func runRuntimeStream(t *testing.T, a *App) (<-chan RuntimeEvent, context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	events := make(chan RuntimeEvent, 256)
	done := make(chan error, 1)
	go func() {
		done <- a.StreamRuntime(ctx, func(event RuntimeEvent) {
			select {
			case events <- event:
			case <-ctx.Done():
			}
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("runtime stream did not release its readers")
		}
	})
	return events, cancel, done
}

func TestStreamRuntimeSourcesAdvanceIndependentlyAndVersionIsCached(t *testing.T) {
	a, svc := installedApp(t)
	var inspections atomic.Int32
	a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
		inspections.Add(1)
		return service.Status{Active: true, State: "active", PID: 101}, ctx.Err()
	}}
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	counts := map[string]*atomic.Int32{}
	for _, path := range []string{"/version", "/traffic", "/memory", "/connections", "/logs"} {
		counts[path] = new(atomic.Int32)
	}
	monitorFixture(t, a, func(w http.ResponseWriter, r *http.Request) {
		count := counts[r.URL.Path]
		if count == nil {
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			return
		}
		count.Add(1)
		if r.URL.Path == "/version" {
			select {
			case <-release:
				fmt.Fprint(w, `{"version":"v1.19.33"}`)
			case <-r.Context().Done():
			}
			return
		}
		conn := runtimeWebSocket(t, w, r)
		if conn == nil {
			return
		}
		defer conn.CloseNow()
		closed := conn.CloseRead(r.Context())
		switch r.URL.Path {
		case "/traffic":
			for index := 1; index <= 3; index++ {
				if !writeRuntimeWebSocket(t, conn, map[string]int{"up": index, "down": index * 2, "upTotal": index * 10, "downTotal": index * 20}) {
					return
				}
			}
		case "/memory":
			writeRuntimeWebSocket(t, conn, map[string]int{"inuse": 0})
			select {
			case <-release:
				writeRuntimeWebSocket(t, conn, map[string]int{"inuse": 65536})
			case <-closed.Done():
				return
			}
		case "/connections":
			writeRuntimeWebSocket(t, conn, map[string]any{"uploadTotal": 10, "downloadTotal": 20, "memory": 0, "connections": []any{}})
		case "/logs":
			writeRuntimeWebSocket(t, conn, map[string]string{"type": "info", "payload": "observed a live event"})
		}
		<-closed.Done()
	})
	events, cancel, _ := runRuntimeStream(t, a)
	first := readRuntimeEvent(t, events)
	if first.Source != RuntimeStatus || first.Instance == 0 || first.Snapshot.State != "ready" {
		t.Fatalf("initial status did not precede every reader: %+v", first)
	}
	traffic := 0
	for traffic < 3 {
		event := readRuntimeEvent(t, events)
		if event.Instance != first.Instance || event.ObservedAt.IsZero() {
			t.Fatalf("source lost its independent timestamp or identity: %+v", event)
		}
		if event.Memory != nil || event.Source == RuntimeVersion {
			t.Fatal("slow source was published before its fixture released it")
		}
		if event.Source == RuntimeTraffic && event.Traffic != nil {
			traffic++
			if event.Traffic == nil || event.Traffic.Up != int64(traffic) {
				t.Fatal("traffic stream dropped or reordered a frame")
			}
		}
	}
	releaseOnce.Do(func() { close(release) })
	gotMemory, gotVersion := false, false
	for !gotMemory || !gotVersion {
		event := readRuntimeEvent(t, events)
		if event.Source == RuntimeMemory && event.Err == nil {
			gotMemory = event.Memory != nil && *event.Memory == 65536
		}
		if event.Source == RuntimeVersion && event.Err == nil {
			gotVersion = event.Snapshot.RunningVersion == "v1.19.33"
		}
	}
	// A reload and subsequent status checks must advance the snapshot,
	// not reconnect healthy streams or request the same version again.
	next := switchRuntimeGeneration(t, a)
	deadline := time.After(4 * time.Second)
	reloaded := false
	for !reloaded || inspections.Load() < 4 {
		select {
		case event := <-events:
			if event.Instance != first.Instance {
				t.Fatal("configuration generation change replaced the runtime session")
			}
			if event.Source == RuntimeStatus && event.Snapshot.Generation == next {
				reloaded = true
			}
		case <-deadline:
			t.Fatal("runtime inspections did not observe the hot reload")
		}
	}
	for path, count := range counts {
		if count.Load() != 1 {
			t.Errorf("%s opened %d requests for one instance", path, count.Load())
		}
	}
	if checks := inspections.Load(); checks < 4 || checks > 5 {
		t.Fatalf("ownership checks were duplicated per endpoint: %d", checks)
	}
	cancel()
}

func TestStreamRuntimeReconnectsOnlyFailedSource(t *testing.T) {
	a, _ := runningApp(t)
	var traffic, memory, connections, logs, versions atomic.Int32
	monitorFixture(t, a, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			versions.Add(1)
			fmt.Fprint(w, `{"version":"v1.19.33"}`)
			return
		}
		conn := runtimeWebSocket(t, w, r)
		if conn == nil {
			return
		}
		defer conn.CloseNow()
		closed := conn.CloseRead(r.Context())
		switch r.URL.Path {
		case "/traffic":
			query := traffic.Add(1)
			writeRuntimeWebSocket(t, conn, map[string]int32{"up": query, "down": query, "upTotal": query, "downTotal": query})
			if query == 1 {
				return
			}
		case "/memory":
			memory.Add(1)
			writeRuntimeWebSocket(t, conn, map[string]int{"inuse": 0})
			writeRuntimeWebSocket(t, conn, map[string]int{"inuse": 10})
		case "/connections":
			connections.Add(1)
			writeRuntimeWebSocket(t, conn, map[string]any{"uploadTotal": 0, "downloadTotal": 0, "connections": []any{}})
		case "/logs":
			logs.Add(1)
		}
		<-closed.Done()
	})
	events, cancel, _ := runRuntimeStream(t, a)
	var instance uint64
	gotGap, gotRecovery := false, false
	for !gotRecovery {
		event := readRuntimeEvent(t, events)
		if event.Source == RuntimeStatus {
			instance = event.Instance
		}
		if event.Source != RuntimeTraffic {
			continue
		}
		if event.Instance != instance {
			t.Fatal("endpoint reconnect changed core instance")
		}
		gotGap = gotGap || event.Err != nil
		gotRecovery = event.Traffic != nil && event.Traffic.Up == 2
	}
	if !gotGap || traffic.Load() != 2 || memory.Load() != 1 || connections.Load() != 1 || logs.Load() != 1 || versions.Load() != 1 {
		t.Fatalf("reconnect restarted unrelated readers: traffic=%d memory=%d connections=%d logs=%d versions=%d gap=%t", traffic.Load(), memory.Load(), connections.Load(), logs.Load(), versions.Load(), gotGap)
	}
	cancel()
}

func TestStreamRuntimeProcessChangeJoinsOldReadersBeforeNewInstance(t *testing.T) {
	for _, nextPID := range []int32{202, 101} {
		t.Run(fmt.Sprintf("next-pid-%d", nextPID), func(t *testing.T) {
			a, svc := installedApp(t)
			var changedProcess atomic.Bool
			a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
				pid, started := 101, uint64(100)
				if changedProcess.Load() {
					pid, started = int(nextPID), 200
				}
				return service.Status{Active: true, State: "active", PID: pid, StartTimestampMonotonic: started}, ctx.Err()
			}}
			var active, opened, versions atomic.Int32
			monitorFixture(t, a, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/version" {
					versions.Add(1)
					fmt.Fprint(w, `{"version":"v1.19.33"}`)
					return
				}
				conn := runtimeWebSocket(t, w, r)
				if conn == nil {
					return
				}
				defer conn.CloseNow()
				closed := conn.CloseRead(r.Context())
				active.Add(1)
				opened.Add(1)
				defer active.Add(-1)
				if r.URL.Path == "/traffic" {
					value := 100
					if changedProcess.Load() {
						value = 200
					}
					writeRuntimeWebSocket(t, conn, map[string]int{"up": value, "down": value, "upTotal": value, "downTotal": value})
				}
				<-closed.Done()
			})
			events, cancel, _ := runRuntimeStream(t, a)
			var initial uint64
			gotTraffic, gotVersion := false, false
			for !gotTraffic || !gotVersion {
				event := readRuntimeEvent(t, events)
				if event.Source == RuntimeStatus {
					initial = event.Instance
				}
				if event.Source == RuntimeTraffic && event.Traffic != nil {
					gotTraffic = true
				}
				if event.Source == RuntimeVersion && event.Err == nil {
					gotVersion = true
				}
			}
			changedProcess.Store(true)
			changed := false
			for {
				event := readRuntimeEvent(t, events)
				if event.Source == RuntimeStatus && event.Instance > initial {
					if event.Snapshot.Service.PID != int(nextPID) || event.Snapshot.Service.StartTimestampMonotonic != 200 {
						t.Fatalf("new instance did not describe the new process: %+v", event)
					}
					changed = true
				}
				if !changed {
					continue
				}
				if event.Instance <= initial {
					t.Fatal("old reader event survived instance invalidation")
				}
				if event.Source == RuntimeTraffic && event.Traffic != nil {
					if event.Traffic.Up != 200 {
						t.Fatal("new instance retained old traffic")
					}
					break
				}
			}
			deadline := time.Now().Add(time.Second)
			for (opened.Load() < 8 || versions.Load() < 2 || active.Load() != 4) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if opened.Load() != 8 || active.Load() != 4 || versions.Load() != 2 {
				t.Fatalf("old readers or version cache survived restart: open=%d active=%d version=%d", opened.Load(), active.Load(), versions.Load())
			}
			cancel()
		})
	}
}

func TestStreamRuntimeSlowInspectionLeavesTimeForGeoActions(t *testing.T) {
	a, svc := installedApp(t)
	a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
		// A slow binary verification can outlast the watcher interval.
		time.Sleep(1500 * time.Millisecond)
		return service.Status{State: "inactive"}, ctx.Err()
	}}
	synctest.Test(t, func(t *testing.T) {
		events, _, _ := runRuntimeStream(t, a)
		if event := readRuntimeEvent(t, events); event.Snapshot.State != "stopped" {
			t.Fatalf("first inspection: %+v", event)
		}
		synctest.Wait()
		// The old one-second timer started another 1.5s inspection here.
		time.Sleep(1200 * time.Millisecond)
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		if _, err := a.GeoInventory(ctx); err != nil {
			t.Fatalf("foreground GEO inventory blocked after a slow inspection: %v", err)
		}
		if event := readRuntimeEvent(t, events); event.Snapshot.State != "stopped" {
			t.Fatalf("next inspection: %+v", event)
		}
	})
}

func TestStreamRuntimeYieldsToReadAfterWrite(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		prepare     bool
	}{
		{"profile", "stopped", false},
		{"install", "uninstalled", false},
		{"prepare then install", "uninstalled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, svc := installedApp(t)
			installation := filepath.Join(a.Home, "installation")
			staged := filepath.Join(a.Home, "pending")
			if tc.state == "uninstalled" {
				testutil.NoError(t, os.Rename(installation, staged))
			}
			a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
				time.Sleep(1500 * time.Millisecond)
				return service.Status{State: "inactive"}, ctx.Err()
			}}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				checks := make(chan runtimeInspection)
				go a.watchRuntime(ctx, checks, nil)
				if first := <-checks; first.snapshot.State != tc.state {
					t.Fatalf("initial inspection: %+v", first.snapshot)
				}
				if tc.prepare {
					// The real TUI can obtain a plan and start installation
					// within one foreground handoff window.
					release, err := store.Lock(ctx, a.Home)
					testutil.NoError(t, err)
					time.Sleep(2 * time.Second)
					release()
					time.Sleep(50 * time.Millisecond)
				}
				// Publishing the installation or a profile spans a polling deadline.
				// The same foreground operation then reads the committed state.
				unlock, err := store.Lock(ctx, a.Home)
				if err != nil {
					t.Fatal(err)
				}
				time.Sleep(2 * time.Second)
				if tc.state == "uninstalled" {
					testutil.NoError(t, os.Rename(staged, installation))
				}
				start := time.Now()
				unlock()
				synctest.Wait()
				if _, err := a.Snapshot(ctx); err != nil {
					t.Fatal(err)
				}
				if elapsed := time.Since(start); elapsed != 1500*time.Millisecond {
					t.Fatalf("foreground read queued behind a periodic inspection for %v", elapsed-1500*time.Millisecond)
				}
				// Even if the poll yielded to the read itself, no more
				// than one final handoff window remains after it.
				next := <-checks
				if elapsed := time.Since(start); next.snapshot.State != "stopped" || elapsed < 3*time.Second || elapsed > 3100*time.Millisecond {
					t.Fatalf("periodic check did not resume: %+v after %v", next.snapshot, time.Since(start))
				}
			})
		})
	}
}

func TestStreamRuntimePreservesActiveReadback(t *testing.T) {
	for _, state := range []string{"ready", "stopped"} {
		t.Run(state, func(t *testing.T) {
			checkActiveReadback(t, state, false, false)
		})
	}
	t.Run("version", func(t *testing.T) {
		checkActiveReadback(t, "ready", true, false)
	})
	t.Run("prepare and commit", func(t *testing.T) {
		checkActiveReadback(t, "ready", false, true)
	})
}

func checkActiveReadback(t *testing.T, initial string, confirmVersion, prepare bool) {
	t.Setenv("XDG_CURRENT_DESKTOP", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	a, svc := runningApp(t)
	const cost = 3 * time.Second
	const query = 1700 * time.Millisecond
	running := initial == "ready"
	a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
		select {
		case <-time.After(cost):
			if !running {
				return service.Status{State: "inactive"}, nil
			}
			return service.Status{State: "active", Active: true, PID: 101}, nil
		case <-ctx.Done():
			return service.Status{}, ctx.Err()
		}
	}}
	serveConfigReadback(a, `{"mode":"rule","tun":{"enable":false},"mixed-port":18789}`)
	previous := a.HTTP.Transport
	a.HTTP = &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/version" {
			time.Sleep(query)
		}
		return previous.RoundTrip(r)
	})}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		checks := make(chan runtimeInspection, 4)
		versions := make(chan runtimeVersionCheck)
		done := make(chan struct{})
		go func() {
			defer close(done)
			a.watchRuntime(ctx, checks, versions)
		}()
		defer func() {
			cancel()
			<-done
		}()
		first := <-checks
		if first.snapshot.State != initial {
			t.Fatalf("first status: %s", first.snapshot.State)
		}
		var confirmed chan error
		start := time.Now()
		if confirmVersion {
			// The first ready heartbeat starts version and snapshot reads
			// together. The version can return during the first check.
			confirmed = make(chan error, 1)
			go func() {
				time.Sleep(100 * time.Millisecond)
				confirmed <- confirmRuntimeVersion(ctx, versions, first.identity)
			}()
		} else {
			if prepare {
				// Selecting a node checks membership between two locked
				// phases. The watcher can have yielded to both by the time
				// the foreground snapshot starts.
				release, err := store.Lock(ctx, a.Home)
				testutil.NoError(t, err)
				time.Sleep(2 * time.Second)
				release()
				time.Sleep(50 * time.Millisecond)
			}
			// A listener change or startup spans a polling deadline.
			unlock, err := store.Lock(ctx, a.Home)
			testutil.NoError(t, err)
			time.Sleep(4 * time.Second)
			running = true
			start = time.Now()
			unlock()
			synctest.Wait()
		}
		read, stop := context.WithTimeout(ctx, 8*time.Second)
		defer stop()
		s, err := a.Snapshot(read)
		if err != nil || !s.Service.Active || s.APIError != "" || s.RunningVersion == "" {
			t.Fatalf("lost active settings after saving: %v", err)
		}
		if elapsed := time.Since(start); elapsed != 2*cost+query {
			t.Fatalf("readback took %v, want both ownership checks and one query", elapsed)
		}
		if confirmVersion {
			testutil.NoError(t, <-confirmed)
		}
		next := <-checks
		if initial == "ready" && next.identity != first.identity || next.snapshot.State != "ready" || time.Since(start) != 3*cost+query {
			t.Fatal("watcher did not recheck the service immediately after readback")
		}
	})
}

func TestStreamRuntimeBoundedReadbackWait(t *testing.T) {
	for _, quit := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%t", quit), func(t *testing.T) {
			a, svc := runningApp(t)
			const cost = 2500 * time.Millisecond
			a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
				time.Sleep(cost)
				return service.Status{State: "active", Active: true, PID: 101}, ctx.Err()
			}}
			synctest.Test(t, func(t *testing.T) {
				stalled := make(chan struct{})
				a.HTTP = &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/version" {
						close(stalled)
					}
					<-r.Context().Done()
					return nil, r.Context().Err()
				})}
				ctx, cancel := context.WithCancel(t.Context())
				checks := make(chan runtimeInspection, 1)
				done := make(chan struct{})
				go func() {
					defer close(done)
					a.watchRuntime(ctx, checks, nil)
				}()
				defer func() {
					cancel()
					<-done
				}()
				<-checks
				read, stop := context.WithCancel(t.Context())
				readDone := make(chan struct{})
				go func() {
					defer close(readDone)
					_, _ = a.Snapshot(read)
				}()
				defer func() {
					stop()
					<-readDone
				}()
				<-stalled
				synctest.Wait()
				start := time.Now()
				if quit {
					cancel()
					<-done
					if !time.Now().Equal(start) {
						t.Fatal("cancellation waited for the controller")
					}
					return
				}
				next := <-checks
				if next.snapshot.State != "ready" || next.snapshot.ObservedAt.Sub(start) != 2*time.Second {
					t.Fatalf("service poll did not resume during stalled read after %v", next.snapshot.ObservedAt.Sub(start))
				}
			})
		})
	}
}

func TestStreamRuntimeInspectionDelayOnlyBacksOffWhileInactive(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status service.Status
		cost   time.Duration
		wait   time.Duration
	}{
		{"fast", service.Status{State: "inactive"}, 10 * time.Millisecond, time.Second},
		{"slow", service.Status{State: "inactive"}, 1600 * time.Millisecond, 1600 * time.Millisecond},
		{"bounded", service.Status{State: "inactive"}, 6 * time.Second, 3 * time.Second},
		{"starting", service.Status{State: "activating"}, 2 * time.Second, time.Second},
		{"running", service.Status{State: "active", Active: true, PID: 101}, 2 * time.Second, time.Second},
		{"failed", service.Status{State: "failed"}, 2 * time.Second, time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, svc := installedApp(t)
			a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
				time.Sleep(tc.cost)
				return tc.status, ctx.Err()
			}}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				checks := make(chan runtimeInspection)
				go a.watchRuntime(ctx, checks, nil)
				first := <-checks
				next := <-checks
				elapsed := next.snapshot.ObservedAt.Sub(first.snapshot.ObservedAt)
				if elapsed != tc.cost+tc.wait {
					t.Fatalf("between inspection starts: got %v, want %v", elapsed, tc.cost+tc.wait)
				}
			})
		})
	}
}

func TestRuntimeVersionCheckRestartsInspectionInterval(t *testing.T) {
	a, svc := installedApp(t)
	var inspections atomic.Int32
	a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
		if inspections.Add(1) == 2 {
			time.Sleep(1500 * time.Millisecond)
		}
		return service.Status{State: "active", Active: true, PID: 101}, ctx.Err()
	}}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		checks, versions := make(chan runtimeInspection, 1), make(chan runtimeVersionCheck)
		go a.watchRuntime(ctx, checks, versions)
		first := <-checks
		testutil.NoError(t, confirmRuntimeVersion(ctx, versions, first.identity))
		confirmed := <-checks
		if confirmed.identity != first.identity || confirmed.snapshot.State != "ready" {
			t.Fatal("version confirmation did not publish its own inspection")
		}
		start := time.Now()
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		if inspections.Load() != 2 {
			t.Fatal("periodic inspection competed with the slow version confirmation")
		}
		testutil.NoError(t, a.SetGuideDismissed(ctx, true))
		<-checks
		if elapsed := time.Since(start); elapsed != time.Second {
			t.Fatalf("first periodic inspection after confirmation took %v", elapsed)
		}
	})
}

func TestRuntimeVersionCheckRejectsReusedPID(t *testing.T) {
	a, svc := installedApp(t)
	var started atomic.Uint64
	a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
		return service.Status{State: "active", Active: true, PID: 101, StartTimestampMonotonic: started.Add(1)}, ctx.Err()
	}}
	first := a.inspectRuntimeSession(t.Context(), runtimeVersionCheck{}, 0)
	req := runtimeVersionCheck{expected: first.identity, result: make(chan error, 1)}
	next := a.inspectRuntimeSession(t.Context(), req, 0)
	if err := <-req.result; err == nil || next.snapshot.State != "ready" || first.identity == next.identity {
		t.Fatal("a replaced process supplied the version of the next instance")
	}
	prefs, err := a.ReadPreferences(t.Context())
	if err != nil || prefs.HasRun {
		t.Fatalf("stale version established first run: hasRun=%v, err=%v", prefs.HasRun, err)
	}
}

func TestRuntimeVersionCheckCancellationDoesNotStrandWatcher(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		versions := make(chan runtimeVersionCheck)
		done := make(chan error, 1)
		go func() { done <- confirmRuntimeVersion(ctx, versions, runtimeIdentity{}) }()
		req := <-versions
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("version reader did not stop: %v", err)
		}
		select {
		case req.result <- nil:
		default:
			t.Fatal("watcher blocked on a canceled reader")
		}
	})
}

func TestStreamRuntimeQuietReadersReleaseTheServiceActionLock(t *testing.T) {
	a, svc := installedApp(t)
	var running atomic.Bool
	running.Store(true)
	a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
		state := "inactive"
		pid := 0
		if running.Load() {
			state = "active"
			pid = 101
		}
		return service.Status{Active: running.Load(), State: state, PID: pid}, ctx.Err()
	}}
	svc.actionHook = func(ctx context.Context, action string) error {
		if action == "stop" {
			running.Store(false)
		}
		return ctx.Err()
	}
	opened := make(chan struct{}, 4)
	closed := make(chan struct{}, 4)
	monitorFixture(t, a, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			fmt.Fprint(w, `{"version":"v1.19.33"}`)
			return
		}
		conn := runtimeWebSocket(t, w, r)
		if conn == nil {
			return
		}
		defer conn.CloseNow()
		opened <- struct{}{}
		<-conn.CloseRead(r.Context()).Done()
		closed <- struct{}{}
	})
	events, cancel, _ := runRuntimeStream(t, a)
	for range 4 {
		select {
		case <-opened:
		case <-time.After(time.Second):
			t.Fatal("runtime source did not connect")
		}
	}
	stopCtx, stop := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer stop()
	if err := a.Control(stopCtx, "stop"); err != nil {
		t.Fatalf("quiet realtime readers held the service action lock: %v", err)
	}
	for {
		event := readRuntimeEvent(t, events)
		if event.Source == RuntimeStatus && event.Snapshot.State == "stopped" {
			break
		}
	}
	for range 4 {
		select {
		case <-closed:
		case <-time.After(time.Second):
			t.Fatal("stopped service retained a live reader")
		}
	}
	cancel()
}

func TestStreamRuntimeContinuesFramesWhileOwnershipCheckWaitsForTheActionLock(t *testing.T) {
	a, _ := runningApp(t)
	var subscriptions atomic.Int32
	monitorFixture(t, a, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			fmt.Fprint(w, `{"version":"v1.19.33"}`)
			return
		}
		conn := runtimeWebSocket(t, w, r)
		if conn == nil {
			return
		}
		defer conn.CloseNow()
		subscriptions.Add(1)
		closed := conn.CloseRead(r.Context())
		if r.URL.Path == "/logs" {
			<-closed.Done()
			return
		}
		var payload any
		switch r.URL.Path {
		case "/traffic":
			payload = map[string]int{"up": 1, "down": 2, "upTotal": 10, "downTotal": 20}
		case "/memory":
			writeRuntimeWebSocket(t, conn, map[string]int{"inuse": 0})
			payload = map[string]int{"inuse": 65536}
		case "/connections":
			payload = map[string]any{"uploadTotal": 10, "downloadTotal": 20, "connections": []any{}}
		}
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-closed.Done():
				return
			case <-ticker.C:
				if !writeRuntimeWebSocket(t, conn, payload) {
					return
				}
			}
		}
	})
	events, cancel, _ := runRuntimeStream(t, a)
	for event := readRuntimeEvent(t, events); event.Traffic == nil; event = readRuntimeEvent(t, events) {
	}
	unlock, err := store.Lock(t.Context(), a.Home)
	testutil.NoError(t, err)
	defer unlock()
	lockedAt := time.Now()
	// The shared ownership watcher runs after one second and has to wait for
	// this foreground operation's lock. Wait past the former eight-second
	// inspection deadline: a busy action must neither delay live frames nor
	// invalidate/rebuild the subscriptions.
	timeout := time.NewTimer(11 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case event := <-events:
			if event.Source == RuntimeStatus && event.Snapshot.State != "ready" {
				t.Fatalf("foreground lock wait invalidated healthy subscriptions: %+v", event)
			}
			if event.Traffic == nil || event.ObservedAt.Before(lockedAt.Add(9200*time.Millisecond)) {
				continue
			}
			if lag := time.Since(event.ObservedAt); lag > 150*time.Millisecond {
				t.Fatalf("pending ownership inspection delayed traffic by %s", lag)
			}
			if subscriptions.Load() != 4 {
				t.Fatalf("long foreground action rebuilt subscriptions: %d handshakes", subscriptions.Load())
			}
			cancel()
			return
		case <-timeout.C:
			t.Fatal("service inspection held up live frames while waiting for a foreground operation")
		}
	}
}

func TestStreamRuntimeUnavailableServiceDoesNotOpenControllerAndCancels(t *testing.T) {
	a, _ := installedApp(t)
	var queries atomic.Int32
	monitorFixture(t, a, func(w http.ResponseWriter, r *http.Request) { queries.Add(1); w.WriteHeader(500) })
	ctx, cancel := context.WithCancel(t.Context())
	var status RuntimeEvent
	err := a.StreamRuntime(ctx, func(event RuntimeEvent) { status = event; cancel() })
	if !errors.Is(err, context.Canceled) || status.Source != RuntimeStatus || status.Snapshot.State != "stopped" || queries.Load() != 0 {
		t.Fatalf("unavailable service opened controller or lost cancellation: %+v %v %d", status, err, queries.Load())
	}
}

func TestStreamRuntimeRemembersFirstRunOnlyAfterAuthenticatedAPIObservation(t *testing.T) {
	for _, authenticated := range []bool{false, true} {
		t.Run(fmt.Sprint(authenticated), func(t *testing.T) {
			a, _ := runningApp(t)
			before, err := a.ReadPreferences(t.Context())
			if err != nil || before.HasRun {
				t.Fatalf("fixture already remembered a running core: %+v %v", before, err)
			}
			monitorFixture(t, a, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/version" && authenticated {
					fmt.Fprint(w, `{"version":"v1.19.33"}`)
					return
				}
				w.WriteHeader(http.StatusBadGateway)
			})
			events, cancel, _ := runRuntimeStream(t, a)
			for {
				event := readRuntimeEvent(t, events)
				if event.Source != RuntimeVersion {
					continue
				}
				if (event.Err == nil) != authenticated {
					t.Fatalf("unexpected version authentication outcome: %+v", event)
				}
				break
			}
			after, err := a.ReadPreferences(t.Context())
			if err != nil || after.HasRun != authenticated {
				t.Fatalf("service active state replaced actual API observation: hasRun=%t want=%t err=%v", after.HasRun, authenticated, err)
			}
			cancel()
		})
	}
}

func TestStreamRuntimeExternalControllerRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
	}{{"recheck", false}, {"cancel", true}} {
		t.Run(tc.name, func(t *testing.T) {
			a, svc := runningApp(t)
			const cost = 2100 * time.Millisecond
			a.Service = monitorService{Services: svc, inspect: func(ctx context.Context) (service.Status, error) {
				time.Sleep(cost)
				return service.Status{State: "active", Active: true, PID: 101}, ctx.Err()
			}}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				checks := make(chan runtimeInspection, 1)
				stopped := make(chan struct{})
				go func() { defer close(stopped); a.watchRuntime(ctx, checks, nil) }()
				defer func() { cancel(); <-stopped }()
				if initial := (<-checks).snapshot; initial.State != "ready" {
					t.Fatal(initial.State)
				}
				// A separate process uses the same flock without joining our channel queue.
				release, err := store.LockFile(ctx, a.Home, ".lock")
				testutil.NoError(t, err)
				time.Sleep(cost)
				if tc.cancel {
					begin := time.Now()
					cancel()
					<-stopped
					release()
					if time.Since(begin) != 0 {
						t.Fatal("waited for another command on exit")
					}
					return
				}
				release()
				// The foreground operation contacts the controller without the lock
				// before reacquiring it to verify ownership.
				time.Sleep(45 * time.Millisecond)
				start := time.Now()
				release, err = store.LockFile(ctx, a.Home, ".lock")
				testutil.NoError(t, err)
				wait := time.Since(start)
				time.Sleep(cost)
				release()
				next := (<-checks).snapshot
				if wait != 0 || next.State != "ready" || next.ObservedAt.Before(start.Add(cost)) || next.ObservedAt.After(start.Add(cost+150*time.Millisecond)) {
					t.Fatalf("foreground waited %v, periodic recheck started after %v (%s)", wait, next.ObservedAt.Sub(start), next.State)
				}
			})
		})
	}
}
