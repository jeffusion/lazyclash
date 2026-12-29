package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/tui/internal/modal"
)

type systemProxyBackend struct {
	*fakeBackend
	requests []bool
}

func TestUnsupportedSystemProxyShowsLocalizedReason(t *testing.T) {
	for _, lang := range []string{i18n.English, i18n.Chinese} {
		b := hostTUNBackend()
		b.snapshot.Capabilities.SystemProxy = app.Capability{Reason: i18n.New(i18n.English).T("diagnostic.systemProxy.policy")}
		b.snapshot.SystemProxy = app.SystemProxyStatus{Desktop: "GNOME"}
		m := ready(b)
		m.locale = i18n.New(lang)
		doc := modal.Document{Width: 160, Locale: m.locale}
		actions := m.systemProxyDocument(&doc)
		m.stopRuntime()
		text := ansi.Strip(strings.Join(doc.Lines, "\n"))
		if len(actions) != 1 || actions[0].ID != "ports.cancel" || !strings.Contains(text, "GNOME") ||
			!strings.Contains(text, m.tr("diagnostic.systemProxy.policy")) || strings.Contains(text, m.tr("bypass.offline")) {
			t.Fatalf("unavailable proxy (%s) %v\n%s", lang, actions, text)
		}
	}
}

func (b *systemProxyBackend) SetSystemProxy(_ context.Context, enabled bool) error {
	b.requests = append(b.requests, enabled)
	s := &b.snapshot.SystemProxy
	s.CanEnable, s.CanDisable = b.snapshot.Installed && !enabled, enabled
	s.State, s.Mode, s.Address = "off", "none", ""
	if enabled {
		s.State, s.Mode, s.Address = "on", "manual", "127.0.0.1:7890"
	}
	return nil
}

func TestSystemProxyRefreshOnDesktopReturn(t *testing.T) {
	b := hostTUNBackend()
	b.snapshot.Capabilities.SystemProxy.Supported = true
	b.snapshot.SystemProxy = app.SystemProxyStatus{State: "off", CanEnable: true}
	m := ready(b)
	defer m.stopRuntime()
	b.snapshot.SystemProxy = app.SystemProxyStatus{Mode: "manual", State: "on", CanDisable: true}
	m, cmd := update(m, tea.BlurMsg{}, tea.FocusMsg{})
	m, _ = update(m, awaitMessage(t, cmd, func(msg tea.Msg) bool { _, ok := msg.(coreStatusMsg); return ok }))
	if m.snapshot.SystemProxy.State != "on" {
		t.Fatal("stale desktop proxy after switching back to the terminal")
	}
}

func TestSystemProxyRoundTripUsesDesktopReadback(t *testing.T) {
	b := &systemProxyBackend{fakeBackend: hostTUNBackend()}
	b.snapshot.Capabilities.SystemProxy.Supported = true
	b.snapshot.SystemProxy = app.SystemProxyStatus{Desktop: "KDE Plasma", State: "off", CanEnable: true}
	b.snapshot.TerminalProxy.State = "off"
	m := ready(b.fakeBackend)
	defer m.stopRuntime()
	m.width, m.height, m.backend, m.focus = 80, 24, b, "network.configure"
	m, _ = update(m, special(tea.KeyEnter))
	if m.page != "settings" || m.focus != "network.terminalDetails" {
		t.Fatalf("configuration did not open on the desktop row: %s %s", m.page, m.focus)
	}
	m.focus = "network.systemDetails"
	m, _ = update(m, special(tea.KeyEnter))
	if !m.network.Open || m.network.Focus != "ports.cancel" || !slices.Equal(m.network.Controls, []string{"ports.cancel", "system.enable"}) {
		t.Fatalf("unexpected desktop controls: %v", m.network.Controls)
	}
	m.layout()
	m, _ = update(m, special(tea.KeyEscape), special(tea.KeyEscape))
	if m.page != "overview" || m.focus != "network.configure" {
		t.Fatalf("Escape lost the overview entry: %s %s", m.page, m.focus)
	}
	for _, want := range []bool{true, false} {
		m.focus = "system.toggle"
		cmd := m.activate(m.focus)
		if !m.navigationOptions().networkView().DesktopStatus().Toggle.Pending || m.activate(m.focus) != nil {
			t.Fatal("the in-flight desktop operation accepted repeated input")
		}
		m, _ = update(m, actionCmd(t, cmd)())
		status := m.navigationOptions().networkView().DesktopStatus()
		label := m.tr("dashboard.network.off")
		if want {
			label = m.tr("dashboard.network.on")
		}
		doc := modal.Document{Width: 72, Locale: m.locale}
		m.systemProxyDocument(&doc)
		details := ansi.Strip(strings.Join(doc.Lines, "\n"))
		if !strings.Contains(details, m.tr("system.scope")) {
			t.Fatal("system proxy details must explain which apps use it")
		}
		if status.Label() != label || want && !strings.Contains(details, "127.0.0.1:7890") || !want && !strings.Contains(details, label) {
			t.Fatalf("desktop summary and details should both show %q after readback", label)
		}
		control := status.Toggle
		if !control.Enabled() || control.On != want || !hasAction(overviewFrame(m.navigationOptions()).Card("overview.card.dashboard.overview.network", 80).Targets, "system.toggle") ||
			m.snapshot.TUN || m.snapshot.TerminalProxy.State != "off" {
			t.Fatalf("incorrect network controls after toggling system proxy to %t", want)
		}
	}
	if !slices.Equal(b.requests, []bool{true, false}) {
		t.Fatalf("incorrect desktop requests: %v", b.requests)
	}
	b.snapshot.Capabilities.SystemProxy.Supported = false
	m.adoptSnapshot(b.snapshot)
	if m.activate("system.toggle") != nil || hasAction(overviewFrame(m.navigationOptions()).Card("overview.card.dashboard.overview.network", 80).Targets, "system.toggle") {
		t.Fatal("an unavailable desktop still exposed a toggle")
	}
}

