package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/tui/pages/rules"
	"github.com/nelvko/lazyclash/internal/tui/panels/providers"
)

func startListRuntime(m *Model) {
	pinListSource(&m.snapshot, "A")
	m.snapshot.ServiceObservedAt = time.Now().Add(-time.Minute)
	m.syncRuntime()
	m.runtime.instance = 1
	m.runtime.source = m.snapshot.Source
	m.runtime.snapshot = app.RuntimeSnapshot{State: "ready", Service: m.snapshot.Service, Generation: m.snapshot.Generation}
}

func heartbeatFor(m Model, s app.Snapshot, at time.Time) runtimeResultMsg {
	return runtimeResultMsg{generation: m.runtime.generation, events: []app.RuntimeEvent{{
		Source: app.RuntimeStatus, Instance: m.runtime.instance, ObservedAt: at, Installation: s.Source.Installation,
		Snapshot: app.RuntimeSnapshot{State: "ready", Service: s.Service, Generation: s.Generation},
	}}}
}

func TestFirstHeartbeatOnlySkipsRefreshForConfirmedSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*Model, *app.Snapshot)
		refresh bool
	}{
		{"same source", func(*Model, *app.Snapshot) {}, false},
		{"uptime calibration", func(_ *Model, next *app.Snapshot) { next.Service.StartedAt = time.Now() }, false},
		{"new installation", func(_ *Model, next *app.Snapshot) { next.Source.Installation = "new" }, true},
		{"hot reload", func(_ *Model, next *app.Snapshot) { next.Generation = "B" }, true},
		{"restart", func(_ *Model, next *app.Snapshot) { next.Service.Restarts++ }, true},
		{"autostart", func(_ *Model, next *app.Snapshot) { next.Service.Enabled = true }, true},
		{"no version", func(m *Model, _ *app.Snapshot) { m.snapshot.RunningVersion = "" }, true},
		{"directory failed", func(m *Model, _ *app.Snapshot) { m.snapshot.APIError = "failed" }, true},
		{"partial configuration", func(m *Model, _ *app.Snapshot) { m.snapshot.Mode.Error = "failed" }, true},
		{"stale", func(m *Model, _ *app.Snapshot) { m.snapshotStale = true }, true},
		{"reconnect", func(m *Model, _ *app.Snapshot) { m.runtime.snapshot.State = "unavailable" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := runtimeModel(t, &fakeBackend{})
			defer m.stopRuntime()
			defer m.stopCoreStatus()
			pinListSource(&m.snapshot, "A")
			m.snapshot.RunningVersion = "v1.19.33"
			m.syncRuntime()
			next := m.snapshot
			tc.change(&m, &next)
			msg := heartbeatFor(m, next, time.Now())
			msg.events[0].Instance = 1
			m.acceptRuntime(msg)
			if (m.statusCancel != nil) != tc.refresh || !m.runtime.received || m.runtime.instance != 1 {
				t.Fatalf("refresh=%v, received=%v, instance=%d", m.statusCancel != nil, m.runtime.received, m.runtime.instance)
			}
		})
	}
}

