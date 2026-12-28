package tui

import (
	"context"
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

type initialRulesBackend struct {
	*profileClickBackend
	previous app.ConfigSource
	rows     []controller.Rule
}

func (b *initialRulesBackend) SnapshotWithInitialRules(ctx context.Context, previous app.ConfigSource) (app.Snapshot, error) {
	b.previous = previous
	s, err := b.Snapshot(ctx)
	pinListSource(&s, "new")
	if previous != s.Source && b.rows != nil {
		s.InitialRules = &app.RuleSnapshot{State: "ready", Source: s.Source, Rules: b.rows, ObservedAt: time.Now()}
	}
	return s, err
}

func TestRulesFirstFrameOnStartup(t *testing.T) {
	for _, visit := range []string{"after startup", "during startup", "start page"} {
		t.Run(visit, func(t *testing.T) {
			f := &fakeBackend{snapshot: settingsTestSnapshot()}
			f.snapshot.Service.Active, f.snapshot.Service.State = true, "active"
			if visit == "start page" {
				f.prefs.StartPage = "rules"
			}
			b := &initialRulesBackend{profileClickBackend: &profileClickBackend{fakeBackend: f}, rows: sampleRules()}
			m := newTestModel(t.Context(), b, "en")
			directionCleanup(t, &m)
			m, _ = update(m, tea.WindowSizeMsg{Width: 120, Height: 32})
			initial := m.snapshotCmd(m.id, m.opCtx, true)
			if visit == "during startup" {
				m, _ = update(m, key("5"))
			}
			m, _ = update(m, initial())
			if visit == "after startup" {
				if m.rules.Active || m.rules.Pending {
					t.Fatal("startup scheduled a separate hidden page read")
				}
				m, _ = update(m, key("5"))
			}
			screen := ansi.Strip(m.screen)
			if b.previous != (app.ConfigSource{}) || m.page != "rules" || !m.rules.Active || m.rules.Pending ||
				!strings.Contains(screen, "needle.example.invalid") || strings.Contains(screen, m.tr("rules.loading")) {
				t.Fatalf("first confirmed frame did not reuse the startup read:\n%s", screen)
			}
		})
	}
}

func TestRulesFirstFrameAfterProfileSwitch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rows    []controller.Rule
		want    string
		delayed bool
	}{
		{"ready", sampleRules(), "needle.example.invalid", false},
		{"empty", []controller.Rule{}, "rules.empty", false},
		{"miss", nil, "rules.loading", false},
		{"delayed", sampleRules(), "needle.example.invalid", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, base := profileClickModel(t, true, true, false, false)
			defer func() { m.rules.Stop(); m.stopRuntime() }()
			b := &initialRulesBackend{profileClickBackend: base, rows: tc.rows}
			m.backend = b
			m.snapshot.Applied, m.snapshot.ConfigReady, m.snapshot.Service.State = "old", true, "active"
			pinListSource(&m.snapshot, "old")
			b.snapshot = m.snapshot
			m.rules.Search.SetValue("example.invalid")
			old := sampleRules()
			old[1].Payload = "old.example.invalid"
			m.rules.Source, m.rules.Received = rules.SourceOf(m.snapshot), true
			m.rules.Snapshot = app.RuleSnapshot{State: "ready", Source: m.snapshot.Source, Rules: old}
			m.rules.Expanded = rules.Identity(old[1])
			m, apply := clickTarget(t, m, "profile.0")
			m = finishProfileJob(t, m, apply)
			if b.previous.Generation != "old" || m.snapshot.Generation != "new" || m.snapshot.InitialRules != nil || m.rules.Pending {
				t.Fatal("the switch did not transfer its rule observation to the hidden page")
			}
			if tc.delayed {
				m.rules.Snapshot.ObservedAt = time.Now().Add(-time.Minute)
			}
			// Inspect the first frame before executing any command returned on entry.
			m, _ = update(m, key("5"))
			screen := ansi.Strip(m.screen)
			want := tc.want
			if strings.HasPrefix(want, "rules.") {
				want = m.tr(want)
			}
			if !strings.Contains(screen, want) || strings.Contains(screen, "old.example.invalid") ||
				strings.Contains(screen, m.tr("rules.loading")) != (tc.rows == nil) {
				t.Fatalf("unexpected first frame, wanted %q:\n%s", want, screen)
			}
			if !m.rules.Active || m.rules.Pending != (tc.rows == nil || tc.delayed) || m.rules.Search.Value() != "example.invalid" {
				t.Fatal("unexpected page entry refresh or reset search")
			}
			if !m.rules.Pending {
				m, _ = update(m, key("g"))
				if !m.rules.Pending {
					t.Fatal("manual refresh did not start a live read")
				}
			}
			fresh := sampleRules()
			fresh[1].Payload = "fresh.example.invalid"
			m, _ = update(m, rules.ReadResult{Generation: m.rules.Generation, Snapshot: app.RuleSnapshot{State: "ready", Source: m.snapshot.Source, Rules: fresh}})
			if m.rules.Pending || !strings.Contains(ansi.Strip(m.screen), "fresh.example.invalid") || m.rules.Expanded != "" {
				t.Fatal("live confirmation failed to replace the first frame or expanded a reused index")
			}
		})
	}
}

