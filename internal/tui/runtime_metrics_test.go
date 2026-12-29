package tui

import (
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/tui/internal/traffic"
)

func proxyMetricStream(t testing.TB, mode string) (Model, runtimeResultMsg) {
	t.Helper()
	var m Model
	if mode == "idle" {
		m = proxyHoverModel(t, 300)
		m.syncNotification()
	} else {
		m = pendingSelection(t, mode)
	}
	live := liveRuntime()
	live.Service = m.snapshot.Service
	m.runtime = runtimeState{active: true, received: true, generation: 2, instance: 1, snapshot: live, ctx: m.ctx}
	m.runtime.history.Observe(live, time.Now())
	m.layout()
	return m, runtimeResultMsg{generation: 2, events: []app.RuntimeEvent{
		{Source: app.RuntimeTraffic, Instance: 1, Traffic: live.Traffic},
		{Source: app.RuntimeMemory, Instance: 1, Memory: new(uint64(8192))},
		{Source: app.RuntimeConnections, Instance: 1, Connections: &controller.ConnectionSnapshot{UploadTotal: 30}},
	}}
}

func BenchmarkProxyMetrics(b *testing.B) {
	for _, mode := range []string{"idle", "plain", "color", "images"} {
		b.Run(mode, func(b *testing.B) {
			m, msg := proxyMetricStream(b, mode)
			b.ReportAllocs()
			for b.Loop() {
				next, _ := m.Update(msg)
				m = *next.(*Model)
				_ = m.View()
			}
		})
	}
}

func TestProxyMetricsPreserveVisibleTargetsAndUpdateSamples(t *testing.T) {
	for _, mode := range []string{"idle", "plain", "color", "images"} {
		t.Run(mode, func(t *testing.T) {
			m, msg := proxyMetricStream(t, mode)
			start := &m.targets[0]
			before := m.View()
			next, cmd := update(m, msg)
			if cmd == nil || start != &next.targets[0] {
				t.Fatal("rebuilt the node list or stopped receiving samples")
			}
			if len(next.runtime.history.Points()) != 2 || *next.runtime.snapshot.Memory != 8192 || next.runtime.snapshot.Connections.UploadTotal != 30 {
				t.Fatal("missed a sample")
			}
			ref := next
			ref.layout()
			if !reflect.DeepEqual(next.View(), before) || !reflect.DeepEqual(ref.View(), before) ||
				!reflect.DeepEqual(next.targets, ref.targets) || next.focus != ref.focus {
				t.Fatal("reused frame differs from a full draw")
			}
		})
	}
}

func TestProxyMetricsPaintRateChangesAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, msg := proxyMetricStream(t, "idle")
		if m.sidebar.rates[0] == "" || m.sidebar.rates[0] == "—" {
			t.Fatal("no visible rates")
		}
		time.Sleep(time.Second)
		msg.events[0].Traffic = &controller.Traffic{}
		zero, _ := update(m, msg)
		if zero.screen == m.screen || zero.sidebar.rates[0] == "—" {
			t.Fatal("missed a measured zero")
		}
		time.Sleep(traffic.MaxGap + time.Nanosecond)
		msg.events = msg.events[1:]
		stale, _ := update(zero, msg)
		if stale.screen == zero.screen || stale.sidebar.rates != [2]string{"—", "—"} {
			t.Fatal("old traffic still visible after a memory update")
		}
	})
}

func TestProxyMetricsKeepTransitionsAndTooltipsLive(t *testing.T) {
	m, msg := proxyMetricStream(t, "plain")
	for _, event := range []app.RuntimeEvent{
		{Source: app.RuntimeStatus, Instance: 1}, {Source: app.RuntimeVersion, Instance: 1},
		{Source: app.RuntimeConnections, Instance: 1, Err: errors.New("lost")},
		{Source: app.RuntimeMemory, Instance: 1, Connected: true},
		{Source: app.RuntimeTraffic, Instance: 2},
	} {
		mixed := msg
		mixed.events = append(mixed.events, event)
		if m.proxyMetricsOnly(mixed) {
			t.Fatalf("suppressed %v", event.Source)
		}
	}
	m.tooltip.open = "sidebar.uptime"
	if m.proxyMetricsOnly(msg) {
		t.Fatal("suppressed an open tooltip")
	}
	m.tooltip.open = ""
	m.message = "publish a new notice"
	if m.proxyMetricsOnly(msg) {
		t.Fatal("suppressed an action update")
	}
}