func TestHeartbeatAfterConfirmedStartup(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*Model, *app.Snapshot)
		refresh bool
	}{
		{"confirmed", func(*Model, *app.Snapshot) {}, false},
		{"no prior observation", func(m *Model, _ *app.Snapshot) { m.runtime.snapshot.ObservedAt = time.Time{} }, true},
		{"older snapshot", func(m *Model, _ *app.Snapshot) { m.snapshot.ServiceObservedAt = m.runtime.snapshot.ObservedAt }, true},
		{"version missing", func(m *Model, _ *app.Snapshot) { m.snapshot.RunningVersion = "" }, true},
		{"partial read", func(m *Model, _ *app.Snapshot) { m.snapshot.APIError = "rediscover controller" }, true},
		{"stale", func(m *Model, _ *app.Snapshot) { m.snapshotStale = true }, true},
		{"reloaded", func(_ *Model, next *app.Snapshot) { next.Generation = "B" }, true},
		{"reinstalled", func(_ *Model, next *app.Snapshot) { next.Source.Installation = "other" }, true},
		{"reused pid", func(_ *Model, next *app.Snapshot) { next.Service.StartTimestampMonotonic++ }, true},
		{"changed unit", func(_ *Model, next *app.Snapshot) { next.Service.Enabled = !next.Service.Enabled }, true},
		{"service restarted", func(_ *Model, next *app.Snapshot) { next.Service.Restarts++ }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := runtimeModel(t, &fakeBackend{})
			defer m.stopRuntime()
			defer m.stopCoreStatus()
			m.syncRuntime()
			m.runtime.instance = 1
			m.runtime.snapshot = app.RuntimeSnapshot{State: "stopped", ObservedAt: time.Now().Add(-time.Second)}
			m.runtime.snapshot.Service.State = "inactive"
			pinListSource(&m.snapshot, "A")
			m.snapshot.RunningVersion = "v1.19.33"
			m.snapshot.ServiceObservedAt = time.Now()
			next := m.snapshot
			tc.change(&m, &next)
			msg := heartbeatFor(m, next, time.Now())
			msg.events[0].Instance = 2
			m.acceptRuntime(msg)
			if (m.statusCancel != nil) != tc.refresh || m.runtime.instance != 2 || m.runtime.snapshot.State != "ready" {
				t.Fatalf("refresh=%v, instance=%d state=%q", m.statusCancel != nil, m.runtime.instance, m.runtime.snapshot.State)
			}
			if !tc.refresh && (m.runtime.snapshot.RunningVersion == "" || m.listsStale()) {
				t.Fatal("confirmation lost version or invalidated lists")
			}
		})
	}
}

func TestRuntimeListsRejectQueuedRulesThroughTwoReloads(t *testing.T) {
	b := &fakeBackend{}
	m := runtimeModel(t, b)
	defer func() { m.rules.Stop(); m.stopRuntime(); m.stopCoreStatus() }()
	startListRuntime(&m)
	m.page, m.focus = "rules", "content"
	b.snapshot = m.snapshot
	b.rules = func(ctx context.Context) (app.RuleSnapshot, error) {
		return app.RuleSnapshot{Source: b.snapshot.Source, State: "ready", Rules: sampleRules()}, ctx.Err()
	}
	a := m.syncRules()().(rules.ReadResult)
	first := m.snapshot
	pinListSource(&first, "B")
	at := time.Now().Add(-3 * time.Second)
	m, _ = update(m, heartbeatFor(m, first, at))
	if m.statusCancel == nil || m.runtime.snapshot.Generation != "B" {
		t.Fatal("heartbeat did not request a full refresh")
	}
	m, _ = update(m, a)
	if m.rules.Received || m.rules.Pending || len(m.rules.Snapshot.Rules) != 0 {
		t.Fatal("old queued rules were displayed or another read used the old snapshot")
	}
	first.ServiceObservedAt = at.Add(time.Second)
	oldID := m.statusGeneration
	latest := first
	pinListSource(&latest, "C")
	m, _ = update(m, heartbeatFor(m, latest, at.Add(2*time.Second)))
	m, _ = update(m, coreStatusMsg{generation: oldID, snapshot: first})
	if m.statusCancel == nil || m.rules.Received || m.rules.Pending || m.proxyFrame().Ready() {
		t.Fatal("B completed after C and reopened an obsolete list")
	}
	latest.ServiceObservedAt = time.Now()
	b.snapshot = latest
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: latest})
	if !m.rules.Pending || m.rules.Received || m.snapshot.Generation != "C" {
		t.Fatal("latest full snapshot did not restart the visible list")
	}
	result, _ := b.Rules(t.Context())
	m, _ = update(m, rules.ReadResult{Generation: m.rules.Generation, Snapshot: result})
	m, _ = update(m, a)
	if !m.rules.Received || len(m.rules.Snapshot.Rules) == 0 || m.rules.Snapshot.Source != latest.Source {
		t.Fatal("C did not remain visible after replaying a queued A result")
	}
}