func TestRulesSwitchReadCoversOnlyTheFirstVisit(t *testing.T) {
	for _, event := range []string{"revisit", "provider update"} {
		t.Run(event, func(t *testing.T) {
			m := runtimeModel(t, &fakeBackend{})
			defer m.rules.Stop()
			next := m.snapshot
			pinListSource(&next, "B")
			next.InitialRules = &app.RuleSnapshot{State: "ready", Source: next.Source, ObservedAt: time.Now(), Rules: sampleRules()}
			m.adoptSnapshot(next)
			m.page = "rules"
			if event == "revisit" {
				if m.syncRules() != nil || !m.rules.Received {
					t.Fatal("immediate entry repeated the switch read")
				}
				m.page = "overview"
				m.syncRules()
				m.page = "rules"
			} else {
				m.updateProviders(providers.UpdateResult{Kind: providers.Rules, Source: m.providerFrame().Source})
			}
			if m.syncRules() == nil || m.syncRules() != nil || !m.rules.Received {
				t.Fatal("expected one live refresh with rows still visible")
			}
		})
	}
}

func TestRulesSwitchRejectsObsoleteFirstFrame(t *testing.T) {
	for _, change := range []string{"installation", "generation", "process", "stopped", "unavailable", "newer heartbeat"} {
		t.Run(change, func(t *testing.T) {
			m := runtimeModel(t, &fakeBackend{})
			defer func() { m.rules.Stop(); m.stopRuntime(); m.stopCoreStatus() }()
			startListRuntime(&m)
			next := m.snapshot
			pinListSource(&next, "B")
			next.ServiceObservedAt = time.Now().Add(-time.Second)
			next.InitialRules = &app.RuleSnapshot{State: "ready", Source: next.Source, Rules: sampleRules()}
			switch change {
			case "installation":
				next.InitialRules.Source.Installation = "retired"
			case "generation":
				next.InitialRules.Source.Generation = "A"
			case "process":
				next.Service.StartTimestampMonotonic++
			case "stopped":
				next.Service.Active, next.Service.State = false, "inactive"
			case "unavailable":
				next.ServiceError = "lost ownership"
			case "newer heartbeat":
				latest := next
				pinListSource(&latest, "C")
				m.acceptRuntime(heartbeatFor(m, latest, time.Now()))
			}
			m.adoptSnapshot(next)
			if m.rules.Received || len(m.rules.Snapshot.Rules) > 0 {
				t.Fatal("a stale or unconfirmed source primed the rule list")
			}
		})
	}
}
