package shellproxy

import (
	"github.com/nelvko/lazyclash/internal/testutil"

	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func hookQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

// These tests exercise the actual installed script text with an attach fixture.
// Real calling-shell identity and pending migration are covered separately.
func hookFixture(t *testing.T, shell string) (script, dir string) {
	t.Helper()
	dir = t.TempDir()
	session := filepath.Join(dir, "session")
	testutil.NoError(t, os.Mkdir(session, 0700))
	for name, value := range map[string]string{"request": "2 1 on 127.0.0.1 17891\n", "endpoint": "1 1 127.0.0.1 17891\n"} {
		testutil.NoError(t, os.WriteFile(filepath.Join(session, name), []byte(value), 0600))
	}
	binary := filepath.Join(dir, "attach")
	body := "#!/bin/sh\nif [ \"$2\" = _attach ]; then printf '%s\\n' fixture " + hookQuote(session) + " " + hookQuote(filepath.Join(session, "endpoint")) + "; fi\n"
	testutil.NoError(t, os.WriteFile(binary, []byte(body), 0700))
	filename := shell + ".sh"
	if shell == "fish" {
		filename = "fish.fish"
	}
	data, err := renderIntegrationScript(filename, shell, binary)
	testutil.NoError(t, err)
	script = filepath.Join(dir, filename)
	testutil.NoError(t, os.WriteFile(script, data, 0600))
	return script, session
}
func runHookShell(t *testing.T, shell, body string) {
	t.Helper()
	path, err := exec.LookPath(shell)
	if err != nil {
		t.Skipf("%s unavailable", shell)
	}
	cmd := exec.Command(path, "-i", "-c", body)
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "TERM=xterm", "XDG_CONFIG_HOME=" + t.TempDir()}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s failed: %v\n%s\nbody:\n%s", shell, err, output, body)
	}
}
func TestHooksOffClearsAddressesAndRestoresBypass(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			if shell == "fish" {
				runHookShell(t, shell, fmt.Sprintf(`for name in http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY
    set -gx $name old
end
set -gu no_proxy 'corp.example'
set -gx NO_PROXY ''
source %s; or exit 1
test "$http_proxy" = http://127.0.0.1:17891; or exit 2
printf '2 2 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
for name in http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY LAZYCLASH_SHELL_BYPASS_BASE
    not set -q $name; or exit 3
end
test "$no_proxy" = corp.example; and not set -qgx no_proxy; or exit 4
set -qgx NO_PROXY; and test "$NO_PROXY" = ''; or exit 5
set -gx HTTP_PROXY manual
printf '2 3 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
not set -q HTTP_PROXY; or exit 6
exit 0`, hookQuote(script), hookQuote(dir), hookQuote(dir)))
			} else {
				runHookShell(t, shell, fmt.Sprintf(`export http_proxy=old https_proxy=old all_proxy=old HTTP_PROXY=old HTTPS_PROXY=old ALL_PROXY=old
no_proxy=corp.example
export NO_PROXY=''
. %s || exit 1
[ "$http_proxy" = http://127.0.0.1:17891 ] || exit 2
printf '2 2 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
[ -z "${http_proxy+x}${https_proxy+x}${all_proxy+x}${HTTP_PROXY+x}${HTTPS_PROXY+x}${ALL_PROXY+x}${LAZYCLASH_SHELL_BYPASS_BASE+x}" ] || exit 3
[ "$no_proxy" = corp.example ] || exit 4
python3 -c 'import os; assert "no_proxy" not in os.environ and os.environ["NO_PROXY"] == ""' || exit 5
export HTTP_PROXY=manual
printf '2 3 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
[ "${HTTP_PROXY+x}" != x ] || exit 6
exit 0`, hookQuote(script), hookQuote(dir), hookQuote(dir)))
			}
		})
	}
}

