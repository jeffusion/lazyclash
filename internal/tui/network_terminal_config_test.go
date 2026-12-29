package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/i18n"
	"github.com/nelvko/lazyclash/internal/proxy/shellproxy"
)

func terminalConfigModel(t *testing.T, backend *fakeBackend) Model {
	t.Helper()
	backend.snapshot.TerminalProxy = shellproxy.Status{State: "off", Shell: "bash"}
	return openTerminalSettingsForTest(t, ready(backend))
}

func TestTerminalSettingsDistinguishExternalAddressesFromTakeover(t *testing.T) {
	m := terminalConfigModel(t, hostTUNBackend())
	defer m.stopRuntime()
	m.snapshot.Service.Active, m.snapshot.TerminalPort = true, 18081
	for _, state := range []string{"off", "uninstalled", "unsupported", "pending", "error"} {
		m.snapshot.TerminalProxy = shellproxy.Status{State: state, Shell: "bash", External: true}
		d, _, _ := m.networkDocument(56)
		show := strings.Contains(ansi.Strip(strings.Join(d.Lines, "\n")), m.tr("terminal.state.external"))
		if show != (state != "pending" && state != "error") {
			t.Fatalf("%s: external proxy shown = %t", state, show)
		}
	}
	m.snapshot.TerminalProxy = shellproxy.Status{State: "unsupported", Shell: "dash", External: true, CanStartBash: true}
	state, help := m.terminalState(m.navigationOptions().networkView())
	if state != m.tr("terminal.state.external") || help != m.tr("dashboard.network.temporaryHelp") {
		t.Fatalf("inherited proxy hid temporary Bash guidance: %s / %s", state, help)
	}
}

func TestTerminalAuthMismatchExplainsBothAccessMethods(t *testing.T) {
	for _, lang := range []string{i18n.English, i18n.Chinese} {
		m := terminalConfigModel(t, hostTUNBackend())
		defer m.stopRuntime()
		m.locale = i18n.New(lang)
		m.snapshot.Service.Active, m.snapshot.TerminalPort, m.snapshot.TerminalAuthRequired = true, 18080, true
		for _, shell := range []string{"bash", "dash", "other"} {
			state := "unsupported"
			if shell == "bash" {
				state = "waiting"
			}
			m.snapshot.TerminalProxy = shellproxy.Status{State: state, Shell: shell}
			d, _, _ := m.networkDocument(54)
			compact := func(text string) string { return strings.Join(strings.Fields(ansi.Strip(text)), "") }
			text := compact(strings.Join(d.Lines, "\n"))
			if !strings.Contains(text, compact(m.tr("network.terminalConfig.authMismatch"))) ||
				!strings.Contains(text, compact(m.tr("network.terminalConfig.checkConfig"))) ||
				strings.Contains(text, compact(m.tr("network.terminalConfig.authHelp"))) ||
				strings.Contains(text, compact(m.tr("terminal.state.waiting"))) {
				t.Fatalf("%s/%s: incorrect diagnosis %q", lang, shell, text)
			}
			for _, id := range []string{credentialHTTP, credentialSOCKS, "terminal.copyApply"} {
				if hasAction(d.Targets, id) || m.activateNetwork(id) != nil {
					t.Fatalf("%s: offered unusable action %s", shell, id)
				}
			}
			if shell == "dash" && (!hasAction(d.Targets, "terminal.copyClose") || m.terminalEnvironment().Clipboard("terminal.copyClose") == "") {
				t.Fatal("closing the manual proxy must remain possible")
			}
		}
		m.snapshot.RuntimeSettings.ProxyUserCount = 1
		d, _, _ := m.networkDocument(54)
		if !hasAction(d.Targets, credentialHTTP) {
			t.Fatal("copy did not become available after a matching snapshot")
		}
	}
}

func TestTerminalReadOnlyEndpointUsesOnlyObservedAddress(t *testing.T) {
	for _, lang := range []string{i18n.English, i18n.Chinese} {
		m := terminalConfigModel(t, hostTUNBackend())
		defer m.stopRuntime()
		m.locale = i18n.New(lang)
		m.snapshot.TerminalProxy = shellproxy.Status{State: "unsupported", Shell: "dash"}
		m.snapshot.Service.Active, m.snapshot.TerminalPort = true, 18080
		text := func() string {
			d, _, _ := m.networkDocument(76)
			return ansi.Strip(strings.Join(d.Lines, "\n"))
		}
		if body := text(); !strings.Contains(body, "127.0.0.1:18080") || strings.Count(body, "127.0.0.1:") != 1 || strings.Contains(body, "7897") {
			t.Fatalf("live and saved port confused: %s", body)
		}
		m.snapshot.Service.Active = false
		if body := text(); strings.Contains(body, "127.0.0.1:") || !strings.Contains(body, m.tr("network.manualConfig.stopped")) {
			t.Fatalf("stopped service exposed a stale address: %s", body)
		}
		m.snapshotStale = true
		m.layout()
		if hasAction(m.targets, "terminal.ports") || m.activateNetwork("terminal.ports") != nil || m.busy {
			t.Fatal("stale snapshot still offered a port edit")
		}
	}
}

