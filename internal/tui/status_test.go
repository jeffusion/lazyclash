package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/tui/pages/rules"
)

func TestRulesObservedStopUpdatesSharedStateAndPageStatus(t *testing.T) {
	b := &fakeBackend{snapshot: app.Snapshot{Installed: true, Service: service.Status{Active: true, State: "active"}}, rules: func(context.Context) (app.RuleSnapshot, error) {
		return app.RuleSnapshot{State: "stopped"}, nil
	}}
	m := ready(b)
	b.snapshot.Service = service.Status{State: "inactive"}
	m.width, m.height, m.page = 120, 32, "rules"
	m.rules.Active, m.rules.Pending, m.rules.Generation = true, true, 4
	m.rules.Source = rules.SourceOf(m.snapshot)
	var cmd tea.Cmd
	m, cmd = update(m, rules.ReadResult{Generation: 4, Snapshot: app.RuleSnapshot{State: "stopped"}})
	if cmd == nil {
		t.Fatal("stopped rules observation did not request shared core status")
	}
	m, cmd = update(m, cmd())
	if cmd == nil || !m.rules.Pending {
		t.Fatal("confirmed stopped process did not refresh its rules observation")
	}
	m, _ = update(m, cmd())
	if m.snapshot.Service.Active || !strings.Contains(ansi.Strip(m.screen), m.tr("rules.core_idle")) || !hasAction(m.targets, "core.start") {
		t.Fatal("Rules did not settle on its empty list after observing a stopped core")
	}
}

func TestLogFailureDoesNotInferStoppedServiceOrStartAnotherStatusWatcher(t *testing.T) {
	m := sessionLogsModel(t, &fakeBackend{})
	m.syncRuntime()
	primeLogRuntime(m)
	m.runtime.snapshot.Traffic = &controller.Traffic{Up: 12, Down: 34}
	generation := m.runtime.generation
	transition := m.acceptRuntimeEvent(app.RuntimeEvent{Source: app.RuntimeLogs, Instance: 1, ObservedAt: time.Now(), Err: errors.New("log stream interrupted")})
	if transition || m.statusCancel != nil || m.busy || !m.logs.Feed().Reconnecting || !m.runtime.active || !m.snapshot.Service.Active || m.runtime.snapshot.Traffic.Down != 34 {
		t.Fatal("a source failure invented a stopped process or duplicated the central status watcher")
	}
	if m.syncRuntime() != nil || m.runtime.generation != generation {
		t.Fatal("log failure replaced the shared session")
	}
	m.acceptRuntimeEvent(app.RuntimeEvent{Source: app.RuntimeStatus, Instance: 2, ObservedAt: time.Now(), Snapshot: app.RuntimeSnapshot{State: "stopped", Service: service.Status{State: "inactive"}}})
	if m.snapshot.Service.Active || m.runtime.snapshot.State != "stopped" || !m.runtime.active {
		t.Fatal("central status could not independently confirm a stopped process")
	}
}

func TestBufferedLogEventsCannotInventOrReplaceSystemdState(t *testing.T) {
	m := sessionLogsModel(t, &fakeBackend{})
	m.syncRuntime()
	m.acceptRuntimeEvent(app.RuntimeEvent{Source: app.RuntimeStatus, Instance: 1, ObservedAt: time.Now(), Snapshot: app.RuntimeSnapshot{State: "stopped", Service: service.Status{State: "inactive"}}})
	m.acceptRuntimeEvent(logSessionEvent("Buffered event from the owned core"))
	if m.snapshot.Service.Active || m.statusCancel != nil {
		t.Fatal("buffered log event invented a running process or started another ownership query")
	}
	m.acceptRuntimeEvent(app.RuntimeEvent{Source: app.RuntimeStatus, Instance: 2, ObservedAt: time.Now(), Snapshot: app.RuntimeSnapshot{State: "ready", Service: service.Status{Active: true, State: "active", PID: 4243}}})
	if !m.snapshot.Service.Active || m.snapshot.Service.State != "active" || m.snapshot.Service.PID != 4243 {
		t.Fatal("confirmed central state kept the old Stopped process")
	}
	before := m.logs.Reading().Retained
	m.acceptRuntimeEvent(logSessionEvent("Old process buffered event"))
	if m.logs.Reading().Retained != before || m.snapshot.Service.PID != 4243 {
		t.Fatal("old-instance log event entered the new process or changed systemd state")
	}
}