func TestRuntimeListsBlockSelectionUntilSuccessfulRetry(t *testing.T) {
	m, b := proxiesModel(t, 160, 40)
	defer func() { m.stopRuntime(); m.stopCoreStatus() }()
	startListRuntime(&m)
	m.syncProxies()
	setProxyTestGroup(&m, "PROXY")
	m.focus = "node.0.1"
	m.layout()
	next := m.snapshot
	pinListSource(&next, "B")
	at := time.Now().Add(-time.Second)
	m, _ = update(m, heartbeatFor(m, next, at))
	m, _ = update(m, special(tea.KeyEnter))
	if m.busy || m.proxyFrame().Ready() || m.statusCancel == nil || m.canOpenProviders(providers.Proxies) ||
		m.proxyActivate("node.0.1") != nil || hasAction(m.targets, "node.0.1") {
		t.Fatal("old proxy directory remained interactive during hot reload")
	}
	err := errors.New("fixture full read failed")
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, err: err})
	m, _ = update(m, heartbeatFor(m, next, at.Add(time.Millisecond)))
	if m.proxyFrame().Ready() || !hasAction(m.targets, "snapshot.retry") || !strings.Contains(ansi.Strip(m.screen), err.Error()) {
		t.Fatal("a repeated heartbeat erased the retry or released stale proxy names")
	}
	next.ServiceObservedAt = time.Now()
	b.snapshot = next
	assertFocus(t, m, "snapshot.retry")
	m, cmd := update(m, special(tea.KeyEnter))
	if !m.busy || m.job != "refresh" || cmd == nil {
		t.Fatal("retry did not start a read-only refresh")
	}
	m, _ = update(m, actionCmd(t, cmd)())
	if m.busy || !m.proxyFrame().Ready() || m.snapshot.Source != next.Source || b.selections != 0 {
		t.Fatal("retry did not restore the replacement directory without a mutation")
	}
}

func TestRuntimeListsStopQueuedProvidersOnSourceChange(t *testing.T) {
	for _, change := range []string{"reload", "reused PID", "reinstall"} {
		t.Run(change, func(t *testing.T) {
			m, b := proxyProviderPanelModel(t)
			defer func() { m.providers.Stop(); m.stopRuntime(); m.stopCoreStatus() }()
			m.closeProviders()
			startListRuntime(&m)
			b.snapshot = m.snapshot
			m.updateProviders(m.openProviders(providers.Proxies)())
			m.layout()
			m.focus = "providers.all"
			queued, _ := m.handleKey(special(tea.KeyEnter))
			if queued == nil {
				t.Fatal("fixture did not queue updates")
			}
			late, _ := m.handleKey(key("ctrl+r"))
			if late == nil {
				t.Fatal("no panel refresh")
			}
			old := late()
			next := m.snapshot
			switch change {
			case "reload":
				pinListSource(&next, "B")
			case "reused PID":
				next.Service.StartTimestampMonotonic++
				next.Source.Started++
			case "reinstall":
				next.Source.Installation = "replacement"
			}
			m, _ = update(m, heartbeatFor(m, next, time.Now()))
			m, _ = update(m, old)
			if !m.providersOpen || m.canOpenProviders(providers.Proxies) || m.providerFrame().Visible ||
				strings.Contains(ansi.Strip(m.screen), b.proxies[0].Name) || m.statusCancel == nil {
				t.Fatal("the panel published old rows while awaiting its new source")
			}
			for _, result := range providerMessages(queued) {
				if cmd := m.updateProviders(result); cmd != nil {
					t.Fatal("a stale completion requested another old read")
				}
			}
			if len(b.updates) != 0 {
				t.Fatalf("canceled queue sent %d updates", len(b.updates))
			}
			m, _ = update(m, special(tea.KeyEscape))
			if m.providersOpen || m.canOpenProviders(providers.Proxies) {
				t.Fatal("escape did not return safely to the suspended page")
			}
			next.ServiceObservedAt = time.Now()
			b.snapshot = next
			m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: next})
			if !m.canOpenProviders(providers.Proxies) || !m.proxyFrame().Ready() {
				t.Fatal("a confirmed replacement did not restore list actions")
			}
		})
	}
}