func TestHooksUninstallClearsManagedAddressesAndRestoresBypass(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			if shell == "fish" {
				runHookShell(t, shell, fmt.Sprintf(`
set -gu http_proxy 'original
quote"value'
set -gx HTTP_PROXY 'UPPER original'
set -gx https_proxy ''
set -eg all_proxy; set -eg ALL_PROXY
set -gx no_proxy 'old, localhost'
set -gx NO_PROXY 'UPPER,old'
source %s; or exit 10
test "$http_proxy" = http://127.0.0.1:17891; or exit 11
test "$ALL_PROXY" = socks5h://127.0.0.1:17891; or exit 12
test "$no_proxy" = 'old,localhost,UPPER,127.0.0.1,::1'; or exit 13
source %s; or exit 14
printf '1 2 127.0.0.1 17892\n' > %s/endpoint
__lazyclash_sync
test "$http_proxy" = http://127.0.0.1:17892; or exit 15
set -gx HTTPS_PROXY edited
printf '2 2 detach 127.0.0.1 0\n' > %s/request
__lazyclash_sync
for name in http_proxy HTTP_PROXY https_proxy all_proxy ALL_PROXY
    not set -q $name; or exit 16
end
test "$HTTPS_PROXY" = edited; or exit 17
test "$no_proxy" = 'old, localhost'; or exit 23
test "$NO_PROXY" = 'UPPER,old'; or exit 24
exit 0
`, hookQuote(script), hookQuote(script), hookQuote(dir), hookQuote(dir)))
			} else {
				runHookShell(t, shell, fmt.Sprintf(`
http_proxy='original
quote"value'; export -n http_proxy 2>/dev/null || typeset +x http_proxy
export HTTP_PROXY='UPPER original' https_proxy=''
unset all_proxy ALL_PROXY
export no_proxy='old, localhost' NO_PROXY='UPPER,old'
. %s || exit 10
[ "$http_proxy" = http://127.0.0.1:17891 ] || exit 11
[ "$ALL_PROXY" = socks5h://127.0.0.1:17891 ] || exit 12
[ "$no_proxy" = 'old,localhost,UPPER,127.0.0.1,::1' ] || exit 13
. %s || exit 14
printf '1 2 127.0.0.1 17892\n' > %s/endpoint
__lazyclash_sync
[ "$http_proxy" = http://127.0.0.1:17892 ] || exit 15
export HTTPS_PROXY=edited
printf '2 2 detach 127.0.0.1 0\n' > %s/request
__lazyclash_sync
[ -z "${http_proxy+x}${HTTP_PROXY+x}${https_proxy+x}${all_proxy+x}${ALL_PROXY+x}" ] || exit 16
[ "$HTTPS_PROXY" = edited ] || exit 17
[ "$no_proxy" = 'old, localhost' ] || exit 23
[ "$NO_PROXY" = 'UPPER,old' ] || exit 24
exit 0
`, hookQuote(script), hookQuote(script), hookQuote(dir), hookQuote(dir)))
			}
		})
	}
}
func TestBashHookKeepsExistingPromptAndReadonlyVariables(t *testing.T) {
	script, dir := hookFixture(t, "bash")
	runHookShell(t, "bash", fmt.Sprintf(`
PROMPT_COMMAND=': original_prompt'
http_proxy=original
readonly HTTP_PROXY=readonly_value
. %s
[ "$http_proxy" = original ] || exit 1
[ "$HTTP_PROXY" = readonly_value ] || exit 2
case "$PROMPT_COMMAND" in *': original_prompt'*) ;; *) exit 3 ;; esac
. %s
[ "$(printf '%%s' "$PROMPT_COMMAND" | python3 -c 'import sys; print(sys.stdin.read().count("__lazyclash_prompt"))')" = 1 ] || exit 4
read v rev enabled port detached error auth < %s/ack
[ "$error" = 1 ] || exit 5
false
__lazyclash_prompt "$?" && :
[ "$?" = 1 ] || exit 6
exit 0
`, hookQuote(script), hookQuote(script), hookQuote(dir)))
}
func TestHooksMissingOrCorruptRequestRetainsAppliedEnvironment(t *testing.T) {
	records := []string{
		"broken\n",
		"2 2  off 127.0.0.1 0\n",
		"2 2 off 127.0.0.1 0",
		"2 2 off 127.0.0.1 0 \n",
		"2 2 off 127.0.0.1 0\n\n",
		"2 2 off 127.0.0.1 0\nextra",
		"2 2 off 127.0.0.1 0\n\x00",
		"2 2 off 127.0.0.1 0\n\x00extra",
		"2 2 off 127.0.0.1 0\x00\n",
		"2 2 off 127.0.0.1 01\n",
		"2 18446744073709551616 off 127.0.0.1 0\n",
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			fail := "||"
			if shell == "fish" {
				fail = "; or"
			}
			var body strings.Builder
			fmt.Fprintf(&body, "source %s %s exit 1\n", hookQuote(script), fail)
			for i, data := range records {
				if _, err := parseRequest([]byte(data)); err == nil {
					t.Fatalf("manager accepted malformed request %q", data)
				}
				fixture := filepath.Join(dir, fmt.Sprintf("invalid-%d", i))
				testutil.NoError(t, os.WriteFile(fixture, []byte(data), 0600))
				fmt.Fprintf(&body, "cp %s %s/request\n", hookQuote(fixture), hookQuote(dir))
				fmt.Fprintf(&body, "__lazyclash_sync\ntest \"$http_proxy\" = http://127.0.0.1:17891 %s exit %d\n", fail, i+2)
			}
			fmt.Fprintf(&body, "rm %s/request\n__lazyclash_sync\ntest \"$http_proxy\" = http://127.0.0.1:17891 %s exit 20\nexit 0", hookQuote(dir), fail)
			runHookShell(t, shell, body.String())
		})
	}
}

