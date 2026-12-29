package tui

import (
	"net"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/proxy/shellproxy"
	"github.com/nelvko/lazyclash/internal/tui/internal/modal"
	"github.com/nelvko/lazyclash/internal/tui/internal/networkview"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/panels/network"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

func (m *Model) saveTerminalDefault() tea.Cmd {
	p := &m.network
	if !p.Terminal.Changed() || !m.navigationOptions().networkView().HasAutomaticTerminal() {
		return nil
	}
	ctx := m.newJob("terminal-default")
	id, backend, draft := m.id, m.backend, p.Terminal
	p.BeginApply()
	m.message = m.tr("network.terminalConfig.saving")
	return tea.Batch(func() tea.Msg {
		err := backend.SaveTerminalDefault(ctx, draft.OriginalDefault, draft.DefaultEnabled)
		return networkMsg{id: id, kind: "terminal-default", terminalDefault: draft.DefaultEnabled, err: err}
	}, m.spinner.Tick)
}

func (m *Model) terminalEnvironment() network.TerminalEnvironment {
	var port int
	if m.snapshotReady && !m.snapshotStale {
		port = networkview.ManualPort(m.snapshot)
	}
	return network.TerminalEnvironment{Port: port, Shell: m.snapshot.TerminalProxy.Shell,
		Bypass: m.snapshot.TerminalBypass.Custom, AuthRequired: m.snapshot.TerminalAuthRequired}
}

func (m *Model) terminalInitialFocus() string {
	env := m.terminalEnvironment()
	switch {
	case networkview.IntegrationCommand(m.snapshot.TerminalProxy) != "":
		return "terminal.copyActivation"
	case m.canUpdateTerminalIntegration():
		return "terminal.updateIntegration"
	case env.Port > 0 && shellproxy.SupportsEnvironmentCommand(env.Shell):
		return "terminal.copyApply"
	case env.Port > 0 && env.AuthRequired:
		return "terminal.copyCredentialHTTP"
	case env.Port > 0:
		return "terminal.copyHTTP"
	case m.navigationOptions().networkView().HasAutomaticTerminal():
		return "terminal.default"
	case shellproxy.ManualShell(env.Shell):
		return "terminal.copyClose"
	default:
		return "ports.cancel"
	}
}

func terminalShellName(shell string) string {
	switch shell {
	case "bash":
		return "Bash"
	case "zsh":
		return "Zsh"
	case "fish":
		return "Fish"
	case "dash":
		return "Dash"
	case "nu":
		return "Nushell"
	}
	return shell
}

func (m *Model) terminalDocument(d *modal.Document) []modal.Action {
	p := &m.network
	if p.Step == "applying" {
		d.Working(m.spinner.View(), m.tr("network.terminalConfig.saving"))
		return []modal.Action{{ID: "ports.cancel", Label: m.tr("ports.cancel")}}
	}
	view := m.navigationOptions().networkView()
	env := m.terminalEnvironment()
	automatic := view.HasAutomaticTerminal()
	d.Disabled = func(id string) bool {
		switch id {
		case "ports.save":
			return !p.Terminal.Changed()
		case "terminal.copyApply", "terminal.copyHTTP", "terminal.copySOCKS":
			return env.Port == 0
		}
		return false
	}
	name := terminalShellName(env.Shell)
	if name == "" {
		name = m.tr("dashboard.status.unknown")
	}
	d.CompactValue(m.tr("network.terminalConfig.shell"), name)
	state, help := m.terminalState(view)
	d.CompactValue(m.tr("network.terminalConfig.state"), state)
	address := m.tr("dashboard.status.unavailable")
	if env.Port > 0 {
		address = net.JoinHostPort(proxy.Host, strconv.Itoa(env.Port))
	}
	d.CompactValue(m.tr("network.manualConfig.address"), address)
	if help != "" {
		d.Hint(help)
	}
	if detail := view.TerminalDiagnostic(); detail != "" {
		d.Line(layout.Clean(detail))
	}
	d.Blank()
	control := func(id string) {
		d.PreferGap()
		d.Control(id, m.tr(network.CopyHint(id)), p.Focus, widget.ButtonModalSecondary)
	}
	if networkview.IntegrationCommand(m.snapshot.TerminalProxy) != "" {
		control("terminal.copyActivation")
		if m.snapshot.TerminalProxy.State == "off" {
			d.Hint(m.tr("terminal.loadOnly"))
		} else {
			d.Hint(m.tr("terminal.activation"))
		}
		d.Blank()
	}
	if m.canUpdateTerminalIntegration() {
		d.Control("terminal.updateIntegration", m.tr("dashboard.network.updateIntegration"), p.Focus, widget.ButtonModalSecondary)
		d.Blank()
	}
	if shellproxy.SupportsEnvironmentCommand(env.Shell) {
		control("terminal.copyApply")
		if env.AuthRequired && env.Port > 0 {
			d.Hint(m.tr("network.manualConfig.authCommandHelp"))
			control("terminal.copyCredentialHTTP")
		}
		if !automatic && shellproxy.ManualShell(env.Shell) {
			control("terminal.copyClose")
		}
	} else if env.AuthRequired && env.Port > 0 {
		d.Hint(m.tr("network.manualConfig.authAddressHelp"))
		control("terminal.copyCredentialHTTP")
		control("terminal.copyCredentialSOCKS")
	} else {
		control("terminal.copyHTTP")
		control("terminal.copySOCKS")
	}
	if !automatic {
		return []modal.Action{{ID: "ports.cancel", Label: m.tr("profiles.close")}}
	}
	d.Blank()
	m.networkEditor().ControlSwitch(d, "terminal.default", m.tr("network.terminalConfig.default"), p.Terminal.DefaultEnabled)
	return []modal.Action{{ID: "ports.cancel", Label: m.tr("ports.cancel")}, {ID: "ports.save", Label: m.tr("profile_settings.save")}}
}

func (m *Model) terminalState(view networkview.State) (state, help string) {
	status := m.snapshot.TerminalProxy
	issue := view.TerminalIssue()
	switch {
	case view.StateUnavailable:
		return m.tr("dashboard.status.unknown"), ""
	case networkview.TerminalAuthMismatch(m.snapshot):
		return m.tr("network.terminalConfig.authMismatch"), m.tr("network.terminalConfig.checkConfig")
	case issue.Reason != "":
		if issue.Help != "" {
			help = m.tr(issue.Help)
		}
		return m.tr(issue.Reason), help
	case status.ShowExternal():
		state = m.tr("terminal.state.external")
	case !view.HasAutomaticTerminal():
		state = m.tr(view.ManualStatusKey())
	case status.RevisionOnly:
		state = m.tr("terminal.state.unchanged", m.terminalDefaultLabel(status.Desired))
	default:
		state = m.tr("terminal.state." + status.State)
	}
	switch {
	case m.snapshot.TerminalCanOpenBash():
		help = m.tr("dashboard.network.temporaryHelp")
	case !view.HasAutomaticTerminal() && !shellproxy.ManualShell(status.Shell):
		help = m.tr("network.manualConfig.direct")
	case m.snapshot.TerminalListenerIssue() == app.TerminalCoreStopped && (view.HasAutomaticTerminal() || status.ShowExternal()):
		help = m.tr("network.manualConfig.stopped")
	case status.Managed && m.snapshot.TerminalAuthRequired:
		help = m.tr("network.terminalConfig.authHelp")
	}
	return state, help
}
