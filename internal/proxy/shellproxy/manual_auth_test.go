package shellproxy

import (
	"github.com/nelvko/lazyclash/internal/testutil"

	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

//go:embed testdata/manual_auth_pty.py
var manualAuthPTYDriver string

func TestManualAuthenticatedCommandPTY(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	const authority = "user:fixtureSecret$(false)%40@127.0.0.1:"
	invalid := []string{
		"", "http://" + authority + "17892",
		"http://user:fixtureSecret@localhost:17891", "socks5h://" + authority + "17891",
		"http://user:fixtureSecret@elsewhere@127.0.0.1:17891", "http://user:%xx@127.0.0.1:17891",
		"http://" + authority + "17891/path", "http://fixtureSecret@127.0.0.1:17891",
	}
	for _, shell := range commandShells {
		t.Run(shell, func(t *testing.T) {
			path, err := exec.LookPath(shell)
			if err != nil {
				t.Skip(shell + " unavailable")
			}
			apply := EnvironmentCommand(shell, 17891, true)
			again := EnvironmentCommand(shell, 17892, true)
			closeCommand := ManualCloseCommand(shell)
			if strings.Contains(strings.ToUpper(apply+again+closeCommand), "NO_PROXY") {
				t.Fatal("authenticated copy accessed a bypass variable")
			}
			checkInvalid := "test \"$HTTP_PROXY\" = corporate && test \"${all_proxy+x}\" = '' || exit 11"
			if shell == "fish" {
				checkInvalid = `test "$HTTP_PROXY" = corporate; and not set -q all_proxy; or exit 11`
			}
			if shell == "nu" {
				checkInvalid = `if $env.HTTP_PROXY != 'corporate' or ($env.all_proxy? != null) { exit 11 }`
			}
			var program strings.Builder
			// A hidden read must not inherit the destination's assignment
			// attributes. In particular, arithmetic errors can quote the input.
			switch shell {
			case "bash", "zsh":
				program.WriteString("typeset -i secret=7\n")
			case "dash":
				program.WriteString("readonly secret=original\n")
			case "fish":
				program.WriteString("function __lc_manual_apply; end\n")
			}
			for range invalid {
				program.WriteString(apply + "\n" + checkInvalid + "\n")
			}
			args := []string{path}
			switch shell {
			case "fish":
				args = append(args, "--no-config")
				program.WriteString("set -g fish_trace 1\n" + apply + "\nset -eg fish_trace\n" +
					"functions -q __lc_manual_apply; or exit 15\n" +
					"test \"$HTTP_PROXY\" = 'http://" + authority + "17891'; and test \"$ALL_PROXY\" = 'socks5h://" + authority + "17891'; or exit 12\n" +
					again + "\n" + "test \"$HTTP_PROXY\" = 'http://" + authority + "17892'; or exit 13\n")
			case "nu":
				args = append(args, "-n")
				program.WriteString(apply + "\n" +
					"if $env.HTTP_PROXY != 'http://" + authority + "17891' or $env.all_proxy != 'socks5h://" + authority + "17891' { exit 12 }\n" +
					"$env.NO_PROXY = 'edited'; hide-env https_proxy\n" + again + "\n" +
					"if $env.HTTP_PROXY != 'http://" + authority + "17892' { exit 13 }\n" + closeCommand + "\n" +
					"if ($env.HTTP_PROXY? != null) or $env.NO_PROXY != 'edited' or ($env.https_proxy? != null) or ($env.all_proxy? != null) { exit 14 }\n")
			default:
				program.WriteString("set -ax\n" + apply + "\nset +ax\n" +
					"test \"$HTTP_PROXY\" = 'http://" + authority + "17891' && test \"$ALL_PROXY\" = 'socks5h://" + authority + "17891' || exit 12\n" +
					"readonly name=original decl=original saved_tty=original\n" +
					"NO_PROXY=edited; unset https_proxy\n" + again + "\n" +
					"test \"$HTTP_PROXY\" = 'http://" + authority + "17892' || exit 13\n")
				if shell == "dash" {
					program.WriteString("set -x\n" + closeCommand + "\nset +x\n" +
						"test \"$NO_PROXY\" = edited && test \"${HTTP_PROXY+x}${https_proxy+x}${all_proxy+x}\" = '' || exit 14\n")
				}
			}
			dir := t.TempDir()
			script := filepath.Join(dir, "exercise."+shell)
			testutil.NoError(t, os.WriteFile(script, []byte(program.String()), 0600))
			entries, err := json.Marshal(append(invalid, "http://"+authority+"17891", "http://"+authority+"17892"))
			testutil.NoError(t, err)
			args = append([]string{"-c", manualAuthPTYDriver, string(entries)}, args...)
			cmd := exec.Command(python, append(args, script)...)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TERM=xterm", "HTTP_PROXY=corporate"}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}
