package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/proxy/shellproxy"
	"github.com/nelvko/lazyclash/internal/tui/panels/network"
)

const credentialHTTP = "terminal.copyCredentialHTTP"
const credentialSOCKS = "terminal.copyCredentialSOCKS"

func credentialDialog(t *testing.T, draft bool, shell string, width int, usernames []string) (*Model, *fakeBackend) {
	t.Helper()
	b := hostTUNBackend()
	b.snapshot.Service.Active = true
	b.snapshot.TerminalPort, b.snapshot.TerminalAuthRequired = 18081, true
	b.snapshot.RuntimeSettings.ProxyUserCount = len(usernames)
	b.snapshot.TerminalProxy = shellproxy.Status{State: "unsupported", Shell: shell}
	if shell == "bash" {
		b.snapshot.TerminalProxy.State = "off"
	}
	b.getProxyAuth = func(context.Context) (app.ProxyAuthSettings, error) {
		return app.ProxyAuthSettings{Usernames: usernames}, nil
	}
	m := ready(b)
	m.width, m.height = width, 40
	m = openTerminalSettingsForTest(t, m)
	if draft {
		m.network.Terminal.DefaultEnabled = true
	}
	m.layout()
	t.Cleanup(m.stopRuntime)
	return &m, b
}

func TestManualProxyCredentialClipboardRequiresExplicitSelection(t *testing.T) {
	for _, tc := range []struct {
		draft         bool
		shell, button string
		width         int
		users         []string
	}{
		{false, "dash", credentialHTTP, 120, []string{"desktop"}},
		{false, "nu", credentialHTTP, 40, []string{"desktop"}},
		{false, "", credentialSOCKS, 40, []string{"desktop", "tablet"}},
		{true, "bash", credentialHTTP, 40, []string{"desktop", "tablet"}},
		{false, "", credentialSOCKS, 40, []string{"desktop", "tablet"}},
	} {
		t.Run(tc.shell+tc.button, func(t *testing.T) {
			m, b := credentialDialog(t, tc.draft, tc.shell, tc.width, tc.users)
			const secret = "private-copy-fixture"
			chosen := tc.users[len(tc.users)-1]
			address := "http://" + chosen + ":" + secret + "@127.0.0.1:18081"
			reads := 0
			b.getTerminalAddress = func(_ context.Context, original app.ProxyAuthSettings, username string, port int) (string, error) {
				reads++
				if username != chosen || port != 18081 || !slices.Equal(original.Usernames, tc.users) {
					t.Fatal("wrong account or a draft port")
				}
				return address, nil
			}
			if !slices.Contains(m.network.Controls, tc.button) || slices.Contains(m.network.Controls, "terminal.copyHTTP") {
				t.Fatalf("credential choices: %v", m.network.Controls)
			}
			if tc.shell == "" {
				doc, _, _ := m.networkDocument(80)
				http := findTarget(t, Model{targets: doc.Targets}, credentialHTTP)
				socks := findTarget(t, Model{targets: doc.Targets}, credentialSOCKS)
				if http.Y == socks.Y || !strings.Contains(ansi.Strip(doc.Lines[http.Y]), "HTTP") || !strings.Contains(ansi.Strip(doc.Lines[socks.Y]), "SOCKS") {
					t.Fatalf("protocol copy actions must identify the protocol: %+v %+v", http, socks)
				}
			}
			m.network.Focus, m.network.Reveal = tc.button, true
			m.layout()
			hit := findTarget(t, *m, tc.button)
			if hit.W < 4 || hit.Tooltip.MessageKey != network.CopyHint(tc.button) || !strings.Contains(ansi.Strip(m.screen), strings.TrimPrefix(tc.button, "terminal.copyCredential")) || reads != 0 {
				t.Fatal("credential button was not labeled or accessed a secret before activation")
			}
			cmd := m.networkKey(special(tea.KeyEnter))
			if cmd == nil || reads != 0 {
				t.Fatal("rendering or focusing accessed the password")
			}
			write := m.acceptProxyCopy(cmd().(proxyCopyMsg))
			if len(tc.users) > 1 {
				m.layout()
				if reads != 0 || write != nil || m.network.Kind != "copyProxy" || !hasAction(m.targets, network.CopyAccountID(1)) {
					t.Fatal("account picker accessed a secret before selection")
				}
				m.networkKey(special(tea.KeyEscape))
				if m.network.Kind != "terminal" || m.network.Focus != tc.button {
					t.Fatal("cancelling the picker did not restore its source")
				}
				m.acceptProxyCopy(m.activateNetwork(tc.button)().(proxyCopyMsg))
				m.layout()
				m.networkKey(special(tea.KeyTab))
				cmd = m.networkKey(special(tea.KeyEnter))
				write = m.acceptProxyCopy(cmd().(proxyCopyMsg))
			}
			want := address
			if tc.button == credentialSOCKS {
				want = strings.Replace(want, "http://", "socks5h://", 1)
			}
			if reads != 1 || write == nil || write() != tea.SetClipboard(want)() {
				t.Fatal("incorrect clipboard content")
			}
			m.layout()
			requireCopyNotification(t, *m, m.tr("notification.copyRequested"))
			if m.network.Kind != "terminal" || m.network.Focus != tc.button || strings.Contains(m.screen+m.failure+m.message, secret) {
				t.Fatal("lost focus or revealed credentials")
			}
			if tc.draft && !m.network.Terminal.DefaultEnabled {
				t.Fatal("copying discarded unsaved terminal settings")
			}
		})
	}
}

