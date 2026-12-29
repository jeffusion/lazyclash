package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
)

func totalsFixture(t *testing.T, language string) Model {
	t.Helper()
	m := connectionsModel(t, &fakeBackend{})
	m.locale = i18n.New(language)
	m.runtime.snapshot.Connections.DownloadTotal = 3 << 20
	m.runtime.snapshot.Connections.UploadTotal = 5 << 20
	m.runtime.snapshot.Connections.Memory = 7 << 20
	m.runtime.snapshot.Traffic.DownTotal = 91 << 20
	m.runtime.snapshot.Traffic.UpTotal = 93 << 20
	m.notification.Items = nil
	m.layout()
	return m
}

func TestConnectionsHeaderTotalsUseResponseAndExcludeMemory(t *testing.T) {
	for _, language := range []string{i18n.English, i18n.Chinese} {
		t.Run(language, func(t *testing.T) {
			m := totalsFixture(t, language)
			for _, compact := range []bool{false, true} {
				value := ansi.Strip(m.connectionTotals(compact))
				if !strings.Contains(value, "3.0 MiB") || !strings.Contains(value, "5.0 MiB") || strings.Contains(value, "7.0 MiB") || strings.Contains(value, "91.0 MiB") || strings.Contains(value, "93.0 MiB") {
					t.Fatalf("header totals used the wrong source or included memory: %q", value)
				}
			}
			header := m.pageHeader()
			if header.summary != m.connectionTotals(false) || header.compactSummary != m.connectionTotals(true) {
				t.Fatal("connection totals are missing from the page header")
			}
			before := m.connectionTotals(false)
			m.connections.Search.SetValue("one.example.invalid")
			m.connectionActivate("conn.closed")
			if m.connectionTotals(false) != before {
				t.Fatal("search or archive selection changed core-wide cumulative totals")
			}
			bar := m.connectionView().Toolbar(160, m.connectionView().ToolbarRows(160))
			body := ansi.Strip(strings.Join(bar.Lines, "\n"))
			if strings.Contains(body, m.tr("connections.summary_download")) || strings.Contains(body, m.tr("connections.summary_upload")) || strings.Contains(body, "7.0 MiB") {
				t.Fatal("old summary metrics remain in the list toolbar")
			}
		})
	}
}

func TestConnectionsHeaderTotalsDistinguishUnavailableAndEmpty(t *testing.T) {
	for _, state := range []string{"nil", "unreceived", "unavailable", "empty", "zero"} {
		t.Run(state, func(t *testing.T) {
			m := totalsFixture(t, i18n.English)
			switch state {
			case "nil":
				m.runtime.snapshot.Connections = nil
			case "unreceived":
				m.runtime.received = false
			case "unavailable":
				m.runtime.snapshot.State = "unavailable"
			case "empty":
				m.runtime.snapshot.Connections.Connections = []controller.Connection{}
			case "zero":
				m.runtime.snapshot.Connections = &controller.ConnectionSnapshot{}
			}
			for _, compact := range []bool{false, true} {
				value := ansi.Strip(m.connectionTotals(compact))
				if state == "empty" {
					if !strings.Contains(value, "3.0 MiB") || !strings.Contains(value, "5.0 MiB") {
						t.Fatalf("empty active array discarded cumulative totals: %q", value)
					}
				} else if state == "zero" {
					if strings.Count(value, "0 B") != 2 || !strings.Contains(ansi.Strip(strings.Join(m.connectionView().Tabs().Layout(80).Lines, "\n")), m.tr("connections.tab_active")+" 0") {
						t.Fatalf("measured zero count or totals were hidden: %q", value)
					}
				} else if strings.Count(value, "--") != 2 || strings.Contains(value, "0 B") {
					t.Fatalf("unavailable totals were displayed as observed zeroes: %q", value)
				}
			}
		})
	}
}

