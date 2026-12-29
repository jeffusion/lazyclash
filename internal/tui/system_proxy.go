package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/tui/internal/modal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
)

func (m *Model) systemProxyDocument(d *modal.Document) []modal.Action {
	buttons := []modal.Action{{ID: "ports.cancel", Label: m.tr("ports.back")}}
	view := m.navigationOptions().networkView()
	if view.StateUnavailable {
		d.Line(m.tr("dashboard.status.unavailable"))
		return buttons
	}
	m.systemProxyReadback(d)
	d.Blank()
	d.Hint(m.tr("system.scope"))
	if action := view.DesktopAction(); action != "" {
		buttons = append(buttons, modal.Action{ID: action, Label: m.tr(action)})
	}
	return buttons
}

func (m *Model) systemProxyReadback(d *modal.Document) {
	s := m.snapshot.SystemProxy
	if s.Desktop != "" {
		d.Value(m.tr("system.desktop"), s.Desktop)
	}
	if reason := m.snapshot.Capabilities.SystemProxy.Reason; !m.snapshot.Capabilities.SystemProxy.Supported {
		if reason == "" {
			reason = m.tr("bypass.offline")
		}
		d.Line(layout.Clean(m.locale.Detail(reason)))
		return
	}
	state := m.tr("dashboard.status.unknown")
	switch {
	case s.State == "on":
		state = "lazyclash"
	case s.CanDisable:
		state = m.tr("system.mode." + s.Mode)
	case s.State == "off":
		state = m.tr("dashboard.network.off")
	}
	d.Value(m.tr("dashboard.field.systemProxy"), state)
	if s.Address != "" {
		d.Value(m.tr("settings.proxyAddress"), layout.Clean(s.Address))
	} else if s.Mode == "manual" {
		d.Line(m.tr("system.hiddenAddress"))
	}
	if s.Detail != "" {
		d.Line(layout.Clean(m.locale.Detail(s.Detail)))
	} else if !s.CanEnable && s.State == "off" {
		d.Line(m.tr("system.listenerRequired"))
	}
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
