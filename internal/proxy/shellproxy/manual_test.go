package shellproxy

import (
	"os/exec"
	"strings"
	"testing"
)

var commandShells = []string{"bash", "zsh", "fish", "dash", "nu"}

func runEnvironmentScript(t *testing.T, shell, script string, initial ...string) map[string]string {
	t.Helper()
	path, err := exec.LookPath(shell)
	if err != nil {
		t.Skip(shell + " unavailable")
	}
	var args []string
	printenv := "env"
	switch shell {
	case "zsh":
		args = []string{"-f"}
	case "fish":
		args = []string{"--no-config"}
	case "nu":
		args = []string{"-n"}
		printenv = "^env"
	}
	args = append(args, "-c", script+"\n"+printenv)
	cmd := exec.Command(path, args...)
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "TERM=xterm"}, initial...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	env := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			env[key] = value
		}
	}
	return env
}

func TestManualPasteUpdatesAddressesAndLeavesBypassAlone(t *testing.T) {
	for _, shell := range commandShells {
		t.Run(shell, func(t *testing.T) {
			t.Setenv("NO_PROXY", "sender.invalid")
			apply := EnvironmentCommand(shell, 17891, false)
			if apply == "" || strings.Contains(apply, "sender.invalid") || strings.Contains(apply, "__lc") || strings.Contains(apply, "LAZYCLASH") {
				t.Fatal("missing command, helper code or sender-dependent command")
			}
			env := runEnvironmentScript(t, shell, apply+"\n"+apply, "http_proxy=external", "ALL_PROXY=old", "no_proxy=*,old", "NO_PROXY=other")
			for name, expected := range map[string]string{
				"http_proxy": "http://127.0.0.1:17891", "https_proxy": "http://127.0.0.1:17891",
				"all_proxy": "socks5h://127.0.0.1:17891",
			} {
				if env[name] != expected || env[strings.ToUpper(name)] != expected {
					t.Errorf("%s=%q, upper=%q, want %q", name, env[name], env[strings.ToUpper(name)], expected)
				}
			}
			if env["no_proxy"] != "*,old" || env["NO_PROXY"] != "other" {
				t.Fatal("paste changed an existing bypass list")
			}
			clean := runEnvironmentScript(t, shell, apply)
			for _, name := range []string{"no_proxy", "NO_PROXY", SessionVariable, "LAZYCLASH_SHELL_BYPASS_BASE"} {
				if _, present := clean[name]; present {
					t.Fatalf("paste introduced %s", name)
				}
			}
		})
	}
}

func TestEnvironmentCommandPlainFormats(t *testing.T) {
	for shell, syntax := range map[string]struct {
		head, ref string
		lines     int
	}{
		"bash":       {"export http_proxy=", `export ALL_PROXY="socks5h://127.0.0.1:7891"`, 6},
		"zsh":        {"export http_proxy=", `export ALL_PROXY="socks5h://127.0.0.1:7891"`, 6},
		"dash":       {"export http_proxy=", `export ALL_PROXY="socks5h://127.0.0.1:7891"`, 6},
		"fish":       {"set -gx http_proxy ", `set -gx ALL_PROXY "socks5h://127.0.0.1:7891"`, 6},
		"nu":         {"$env.http_proxy = ", `$env.ALL_PROXY = "socks5h://127.0.0.1:7891"`, 6},
		"powershell": {"$env:http_proxy = ", `$env:ALL_PROXY = "socks5h://127.0.0.1:7891"`, 6},
		"cmd":        {`set "HTTP_PROXY=`, `set "ALL_PROXY=socks5h://127.0.0.1:7891"`, 3},
	} {
		got := EnvironmentCommand(shell, 7891, false)
		httpCount, socksCount := 4, 2
		if shell == "cmd" {
			httpCount, socksCount = 2, 1
		}
		if strings.Count(got, "\n")+1 != syntax.lines || !strings.HasPrefix(got, syntax.head) || !strings.Contains(got, syntax.ref) ||
			strings.Count(got, "socks5h://127.0.0.1:7891") != socksCount || strings.Count(got, "http://127.0.0.1:7891") != httpCount {
			t.Errorf("%s: unexpected command %q", shell, got)
		}
		if strings.Contains(strings.ToUpper(got+ManualCloseCommand(shell)), "NO_PROXY") {
			t.Errorf("%s included bypass variables", shell)
		}
		if strings.HasPrefix(got, "export ") && strings.ContainsAny(got, "$&\\") {
			t.Errorf("%s: expected independent exports with literal addresses: %q", shell, got)
		}
	}
}

func TestManualPasteDoesNotCopyAReadOnlyAddressToOtherVariables(t *testing.T) {
	for _, name := range []string{"http_proxy", "https_proxy", "all_proxy"} {
		t.Run(name, func(t *testing.T) {
			script := "readonly " + name + "\n" + EnvironmentCommand("bash", 17891, false)
			env := runEnvironmentScript(t, "bash", script, name+"=previous")
			if env[name] != "previous" || env["HTTP_PROXY"] != "http://127.0.0.1:17891" ||
				env["HTTPS_PROXY"] != "http://127.0.0.1:17891" || env["ALL_PROXY"] != "socks5h://127.0.0.1:17891" {
				t.Fatal("a read-only variable affected another export")
			}
		})
	}
}