func TestRuntimeListsNoticeAReadFromANewerSourceBeforeHeartbeat(t *testing.T) {
	for _, page := range []string{"rules", "rule providers", "proxy providers"} {
		t.Run(page, func(t *testing.T) {
			m, b := proxyProviderPanelModel(t)
			defer func() { m.rules.Stop(); m.providers.Stop(); m.stopRuntime(); m.stopCoreStatus() }()
			m.closeProviders()
			startListRuntime(&m)
			b.snapshot = m.snapshot
			var read tea.Cmd
			switch page {
			case "rules":
				m.page = "rules"
				b.rules = nil
				b.fakeBackend.rules = func(ctx context.Context) (app.RuleSnapshot, error) {
					return app.RuleSnapshot{Source: b.snapshot.Source, State: "ready", Rules: sampleRules()}, ctx.Err()
				}
				read = m.syncRules()
			case "rule providers":
				m.page = "rules"
				read = m.openProviders(providers.Rules)
			case "proxy providers":
				read = m.openProviders(providers.Proxies)
			}
			// The source changed after scheduling the read but before its HTTP discovery.
			pinListSource(&b.snapshot, "B")
			if read == nil {
				t.Fatal("missing list read")
			}
			late := read()
			m, _ = update(m, late)
			if m.statusCancel == nil || m.rules.Received || m.rules.Pending || m.proxyFrame().Ready() ||
				strings.Contains(ansi.Strip(m.screen), "rule-source") || strings.Contains(ansi.Strip(m.screen), b.proxies[0].Name) {
				t.Fatal("mixed a new list with an older full snapshot")
			}
			id := m.statusGeneration
			m, _ = update(m, late)
			if m.statusGeneration != id {
				t.Fatal("a replayed read restarted the refresh")
			}
			m, _ = update(m, coreStatusMsg{generation: id, err: errors.New("read failed")})
			if m.providersOpen || !hasAction(m.targets, "snapshot.retry") || m.proxyFrame().Ready() {
				t.Fatal("a failed full read did not leave a safe retry")
			}
		})
	}
}

func TestRuntimeListsDoNotConfirmSelectionAgainstAnotherSource(t *testing.T) {
	m, b := proxiesModel(t, 160, 40)
	defer m.stopRuntime()
	startListRuntime(&m)
	m.syncProxies()
	setProxyTestGroup(&m, "PROXY")
	queued := m.selectProxyMember(m.snapshot.Groups[0], "HK 01")
	if queued == nil {
		t.Fatal("selection was not queued")
	}
	b.snapshot = m.snapshot
	pinListSource(&b.snapshot, "B")
	result := actionCmd(t, queued)().(resultMsg)
	if result.err != nil || result.snapshot.Groups[0].Now != "HK 01" {
		t.Fatal("fixture did not reuse the same group and member")
	}
	if _, warning := m.controlCompletion(result); !warning {
		t.Fatal("a different configuration confirmed an old selection")
	}
}

func TestRuntimeListsConfirmTheSelectedProviderMember(t *testing.T) {
	m, b := proxiesModel(t, 160, 40)
	defer m.stopRuntime()
	startListRuntime(&m)
	const group, node = "PROXY", "HK 01"
	member := controller.ProxyMember{Provider: "remote", Proxy: controller.Proxy{Name: node, Type: "Socks5", ID: "first"}}
	m.snapshot.ProxyMembers = controller.ProxyMembers{group: {node: member}}
	m.syncProxies()
	setProxyTestGroup(&m, group)
	b.snapshot = m.snapshot
	queued := m.selectProxyMember(m.snapshot.Groups[0], node)
	result := actionCmd(t, queued)().(resultMsg)
	if _, warning := m.controlCompletion(result); warning || result.err != nil {
		t.Fatal("the original member was not confirmed")
	}
	member.Proxy.ID = "second"
	result.snapshot.ProxyMembers = controller.ProxyMembers{group: {node: member}}
	if _, warning := m.controlCompletion(result); !warning {
		t.Fatal("a replacement with the same name confirmed the old selection")
	}
}

