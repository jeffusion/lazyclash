package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/proxy/shellproxy"
	"github.com/nelvko/lazyclash/internal/tui/panels/network"
)

func openTerminalSettingsForTest(t *testing.T, m Model) Model {
	t.Helper()
	m.page, m.focus = "settings", "network.terminalDetails"
	if cmd := m.activate(m.focus); cmd != nil || m.busy {
		t.Fatal("terminal settings must open from the current snapshot")
	}
	m.layout()
	if !m.network.Open || m.network.Kind != "terminal" || m.network.Step != "edit" {
		t.Fatal("could not open terminal settings")
	}
	return m
}

func TestTerminalCommandsAndFocusFollowShellAndVerifiedEndpoint(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "dash", "nu", "other", ""} {
		t.Run(shell, func(t *testing.T) {
			b := hostTUNBackend()
			auto := shell == "bash" || shell == "zsh" || shell == "fish"
			manual := shell == "dash" || shell == "nu"
			b.snapshot.TerminalProxy = shellproxy.Status{State: "unsupported", Shell: shell}
			if auto {
				b.snapshot.TerminalProxy.State = "off"
			}
			b.snapshot.Service.Active, b.snapshot.TerminalPort = true, 18081
			b.snapshot.RuntimeSettings.MixedPort = 7897
			b.snapshot.TerminalBypass.Custom = "shared.invalid,terminal.invalid"
			m := ready(b)
			defer m.stopRuntime()
			m.width, m.height = 120, 32
			m = openTerminalSettingsForTest(t, m)
			doc, buttons, _ := m.networkDocument(54)
			body := ansi.Strip(strings.Join(doc.Lines, "\n"))
			if strings.Count(body, "127.0.0.1:18081") != 1 || strings.Contains(body, "7897") || strings.Contains(body, "://") || hasAction(doc.Targets, "terminal.ports") {
				t.Fatalf("unverified or duplicate endpoint: %s", body)
			}
			if hasAction(doc.Targets, "terminal.default") != auto || (len(buttons) == 2) != auto || !auto && (len(buttons) != 1 || buttons[0].Label != m.tr("profiles.close")) {
				t.Fatalf("wrong footer or preference for %q", shell)
			}
			if !auto {
				m.activateNetwork("terminal.default")
				if m.network.Terminal.Changed() {
					t.Fatal("hidden switch was actionable")
				}
			}
			for id, want := range map[string]string{
				"terminal.copyApply": shellproxy.EnvironmentCommand(shell, 18081, false),
				"terminal.copyClose": shellproxy.ManualCloseCommand(shell),
				"terminal.copyHTTP":  "http://127.0.0.1:18081",
				"terminal.copySOCKS": "socks5h://127.0.0.1:18081",
			} {
				if id == "terminal.copyClose" && !manual {
					want = ""
				}
				if (auto || manual) && (id == "terminal.copyHTTP" || id == "terminal.copySOCKS") {
					want = ""
				}
				if hasAction(doc.Targets, id) != (want != "") {
					t.Fatalf("%s offered unexpectedly or missing", id)
				}
				cmd := m.activateNetwork(id)
				if (cmd == nil) != (want == "") || cmd != nil && cmd() != tea.SetClipboard(want)() {
					t.Fatalf("wrong %s clipboard payload", id)
				}
			}
			if auto || manual {
				if m.network.Focus != "terminal.copyApply" {
					t.Fatalf("initial focus %s", m.network.Focus)
				}
			}
			m.snapshot.Service.Active = false
			m.layout()
			if hasAction(m.targets, "terminal.copyApply") || m.activateNetwork("terminal.copyApply") != nil || m.activateNetwork("terminal.copyHTTP") != nil || slices.Contains(m.network.Controls, "terminal.copyClose") != manual {
				t.Fatalf("stale or missing commands after stop: %v", m.network.Controls)
			}
			focus := "ports.cancel"
			if manual {
				focus = "terminal.copyClose"
				if m.activateNetwork(focus) == nil {
					t.Fatal("missing manual close after stop")
				}
			}
			if auto {
				focus = "terminal.default"
			}
			if m.network.Focus != focus {
				t.Fatalf("stopped focus %s, want %s", m.network.Focus, focus)
			}
		})
	}
}

func TestTerminalDefaultExplanationOnlyOnDemand(t *testing.T) {
	for _, lang := range []string{i18n.Chinese, i18n.English} {
		m := terminalConfigModel(t, hostTUNBackend())
		defer m.stopRuntime()
		m.locale = i18n.New(lang)
		m.width, m.height = 120, 32
		m.layout()
		help := m.tr("network.terminalConfig.defaultHelp")
		if strings.Contains(ansi.Strip(m.screen), help) || m.network.Focus != "terminal.default" {
			t.Fatal("unexpected static switch help or focus")
		}
		m, _ = update(m, special(tea.KeyF1))
		if m.tooltip.open == "" || tooltipAnchor(m.tooltip.anchors, m.tooltip.open).Tooltip.Text != help {
			t.Fatalf("%s: default tooltip unavailable", lang)
		}
		m, _ = update(m, special(tea.KeyEscape))
		if !m.network.Open || m.network.Focus != "terminal.default" || m.tooltip.open != "" {
			t.Fatal("closing the explanation dismissed the editor")
		}
	}
}