func TestConnectionsHeaderTotalsFreezeWithPauseAndResume(t *testing.T) {
	m := totalsFixture(t, i18n.English)
	m, _ = update(m, key("p"))
	before := m.connectionTotals(false)
	fresh := liveRuntime()
	fresh.ObservedAt = time.Now()
	fresh.Connections = &controller.ConnectionSnapshot{DownloadTotal: 13 << 20, UploadTotal: 15 << 20, Connections: []controller.Connection{fixtureConnection("new", "new.example.invalid", 20)}}
	m = acceptConnectionsSample(m, fresh)
	if !m.connections.Capture.Paused() || m.connectionTotals(false) != before {
		t.Fatal("live connection updates changed paused header totals")
	}
	m, _ = update(m, key("p"))
	value := ansi.Strip(m.connectionTotals(false))
	if !strings.Contains(value, "13.0 MiB") || !strings.Contains(value, "15.0 MiB") {
		t.Fatalf("resume did not display latest header totals: %q", value)
	}
}

func TestConnectionsHeaderTotalsAndTabsRemainBoundedAcrossSizes(t *testing.T) {
	for _, language := range []string{i18n.English, i18n.Chinese} {
		m := totalsFixture(t, language)
		for _, size := range [][2]int{{160, 45}, {120, 32}, {80, 24}, {60, 20}, {40, 16}, {40, 10}, {20, 7}, {5, 2}, {160, 45}} {
			t.Run(fmt.Sprintf("%s/%dx%d", language, size[0], size[1]), func(t *testing.T) {
				m, _ = update(m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				assertScreen(t, m, size[0], size[1])
				if size[0] >= 40 && size[1] >= 16 {
					findTarget(t, m, "conn.search")
					findTarget(t, m, "conn.active")
					findTarget(t, m, "conn.closed")
					findTarget(t, m, "connection.first")
				}
				if size[0] == 160 {
					g := dashboardGeometry(m.dashboardOptions())
					header := ansi.Strip(strings.Join(strings.Split(m.screen, "\n")[:g.Y], "\n"))
					if !strings.Contains(header, "3.0 MiB") || !strings.Contains(header, "5.0 MiB") {
						t.Fatal("wide header did not render both cumulative totals above the list")
					}
				}
			})
		}
	}
}

func TestConnectionsHeaderTotalsStayAlignedAcrossUnitChanges(t *testing.T) {
	for _, lang := range []string{i18n.English, i18n.Chinese} {
		m := totalsFixture(t, lang)
		for _, width := range []int{40, 55, 70, 80, 120, 160} {
			m, _ = update(m, tea.WindowSizeMsg{Width: width, Height: 24})
			var first [4]int
			for i, pair := range [][2]int64{
				{2 << 30, 128 << 20}, {3<<30 + 128<<20, 1000 << 20},
				{1024<<30 - 1, 1023<<20 + 512<<10}, {4 << 30, 1 << 30}, {0, 0},
			} {
				snapshot := m.runtime.snapshot.Connections
				snapshot.DownloadTotal, snapshot.UploadTotal = pair[0], pair[1]
				m.layout()
				pause, closeAll := findTarget(t, m, "conn.pause"), findTarget(t, m, "conn.close-all")
				line := ansi.Strip(strings.Split(m.screen, "\n")[pause.Y])
				if width == 40 && (!strings.Contains(line, m.tr("connections.pause")) || !strings.Contains(line, m.tr("connections.close_all"))) {
					t.Fatalf("40-column header lost button labels in %q", line)
				}
				position := func(key, arrow string) int {
					for _, label := range []string{m.tr(key), arrow} {
						if prefix, _, found := strings.Cut(line, label); found {
							return ansi.StringWidth(prefix)
						}
					}
					t.Fatalf("%s/%d lost %s in %q", lang, width, key, line)
					return -1
				}
				got := [4]int{position("connections.summary_download", "↓"), position("connections.summary_upload", "↑"), pause.X, closeAll.X}
				if i == 0 {
					first = got
				} else if got != first {
					t.Fatalf("%s/%d moved counts or actions from %v to %v", lang, width, first, got)
				}
			}
		}
	}
}
