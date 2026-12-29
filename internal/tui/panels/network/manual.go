package network

import (
	"fmt"

	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/proxy/shellproxy"
	"github.com/nelvko/lazyclash/internal/tui/internal/modal"
	"github.com/nelvko/lazyclash/internal/tui/layout"
	"github.com/nelvko/lazyclash/internal/tui/theme"
	"github.com/nelvko/lazyclash/internal/tui/widget"
)

// TerminalEnvironment describes the observed terminal endpoint without retaining credentials.
// A stopped or unverified endpoint has port zero and still permits manual cleanup.
type TerminalEnvironment struct {
	Port          int
	Shell, Format string
	AuthRequired  bool
}

func (m TerminalEnvironment) Clipboard(id string) string {
	format, port := m.CommandFormat(), m.Port
	switch id {
	case "terminal.copyClose":
		if shellproxy.ManualShell(m.Shell) {
			return shellproxy.ManualCloseCommand(format)
		}
	case "terminal.copyApply":
		return shellproxy.EnvironmentCommand(format, port, m.AuthRequired)
	case "terminal.copyHTTP", "terminal.copySOCKS":
		if port > 0 && !m.AuthRequired && format == "" {
			scheme := "http"
			if id == "terminal.copySOCKS" {
				scheme = "socks5h"
			}
			return fmt.Sprintf("%s://%s:%d", scheme, proxy.Host, port)
		}
	}
	return ""
}

const TerminalFormatID = "terminal.copyFormat"

// Leave the override empty until the user chooses a paste destination.
// The observed shell still controls activation, cleanup and preferences.
func (m TerminalEnvironment) CommandFormat() string {
	if m.Format != "" {
		return m.Format
	}
	if shellproxy.SupportsEnvironmentCommand(m.Shell, false) {
		return m.Shell
	}
	return ""
}

func (m TerminalEnvironment) CanChooseFormat() bool {
	return m.Port > 0 || shellproxy.ManualShell(m.Shell)
}

func (m TerminalEnvironment) FormatSelect(icons widget.Icons) widget.Select {
	posix := "bash"
	if m.Shell == "zsh" || m.Shell == "dash" {
		posix = m.Shell
	}
	return widget.Select{Icons: icons, Value: m.CommandFormat(), Items: []widget.MenuItem{
		{ID: posix, Label: "Bash / Zsh / Dash"},
		{ID: "fish", Label: "Fish"},
		{ID: "nu", Label: "Nushell"},
		{ID: "powershell", Label: "PowerShell"},
		{ID: "cmd", Label: "CMD"},
	}}
}

func (m TerminalEnvironment) CanApply() bool {
	return m.Port > 0 && shellproxy.SupportsEnvironmentCommand(m.CommandFormat(), m.AuthRequired)
}

func (m Editor) TerminalCommands(d *modal.Document, env TerminalEnvironment, expanded bool) {
	format := env.CommandFormat()
	enabled := env.CanApply()
	copyRow := func(id, label string, enabled bool) {
		m.terminalAction(d, label, m.copyButton(id, CopyHint(id), enabled))
	}

	// Show the actual shell name for the shared Bash / Zsh / Dash syntax.
	// The full menu can grow to the left without moving the copy icon.
	copy := m.copyButton("terminal.copyApply", "network.manualConfig.applyHelp", enabled)
	trigger := widget.Select{Icons: d.Icons, Value: ShellName(format)}
	if format == "" {
		trigger.Placeholder = m.Locale.T("network.manualConfig.choose")
	}
	face, hit := trigger.Render(TerminalFormatID, widget.ButtonOptions{
		Decorations: d.Decorations, Surface: theme.ModalBackground, Plain: d.Plain,
		Focused: d.Pointer.Keyboard(m.Panel.Focus) == TerminalFormatID, Hovered: d.Hover == TerminalFormatID,
		Disabled: !env.CanChooseFormat(),
	}, expanded, d.Width-ansi.StringWidth(copy.Lines[0])-1)
	field := layout.Block{Lines: []string{face}}
	if hit.ID != "" {
		hit.SelectRight = true
		field.Targets = []layout.Region{hit}
	}
	m.terminalAction(d, "variables", widget.Join(1, field, copy))

	if env.AuthRequired && env.Port > 0 {
		if enabled {
			d.Hint(m.Locale.T("network.manualConfig.authCommandHelp"))
		} else if format == "" {
			d.Hint(m.Locale.T("network.manualConfig.authAddressHelp"))
		} else {
			d.Hint(m.Locale.T("network.manualConfig.authUnsupported"))
		}
		copyRow("terminal.copyCredentialHTTP", "credentialHTTP", true)
		if !enabled {
			copyRow("terminal.copyCredentialSOCKS", "credentialSOCKS", true)
		}
	} else if format == "" {
		copyRow("terminal.copyHTTP", "http", env.Port > 0)
		copyRow("terminal.copySOCKS", "socks", env.Port > 0)
	}
	if shellproxy.ManualShell(env.Shell) {
		copyRow("terminal.copyClose", "closeCommand", true)
	}
}

func (m Editor) terminalAction(d *modal.Document, key string, actions layout.Block) {
	d.PreferGap()
	left := d.Width - ansi.StringWidth(actions.Lines[0])
	label := m.Locale.T("network.manualConfig." + key)
	if key == "variables" && ansi.StringWidth(label)+2 > left {
		label = m.Locale.T("network.manualConfig.variablesShort")
	}
	if ansi.StringWidth(label)+2 > left {
		d.Hint(label)
		label = ""
	}
	prefix := theme.Render(layout.Pad(label, left), theme.Muted, theme.ModalBackground, false)
	AppendAccessFields(d, 0, layout.Block{Lines: []string{prefix}}, actions)
}

func ShellName(shell string) string {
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
	case "cmd":
		return "CMD"
	case "powershell":
		return "PowerShell"
	}
	return shell
}