func TestQuietSharedStatusUpdatesTheHeaderWithoutWaitingForLogEvents(t *testing.T) {
	m := sessionLogsModel(t, &fakeBackend{})
	m.snapshot.Service = service.Status{State: "inactive"}
	m.syncRuntime()
	generation := m.runtime.generation
	m.acceptRuntimeEvent(app.RuntimeEvent{Source: app.RuntimeStatus, Instance: 1, ObservedAt: time.Now(), Snapshot: app.RuntimeSnapshot{State: "ready", Service: service.Status{Active: true, State: "active", PID: 4242}}})
	m.layout()
	if !m.snapshot.Service.Active || !m.runtime.active || m.runtime.generation != generation || m.logs.Reading().Retained != 0 {
		t.Fatal("quiet central status needed log data, replaced the session, or invented a record")
	}
}

func TestLateFullStatusReadCannotOverwriteForegroundOperation(t *testing.T) {
	m := sessionLogsModel(t, &fakeBackend{})
	m.snapshot.Service = service.Status{State: "inactive"}
	m.refreshCoreStatus()
	old := m.statusGeneration
	m.newJob("action")
	defer m.cancel()
	updated, _ := update(*m, coreStatusMsg{generation: old, snapshot: app.Snapshot{Installed: true, Service: service.Status{Active: true}}})
	*m = updated
	if m.snapshot.Service.Active {
		t.Fatal("late status read overwrote a newer foreground operation")
	}
}

func TestRulesRefreshAfterExternalStartReadsServiceBeforeRules(t *testing.T) {
	b := &fakeBackend{snapshot: app.Snapshot{Installed: true, Service: service.Status{State: "inactive"}}}
	m := ready(b)
	m.width, m.height, m.page = 120, 32, "rules"
	defer func() { m.rules.Stop(); m.stopCoreStatus(); m.stopRuntime() }()
	// The last stopped observation is settled. Startup in another
	// process is not yet visible to the watcher.
	m.rules.Source = rules.SourceOf(m.snapshot)
	m.rules.Active, m.rules.Received = true, true
	m.rules.Snapshot = app.RuleSnapshot{State: "stopped"}
	b.snapshot.Service = service.Status{Active: true, State: "active", PID: 101}
	b.snapshot.Source = app.ConfigSource{Installation: "current", PID: 101, Generation: "applied"}
	reads := 0
	b.rules = func(ctx context.Context) (app.RuleSnapshot, error) {
		reads++
		return app.RuleSnapshot{State: "ready", Source: b.snapshot.Source, Rules: sampleRules()}, ctx.Err()
	}
	m, cmd := update(m, key("g"))
	if cmd == nil || m.busy || m.statusCancel == nil || m.rules.Pending {
		t.Fatal("refresh used the stopped source or blocked navigation")
	}
	id := m.statusGeneration
	for _, press := range []tea.KeyPressMsg{key("g"), {Code: 'r', Mod: tea.ModCtrl}} {
		var extra tea.Cmd
		m, extra = update(m, press)
		if extra != nil || m.rules.Pending || m.statusGeneration != id || m.runtime.refreshNeeded {
			t.Fatal("repeated refresh queued another service or rules request")
		}
	}
	m, cmd = update(m, cmd())
	if cmd == nil || !m.rules.Pending || m.rules.Source != rules.SourceOf(b.snapshot) {
		t.Fatal("refresh did not use the new process for the page request")
	}
	m, _ = update(m, cmd())
	if reads != 1 || m.rules.Pending || len(m.rules.List(m.coreListIdle()).Rows) != len(sampleRules()) {
		t.Fatal("a single refresh did not restore the new core's rules")
	}
}