func TestBashHookIgnoresCaseInsensitivePatternMatching(t *testing.T) {
	script, dir := hookFixture(t, "bash")
	runHookShell(t, "bash", fmt.Sprintf(`shopt -s nocasematch
export no_proxy=Example.test NO_PROXY=example.test
source %s || exit 1
shopt -q nocasematch || exit 2
printf '2 2 OFF 127.0.0.1 0\n' > %s/request
__lazyclash_sync
test "$HTTP_PROXY" = http://127.0.0.1:17891 || exit 3
test "$no_proxy" = Example.test,example.test,localhost,127.0.0.1,::1 || exit 4
shopt -q nocasematch || exit 5
exit 0`, hookQuote(script), hookQuote(dir)))
}

func TestHooksNormalizeInheritedBypassSeparators(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, _ := hookFixture(t, shell)
			setup, fail := "export no_proxy=", "||"
			if shell == "fish" {
				setup, fail = "set -gx no_proxy ", "; or"
			}
			runHookShell(t, shell, fmt.Sprintf(`%s%s
source %s %s exit 1
test "$no_proxy" = '-first,second,third,localhost,127.0.0.1,::1' %s exit 2
test "$NO_PROXY" = "$no_proxy" %s exit 3
exit 0`, setup, hookQuote("-first\rsecond\nthird, second"), hookQuote(script), fail, fail, fail))
		})
	}
}

func TestHooksKeepPrivateStateLocalWithAllexport(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			runHookShell(t, shell, fmt.Sprintf(`
set -a
source %s || exit 1
case $- in *a*) ;; *) exit 2 ;; esac
printf '1 2 127.0.0.1 17892\n' > %s/endpoint
__lazyclash_sync
case $- in *a*) ;; *) exit 3 ;; esac
python3 -c 'import os
assert os.environ["http_proxy"] == "http://127.0.0.1:17892"
assert "LAZYCLASH_SHELL_SESSION" in os.environ
assert not any("__lazyclash_" in k for k in os.environ)
assert "__lazyclash_prompt" not in os.environ.get("PROMPT_COMMAND", "")' || exit 4
exit 0
`, hookQuote(script), hookQuote(dir)))
		})
	}
}

