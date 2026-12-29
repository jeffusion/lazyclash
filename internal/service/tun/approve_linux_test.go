package tun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/testutil"
	"github.com/nelvko/lazyclash/internal/version"
)

func TestApprovalWaitsForJournalBeforeSendingTheImage(t *testing.T) {
	// Capture only the synthetic input to an unprivileged pipe peer.
	const peer = `set -eu
printf 'approved\n'
if [ "$1" = stage ]; then
    dd bs=1 count=5 of="$2" 2>/dev/null
    printf 'ready\n'
fi
cat >> "$2"`
	for _, tc := range []struct {
		name, phase string
		commit      bool
		want        string
	}{
		{"decline before stage", "stop", false, ""},
		{"cancel after approval", "cancel", false, ""},
		{"restore old image", "stage", false, "\x01core"},
		{"commit new image", "stage", true, "\x01core\x01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path, capture := filepath.Join(dir, "source"), filepath.Join(dir, "capture")
			testutil.NoError(t, os.WriteFile(path, []byte("core"), 0600))
			f, err := os.Open(path)
			testutil.NoError(t, err)
			auth := &foregroundAuthorization{file: f, size: 4}
			defer auth.Close()
			cmd := exec.CommandContext(t.Context(), "sh", "-c", peer, "peer", tc.phase, capture)
			testutil.NoError(t, auth.start(t.Context(), cmd))
			switch tc.phase {
			case "cancel":
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if _, err := auth.Stage(ctx); !errors.Is(err, context.Canceled) {
					t.Fatal("cancelled request entered staging", err)
				}
			case "stage":
				permission, err := auth.Stage(t.Context())
				testutil.NoError(t, err)
				if _, err := auth.Stage(t.Context()); err == nil {
					t.Fatal("one approval allowed a second publication")
				}
				testutil.NoError(t, permission.Finish(tc.commit))
			}
			testutil.NoError(t, auth.Close())
			got, err := os.ReadFile(capture)
			testutil.NoError(t, err)
			if string(got) != tc.want {
				t.Fatalf("staging bytes %q, want %q", got, tc.want)
			}
		})
	}
}

func TestApprovalRehashesTheProtectedCopyBeforeMakingItExecutable(t *testing.T) {
	for _, payload := range []string{"wrong", "cut"} {
		t.Run(payload, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "protected")
			change := Change{Approval: Approval{SHA256: hash("right")}, Size: 5}
			if err := change.stage(t.Context(), os.Geteuid(), dir, "account", strings.NewReader(payload)); err == nil {
				t.Fatal("accepted bytes that differ from the approved digest")
			}
			info, err := os.Stat(filepath.Join(dir, "mihomo"))
			testutil.NoError(t, err)
			if info.Mode().Perm()&0111 != 0 {
				t.Fatal("an unverified image was executable")
			}
			if _, err := os.Lstat(filepath.Join(dir, "approval.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("an unverified image received an approval receipt")
			}
		})
	}
}

func TestApprovalCommandPinsCallerAndRejectsEnvironment(t *testing.T) {
	c := Change{Approval: Approval{Identity: Identity{"lazyclash-test", strings.Repeat("f", 24)}}, Operation: NewOperation()}
	data, _ := json.Marshal(c)
	t.Setenv("PATH", "/untrusted")
	t.Setenv("HOME", "/untrusted")
	t.Setenv("BASH_ENV", "/untrusted")
	t.Setenv("CURL_CA_BUNDLE", "/untrusted")
	cmd, err := c.approvalCommand(t.Context(), "/usr/bin/sudo")
	testutil.NoError(t, err)
	image, err := os.ReadFile("/proc/self/exe")
	testutil.NoError(t, err)
	if cmd.Dir != "/" || cmd.Path != "/usr/bin/sudo" || len(cmd.Args) != 11 ||
		cmd.Args[1] != "--" || !filepath.IsAbs(cmd.Args[2]) || filepath.Base(cmd.Args[2]) != "sh" ||
		!slices.Equal(cmd.Args[3:], []string{"-c", approvalScript, "lazyclash-authorize", strconv.Itoa(os.Getpid()), hash(string(image)), version.Current, runtime.GOARCH, string(data)}) {
		t.Fatal("unexpected first-use sudo command")
	}
	if strings.Contains(strings.Join(cmd.Env, " "), "/untrusted") {
		t.Fatal("approval inherited untrusted paths")
	}
}

func TestApprovalReleaseTag(t *testing.T) {
	for _, tag := range []string{"v0.1.0", "v1.2.3-rc.1", "v10.0.21-beta.1"} {
		if !version.IsReleaseTag(tag) {
			t.Errorf("rejected %q", tag)
		}
	}
	for _, tag := range []string{"", "dev", "latest", "1.0.0", "v1.2.3/../v2.0.0", "v1.2.3?tag=a", "v1.2.3\n", "v1.2.03"} {
		if version.IsReleaseTag(tag) {
			t.Errorf("accepted %q", tag)
		}
	}
}

