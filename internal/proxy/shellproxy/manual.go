package shellproxy

import (
	_ "embed"
	"strconv"
	"strings"

	"github.com/nelvko/lazyclash/internal/proxy"
)

//go:embed scripts/manual-posix.sh
var posixManual string

//go:embed scripts/manual-posix-run.sh
var posixRun string

//go:embed scripts/manual-dash.sh
var dashManual string

//go:embed scripts/manual.fish
var fishManual string

//go:embed scripts/manual.nu
var nuManual string

//go:embed scripts/manual-auth-read.sh
var authenticatedInput string

// Ctrl+C must reach the terminal reader without bypassing option cleanup.
// Zsh and Dash scope options to the function. Bash also needs to restore a
// shopt flag, so the outer shell catches INT during the read. Only Bash's
// own trap -p output is replayed, never text read from the terminal.
//
//go:embed scripts/manual-auth-posix.sh
var posixAuthenticatedSetup string

//go:embed scripts/manual-auth.fish
var fishAuthenticatedSetup string

//go:embed scripts/manual-auth.nu
var nuAuthenticatedSetup string

func ManualShell(shell string) bool { return shell == "dash" || shell == "nu" }

func SupportsEnvironmentCommand(shell string) bool {
	return installerShell(shell) || ManualShell(shell)
}

// ManualCloseCommand clears addresses even without a snapshot or live core.
// Only shells without prompt integration keep a manual bypass snapshot.
func ManualCloseCommand(shell string) string {
	var script string
	switch shell {
	case "dash":
		script = dashManual
	case "nu":
		script = nuManual
	default:
		return ""
	}
	_, close, _ := strings.Cut(script, "\n# CLOSE\n")
	if shell == "dash" {
		return posixCommand(close)
	}
	return strings.TrimSpace(close)
}

func posixCommand(body string) string {
	return strings.TrimSpace(strings.Replace(posixRun, "@UPDATE@", strings.TrimRight(body, "\n"), 1))
}

// EnvironmentCommand is evaluated in the receiving shell. Never substitute
// the sender's environment or account into the clipboard text.
func EnvironmentCommand(shell string, port int, authenticated bool, bypass string) string {
	if !SupportsEnvironmentCommand(shell) || port < 1 || port > 65535 {
		return ""
	}
	custom, err := proxy.NormalizeBypass(proxy.TerminalBypass, bypass)
	if err != nil {
		return ""
	}
	apply := posixManual
	nonspace := "[![:space:]]"
	setup := "    __lc_http=http://127.0.0.1:@PORT@"
	auth := posixAuthenticatedSetup
	original := `    remaining="${no_proxy-},${NO_PROXY-}"`
	export := `    export no_proxy="$bypass" NO_PROXY="$bypass"`
	var attributes string
	switch shell {
	case "bash":
		attributes = `    local name decl
    for name in http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY no_proxy NO_PROXY; do
        decl=$(declare -p "$name" 2>/dev/null || { printf -v "$name" '%s' '' && declare -p "$name"; } 2>/dev/null) || decl=''
        case $decl in 'declare -- '*|'declare -x '*) ;; *) printf 'Cannot update %s\n' "$name" >&2; return 1 ;; esac
    done`
	case "zsh":
		// History expansion runs before the pasted function can set options.
		nonspace = "[^[:space:]]"
		attributes = `    emulate -L zsh
    local name
    for name in http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY no_proxy NO_PROXY; do
        case ${parameters[$name]-scalar} in scalar|scalar-export) ;; *) printf 'Cannot update %s\n' "$name" >&2; return 1 ;; esac
    done`
	case "dash":
		save, _, _ := strings.Cut(dashManual, "\n# CLOSE\n")
		original, export, _ = strings.Cut(save, "\n# EXPORT\n")
	case "fish":
		apply, auth = fishManual, fishAuthenticatedSetup
		setup = "    set -l http_url 'http://127.0.0.1:@PORT@'"
	case "nu":
		apply, _, _ = strings.Cut(nuManual, "\n# CLOSE\n")
		auth = nuAuthenticatedSetup
		setup = "    let http_url = 'http://127.0.0.1:@PORT@'"
	}
	if authenticated {
		// RFC 3986 userinfo, with complete percent encodings and a password.
		const userChar = "([A-Za-z0-9._~!$&'()*+,;=-]|%[0-9A-Fa-f]{2})"
		const passChar = "([A-Za-z0-9._~!$&'()*+,;=:-]|%[0-9A-Fa-f]{2})"
		const pattern = "^http://" + userChar + "+:" + passChar + "+@127[.]0[.]0[.]1:@PORT@$"
		quoted := integrationQuote(pattern, shell)
		if shell == "nu" {
			quoted = "r#'" + pattern + "'#"
		}
		// Fish can display a read -s prompt before disabling terminal echo.
		// Use the same guarded terminal read as the POSIX shells.
		reader := strings.TrimSpace(authenticatedInput)
		if shell == "fish" {
			reader = integrationQuote(reader, shell)
		} else {
			reader = "        " + strings.ReplaceAll(reader, "\n", "\n        ")
		}
		setup = strings.NewReplacer("@AUTH_PATTERN@", quoted, "@AUTH_READ@", reader).Replace(auth)
	}
	rules := proxy.MergeBypass(proxy.Bypass, custom)
	switch shell {
	case "bash", "zsh", "dash":
		apply = posixCommand(apply)
		// Linux canonical input truncates lines at 4096 bytes (notably
		// in Dash). A backslash-newline inside the double quotes vanishes
		// during parsing. Leave room for the assignment and its suffix.
		const width = 2048
		for i := len(rules) - width; i > 0; i -= width {
			rules = rules[:i] + "\\\n" + rules[i:]
		}
	}
	apply = strings.NewReplacer(
		"@PROXY_SETUP@", strings.TrimRight(setup, "\n"),
		"@BYPASS@", rules,
		"@BYPASS_ORIGINAL@", original,
		"@BYPASS_EXPORT@", export,
		"@NONSPACE@", nonspace,
		"@ATTRIBUTES@", attributes,
	).Replace(apply)
	return strings.TrimSpace(strings.ReplaceAll(apply, "@PORT@", strconv.Itoa(port)))
}