func TestZshBypassDistinguishesExportDeclarationFromEmptyValue(t *testing.T) {
	script, dir := hookFixture(t, "zsh")
	runHookShell(t, "zsh", fmt.Sprintf(`
unset no_proxy NO_PROXY
export no_proxy NO_PROXY=''
. %s || exit 1
printf '2 2 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
printenv no_proxy >/dev/null && exit 2
printenv NO_PROXY >/dev/null || exit 3
test -z "$NO_PROXY" || exit 4
no_proxy=lower
test "$(printenv no_proxy)" = lower || exit 5
exit 0
`, hookQuote(script), hookQuote(dir)))
}

func TestBashHookPreservesUnassignedDeclarations(t *testing.T) {
	t.Run("export", func(t *testing.T) {
		script, dir := hookFixture(t, "bash")
		runHookShell(t, "bash", fmt.Sprintf(`
unset no_proxy NO_PROXY
export no_proxy
. %s || exit 1
printf '2 2 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
test -z "${no_proxy+x}${NO_PROXY+x}" || exit 2
no_proxy=lower NO_PROXY=upper
test "$(printenv no_proxy)" = lower || exit 3
printenv NO_PROXY >/dev/null && exit 4
exit 0
`, hookQuote(script), hookQuote(dir)))
	})
	t.Run("readonly", func(t *testing.T) {
		script, dir := hookFixture(t, "bash")
		runHookShell(t, "bash", fmt.Sprintf(`
unset ALL_PROXY
readonly ALL_PROXY
export http_proxy=original no_proxy=old
. %s || exit 1
test "$http_proxy" = original && test "$no_proxy" = old || exit 2
grep -q '^2 1 0 0 0 1 - 1$' %s/ack || exit 3
exit 0
`, hookQuote(script), hookQuote(dir)))
	})
}

func TestBashExportedPromptIsSafeInChildWithoutIntegration(t *testing.T) {
	script, _ := hookFixture(t, "bash")
	runHookShell(t, "bash", fmt.Sprintf(`
export PROMPT_COMMAND=': original_prompt'
. %s || exit 1
. %s || exit 2
bash --noprofile --norc -uc '
    case $PROMPT_COMMAND in *original_prompt*) ;; *) exit 3 ;; esac
    eval "$PROMPT_COMMAND"
' || exit 4
exit 0
`, hookQuote(script), hookQuote(script)))
}

func TestBashPromptArrayAndStatusPreserved(t *testing.T) {
	script, _ := hookFixture(t, "bash")
	runHookShell(t, "bash", fmt.Sprintf(`
set -a
PROMPT_COMMAND=('existing_one' 'existing_two')
. %s || exit 1
. %s || exit 2
case $- in *a*) set +a ;; *) exit 7 ;; esac
if (( BASH_VERSINFO[0] > 5 || BASH_VERSINFO[0] == 5 && BASH_VERSINFO[1] >= 1 )); then
    [ "${#PROMPT_COMMAND[@]}" = 3 ] || exit 3
    [ "${PROMPT_COMMAND[0]}" = existing_one ] || exit 4
else
    [ "${#PROMPT_COMMAND[@]}" = 2 ] || exit 3
    [[ ${PROMPT_COMMAND[0]} == existing_one$'\n'*'__lazyclash_prompt '* ]] || exit 4
fi
[ "${PROMPT_COMMAND[1]}" = existing_two ] || exit 5
false
__lazyclash_prompt "$?" && :
[ "$?" = 1 ] || exit 6
set -e
false || __lazyclash_prompt "$?" && :
exit 0
`, hookQuote(script), hookQuote(script)))
}