func TestTerminalCopyFormatDoesNotChangeTheDetectedShellOrPreferences(t *testing.T) {
	b := hostTUNBackend()
	b.snapshot.Service.Active, b.snapshot.TerminalPort = true, 18081
	m := terminalConfigModel(t, b)
	defer m.stopRuntime()
	m.width, m.height = 120, 32
	m.layout()
	m, _ = update(m, special(tea.KeyF1))
	help := tooltipAnchor(m.tooltip.anchors, m.tooltip.open).Tooltip
	if m.tooltip.open == "" || help.Text != m.tr("network.manualConfig.applyHelp") {
		t.Fatal("copy help must explain where the address and bypass rules come from")
	}
	m, _ = update(m, special(tea.KeyEscape), shiftTab(), special(tea.KeyEnter))
	if !m.menu.SelectOpen(network.TerminalFormatID) || m.menu.SelectedItem().ID != "bash" {
		t.Fatal("keyboard did not open the format list on the current shell")
	}
	m, _ = update(m, special(tea.KeyDown), tea.WindowSizeMsg{Width: 80, Height: 24}, special(tea.KeyEscape))
	if m.menu.IsOpen() || !m.network.Open || m.network.Focus != network.TerminalFormatID || m.network.Terminal.CopyFormat != "" {
		t.Fatal("cancelling a resized popup committed a format or closed the dialog")
	}

	for i, format := range []string{"bash", "fish", "nu", "powershell", "cmd"} {
		trigger := findTarget(t, m, network.TerminalFormatID)
		copy := findTarget(t, m, "terminal.copyApply")
		if trigger.Y != copy.Y || trigger.X+trigger.W >= copy.X || copy.W < 4 {
			t.Fatalf("copy must be separate and to the right of the trigger: %+v %+v", trigger, copy)
		}
		m, _ = clickTarget(t, m, network.TerminalFormatID)
		if !m.menu.SelectOpen(network.TerminalFormatID) || len(m.menu.Items()) != 5 {
			t.Fatal("format menu did not open")
		}
		m, _ = update(m, menuMouse(m.menu, i, tea.MouseLeft))
		if m.menu.IsOpen() || m.network.Focus != "terminal.copyApply" || m.terminalEnvironment().CommandFormat() != format ||
			m.terminalEnvironment().Shell != "bash" || !hasAction(m.targets, "terminal.default") || hasAction(m.targets, "terminal.copyClose") {
			t.Fatalf("%s: choosing a paste format changed terminal capabilities or focus", format)
		}
		if m.network.Terminal.Changed() || m.ctrlCHasDraft() || m.network.Terminal.DefaultEnabled != b.snapshot.TerminalDefault || m.saveTerminalDefault() != nil {
			t.Fatal("format selection created a preference draft")
		}
		m.snapshot.TerminalPort++
		cmd := m.activateNetwork("terminal.copyApply")
		if cmd == nil || cmd() != tea.SetClipboard(shellproxy.EnvironmentCommand(format, m.snapshot.TerminalPort, false))() {
			t.Fatalf("%s: wrong clipboard syntax or stale port", format)
		}
	}
	m.closeNetwork()
	m = openTerminalSettingsForTest(t, m)
	if m.terminalEnvironment().CommandFormat() != "bash" {
		t.Fatal("copy format persisted across dialogs")
	}
	m, _ = clickTarget(t, m, network.TerminalFormatID)
	m.snapshot.Service.Active = false
	m.layout()
	if m.menu.IsOpen() || hasAction(m.targets, network.TerminalFormatID) || m.network.Focus != "terminal.default" {
		t.Fatal("stale popup after losing the terminal endpoint")
	}
}

func TestTerminalCopyFormatAtManualAndUnknownShells(t *testing.T) {
	for _, shell := range []string{"dash", "nu", "other"} {
		t.Run(shell, func(t *testing.T) {
			b := hostTUNBackend()
			b.snapshot.Service.Active, b.snapshot.TerminalPort = true, 18081
			b.snapshot.TerminalProxy = shellproxy.Status{State: "unsupported", Shell: shell}
			m := openTerminalSettingsForTest(t, ready(b))
			defer m.stopRuntime()
			m, _ = clickTarget(t, m, network.TerminalFormatID)
			m, _ = update(m, menuMouse(m.menu, 1, tea.MouseLeft))
			if m.terminalEnvironment().CommandFormat() != "fish" || hasAction(m.targets, "terminal.copyHTTP") ||
				hasAction(m.targets, "terminal.default") || m.activateNetwork("terminal.copyApply") == nil {
				t.Fatal("selecting a known format failed to replace the address fallback")
			}
			m.snapshot.TerminalPort = 65536
			m.layout()
			if m.activateNetwork("terminal.copyApply") != nil || hasAction(m.targets, "terminal.copyApply") {
				t.Fatal("offered an invalid endpoint")
			}
			if shell == "other" {
				if m.activateNetwork("terminal.copyClose") != nil {
					t.Fatal("format override enabled manual mode")
				}
				return
			}
			m, _ = clickTarget(t, m, network.TerminalFormatID)
			m, _ = update(m, menuMouse(m.menu, 4, tea.MouseLeft))
			cmd := m.activateNetwork("terminal.copyClose")
			if m.network.Focus != "terminal.copyClose" || cmd == nil || cmd() != tea.SetClipboard(shellproxy.ManualCloseCommand("cmd"))() {
				t.Fatal("manual close did not follow the chosen format while the endpoint was unavailable")
			}
		})
	}
}