func TestTerminalSettingsShowShellSyncDiagnostic(t *testing.T) {
	m := terminalConfigModel(t, &fakeBackend{snapshot: app.Snapshot{Installed: true}})
	m.snapshot.TerminalProxy.State = "error"
	m.snapshot.TerminalProxy.HookConfirmed = true
	m.snapshot.TerminalProxy.Detail = "the shell hook could not apply or restore proxy variables"
	d, _, _ := m.networkDocument(78)
	if !strings.Contains(ansi.Strip(strings.Join(d.Lines, "\n")), m.locale.Detail(m.snapshot.TerminalProxy.Detail)) {
		t.Fatal("terminal settings omitted the shell synchronization diagnostic")
	}
}

func TestManualPortDiagnosticsKeepOnlyClose(t *testing.T) {
	for _, lang := range []string{i18n.English, i18n.Chinese} {
		m := terminalConfigModel(t, hostTUNBackend())
		defer m.stopRuntime()
		m.locale = i18n.New(lang)
		m.snapshot.Service.Active = true
		m.snapshot.TerminalProxy = shellproxy.Status{State: "unsupported", Shell: "dash"}
		for issue, key := range map[app.TerminalPortIssue]string{
			0: "portUnknown", app.TerminalPortDisabled: "portDisabled", app.TerminalBindExcluded: "bindExcluded",
			app.TerminalAccessDenied: "accessDenied", app.TerminalProbeFailed: "probeFailed",
		} {
			m.snapshot.TerminalPortIssue = issue
			d, _, _ := m.networkDocument(32)
			compact := func(s string) string { return strings.Join(strings.Fields(ansi.Strip(s)), "") }
			text := compact(strings.Join(d.Lines, "\n"))
			if !strings.Contains(text, compact(m.tr("network.manualConfig."+key))) ||
				!hasAction(d.Targets, "terminal.copyClose") || hasAction(d.Targets, "terminal.copyApply") || hasAction(d.Targets, "terminal.copyHTTP") {
				t.Fatalf("%s/%s: missing diagnosis or invalid manual action: %s", lang, key, text)
			}
		}
	}
}

func TestTerminalActivationCopiesPendingShellCommand(t *testing.T) {
	const command = "source '/home/用户/My Network Tools/.config/custom dir/it'\\''s/bash.sh'"
	b := hostTUNBackend()
	b.snapshot.TerminalProxy = shellproxy.Status{State: "pending", Desired: true, Pending: true, ActivationCommand: command}
	for _, width := range []int{120, 40} {
		m := ready(b)
		defer m.stopRuntime()
		m.width, m.height = width, 16
		m = openTerminalSettingsForTest(t, m)
		if m.network.Focus != "terminal.copyActivation" || m.busy || !strings.Contains(ansi.Strip(m.screen), m.tr("network.terminalConfig.title")) {
			t.Fatalf("pending command did not receive focus in terminal settings at width %d", width)
		}
		closeButton := findTarget(t, m, "ports.cancel")
		copyButton := findTarget(t, m, "terminal.copyActivation")
		rows := strings.Split(ansi.Strip(m.screen), "\n")
		if !strings.Contains(rows[copyButton.Y], m.tr("terminal.activationCopy")) {
			t.Fatalf("%d columns: missing copy action: %q", width, rows[copyButton.Y])
		}
		var cmd tea.Cmd
		m, cmd = update(m, special(tea.KeyEnter))
		if cmd == nil {
			t.Fatal("Enter on Copy command did not write to the terminal clipboard")
		}
		if actionCmd(t, cmd)() != tea.SetClipboard(command)() {
			t.Fatal("clipboard request lost shell quoting")
		}
		notice := requireCopyNotification(t, m, m.tr("notification.copyRequested"))
		if findTarget(t, m, "ports.cancel") != closeButton || findTarget(t, m, "terminal.copyActivation") != copyButton {
			t.Fatal("Copy should keep its natural width and position while feedback is visible")
		}
		// The toast is drawn above the dialog and keeps counting down. It is
		// not part of the dialog's focus order, and closing it keeps Copy focused.
		if noticeByID(t, m, notice.ID).Started.IsZero() || len(m.notification.Overlays) != 1 {
			t.Fatal("copy feedback was hidden or paused above the dialog")
		}
		m, _ = click(m, noticeTarget(t, m, noticeCloseID(notice.ID)))
		if m.notification.copyNotificationIndex() >= 0 || m.network.Focus != copyButton.ID || !m.network.Open {
			t.Fatal("dismissing the toast should keep focus on Copy")
		}
		m, _ = update(m, special(tea.KeyEscape))
		if m.network.Open || m.focus != "network.terminalDetails" {
			t.Fatal("Escape did not return to the activation command")
		}
		m, _ = update(m, special(tea.KeyEnter))
		if !m.network.Open || m.network.Focus != "terminal.copyActivation" {
			t.Fatal("keyboard could not reopen the activation command")
		}
		m, _ = clickTarget(t, m, "ports.cancel")
		if m.network.Open || m.focus != "network.terminalDetails" {
			t.Fatal("clicking Close did not return to the command")
		}
	}
}

