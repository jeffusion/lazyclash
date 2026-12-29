package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/proxy/shellproxy"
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
				"terminal.copyApply": shellproxy.EnvironmentCommand(shell, 18081, false, b.snapshot.TerminalBypass.Custom),
				"terminal.copyClose": shellproxy.ManualCloseCommand(shell),
				"terminal.copyHTTP":  "http://127.0.0.1:18081",
				"terminal.copySOCKS": "socks5h://127.0.0.1:18081",
			} {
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