func TestBashAuthenticatedCommandRefusesUnassignedInteger(t *testing.T) {
	script := "declare -i ALL_PROXY\n" + EnvironmentCommand("bash", 17891, true)
	env := runEnvironmentScript(t, "bash", script, "http_proxy=original")
	if env["http_proxy"] != "original" || env["HTTP_PROXY"] != "" {
		t.Fatal("unassigned integer caused a partial update")
	}
}

func TestAuthenticatedReadOnlyPreflightKeepsShellOptionsAndEnvironment(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "dash"} {
		t.Run(shell, func(t *testing.T) {
			script := "readonly HTTP_PROXY\nset -ea\n" + EnvironmentCommand(shell, 17891, true)
			script += "\ncheck_export=kept\ncase $- in *e*) ;; *) exit 1 ;; esac"
			env := runEnvironmentScript(t, shell, script, "HTTP_PROXY=external", "no_proxy=original")
			if env["check_export"] != "kept" || env["HTTP_PROXY"] != "external" ||
				env["http_proxy"] != "" || env["no_proxy"] != "original" {
				t.Fatal("read-only preflight changed options or proxy variables")
			}
		})
	}
}

func TestManualCloseClearsOnlyAddresses(t *testing.T) {
	for _, shell := range commandShells {
		t.Run(shell, func(t *testing.T) {
			apply := EnvironmentCommand(shell, 17891, false)
			closeCommand := ManualCloseCommand(shell)
			edit := "export HTTP_PROXY=external NO_PROXY=edited; unset https_proxy"
			if shell == "nu" {
				edit = "$env.HTTP_PROXY = 'external'; $env.NO_PROXY = 'edited'; hide-env https_proxy"
			} else if shell == "fish" {
				edit = "set -gx HTTP_PROXY external; set -gx NO_PROXY edited; set -eg https_proxy"
			}
			for _, applied := range []bool{false, true} {
				script := closeCommand + "\n" + closeCommand
				lower, upper := "office, localhost", "old"
				if applied {
					script = apply + "\n" + edit + "\n" + script
					upper = "edited"
				}
				env := runEnvironmentScript(t, shell, script, "http_proxy=private", "HTTPS_PROXY=corporate", "no_proxy=office, localhost", "NO_PROXY=old")
				for _, k := range []string{"http_proxy", "https_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "LAZYCLASH_SHELL_BYPASS_BASE"} {
					if _, ok := env[k]; ok {
						t.Errorf("manual close left %s", k)
					}
				}
				if env["no_proxy"] != lower || env["NO_PROXY"] != upper {
					t.Errorf("bypass changed to %q %q", env["no_proxy"], env["NO_PROXY"])
				}
			}
		})
	}
}

func TestManualCloseMasksFishUniversal(t *testing.T) {
	closeCommand := ManualCloseCommand("fish")
	script := "set -gx name keep; set -Ux http_proxy universal; set -U HTTPS_PROXY hidden\n" +
		EnvironmentCommand("fish", 17891, false) + "\n" + closeCommand + `
test "$name" = keep; or exit 9
set -eg name
` + closeCommand + `
not set -q name; or exit 10
test -z "$http_proxy"; and test -z "$HTTPS_PROXY"; or exit 11
set -eg http_proxy HTTPS_PROXY
test "$http_proxy" = universal; and test "$HTTPS_PROXY" = hidden; or exit 12`
	// --no-config also disables universal variables on Fish 3.6.
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("fish unavailable")
	}
	cmd := exec.Command(fish, "-c", script)
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "TERM=xterm"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestWindowsEnvironmentCommands(t *testing.T) {
	for _, shell := range []string{"powershell", "cmd"} {
		if EnvironmentCommand(shell, 17891, true) != "" {
			t.Errorf("%s offered an unsupported authenticated command", shell)
		}
		closeCommand := ManualCloseCommand(shell)
		if !strings.Contains(closeCommand, "HTTP_PROXY") || !strings.Contains(closeCommand, "ALL_PROXY") || strings.Contains(strings.ToUpper(closeCommand), "NO_PROXY") {
			t.Errorf("bad %s close command %q", shell, closeCommand)
		}
	}
}

func TestEnvironmentCommandUnavailable(t *testing.T) {
	if EnvironmentCommand("other", 17891, false) != "" || ManualCloseCommand("other") != "" {
		t.Fatal("emitted a command for an unknown shell")
	}
	for _, shell := range commandShells {
		if ManualCloseCommand(shell) == "" {
			t.Fatalf("invalid manual close support for %s", shell)
		}
		for _, port := range []int{0, -1, 65536} {
			for _, auth := range []bool{false, true} {
				if EnvironmentCommand(shell, port, auth) != "" {
					t.Fatalf("%s generated a command for invalid port %d", shell, port)
				}
			}
		}
	}
}