func TestRuntimeListsResumeAfterForegroundRead(t *testing.T) {
	m, b := proxiesModel(t, 160, 40)
	defer func() { m.stopCoreStatus(); m.stopRuntime() }()
	startListRuntime(&m)
	b.snapshot = m.snapshot
	pinListSource(&b.snapshot, "B")
	m, _ = update(m, heartbeatFor(m, b.snapshot, time.Now().Add(-time.Second)))
	old := m.statusGeneration
	if m.statusCancel == nil {
		t.Fatal("no background snapshot")
	}
	m.newJob("profile.customization.load")
	if m.statusCancel != nil {
		t.Fatal("background snapshot overlapped a foreground job")
	}
	m, cmd := update(m, resultMsg{id: m.id})
	if m.statusGeneration == old || m.statusCancel == nil || cmd == nil || m.proxyFrame().Ready() {
		t.Fatal("the interrupted full read was not resumed after a foreground read")
	}
	b.snapshot.ServiceObservedAt = time.Now()
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: b.snapshot})
	if !m.proxyFrame().Ready() || m.statusCancel != nil || m.runtime.refreshNeeded {
		t.Fatal("the resumed read did not restore the list exactly once")
	}
}

func TestRuntimeListsDoNotLetBackgroundResultsReplaceNewerState(t *testing.T) {
	m, b := proxyProviderPanelModel(t)
	defer func() { m.stopCoreStatus(); m.stopRuntime(); m.providers.Stop() }()
	m.closeProviders()
	startListRuntime(&m)
	b.snapshot = m.snapshot
	m.updateProviders(m.openProviders(providers.Proxies)())
	m.focus = "provider.update." + b.proxies[0].Name
	m.layout()
	findTarget(t, m, m.focus)
	cmd, _ := m.handleKey(special(tea.KeyEnter))
	if cmd == nil {
		t.Fatal("no update command")
	}
	result := cmd()
	m.closeProviders()
	m.newJob("action")
	if m.updateProviders(result) != nil || m.statusCancel != nil || !m.runtime.refreshNeeded {
		t.Fatal("closed panel started a competing read during a foreground job")
	}
	before := m.snapshot
	next := before
	pinListSource(&next, "B")
	next.ServiceObservedAt = time.Now()
	m, _ = update(m, resultMsg{id: m.id, hasSnapshot: true, snapshot: next})
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: before})
	if m.snapshot.Generation != "B" {
		t.Fatal("late background result replaced a newer full snapshot")
	}
}

func TestRuntimeListsDoNotRefetchOnRepeatedIdleHeartbeats(t *testing.T) {
	m := runtimeModel(t, &fakeBackend{})
	defer func() { m.rules.Stop(); m.stopCoreStatus(); m.stopRuntime() }()
	startListRuntime(&m)
	m.page = "rules"
	stopped := app.RuntimeSnapshot{State: "stopped", Service: m.snapshot.Service}
	stopped.Service.Active, stopped.Service.State = false, "inactive"
	at := time.Now().Add(-time.Second)
	idle := func() runtimeResultMsg {
		at = at.Add(time.Millisecond)
		return runtimeResultMsg{generation: m.runtime.generation, events: []app.RuntimeEvent{{
			Source: app.RuntimeStatus, Instance: 2, ObservedAt: at, Snapshot: stopped,
		}}}
	}
	m, _ = update(m, idle())
	if !m.rules.Pending {
		t.Fatal("stopped observation was not requested")
	}
	request := m.rules.Generation
	m, _ = update(m, idle())
	if request != m.rules.Generation {
		t.Fatal("an identical idle heartbeat canceled an in-flight rules read")
	}
	m, _ = update(m, rules.ReadResult{Generation: request, Snapshot: app.RuleSnapshot{State: "stopped"}})
	m, _ = update(m, idle())
	if !m.rules.Received || m.rules.Pending || request != m.rules.Generation {
		t.Fatal("an identical idle heartbeat refetched a settled list")
	}
}

