package shellproxy

import (
	"fmt"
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

func TestEnvironmentCommandsMergeInTargetAndExportBothCases(t *testing.T) {
	for _, shell := range commandShells {
		t.Run(shell, func(t *testing.T) {
			t.Setenv("NO_PROXY", "sender.invalid")
			apply := EnvironmentCommand(shell, 17891, false, "office.test,10.0.0.0/8")
			if apply == "" || strings.Contains(apply, "sender.invalid") || strings.Contains(apply, "__shell") {
				t.Fatal("missing or sender-dependent command")
			}
			base := `intranet, localhost, 'quoted', $(false), $value`
			env := runEnvironmentScript(t, shell, apply, "http_proxy=external", "ALL_PROXY=old", "no_proxy="+base, "NO_PROXY=other,intranet")
			for name, expected := range map[string]string{
				"http_proxy": "http://127.0.0.1:17891", "https_proxy": "http://127.0.0.1:17891",
				"all_proxy": "socks5h://127.0.0.1:17891",
				"no_proxy":  `intranet,localhost,'quoted',$(false),$value,other,127.0.0.1,::1,office.test,10.0.0.0/8`,
			} {
				if env[name] != expected || env[strings.ToUpper(name)] != expected {
					t.Errorf("%s=%q, upper=%q, want %q", name, env[name], env[strings.ToUpper(name)], expected)
				}
			}
			if _, ok := env[SessionVariable]; ok || !ManualShell(shell) && env["LAZYCLASH_SHELL_BYPASS_BASE"] != "" {
				t.Fatal("manual paste enrolled a hook")
			}
			wild := runEnvironmentScript(t, shell, apply, "NO_PROXY=example.test,*,local")
			if wild["no_proxy"] != "*" || wild["NO_PROXY"] != "*" {
				t.Fatal("wildcard not collapsed")
			}
			if EnvironmentCommand(shell, 17891, false, "'$(false)'") != "" {
				t.Fatal("invalid custom rule accepted")
			}
		})
	}
}

func TestBashManualBypassMatchesHookWithNoCaseMatch(t *testing.T) {
	script := "set -eu\nshopt -s nocasematch\n" + EnvironmentCommand("bash", 17891, false, "example.test") +
		"\nshopt -q nocasematch"
	env := runEnvironmentScript(t, "bash", script, "no_proxy=Example.test")
	want := "Example.test,localhost,127.0.0.1,::1,example.test"
	if env["no_proxy"] != want || env["NO_PROXY"] != want {
		t.Fatal("nocasematch changed bypass merging")
	}
}

func TestBashManualRefusesUnassignedInteger(t *testing.T) {
	script := "declare -i ALL_PROXY\n" + EnvironmentCommand("bash", 17891, false, "")
	env := runEnvironmentScript(t, "bash", script, "http_proxy=original")
	if env["http_proxy"] != "original" || env["HTTP_PROXY"] != "" {
		t.Fatal("unassigned integer caused a partial update")
	}
}

func TestManualReadOnlyPreflightKeepsShellOptionsAndEnvironment(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "dash"} {
		t.Run(shell, func(t *testing.T) {
			script := "readonly HTTP_PROXY\nset -ea\n" + EnvironmentCommand(shell, 17891, false, "")
			if shell == "dash" {
				script += "\n" + ManualCloseCommand(shell)
			}
			script += "\ncheck_export=kept\ncase $- in *e*) ;; *) exit 1 ;; esac"
			env := runEnvironmentScript(t, shell, script, "HTTP_PROXY=external", "no_proxy=original")
			if env["check_export"] != "kept" || env["HTTP_PROXY"] != "external" ||
				env["http_proxy"] != "" || env["no_proxy"] != "original" {
				t.Fatal("read-only preflight changed options or proxy variables")
			}
		})
	}
}

