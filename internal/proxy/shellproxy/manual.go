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

func ManualShell(shell string) bool { return shell == "dash" || shell == "nu" }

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
		return fmt.Sprintf(`export http_proxy="http://%[1]s"
export https_proxy="$http_proxy"
export all_proxy="socks5h://%[1]s"
export HTTP_PROXY="$http_proxy"
export HTTPS_PROXY="$https_proxy"
export ALL_PROXY="$all_proxy"`, address)
	case "fish":
		return fmt.Sprintf(`set -gx http_proxy "http://%[1]s"
set -gx https_proxy "$http_proxy"
set -gx all_proxy "socks5h://%[1]s"
set -gx HTTP_PROXY "$http_proxy"
set -gx HTTPS_PROXY "$https_proxy"
set -gx ALL_PROXY "$all_proxy"`, address)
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
$env:https_proxy = $env:http_proxy
$env:all_proxy = "socks5h://%[1]s"
$env:HTTP_PROXY = $env:http_proxy
$env:HTTPS_PROXY = $env:https_proxy
$env:ALL_PROXY = $env:all_proxy`, address)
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
	quoted := integrationQuote(pattern, format)
	reader := strings.TrimSpace(authenticatedInput)
	var script string
	switch format {
	case "bash", "zsh", "dash":
		script = posixAuthenticated
		reader = "        " + strings.ReplaceAll(reader, "\n", "\n        ")
	case "fish":
		// Fish can display a read -s prompt before disabling terminal echo.
		script = fishAuthenticated
		reader = integrationQuote(reader, format)
	case "nu":
		script = nuAuthenticated
		quoted = "r#'" + pattern + "'#"
	default:
		return ""
	}
	command := strings.NewReplacer("@AUTH_PATTERN@", quoted, "@AUTH_READ@", reader).Replace(script)
	return strings.TrimSpace(strings.ReplaceAll(command, "@PORT@", strconv.Itoa(port)))
}