// Exercise the embedded installer as a normal user. Redirect only the test
// copy to a private fixture tree. No filesystem or URL override is available
// to the installed program.
func TestApprovalVerificationAndCleanup(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run the unprivileged installer fixture as an ordinary user")
	}
	const image = "#!/bin/sh\nprintf '%s\\n' \"$SUDO_UID\" \"$SUDO_USER\" \"$@\"\n"
	digest := hash(image)
	for _, tc := range []struct {
		name, tag, expected, reply string
		code                       int
	}{
		{"dev", "dev", digest, "", 0},
		{"release", "v1.2.3", digest, digest + "\n", 0},
		{"image changed", "dev", hash("changed"), "", 65},
		{"wrong release", "v1.2.3", digest, hash("other") + "\n", 65},
		{"extra data", "v1.2.3", digest, digest + "\nextra", 65},
		{"offline", "v1.2.3", digest, "", 69},
		{"unsafe directory", "dev", digest, "", 73},
		{"existing symlink", "dev", digest, "", 73},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, body string) {
				t.Helper()
				testutil.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0700))
			}
			write("client", image)
			write("reply", tc.reply)
			write("curl", `#!/bin/sh
set -eu
test "$1" = -qfsSL
while [ "$1" != --output ]; do shift; done
test "$3" = https://github.com/lazyclash/lazyclash/releases/download/v1.2.3/lazyclash_linux_arm64.sha256
test -s reply
cat reply > "$2"
`)
			testutil.NoError(t, os.Mkdir(filepath.Join(dir, "libexec"), 0755))
			if tc.name == "unsafe directory" {
				testutil.NoError(t, os.Chmod(filepath.Join(dir, "libexec"), 0777))
			}
			if tc.name == "existing symlink" {
				testutil.NoError(t, os.Remove(filepath.Join(dir, "libexec")))
				testutil.NoError(t, os.Symlink("missing", filepath.Join(dir, "libexec")))
			}
			script := strings.NewReplacer(
				"cd /\n", "",
				"for dir in / /var /var/lib /var/lib/lazyclash;", "for dir in libexec;",
				"/var/lib/lazyclash/", "libexec/",
				"/proc/$1/exe", "client",
				`"$(id -u)" = 0`, `"$(id -u)" = "$(id -u)"`,
				`"$(stat -c %u "$dir")" = 0`, fmt.Sprintf(`"$(stat -c %%u "$dir")" = %d`, os.Geteuid()),
				"LC_ALL=C curl ", "LC_ALL=C ./curl ",
			).Replace(approvalScript)
			if strings.Contains(script, "/var/lib/lazyclash") || strings.Contains(script, "LC_ALL=C curl ") {
				t.Fatal("unisolated fixture")
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script, "test", "1", tc.expected, tc.tag, "arm64", "test-request")
			cmd.Dir = dir
			cmd.Env = []string{"SUDO_UID=123", "SUDO_USER=fixture"}
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.code {
				t.Fatalf("exit %v, want %d: %s", err, tc.code, out)
			}
			if err != nil {
				want := map[int]string{65: "tunDigest", 69: "tunDownload", 73: "tunInstall"}[tc.code]
				d, ok := AuthorizationError(err).(*diag.Error)
				if !ok || d.Code != "diagnostic.runtime."+want {
					t.Fatalf("wrong result for status=%d: %v", tc.code, d)
				}
			}
			if tc.code == 0 && string(out) != "123\nfixture\n__core-permission\ntest-request\n" || tc.code != 0 && len(out) != 0 {
				t.Fatalf("unexpected staged invocation %q", out)
			}
			if tc.name == "existing symlink" {
				return
			}
			entries, err := os.ReadDir(filepath.Join(dir, "libexec"))
			if err != nil || len(entries) != 0 {
				t.Fatalf("staging leaked or unexpected persisted file: %v %v", entries, err)
			}
		})
	}
}

func TestProtectedChangeDistinguishesInterruptedGrantReplacementAndRevoke(t *testing.T) {
	spec := Approval{Identity: Identity{"lazyclash-test", strings.Repeat("d", 24)}, Version: "v1.19.36", SHA256: hash("core")}
	old := receipt{spec, "caller", NewOperation()}
	for _, action := range []string{"grant", "replace", "revoke"} {
		t.Run(action, func(t *testing.T) {
			request := Change{Approval: spec, Operation: NewOperation(), Size: 10}
			p := protectedChange{Account: old.Account}
			if action != "grant" {
				request.Previous = old.SHA256
				p.Old = old
			}
			next := receipt{request.Approval, p.Account, request.Operation}
			if action == "revoke" {
				request.Size, request.Revoke = 0, true
				next = receipt{}
			}
			p.Request = request
			if !request.valid() {
				t.Fatal("invalid fixture")
			}
			if got, err := p.published(p.Old); err != nil || got {
				t.Fatal("previous image classified as committed", err)
			}
			if got, err := p.published(next); err != nil || !got {
				t.Fatal("unrecognized atomic exchange", err)
			}
			alien := old
			alien.Operation = NewOperation()
			if _, err := p.published(alien); err == nil {
				t.Fatal("claimed an unrelated same-byte replacement")
			}
			request.recoveryRequest()
			if request.valid() {
				t.Fatal("recovery request could be replayed as a new authorization")
			}
		})
	}
}

func TestApprovalExitCodePreservesOnlyKnownDiagnostics(t *testing.T) {
	if ApprovalExitCode(nil) != 0 {
		t.Fatal("success returned a failure code")
	}
	for _, key := range []string{"tun.setACL", "tun.setCapability", "tun.mount", "tun.binding", "release.trust", "release.digest", "unexpected"} {
		t.Run(key, func(t *testing.T) {
			code := "diagnostic." + key
			issue := errors.Join(diag.New(code, "private context"), errors.New("private context"))
			exit := ApprovalExitCode(issue)
			err := exec.Command("sh", "-c", `exit "$1"`, "approval-test", strconv.Itoa(exit)).Run()
			var got *diag.Error
			if !errors.As(AuthorizationError(err), &got) || strings.Contains(got.Error(), "private context") {
				t.Fatalf("unexpected authorization result: %v", err)
			}
			if key == "unexpected" {
				code = "diagnostic.runtime.tunDenied"
			}
			if got.Code != code {
				t.Fatalf("diagnostic = %s, want %s", got.Code, code)
			}
		})
	}
}
