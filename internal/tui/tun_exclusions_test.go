package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
	"github.com/nelvko/lazyclash/internal/tui/panels/network"
)

func (b *fakeBackend) SetObservedTUNExclusions(ctx context.Context, list []string, review app.TUNReview) error {
	if review != b.snapshot.TUNReview() || !b.snapshot.CanEditTUNExclusions() {
		return errors.New("stale TUN review")
	}
	b.snapshot.TUNExcludeCIDRs = slices.Clone(list)
	return nil
}

func exclusionFixture(lang string, w, h int, b *fakeBackend) Model {
	b.snapshot.Capabilities.TUNScope = "host"
	m := ready(b)
	m.width, m.height, m.locale = w, h, i18n.New(lang)
	m.page, m.focus = "settings", "network.tunDetails"
	m.openNetwork("tun")
	m.layout()
	return m
}

func TestTUNExclusions(t *testing.T) {
	for _, lang := range []string{i18n.English, i18n.Chinese} {
		for _, size := range [][2]int{{160, 45}, {120, 32}, {80, 24}, {40, 16}} {
			t.Run(fmt.Sprint(lang, size), func(t *testing.T) {
				b := hostTUNBackend()
				m := exclusionFixture(lang, size[0], size[1], b)
				defer m.stopRuntime()
				assertScreen(t, m, m.width, m.height)
				m, _ = update(m, key("tab"))
				m, _ = update(m, key("enter"))
				if m.network.Focus != network.TUNExclusionField {
					t.Fatalf("%v\n%s", m.network.Controls, ansi.Strip(m.screen))
				}
				list := []string{"192.0.2.0/24", "2001:db8::/32"}
				m, _ = update(m, tea.PasteMsg{Content: strings.Join(list, "\r\n")})
				assertScreen(t, m, m.width, m.height)
				m, _ = clickTarget(t, m, "ports.save")
				if m.network.Focus != "ports.back" || !slices.Equal(m.network.TUN.Exclusions, list) || !strings.Contains(ansi.Strip(m.screen), "VPN") {
					t.Fatal(ansi.Strip(m.screen))
				}
				assertScreen(t, m, m.width, m.height)
				m, _ = update(m, key("enter"))
				if m.network.Focus != network.TUNExclusionField || m.busy || len(b.snapshot.TUNExcludeCIDRs) > 0 {
					t.Fatal("default action saved")
				}
				m, _ = clickTarget(t, m, "ports.save")
				m, _ = update(m, key("esc"))
				m, _ = clickTarget(t, m, "ports.save")
				m, _ = update(m, key("tab"))
				m, cmd := update(m, key("enter"))
				m, _ = update(m, actionCmd(t, cmd)())
				if !slices.Equal(m.snapshot.TUNExcludeCIDRs, list) || m.network.Kind != "tun" {
					t.Fatal(ansi.Strip(m.screen))
				}
				m, _ = clickTarget(t, m, "tun.exclusions")
				m, _ = clickTarget(t, m, "tun.clearList")
				if m.network.Textarea(network.TUNExclusionField).Value() != "" || !slices.Equal(b.snapshot.TUNExcludeCIDRs, list) {
					t.Fatal("clear must only edit draft")
				}
				m, _ = update(m, key("esc"))
				if m.network.Focus != "tun.exclusions" || m.network.Kind != "tun" {
					t.Fatal("lost parent")
				}
				m, _ = clickTarget(t, m, "tun.exclusions")
				m, _ = clickTarget(t, m, "tun.clearList")
				m, _ = clickTarget(t, m, "ports.save")
				m, cmd = clickTarget(t, m, "ports.apply")
				m, _ = update(m, actionCmd(t, cmd)())
				if len(m.snapshot.TUNExcludeCIDRs) != 0 {
					t.Fatal("did not clear list")
				}
			})
		}
	}
}