func TestZshPreservesExistingHooksAndDoesNotDuplicate(t *testing.T) {
	script, _ := hookFixture(t, "zsh")
	runHookShell(t, "zsh", fmt.Sprintf(`
existing_precmd() { return 0; }
precmd_functions=(existing_precmd)
. %s || exit 1
. %s || exit 2
[ "${#precmd_functions[@]}" = 2 ] || exit 3
[ "${precmd_functions[1]}" = existing_precmd ] || exit 4
[ "${precmd_functions[2]}" = __lazyclash_precmd ] || exit 5
false
__lazyclash_precmd
[ "$?" = 0 ] || exit 6
exit 0
`, hookQuote(script), hookQuote(script)))
}

func TestFishPreservesUniversalVariablesAndPrompt(t *testing.T) {
	script, dir := hookFixture(t, "fish")
	runHookShell(t, "fish", fmt.Sprintf(`
function fish_prompt; printf 'original prompt'; end
set -Ux HTTP_PROXY 'universal original'
set -Ux no_proxy 'universal.example'
source %s; or exit 1
test "$HTTP_PROXY" = http://127.0.0.1:17891; or exit 2
set -qU HTTP_PROXY; or exit 3
source %s; or exit 4
test (functions --handlers | string match -r '__lazyclash_prompt' | count) = 1; or exit 5
printf '2 2 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
test -z "$HTTP_PROXY"; or exit 6
python3 -c 'import os; assert not os.getenv("HTTP_PROXY")'; or exit 7
set -qUx HTTP_PROXY; or exit 8
test "$no_proxy" = universal.example; or exit 9
test (fish_prompt) = 'original prompt'; or exit 10
set -eg HTTP_PROXY
test "$HTTP_PROXY" = 'universal original'; or exit 11
exit 0
`, hookQuote(script), hookQuote(script), hookQuote(dir)))
}

func TestHooksMissingEndpointRetainsLatestPortButOffStillClears(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			if shell == "fish" {
				runHookShell(t, shell, fmt.Sprintf(`
source %s; or exit 1
printf '1 2 127.0.0.1 17892\n' > %s/endpoint
__lazyclash_sync
test "$http_proxy" = http://127.0.0.1:17892; or exit 2
rm %s/endpoint
__lazyclash_sync
test "$http_proxy" = http://127.0.0.1:17892; or exit 3
printf '2 2 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
not set -q http_proxy; or exit 4
exit 0
`, hookQuote(script), hookQuote(dir), hookQuote(dir), hookQuote(dir)))
			} else {
				runHookShell(t, shell, fmt.Sprintf(`
. %s || exit 1
printf '1 2 127.0.0.1 17892\n' > %s/endpoint
__lazyclash_sync
[ "$http_proxy" = http://127.0.0.1:17892 ] || exit 2
rm %s/endpoint
__lazyclash_sync
[ "$http_proxy" = http://127.0.0.1:17892 ] || exit 3
printf '2 2 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
[ "${http_proxy+x}" != x ] || exit 4
exit 0
`, hookQuote(script), hookQuote(dir), hookQuote(dir), hookQuote(dir)))
			}
		})
	}
}

func TestHooksUnsetVariablesWithNounset(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			script, _ := hookFixture(t, shell)
			runHookShell(t, shell, fmt.Sprintf("set -u\n. %s || exit 1\n[ \"$http_proxy\" = http://127.0.0.1:17891 ] || exit 2\nexit 0", hookQuote(script)))
		})
	}
}

func TestReadonlyPromptConfigurationDoesNotClaimLoaded(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			script, _ := hookFixture(t, shell)
			setup := "readonly PROMPT_COMMAND=': original'"
			if shell == "zsh" {
				setup = "typeset -ar precmd_functions=(original)"
			}
			runHookShell(t, shell, fmt.Sprintf("%s\nset -a\n. %s && exit 1\ncase $- in *a*) ;; *) exit 4 ;; esac\n[ \"${LAZYCLASH_SHELL_SESSION+x}\" != x ] || exit 2\n[ \"${http_proxy+x}\" != x ] || exit 3\nexit 0", setup, hookQuote(script)))
		})
	}
}