func TestLongBypassFitsCanonicalTerminalLines(t *testing.T) {
	var rules []string
	for i := range 950 {
		rules = append(rules, fmt.Sprintf("domain-%04d.test", i))
	}
	list := strings.Join(rules, ",")
	for _, shell := range []string{"bash", "zsh", "dash"} {
		t.Run(shell, func(t *testing.T) {
			apply := EnvironmentCommand(shell, 17891, false, list)
			for line := range strings.SplitSeq(apply, "\n") {
				if len(line) >= 4096 {
					t.Fatalf("a %d-byte input line would be truncated", len(line))
				}
			}
			env := runEnvironmentScript(t, shell, apply, "no_proxy=target.test")
			want := "target.test,localhost,127.0.0.1,::1," + list
			if env["no_proxy"] != want || env["NO_PROXY"] != want {
				t.Fatal("long bypass list was changed by line wrapping")
			}
		})
	}
}

func TestManualCloseClearsEvenUnmanagedAndPreservesLaterBypassEdits(t *testing.T) {
	for _, shell := range []string{"dash", "nu"} {
		t.Run(shell, func(t *testing.T) {
			apply := EnvironmentCommand(shell, 17891, false, "office.test")
			again := EnvironmentCommand(shell, 17892, false, "")
			close := ManualCloseCommand(shell)
			edit := "export HTTP_PROXY=external NO_PROXY=edited; unset https_proxy"
			reset := "export http_proxy=external"
			if shell == "nu" {
				edit = "$env.HTTP_PROXY = 'external'; $env.NO_PROXY = 'edited'; hide-env https_proxy"
				reset = "$env.http_proxy = 'external'"
			}
			for _, script := range []string{close, apply + "\n" + edit + "\n" + close, strings.Join([]string{apply, edit, again, close, reset, close}, "\n")} {
				env := runEnvironmentScript(t, shell, script, "http_proxy=private", "HTTPS_PROXY=corporate", "no_proxy=office, localhost", "NO_PROXY=old")
				for _, k := range []string{"http_proxy", "https_proxy", "all_proxy", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "LAZYCLASH_SHELL_BYPASS_BASE"} {
					if _, ok := env[k]; ok {
						t.Errorf("manual close left %s", k)
					}
				}
				want := "edited"
				if script == close {
					want = "old"
				}
				if env["no_proxy"] != "office, localhost" || env["NO_PROXY"] != want {
					t.Errorf("bypass changed to %q %q", env["no_proxy"], env["NO_PROXY"])
				}
			}
		})
	}
}

func TestDashManualRestoresUnassignedExport(t *testing.T) {
	script := "set -eu\nexport no_proxy\n" + EnvironmentCommand("dash", 17891, false, "") +
		"\n" + ManualCloseCommand("dash") + "\n" + `test -z "${no_proxy+x}${NO_PROXY+x}"
no_proxy=lower NO_PROXY=upper`
	env := runEnvironmentScript(t, "dash", script)
	if _, present := env["NO_PROXY"]; present || env["no_proxy"] != "lower" {
		t.Fatal("lost export attributes on unset bypass variables")
	}
}

func TestDashManualBypassRestoresExistenceAndExport(t *testing.T) {
	script := "set -eu\nno_proxy='intranet, localhost'\nexport NO_PROXY=''\n" + EnvironmentCommand("dash", 17891, false, "") +
		"\n" + ManualCloseCommand("dash") + "\n" + `test "$no_proxy" = 'intranet, localhost'`
	env := runEnvironmentScript(t, "dash", script)
	if _, ok := env["no_proxy"]; ok {
		t.Fatal("unexported list was exported")
	}
	if value, ok := env["NO_PROXY"]; !ok || value != "" {
		t.Fatal("exported empty list was lost")
	}
}

func TestEnvironmentCommandUnavailable(t *testing.T) {
	if EnvironmentCommand("other", 17891, false, "") != "" || ManualCloseCommand("other") != "" {
		t.Fatal("emitted a command for an unknown shell")
	}
	for _, shell := range commandShells {
		if (ManualCloseCommand(shell) != "") != ManualShell(shell) {
			t.Fatalf("invalid manual close support for %s", shell)
		}
		for _, port := range []int{0, -1, 65536} {
			for _, auth := range []bool{false, true} {
				if EnvironmentCommand(shell, port, auth, "") != "" {
					t.Fatalf("%s generated a command for invalid port %d", shell, port)
				}
			}
		}
	}
}