func TestOtherProxyLooksOffAndCanBeDisabledWithoutCore(t *testing.T) {
	for _, lang := range []string{i18n.English, i18n.Chinese} {
		for _, installed := range []bool{true, false} {
			b := &systemProxyBackend{fakeBackend: hostTUNBackend()}
			b.snapshot.Installed = installed
			b.snapshot.Capabilities.SystemProxy.Supported = true
			b.snapshot.SystemProxy = app.SystemProxyStatus{State: "off", Desktop: "GNOME", Mode: "manual", Address: "proxy.example:3128", CanDisable: true, CanEnable: installed}
			m := ready(b.fakeBackend)
			m.backend, m.width, m.height, m.locale = b, 100, 30, i18n.New(lang)
			m.page, m.focus = "settings", "network.systemDetails"
			m.layout()
			if text := ansi.Strip(m.screen); strings.Contains(text, "proxy.example") || strings.Contains(text, m.tr("system.mode.manual")) || hasAction(m.targets, "system.toggle") != installed {
				t.Fatalf("extra information or incorrect switch in the proxy row\n%s", text)
			}
			m, _ = update(m, special(tea.KeyEnter))
			m.layout()
			if !m.network.Open || m.network.Focus != "ports.cancel" || !slices.Equal(m.network.Controls, []string{"ports.cancel", "system.disable"}) || !strings.Contains(ansi.Strip(m.screen), "proxy.example:3128") {
				t.Fatalf("incorrect external desktop actions %v\n%s", m.network.Controls, ansi.Strip(m.screen))
			}
			m, cmd := clickTarget(t, m, "system.disable")
			m, _ = update(m, actionCmd(t, cmd)())
			if !slices.Equal(b.requests, []bool{false}) || m.network.Open || m.snapshot.SystemProxy.CanDisable {
				t.Fatal("desktop proxy was not turned off")
			}
			m.stopRuntime()
		}
	}
}

func TestExternalPACSwitchEnablesWithoutConfirmation(t *testing.T) {
	b := &systemProxyBackend{fakeBackend: hostTUNBackend()}
	b.snapshot.Capabilities.SystemProxy.Supported = true
	b.snapshot.SystemProxy = app.SystemProxyStatus{State: "off", Desktop: "KDE Plasma", Mode: "auto", CanEnable: true, CanDisable: true}
	m := ready(b.fakeBackend)
	defer m.stopRuntime()
	m.backend, m.focus, m.width, m.height = b, "system.toggle", 120, 32
	m.layout()
	if s := m.navigationOptions().networkView().DesktopStatus(); !s.Toggle.Enabled() || s.Toggle.On || s.Label() != m.tr("dashboard.network.off") || strings.Contains(ansi.Strip(m.screen), "PAC") {
		t.Fatal("the main switch should look like a normal OFF switch")
	}
	m, cmd := update(m, special(tea.KeyEnter))
	if !m.busy || m.network.Open {
		t.Fatal("direct click was blocked")
	}
	m, _ = update(m, actionCmd(t, cmd)())
	if !slices.Equal(b.requests, []bool{true}) || m.snapshot.SystemProxy.State != "on" {
		t.Fatal("failed to enable over PAC")
	}
}
