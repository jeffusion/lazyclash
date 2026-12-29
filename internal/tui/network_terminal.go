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
	p := &m.network
	if p.Parent != nil {
		p = p.Parent // The account picker suspends the terminal editor.
	}
	return network.TerminalEnvironment{Port: port, Shell: m.snapshot.TerminalProxy.Shell, Format: p.Terminal.CopyFormat,
		AuthRequired: m.snapshot.TerminalAuthRequired}
}

func (m *Model) canChooseTerminalFormat() bool {
	p := &m.network
	return p.Open && p.Kind == "terminal" && p.Step == "edit" && !m.busy && !m.quitting && m.terminalEnvironment().CanChooseFormat()
}

func (m *Model) applyTerminalFormat(result widget.MenuResult) {
	if !result.Closed || !m.canChooseTerminalFormat() {
		return
	}
	m.hover = ""
	p := &m.network
	p.Focus, p.Reveal = network.TerminalFormatID, true
	if !shellproxy.SupportsEnvironmentCommand(result.Action, false) {
		return
	}
	p.Terminal.CopyFormat = result.Action
	env := m.terminalEnvironment()
	if env.CanApply() {
		p.Focus = "terminal.copyApply"
	} else if shellproxy.ManualShell(env.Shell) && env.Port == 0 {
		p.Focus = "terminal.copyClose"
	}
}

func (m *Model) terminalInitialFocus() string {
	env := m.terminalEnvironment()
	switch {
	case networkview.IntegrationCommand(m.snapshot.TerminalProxy) != "":
		return "terminal.copyActivation"
	case m.canUpdateTerminalIntegration():
		return "terminal.updateIntegration"
	case env.CanApply():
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

func (m *Model) terminalDocument(d *modal.Document) []modal.Action {
	p := &m.network
	if p.Step == "applying" {
		d.Working(m.spinner.View(), m.tr("network.terminalConfig.saving"))
		return []modal.Action{{ID: "ports.cancel", Label: m.tr("ports.cancel")}}
	}
	view := m.navigationOptions().networkView()
	env := m.terminalEnvironment()
	automatic := view.HasAutomaticTerminal()
	d.Disabled = func(id string) bool { return id == "ports.save" && !p.Terminal.Changed() }
	name := network.ShellName(env.Shell)
	if name == "" {
		name = m.tr("dashboard.status.unknown")
	}
	d.Value(m.tr("network.terminalConfig.shell"), name)
	state, help := m.terminalState(view)
	d.Value(m.tr("network.terminalConfig.state"), state)
	address := m.tr("dashboard.status.unavailable")
	if env.Port > 0 {
		address = net.JoinHostPort(proxy.Host, strconv.Itoa(env.Port))
	}
	d.Value(m.tr("network.manualConfig.address"), address)
	if help != "" {
		d.Hint(help)
	}
	if detail := view.TerminalDiagnostic(); detail != "" {
		d.Line(layout.Clean(detail))
	}
	d.Blank()
	if networkview.IntegrationCommand(m.snapshot.TerminalProxy) != "" {
		d.Control("terminal.copyActivation", m.tr("terminal.activationCopy"), p.Focus, widget.ButtonModalSecondary)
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
	m.networkEditor().TerminalCommands(d, env, m.menu.SelectOpen(network.TerminalFormatID))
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