func TestHooksReleaseKeepsLaterEditsAndDeletionsAcrossPortChanges(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			if shell == "fish" {
				runHookShell(t, shell, fmt.Sprintf(`set -gx HTTPS_PROXY company
source %s; or exit 1
set -gx NO_PROXY edited; set -gx http_proxy manual; set -eg all_proxy
printf '1 2 127.0.0.1 17892\n' > %s/endpoint
__lazyclash_sync
test "$HTTPS_PROXY" = http://127.0.0.1:17892; or exit 2
printf '2 2 release 127.0.0.1 0\n' > %s/request
__lazyclash_sync
not set -q HTTPS_PROXY; and test "$http_proxy" = manual; and test "$NO_PROXY" = edited; and not set -q all_proxy
exit $status`, hookQuote(script), hookQuote(dir), hookQuote(dir)))
			} else {
				runHookShell(t, shell, fmt.Sprintf(`export HTTPS_PROXY=company
. %s || exit 1
export NO_PROXY=edited http_proxy=manual; unset all_proxy
printf '1 2 127.0.0.1 17892\n' > %s/endpoint
__lazyclash_sync
[ "$HTTPS_PROXY" = http://127.0.0.1:17892 ] || exit 2
printf '2 2 release 127.0.0.1 0\n' > %s/request
__lazyclash_sync
[ "${HTTPS_PROXY+x}" != x ] && [ "$http_proxy" = manual ] && [ "$NO_PROXY" = edited ] && [ "${all_proxy+x}" != x ]
exit $?`, hookQuote(script), hookQuote(dir), hookQuote(dir)))
			}
		})
	}
}

func extendHookHelper(t *testing.T, dir, body string) {
	t.Helper()
	binary := filepath.Join(filepath.Dir(dir), "attach")
	file, err := os.OpenFile(binary, os.O_WRONLY|os.O_APPEND, 0)
	testutil.NoError(t, err)
	_, err = file.WriteString("cd " + hookQuote(dir) + " || exit 1\n" + body)
	testutil.NoError(t, file.Close())
	testutil.NoError(t, err)
}

func TestHooksRetryCredentialReadWithoutReplayingActivation(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			extendHookHelper(t, dir, `if [ "$2" = _userinfo ]; then
    echo probe >> calls
    [ -f ready ] || exit 1
    echo fixture:account
fi
`)
			edit, fail := "export HTTP_PROXY=edited", "||"
			if shell == "fish" {
				edit, fail = "set -gx HTTP_PROXY edited", "; or"
			}
			runHookShell(t, shell, fmt.Sprintf(`source %[1]s %[2]s exit 1
%[3]s
printf '1 2 127.0.0.1 17892 %[4]s\n' > %[5]s/endpoint
__lazyclash_sync
test "$http_proxy" = http://127.0.0.1:17891 %[2]s exit 2
test "$__lazyclash_error" != 0 %[2]s exit 3
touch %[5]s/ready
__lazyclash_sync
test "$http_proxy" = http://fixture:account@127.0.0.1:17892 %[2]s exit 4
test "$HTTP_PROXY" = edited %[2]s exit 5
grep -q '^2 1 1 17892 0 0 %[4]s 2$' %[5]s/ack %[2]s exit 6
__lazyclash_sync
exit 0`, hookQuote(script), fail, edit, strings.Repeat("f", 64), hookQuote(dir)))
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil || string(calls) != "probe\nprobe\n" {
				t.Fatalf("credential lookups %q: %v", calls, err)
			}
		})
	}
}