func TestRuntimeListsRulesRetryResumesWithTheNewSource(t *testing.T) {
	for _, keypress := range []tea.KeyPressMsg{key("g"), {Code: 'r', Mod: tea.ModCtrl}} {
		t.Run(keypress.String(), func(t *testing.T) {
			b := &fakeBackend{}
			m := rulesModel(t, b)
			defer func() { m.rules.Stop(); m.stopCoreStatus(); m.stopRuntime() }()
			startListRuntime(&m)
			reads := 0
			b.rules = func(ctx context.Context) (app.RuleSnapshot, error) {
				reads++
				return app.RuleSnapshot{State: "ready", Source: b.snapshot.Source, Rules: sampleRules()}, ctx.Err()
			}
			m.rules.Search.SetValue("needle")
			b.snapshot = m.snapshot
			pinListSource(&b.snapshot, "B")
			m, _ = update(m, heartbeatFor(m, b.snapshot, time.Now().Add(-time.Second)))
			m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, err: errors.New("fixture read failed")})
			if strings.Contains(ansi.Strip(m.screen), "needle.example.invalid") || !hasAction(m.targets, "snapshot.retry") {
				t.Fatal("old rules displaced the retry")
			}
			b.snapshot.ServiceObservedAt = time.Now()
			m, cmd := update(m, keypress)
			if !m.busy || cmd == nil || m.job != "refresh" || m.rules.Pending || reads != 0 {
				t.Fatal("shortcut did not request the full snapshot first")
			}
			m, cmd = update(m, actionCmd(t, cmd)())
			if !m.rules.Pending || cmd == nil || m.statusCancel != nil {
				t.Fatal("the successful retry did not schedule exactly the new rules")
			}
			m, _ = update(m, cmd())
			if reads != 1 || !m.rules.Received || m.rules.Snapshot.Source != b.snapshot.Source || m.rules.Search.Value() != "needle" {
				t.Fatalf("rules did not resume on B with their filter, reads=%d", reads)
			}
		})
	}
}

func TestRuntimeListsRetainRetryWhenServiceInspectionFails(t *testing.T) {
	m, b := proxyProviderPanelModel(t)
	defer func() { m.providers.Stop(); m.stopCoreStatus(); m.stopRuntime() }()
	m.closeProviders()
	startListRuntime(&m)
	b.snapshot = m.snapshot
	m.updateProviders(m.openProviders(providers.Proxies)())
	next := m.snapshot
	pinListSource(&next, "B")
	at := time.Now().Add(-3 * time.Second)
	m, _ = update(m, heartbeatFor(m, next, at))
	unavailable := app.Snapshot{Installed: true, ServiceError: "fixture service unavailable", ServiceObservedAt: at.Add(time.Second)}
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: unavailable})
	if m.providersOpen || m.proxyFrame().Ready() || !hasAction(m.targets, "snapshot.retry") ||
		!strings.Contains(ansi.Strip(m.screen), unavailable.ServiceError) {
		t.Fatal("service inspection failure did not return to a retryable directory")
	}
	m, _ = update(m, heartbeatFor(m, next, at.Add(2*time.Second)))
	if m.statusCancel != nil || !hasAction(m.targets, "snapshot.retry") {
		t.Fatal("an unchanged heartbeat retried an unsuccessful inspection")
	}
}

func TestRuntimeListsLateFullReadCannotReopenAfterWatcherEnds(t *testing.T) {
	m, _ := proxiesModel(t, 160, 40)
	defer func() { m.stopCoreStatus(); m.stopRuntime() }()
	startListRuntime(&m)
	older := m.snapshot
	next := m.snapshot
	pinListSource(&next, "B")
	m, _ = update(m, heartbeatFor(m, next, time.Now().Add(-time.Second)))
	m, _ = update(m, runtimeEndedMsg{generation: m.runtime.generation, err: errors.New("fixture watcher ended")})
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: older})
	if m.proxyFrame().Ready() || len(m.snapshot.Groups) > 0 {
		t.Fatal("losing the watcher authorized a snapshot taken before the last reload")
	}
}