func TestTUNExclusionsRunningCoreAndFailedSave(t *testing.T) {
	b := hostTUNBackend()
	b.snapshot.Service.Active, b.snapshot.Service.State, b.snapshot.TUNActual = true, "active", new(false)
	m := exclusionFixture(i18n.Chinese, 80, 24, b)
	defer m.stopRuntime()
	m, _ = clickTarget(t, m, "tun.exclusions")
	m, _ = update(m, tea.PasteMsg{Content: "192.0.2.0/24"})
	m, _ = clickTarget(t, m, "ports.save")
	b.snapshot.Generation = "new-generation"
	m, cmd := clickTarget(t, m, "ports.apply")
	m, _ = update(m, actionCmd(t, cmd)())
	if m.network.Step != "edit" || m.network.Problem == "" || m.network.Textarea(network.TUNExclusionField).Value() != "192.0.2.0/24" || hasAction(m.targets, "ports.save") || len(b.snapshot.TUNExcludeCIDRs) > 0 {
		t.Fatal(ansi.Strip(m.screen))
	}
}

func TestTUNExclusionsBlocked(t *testing.T) {
	for _, lang := range []string{i18n.English, i18n.Chinese} {
		for name, change := range map[string]func(*Model){
			"enabled": func(m *Model) { m.snapshot.TUN = true },
			"active": func(m *Model) {
				m.snapshot.Service.Active = true
				m.snapshot.Service.State = "active"
				m.snapshot.TUNActual = new(true)
			},
			"unknown":     func(m *Model) { m.snapshot.Service.Active = true; m.snapshot.Service.State = "active" },
			"stale":       func(m *Model) { m.snapshotStale = true },
			"unsupported": func(m *Model) { m.snapshot.Capabilities.TUN.Supported = false },
			"generation":  func(m *Model) { m.snapshot.Generation = "changed" },
		} {
			t.Run(lang+name, func(t *testing.T) {
				m := exclusionFixture(lang, 80, 24, hostTUNBackend())
				defer m.stopRuntime()
				m, _ = clickTarget(t, m, "tun.exclusions")
				m, _ = update(m, tea.PasteMsg{Content: "192.0.2.0/24\n\n192.0.2.1/24"})
				m, _ = clickTarget(t, m, "ports.save")
				if m.network.Problem != m.tr("tun.exclusions.host", 3) || m.network.Step != "edit" {
					t.Fatal("invalid CIDR reached review")
				}
				m, _ = clickTarget(t, m, "tun.clearList")
				m, _ = update(m, tea.PasteMsg{Content: "192.0.2.0/24"})
				m, _ = clickTarget(t, m, "ports.save")
				change(&m)
				m.layout()
				if m.activateNetwork("ports.apply") != nil || m.busy || hasAction(m.targets, "ports.apply") {
					t.Fatal(ansi.Strip(m.screen))
				}
				m, _ = update(m, key("esc"))
				if m.network.Textarea(network.TUNExclusionField).Value() != "192.0.2.0/24" || hasAction(m.targets, "ports.save") {
					t.Fatal("lost or enabled stale draft")
				}
				m, _ = update(m, key("esc"))
				if name != "generation" && hasAction(m.targets, "tun.exclusions") {
					t.Fatal("opened editor without confirmed off state")
				}
			})
		}
	}
}

// TestTUNExclusionsPTYFixture starts on TUN details with an in-memory instance.
func TestTUNExclusionsPTYFixture(t *testing.T) {
	report := ptyReportPath(t, "TUN_EXCLUSIONS")
	b := hostTUNBackend()
	switch os.Getenv("LAZYCLASH_TUN_EXCLUSIONS_PTY_STATE") {
	case "on":
		b.snapshot.TUN = true
		b.snapshot.Service.Active = true
		b.snapshot.Service.State = "active"
		b.snapshot.TUNActual = new(true)
	case "saved":
		b.snapshot.TUNExcludeCIDRs = []string{"192.0.2.0/24", "2001:db8::/32"}
	}
	m := exclusionFixture(ptyLanguage("TUN_EXCLUSIONS"), 80, 24, b)
	defer m.stopRuntime()
	if _, err := terminal.NewProgram(m, os.Stdout).Run(); err != nil {
		t.Fatal(err)
	}
	writePTYReport(t, report, b.snapshot.TUNExcludeCIDRs)
}