func TestManualProxyCredentialClipboardDropsStaleAndCancelledReplies(t *testing.T) {
	for _, reason := range []string{"port", "format", "auth", "mismatch", "generation", "restart", "same port restart", "list changed", "cancel", "stale job", "error"} {
		t.Run(reason, func(t *testing.T) {
			m, b := credentialDialog(t, false, "dash", 80, []string{"desktop"})
			const secret = "private-error-fixture"
			b.getTerminalAddress = func(context.Context, app.ProxyAuthSettings, string, int) (string, error) {
				if reason == "error" {
					return "", errors.New(secret)
				}
				return "http://desktop:" + secret + "@127.0.0.1:18081", nil
			}
			reply := m.activateNetwork(credentialHTTP)().(proxyCopyMsg)
			switch reason {
			case "port":
				m.snapshot.TerminalPort++
			case "format":
				m.network.Terminal.CopyFormat = "fish"
			case "auth":
				m.snapshot.TerminalAuthRequired = false
			case "mismatch":
				m.snapshot.RuntimeSettings.ProxyUserCount = 0
			case "generation":
				m.snapshot.Generation += "changed"
			case "same port restart":
				m.snapshot.Source.Started++
				m.snapshot.Service.StartTimestampMonotonic++
			case "list changed":
				m.listSourceChanged()
			case "restart":
				s := m.snapshot.Service
				s.PID++
				m.acceptRuntimeEvent(app.RuntimeEvent{Source: app.RuntimeStatus, Instance: 2,
					Snapshot: app.RuntimeSnapshot{State: "ready", Service: s, Generation: m.snapshot.Generation}})
				if m.terminalEnvironment().Clipboard("terminal.copyApply") != "" || m.terminalEnvironment().Clipboard("terminal.copyClose") == "" {
					t.Fatal("a different process must invalidate the address but still allow manual cleanup")
				}
			case "cancel":
				m.networkKey(special(tea.KeyEscape))
			case "stale job":
				m.abortLookup()
			}
			if write := m.acceptProxyCopy(reply); write != nil || m.notification.copyNotificationIndex() >= 0 || m.network.Cancelling {
				t.Fatal("late or failed result changed the clipboard")
			}
			m.layout()
			if reason == "error" && (m.network.Problem != m.tr("network.manualConfig.credentialFailed") || !strings.Contains(m.screen, strings.Fields(m.network.Problem)[0]) || strings.Contains(m.screen+m.network.Problem+reply.err.Error(), secret)) {
				t.Fatal("copy error was exposed or missing")
			}
		})
	}
}

func TestManualProxyCredentialChooserReturnsToSafeFocusWhenEndpointStops(t *testing.T) {
	m, _ := credentialDialog(t, true, "bash", 80, []string{"desktop", "tablet"})
	m.acceptProxyCopy(m.activateNetwork(credentialHTTP)().(proxyCopyMsg))
	m.snapshot.Service.Active = false
	m.layout()
	if m.network.Kind != "terminal" || m.network.Focus != "terminal.default" || !m.network.Terminal.DefaultEnabled {
		t.Fatal("stale picker lost the unsaved editor or its remaining actions")
	}
}

func TestTerminalCopyFormatRequiresPrivateCredentialInput(t *testing.T) {
	m, _ := credentialDialog(t, true, "bash", 120, []string{"desktop", "tablet"})
	for _, index := range []int{3, 4} {
		*m, _ = clickTarget(t, *m, network.TerminalFormatID)
		*m, _ = update(*m, menuMouse(m.menu, index, tea.MouseLeft))
		if m.network.Focus != network.TerminalFormatID || m.activateNetwork("terminal.copyApply") != nil ||
			hasAction(m.targets, "terminal.copyApply") || !hasAction(m.targets, credentialHTTP) || !hasAction(m.targets, credentialSOCKS) {
			t.Fatal("unsupported authenticated format must offer only explicit credential copies")
		}
		m.acceptProxyCopy(m.activateNetwork(credentialSOCKS)().(proxyCopyMsg))
		m.layout()
		if m.network.Kind != "copyProxy" {
			t.Fatal("format override was lost when the account picker opened")
		}
		m.networkKey(special(tea.KeyEscape))
		m.layout()
		if m.network.Kind != "terminal" || m.network.Focus != credentialSOCKS || !m.network.Terminal.Changed() {
			t.Fatal("cancelling account selection lost the terminal draft")
		}
	}
	*m, _ = clickTarget(t, *m, network.TerminalFormatID)
	*m, _ = update(*m, menuMouse(m.menu, 1, tea.MouseLeft))
	cmd := m.activateNetwork("terminal.copyApply")
	if cmd == nil || cmd() != tea.SetClipboard(shellproxy.EnvironmentCommand("fish", 18081, true))() ||
		m.activateNetwork(credentialSOCKS) != nil || !m.network.Terminal.Changed() {
		t.Fatal("returning to Fish did not restore the hidden-input command and preserve the draft")
	}
}