func TestTerminalActivationCommandAfterCancel(t *testing.T) {
	b := hostTUNBackend()
	const command = "source '/home/test/bash.sh'"
	b.snapshot.TerminalProxy = shellproxy.Status{State: "off", Installed: true, LoadCommand: command}
	m := ready(b)
	defer m.stopRuntime()
	m.width, m.height = 120, 32
	m = openTerminalSettingsForTest(t, m)
	if !hasAction(m.targets, "terminal.copyActivation") || m.activateNetwork("terminal.copyActivation")() != tea.SetClipboard(command)() {
		t.Fatal("missing manual load command after cancellation")
	}
}

func TestTerminalActivationDropsACommandThatIsNoLongerPending(t *testing.T) {
	b := hostTUNBackend()
	b.snapshot.TerminalProxy = shellproxy.Status{State: "pending", Pending: true, ActivationCommand: "source '/home/test/bash.sh'"}
	m := ready(b)
	defer m.stopRuntime()
	m.width, m.height = 120, 32
	m = openTerminalSettingsForTest(t, m)
	b.snapshot.TerminalProxy.State, b.snapshot.TerminalProxy.Pending = "off", false
	m.adoptSnapshot(b.snapshot)
	m.layout()
	if hasAction(m.targets, "terminal.copyActivation") || strings.Contains(ansi.Strip(m.screen), "bash.sh") {
		t.Fatal("a stale command was still available")
	}
	m, _ = update(m, special(tea.KeyEscape))
	if m.network.Open || m.focus != "network.terminalDetails" {
		t.Fatal("closing the dialog restored a missing action")
	}
}

func TestTerminalSettingsCopyPendingCommandBesideDraft(t *testing.T) {
	const command = "source '/home/用户/my  tools/it'\\''s/bash.sh'"
	const copyID = "terminal.copyActivation"
	for _, width := range []int{120, 40} {
		m := terminalConfigModel(t, &fakeBackend{snapshot: app.Snapshot{Installed: true}})
		m.snapshot.TerminalProxy = shellproxy.Status{State: "pending", Shell: "bash", Pending: true, ActivationCommand: command}
		m.activateNetwork("terminal.default")
		m, _ = update(m, tea.WindowSizeMsg{Width: width, Height: 24})
		back := shiftTab()
		m, _ = update(m, back)
		if m.network.Focus != copyID {
			t.Fatalf("%d columns: Shift+Tab from the switch focused %s", width, m.network.Focus)
		}
		findTarget(t, m, copyID)
		m, _ = update(m, special(tea.KeyTab))
		if m.network.Focus != "terminal.default" {
			t.Fatalf("%d columns: Tab from Copy focused %s", width, m.network.Focus)
		}
		var cmd tea.Cmd
		if width == 120 {
			m, cmd = clickTarget(t, m, copyID)
		} else {
			m, _ = update(m, back)
			m, cmd = update(m, special(tea.KeyEnter))
		}
		if actionCmd(t, cmd)() != tea.SetClipboard(command)() || !m.network.Open || !m.network.Terminal.DefaultEnabled {
			t.Fatal("copy lost shell quoting or discarded the terminal draft")
		}
		requireCopyNotification(t, m, m.tr("notification.copyRequested"))

		m.snapshot.TerminalProxy.Pending = false
		m.layout()
		if hasAction(m.targets, copyID) || m.network.Focus == copyID || m.activateNetwork(copyID) != nil {
			t.Fatal("copy remained available after activation")
		}
	}
}

