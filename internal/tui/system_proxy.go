package tui

import (
	"context"
	"net"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/tui/internal/modal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
)

func (m *Model) systemProxyDocument(d *modal.Document) []modal.Action {
	buttons := []modal.Action{{ID: "ports.cancel", Label: m.tr("profiles.close")}}
	o := m.navigationOptions()
	if !o.networkView().CanOpenSettings() || o.StateUnavailable {
		d.Line(m.tr("dashboard.status.unavailable"))
		return buttons
	}
	view := o.networkView()
	if m.network.Step == "review" {
		buttons = []modal.Action{{ID: "ports.back", Label: m.tr("ports.back")}}
		if !view.CanInitializePlasma() {
			d.Line(m.tr("system.unconfirmed"))
			return buttons
		}
		d.Line(m.tr("system.plasmaConfirm"))
		d.Blank()
		d.Hint(m.tr("system.plasmaRestart"))
		return append(buttons, modal.Action{ID: "ports.apply", Label: m.tr("system.plasmaApply")})
	}
	if view.HasDesktop() {
		m.systemProxyReadback(d)
	} else {
		if name := o.Snapshot.SystemProxy.Desktop; name != "" {
			d.Value(m.tr("system.desktop"), name)
			d.Blank()
		}
		if reason := o.Snapshot.Capabilities.SystemProxy.Reason; reason != "" {
			d.Line(layout.Clean(m.locale.Detail(reason)))
		} else {
			d.Line(m.tr("bypass.offline"))
		}
	}
	d.Blank()
	d.Hint(m.tr("system.scope"))
	if view.CanInitializePlasma() {
		buttons = append(buttons, modal.Action{ID: "system.plasmaInit", Label: m.tr("system.plasmaInit")})
	}
	if action := view.DesktopAction(); action != "" {
		buttons = append(buttons, modal.Action{ID: action, Label: m.tr(action)})
	}
	return buttons
}

func (m *Model) systemProxyReadback(d *modal.Document) {
	o := m.navigationOptions()
	s := o.Snapshot.SystemProxy
	d.Value(m.tr("system.desktop"), s.Desktop)
	state := m.tr("dashboard.status.unknown")
	switch s.State {
	case "on", "off":
		state = m.tr("dashboard.network." + s.State)
	case "unavailable", "unapplied", "conflict":
		state = m.tr("system.state." + s.State)
	}
	d.Value(m.tr("dashboard.field.systemProxy"), state)
	if s.Port > 0 {
		d.Value(m.tr("ports.proxy_address"), net.JoinHostPort(proxy.Host, strconv.Itoa(s.Port)))
	}
	if o.networkView().DesktopAction() == "system.release" {
		d.Line(m.tr("system.keepExternal"))
	} else if s.Detail != "" {
		d.Line(layout.Clean(m.locale.Detail(s.Detail)))
	} else if s.State == "off" && !s.CanEnable {
		d.Line(m.tr("system.listenerRequired"))
	}
	if s.PlasmaInherits {
		d.Line(m.tr("system.plasmaReload"))
	}
}

func (m *Model) initializePlasmaProxy() tea.Cmd {
	backend, ok := m.backend.(interface {
		InitializePlasmaProxy(context.Context) error
	})
	if !ok || !m.navigationOptions().networkView().CanInitializePlasma() {
		return nil
	}
	m.closeNetwork()
	return m.begin(m.tr("system.updating"), m.tr("system.plasmaInitialized"), backend.InitializePlasmaProxy,
		notificationOperation{Key: "system-proxy:initialize", Context: m.tr("dashboard.field.systemProxy")})
}

func (m *Model) systemProxyAction(enabled bool) tea.Cmd {
	backend, ok := m.backend.(interface {
		SetSystemProxy(context.Context, bool) error
	})
	if !ok {
		return nil
	}
	action := "disable"
	if enabled {
		action = "enable"
	}
	return m.begin(m.tr("system.updating"), m.tr("system.updated"), func(ctx context.Context) error {
		return backend.SetSystemProxy(ctx, enabled)
	}, notificationOperation{Key: "system-proxy:" + action, Context: m.tr("dashboard.field.systemProxy")})
}
