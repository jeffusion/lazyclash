package network

import (
	"fmt"

	"github.com/nelvko/lazyclash/internal/proxy"
	"github.com/nelvko/lazyclash/internal/proxy/shellproxy"
)

// TerminalEnvironment describes the observed terminal endpoint without retaining credentials.
// A stopped or unverified endpoint has port zero and still permits manual cleanup.
type TerminalEnvironment struct {
	Port          int
	Shell, Bypass string
	AuthRequired  bool
}

func (m TerminalEnvironment) Clipboard(id string) string {
	shell, port := m.Shell, m.Port
	switch id {
	case "terminal.copyClose":
		return shellproxy.ManualCloseCommand(shell)
	case "terminal.copyApply":
		return shellproxy.EnvironmentCommand(shell, port, m.AuthRequired, m.Bypass)
	case "terminal.copyHTTP", "terminal.copySOCKS":
		if port > 0 && !m.AuthRequired && !shellproxy.SupportsEnvironmentCommand(shell) {
			scheme := "http"
			if id == "terminal.copySOCKS" {
				scheme = "socks5h"
			}
			return fmt.Sprintf("%s://%s:%d", scheme, proxy.Host, port)
		}
	}
	return ""
}