func TestNewShellHooksWaitForLiveDefaultAndStopProbingAfterApply(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			writes := map[string]string{
				"request":  "2 1 sync 127.0.0.1 0\n",
				"endpoint": "1 1 127.0.0.1 0\n",
			}
			for name, contents := range writes {
				testutil.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600))
			}
			extendHookHelper(t, dir, `if [ "$2" = _ready ]; then
    echo probe >> calls
    [ -e ready ] || exit 1
    printf '1 2 127.0.0.1 17891\n' > endpoint
    printf '2 2 sync 127.0.0.1 17891\n' > request
fi
`)
			if shell == "fish" {
				runHookShell(t, shell, fmt.Sprintf(`set -gx HTTPS_PROXY corporate
source %s
test "$HTTPS_PROXY" = corporate; or exit 1
sleep 1
touch %s/ready
__lazyclash_sync
test "$HTTPS_PROXY" = http://127.0.0.1:17891; or exit 2
__lazyclash_sync
`, hookQuote(script), hookQuote(dir)))
			} else {
				runHookShell(t, shell, fmt.Sprintf(`export HTTPS_PROXY=corporate
. %s
[ "$HTTPS_PROXY" = corporate ] || exit 1
sleep 1
touch %s/ready
__lazyclash_sync
[ "$HTTPS_PROXY" = http://127.0.0.1:17891 ] || exit 2
__lazyclash_sync
`, hookQuote(script), hookQuote(dir)))
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil || string(calls) != "probe\nprobe\n" {
				t.Fatalf("probes %q: %v", calls, err)
			}
		})
	}
}

func TestHooksRetryReceiptWithoutRepeatingExplicitWrites(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			var body string
			if shell == "fish" {
				body = `source %s; or exit 1
set -l saved_path $PATH
set -gx http_proxy edited
printf '2 2 off 127.0.0.1 0\n' > %s/request
set -gx PATH /nonexistent
__lazyclash_sync 2>/dev/null
not set -q http_proxy; or exit 2
set -gx http_proxy external
set -gx PATH $saved_path
__lazyclash_sync
test "$http_proxy" = external; or exit 3
printf '2 3 on 127.0.0.1 17891\n' > %s/request
set -gx PATH /nonexistent
__lazyclash_sync 2>/dev/null
test "$http_proxy" = http://127.0.0.1:17891; or exit 4
set -gx http_proxy customized
set -gx PATH $saved_path
__lazyclash_sync
test "$http_proxy" = customized; or exit 5
grep -q '^2 3 1 17891 0 0 - 1$' "$__lazyclash_dir/ack"; or exit 6
exit 0`
			} else {
				body = `. %s || exit 1
set -C
saved_path=$PATH
export http_proxy=edited
printf '2 2 off 127.0.0.1 0\n' >| %s/request
PATH=/nonexistent
__lazyclash_sync 2>/dev/null
[ "${http_proxy+x}" != x ] || exit 2
export http_proxy=external
PATH=$saved_path
__lazyclash_sync
[ "$http_proxy" = external ] || exit 3
printf '2 3 on 127.0.0.1 17891\n' >| %s/request
PATH=/nonexistent
__lazyclash_sync 2>/dev/null
[ "$http_proxy" = http://127.0.0.1:17891 ] || exit 4
export http_proxy=customized
PATH=$saved_path
__lazyclash_sync
[ "$http_proxy" = customized ] || exit 5
grep -q '^2 3 1 17891 0 0 - 1$' "$__lazyclash_dir/ack" || exit 6
exit 0`
			}
			runHookShell(t, shell, fmt.Sprintf(body, hookQuote(script), hookQuote(dir), hookQuote(dir)))
		})
	}
}

func TestHooksReadonlyAfterActivationPreventsPartialOff(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			script, dir := hookFixture(t, shell)
			runHookShell(t, shell, fmt.Sprintf(`. %s || exit 1
readonly ALL_PROXY
printf '2 2 off 127.0.0.1 0\n' > %s/request
__lazyclash_sync
[ "$http_proxy" = http://127.0.0.1:17891 ] && [ "$ALL_PROXY" = socks5h://127.0.0.1:17891 ] || exit 2
[ "$NO_PROXY" = localhost,127.0.0.1,::1 ] || exit 3
grep -q '^2 2 1 17891 0 1 - 0$' "$__lazyclash_dir/ack" || exit 4
exit 0`, hookQuote(script), hookQuote(dir)))
		})
	}
}
