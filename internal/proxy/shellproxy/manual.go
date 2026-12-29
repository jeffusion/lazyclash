package shellproxy

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"

	"github.com/nelvko/lazyclash/internal/proxy"
)

// Only authenticated commands need code in the receiving shell to read a
// credential without putting it in the command, shell history or a trace.

//go:embed scripts/manual-auth-read.sh
var authenticatedInput string

//go:embed scripts/manual-auth-posix.sh
var posixAuthenticated string

//go:embed scripts/manual-auth.fish
var fishAuthenticated string

//go:embed scripts/manual-auth.nu
var nuAuthenticated string

// ManualShell identifies a known shell with a matching close command.
func ManualShell(shell string) bool { return shell == "dash" || shell == "nu" }

// UsesManualSetup includes unrecognized shells where a paste format can
// be chosen, but the integration cannot apply bypass rules.
func (s Status) UsesManualSetup() bool {
	return s.State == "unsupported" || ManualShell(s.Shell)
}

func SupportsEnvironmentCommand(format string, authenticated bool) bool {
	return installerShell(format) || ManualShell(format) || !authenticated && (format == "powershell" || format == "cmd")
}

// ManualCloseCommand is for the chosen paste destination. The dialog decides
// whether to offer it based on the actual shell, independently of this format.
func ManualCloseCommand(format string) string {
	const names = "http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY"
	switch format {
	case "bash", "zsh", "dash":
		return "unset " + names
	case "fish":
		// Erasing a global must not expose a universal proxy or change it
		// for other sessions.
		return `begin
    set -l name
    for name in ` + names + `
        if set -qUx $name
            set -gx $name ""
        else if set -qU $name
            set -gu $name ""
        else if set -qg $name
            set -eg $name
        end
    end
end`
	case "nu":
		return "hide-env --ignore-errors " + names
	case "powershell":
		return `$env:http_proxy = $null
$env:https_proxy = $null
$env:all_proxy = $null
$env:HTTP_PROXY = $null
$env:HTTPS_PROXY = $null
$env:ALL_PROXY = $null`
	case "cmd":
		return `set "HTTP_PROXY="
set "HTTPS_PROXY="
set "ALL_PROXY="`
	default:
		return ""
	}
}

// EnvironmentCommand only writes proxy addresses. A paste must not read,
// replace or export either of the destination's bypass variables.
func EnvironmentCommand(format string, port int, authenticated bool) string {
	if !SupportsEnvironmentCommand(format, authenticated) || port < 1 || port > 65535 {
		return ""
	}
	if authenticated {
		return authenticatedCommand(format, port)
	}
	address := proxy.Host + ":" + strconv.Itoa(port)
	switch format {
	case "bash", "zsh", "dash":
		// Each line can be pasted on its own, even if another variable is read-only.
		return fmt.Sprintf(`export http_proxy="http://%[1]s"
export https_proxy="http://%[1]s"
export all_proxy="socks5h://%[1]s"
export HTTP_PROXY="http://%[1]s"
export HTTPS_PROXY="http://%[1]s"
export ALL_PROXY="socks5h://%[1]s"`, address)
	case "fish":
		return fmt.Sprintf(`set -gx http_proxy "http://%[1]s"
set -gx https_proxy "http://%[1]s"
set -gx all_proxy "socks5h://%[1]s"
set -gx HTTP_PROXY "http://%[1]s"
set -gx HTTPS_PROXY "http://%[1]s"
set -gx ALL_PROXY "socks5h://%[1]s"`, address)
	case "nu":
		// Set both spellings in one record even if only one existed before.
		return fmt.Sprintf(`load-env {
  http_proxy: "http://%[1]s"
  https_proxy: "http://%[1]s"
  all_proxy: "socks5h://%[1]s"
  HTTP_PROXY: "http://%[1]s"
  HTTPS_PROXY: "http://%[1]s"
  ALL_PROXY: "socks5h://%[1]s"
}`, address)
	case "powershell":
		return fmt.Sprintf(`$env:http_proxy = "http://%[1]s"
$env:https_proxy = "http://%[1]s"
$env:all_proxy = "socks5h://%[1]s"
$env:HTTP_PROXY = "http://%[1]s"
$env:HTTPS_PROXY = "http://%[1]s"
$env:ALL_PROXY = "socks5h://%[1]s"`, address)
	case "cmd":
		// Environment names in cmd.exe are case-insensitive.
		return fmt.Sprintf(`set "HTTP_PROXY=http://%[1]s"
set "HTTPS_PROXY=http://%[1]s"
set "ALL_PROXY=socks5h://%[1]s"`, address)
	default:
		return ""
	}
}

func authenticatedCommand(format string, port int) string {
	// RFC 3986 userinfo, with complete percent encodings and a password.
	const userChar = "([A-Za-z0-9._~!$&'()*+,;=-]|%[0-9A-Fa-f]{2})"
	const passChar = "([A-Za-z0-9._~!$&'()*+,;=:-]|%[0-9A-Fa-f]{2})"
	const pattern = "^http://" + userChar + "+:" + passChar + "+@127[.]0[.]0[.]1:@PORT@$"
	script := posixAuthenticated
	if format == "nu" {
		script = strings.ReplaceAll(nuAuthenticated, "@AUTH_PATTERN@", "r#'"+pattern+"'#")
	} else {
		if format == "fish" {
			script = fishAuthenticated
		}
		// A separate sh isolates the hidden read from typed or read-only
		// shell variables. Fish's own read -s can show the prompt before
		// switching off echo. Only the pattern is passed as an argument.
		reader := "command sh -c " + integrationQuote(strings.TrimSpace(authenticatedInput), format) + " sh " + integrationQuote(pattern, format)
		script = strings.ReplaceAll(script, "@AUTH_READ@", reader)
	}
	return strings.TrimSpace(strings.ReplaceAll(script, "@PORT@", strconv.Itoa(port)))
}