func TestNetworkConfigFloatsCenteredWithVisibleBackground(t *testing.T) {
	for _, kind := range []string{"terminal", "tun"} {
		m := ready(&fakeBackend{snapshot: app.Snapshot{Installed: true}})
		cmd := m.openNetwork(kind)
		if cmd != nil {
			m, _ = update(m, actionCmd(t, cmd)())
		}
		for _, size := range [][2]int{{160, 45}, {120, 32}, {80, 24}, {40, 16}} {
			w, h := size[0], size[1]
			m.width, m.height = w, h
			backgroundRow := strings.Repeat(".", w)
			base := strings.TrimSuffix(strings.Repeat(backgroundRow+"\n", h), "\n")
			screen, targets := m.renderNetwork(base)
			lines := strings.Split(ansi.Strip(screen), "\n")
			top, bottom, left, right := -1, -1, -1, -1
			for y, line := range lines {
				if line == backgroundRow {
					continue
				}
				if top == -1 {
					top = y
					left = len(line) - len(strings.TrimLeft(line, "."))
					right = len(line) - len(strings.TrimRight(line, "."))
				}
				bottom = h - y - 1
			}
			if left < 1 || top < 1 || right-left < 0 || right-left > 1 || bottom-top < 0 || bottom-top > 1 || lines[0] != strings.Repeat(".", w) {
				t.Fatalf("%s in %dx%d has incorrect margins L%d R%d T%d B%d\n%s", kind, w, h, left, right, top, bottom, strings.Join(lines, "\n"))
			}
			if !hasAction(targets, "ports.cancel") {
				t.Fatalf("%s in %dx%d has no footer action", kind, w, h)
			}
			for _, target := range targets {
				if target.X <= left || target.X+target.W > w-right-1 || target.Y <= top || target.Y+target.H > h-bottom-1 {
					t.Fatalf("hit target outside of centered modal: %+v", target)
				}
			}
		}
	}
}

func TestTerminalDefaultOnlySavesCapturedPreference(t *testing.T) {
	b := hostTUNBackend()
	b.snapshot.RuntimeSettings.MixedPort = 0
	b.getSettings = func(context.Context) (app.RuntimeSettings, error) {
		t.Fatal("terminal settings read the runtime draft")
		return app.RuntimeSettings{}, nil
	}
	b.applySettings = func(context.Context, app.RuntimeSettingsPlan) (app.RuntimeSettingsResult, error) {
		t.Fatal("preference used the listener transaction")
		return app.RuntimeSettingsResult{}, nil
	}
	m := terminalConfigModel(t, b)
	defer m.stopRuntime()
	if cmd := m.activateNetwork("terminal.default"); cmd != nil || !m.network.Terminal.DefaultEnabled || b.snapshot.TerminalDefault || !m.ctrlCHasDraft() {
		t.Fatal("editing started a preference write or lost the draft")
	}
	m.closeNetwork()
	if m.openNetwork("terminal") != nil || m.network.Terminal.DefaultEnabled || m.prepareNetwork() != nil {
		t.Fatal("cancel retained the draft or caused I/O")
	}
	m.activateNetwork("terminal.default")
	cmd := m.activateNetwork("ports.save")
	m.network.Terminal.DefaultEnabled = false
	m, _ = update(m, actionCmd(t, cmd)())
	if m.network.Open || !b.snapshot.TerminalDefault || !m.snapshot.TerminalDefault || m.snapshot.TerminalProxy.State != "off" || m.snapshot.RuntimeSettings.MixedPort != 0 || m.busy {
		t.Fatal("saving a preference must leave the session and listener alone")
	}
}

func TestTerminalDefaultSaveErrorKeepsDraft(t *testing.T) {
	b := hostTUNBackend()
	m := terminalConfigModel(t, b)
	defer m.stopRuntime()
	m.activateNetwork("terminal.default")
	b.snapshot.TerminalDefault = true
	m, _ = update(m, actionCmd(t, m.prepareNetwork())())
	if !m.network.Open || m.network.Step != "edit" || m.network.Problem == "" || !m.network.Terminal.DefaultEnabled || m.snapshot.TerminalDefault {
		t.Fatal("stale preference write did not preserve the draft and report the failure")
	}
}