func TestRulesStoppedSnapshotRetiresOldSourceOnce(t *testing.T) {
	m := runtimeModel(t, &fakeBackend{})
	defer func() { m.rules.Stop(); m.stopCoreStatus(); m.stopRuntime() }()
	startListRuntime(&m)
	m.page = "rules"
	stopped := app.RuntimeSnapshot{State: "stopped", Service: service.Status{State: "inactive"}}
	at := time.Now().Add(-time.Second)
	m, _ = update(m, runtimeResultMsg{generation: m.runtime.generation, events: []app.RuntimeEvent{
		{Source: app.RuntimeStatus, Instance: 2, ObservedAt: at, Snapshot: stopped},
	}})
	if !m.rules.Pending || m.statusCancel == nil {
		t.Fatal("missing stopped observations")
	}
	request := m.rules.Generation
	m, _ = update(m, rules.ReadResult{Generation: request, Snapshot: app.RuleSnapshot{State: "stopped"}})
	// The full snapshot can arrive later with the controller identity
	// cleared. It confirms the same stop as the first heartbeat.
	confirmed := m.snapshot
	confirmed.Source = app.ConfigSource{}
	confirmed.ServiceObservedAt = at.Add(time.Millisecond)
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: confirmed})
	if !m.rules.Received || m.rules.Pending || m.rules.Generation != request {
		t.Fatal("settling the controller identity repeated the stopped request")
	}
}

func TestRulesRetryAfterStoppedReadFailure(t *testing.T) {
	for _, err := range []error{errors.New("query interrupted"), nil} {
		b := &fakeBackend{snapshot: app.Snapshot{Installed: true, Service: service.Status{State: "inactive"}}}
		m := ready(b)
		m.page, m.width, m.height = "rules", 120, 32
		m.rules.Active, m.rules.Received = true, true
		m.rules.Source = rules.SourceOf(m.snapshot)
		m.rules.Snapshot = app.RuleSnapshot{State: "unavailable"}
		m.rules.Err = err
		if err == nil {
			m.rules.Snapshot.Error = "rule request failed"
		}
		m.layout()
		m, request := clickTarget(t, m, "rules.retry")
		if request == nil || !m.rules.Pending || m.busy {
			t.Fatal("the stopped page did not retry its failed read")
		}
		m, _ = update(m, request())
		if m.rules.Err != nil || m.rules.Snapshot.State != "stopped" || m.rules.Pending || !hasAction(m.targets, "core.start") {
			t.Fatal("a successful retry retained the stopped page's error")
		}
		m.rules.Stop()
		m.stopRuntime()
		m.stopCoreStatus()
	}
}

func TestRulesRetryAfterFailedServiceCheck(t *testing.T) {
	b := &fakeBackend{snapshot: app.Snapshot{Installed: true, Service: service.Status{State: "inactive"}}}
	m := ready(b)
	m.page, m.width, m.height = "rules", 120, 32
	defer func() { m.rules.Stop(); m.stopCoreStatus(); m.stopRuntime() }()
	m.rules.Active, m.rules.Received = true, true
	m.rules.Source = rules.SourceOf(m.snapshot)
	m.rules.Snapshot = app.RuleSnapshot{State: "stopped"}
	m.refreshCoreStatus()
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, err: context.DeadlineExceeded})
	if m.rules.Pending || !hasAction(m.targets, "snapshot.retry") {
		t.Fatal("failed service check triggered a speculative rules request")
	}
	m, cmd := update(m, key("g"))
	if cmd == nil || m.statusCancel == nil || m.busy || m.rules.Pending {
		t.Fatal("refresh did not recover the service first")
	}
	m, cmd = update(m, cmd())
	if cmd == nil || !m.rules.Pending || m.snapshot.ServiceError != "" {
		t.Fatal("stopped page failed to recover after service check")
	}
	m, _ = update(m, cmd())
	if !m.rules.Received || m.rules.Snapshot.State != "stopped" || !hasAction(m.targets, "core.start") {
		t.Fatal("stopped page did not settle")
	}
}