func TestRuntimeListsRecoverAfterInterruptedServiceCheck(t *testing.T) {
	m, b := proxiesModel(t, 160, 40)
	defer func() { m.stopRuntime(); m.stopCoreStatus() }()
	startListRuntime(&m)
	m.syncProxies()
	setProxyTestGroup(&m, "PROXY")
	m.focus = "node.0.1"
	m.layout()
	previous := m.snapshot
	at := time.Now().Add(-4 * time.Second)
	failed := runtimeResultMsg{generation: m.runtime.generation, events: []app.RuntimeEvent{{
		Source: app.RuntimeStatus, Instance: 2, ObservedAt: at,
		Snapshot: app.RuntimeSnapshot{State: "unavailable", Error: "fixture status timeout"},
	}}}
	m, _ = update(m, failed)
	if m.statusCancel == nil || m.proxyFrame().Ready() || hasAction(m.targets, "node.0.1") {
		t.Fatal("unverified directory remained interactive")
	}
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, err: context.DeadlineExceeded})
	ready := heartbeatFor(m, previous, at.Add(time.Second))
	ready.events[0].Instance = 3
	m, _ = update(m, ready)
	if m.statusCancel == nil || m.proxyFrame().Ready() {
		t.Error("heartbeat alone reopened an unverified directory")
	}
	m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, err: context.DeadlineExceeded})
	m, _ = update(m, heartbeatFor(m, previous, at.Add(2*time.Second)))
	if m.proxyFrame().Ready() || !hasAction(m.targets, "snapshot.retry") || m.statusCancel != nil {
		t.Fatal("another heartbeat replaced the retry with an empty or stale directory")
	}
	previous.ServiceObservedAt = time.Now()
	b.snapshot = previous
	assertFocus(t, m, "snapshot.retry")
	m, cmd := update(m, special(tea.KeyEnter))
	m, _ = update(m, actionCmd(t, cmd)())
	if !m.proxyFrame().Ready() || !hasAction(m.targets, "node.0.1") || b.selections != 0 {
		t.Fatal("retry did not restore the verified directory")
	}
	assertFocus(t, m, "node.0.1")
}

func TestRuntimeListsRestoreScrollOnlyOnVerifiedSameSource(t *testing.T) {
	for _, change := range []string{"same", "reordered", "generation", "process"} {
		t.Run(change, func(t *testing.T) {
			m, b := proxiesModel(t, 100, 16)
			defer func() { m.stopRuntime(); m.stopCoreStatus() }()
			startListRuntime(&m)
			for i := range 30 {
				m.snapshot.Groups[1].All = append(m.snapshot.Groups[1].All, fmt.Sprintf("Extra %02d", i))
			}
			m.syncProxies()
			setProxyTestGroup(&m, "PROXY")
			m.focus = "node.0.0"
			m.layout()
			m.rememberPageView()
			m, _ = update(m, key("o"), special(tea.KeyEnd))
			at := time.Now().Add(-4 * time.Second)
			location := m.proxyFrame().Location()
			if location.Scroll == 0 || location.Identity.Node != "Extra 29" {
				t.Fatal("expected a scrolled proxy group")
			}
			next := m.snapshot
			m, _ = update(m, runtimeResultMsg{generation: m.runtime.generation, events: []app.RuntimeEvent{{
				Source: app.RuntimeStatus, Instance: 2, ObservedAt: at,
				Snapshot: app.RuntimeSnapshot{State: "unavailable", Error: "fixture status timeout"},
			}}})
			m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, err: context.DeadlineExceeded})
			switch change {
			case "reordered":
				all := next.Groups[1].All
				n := len(all)
				all[n-2], all[n-1] = all[n-1], all[n-2]
			case "generation":
				pinListSource(&next, "B")
			case "process":
				next.Service.PID++
				next.Source.PID = next.Service.PID
			}
			ready := heartbeatFor(m, next, at.Add(time.Second))
			ready.events[0].Instance = 3
			m, _ = update(m, ready)
			if m.statusCancel == nil || m.proxyFrame().Ready() {
				t.Fatal("lost the full read during recovery")
			}
			next.ServiceObservedAt = time.Now()
			m, _ = update(m, coreStatusMsg{generation: m.statusGeneration, snapshot: next})
			if !m.proxyFrame().Ready() || b.selections != 0 {
				t.Fatal("recovery did not resume read-only browsing")
			}
			got := m.proxyFrame().Location()
			if change == "same" || change == "reordered" {
				if got.Identity.Node != location.Identity.Node || got.Scroll != location.Scroll || got.Group != location.Group {
					t.Fatalf("lost place after recovery: %+v, wanted %+v", got, location)
				}
			} else if got.Identity.Node == location.Identity.Node || len(m.proxies.History) != 0 {
				t.Fatal("resumed the old proxy directory after replacement")
			}
		})
	}
}
