package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/proxy/shellproxy"
	"github.com/nelvko/lazyclash/internal/tui/layout"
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

func TestTerminalCopyLabelAndHelp(t *testing.T) {
	for _, tc := range []struct{ lang, label string }{
		{i18n.Chinese, "代理环境变量"},
		{i18n.English, "Proxy environment variables"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			b := hostTUNBackend()
			b.snapshot.Service.Active, b.snapshot.TerminalPort = true, 18081
			m := terminalConfigModel(t, b)
			defer m.stopRuntime()
			m.locale = i18n.New(tc.lang)
			m.width, m.height = 120, 32
			m.network.Terminal.CopyFormat = "powershell"
			for _, width := range []int{50, 28} {
				doc, _, _ := m.networkDocument(width)
				format, ok := layout.Find(doc.Targets, network.TerminalFormatID)
				copy, enabled := layout.Find(doc.Targets, "terminal.copyApply")
				if !ok || !enabled || format.Y != copy.Y || format.X+format.W >= copy.X || copy.X+copy.W != width {
					t.Fatalf("misaligned format and copy button at width %d: %+v %+v", width, format, copy)
				}
				labelRow := copy.Y
				if width == 28 {
					labelRow--
				}
				if labelRow < 0 || !strings.HasPrefix(ansi.Strip(doc.Lines[labelRow]), tc.label) ||
					!strings.Contains(ansi.Strip(doc.Lines[copy.Y]), "PowerShell") {
					t.Fatalf("missing full label or format at width %d:\n%s", width, ansi.Strip(strings.Join(doc.Lines, "\n")))
				}
			}
			m.layout()
			icon := findTarget(t, m, "terminal.copyApply")
			check := func(key string) {
				t.Helper()
				tip := tooltipAnchor(m.tooltip.anchors, m.tooltip.open)
				if tip.ID != icon.ID || tip.Tooltip.Text != m.tr(key) || m.tooltip.bounds.W == 0 {
					t.Fatalf("expected visible %s, got %q", key, tip.Tooltip.Text)
				}
			}
			m, _ = update(m, tea.MouseMotionMsg{X: icon.X + icon.W/2, Y: icon.Y})
			m, _ = update(m, m.tooltip.generation)
			check("tooltip.copy")
			m, _ = update(m, special(tea.KeyF1))
			check("network.manualConfig.applyHelp")
			m, _ = update(m, special(tea.KeyF1))
			if m.tooltip.open != "" || !m.network.Open || m.network.Focus != icon.ID {
				t.Fatal("F1 did not dismiss help and keep focus")
			}
			m, _ = update(m, shiftTab(), special(tea.KeyTab))
			m = finishFocusTooltip(t, m)
			check("tooltip.copy")
			m, _ = update(m, key("?"))
			check("network.manualConfig.applyHelp")
			m, _ = update(m, special(tea.KeyEscape))
			if m.tooltip.open != "" || !m.network.Open || m.network.Focus != icon.ID {
				t.Fatal("Escape dismissed the editor instead of the help")
			}
		})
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
