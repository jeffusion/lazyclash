package sysproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

// t.TempDir follows the test runner's umask. Desktop fixtures must
// start with a private directory even on systems with umask 0002.
func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	testutil.NoError(t, os.Chmod(dir, 0700))
	return dir
}

func setTestACL(t *testing.T, path, acl string) {
	t.Helper()
	tool, err := exec.LookPath("setfacl")
	if err != nil {
		t.Skip("optional POSIX ACL tools not installed")
	}
	if err := exec.CommandContext(t.Context(), tool, "-m", acl, path).Run(); err != nil {
		t.Skip("POSIX ACLs not supported on this filesystem")
	}
}

func checkConfigACLs(t *testing.T, file string, read func() error) {
	t.Helper()
	dir := filepath.Dir(file)
	testutil.NoError(t, read())
	for _, tc := range []struct{ path, acl string }{
		{file, "u:65532:r--"}, {dir, "d:u:65532:r--"},
	} {
		setTestACL(t, tc.path, tc.acl)
		if err := read(); err != errACL {
			t.Fatal("accepted a configuration that would change access on replacement")
		}
		testutil.NoError(t, exec.CommandContext(t.Context(), "setfacl", "-b", tc.path).Run())
	}
}

func gnomeDefaults() snapshot {
	s := snapshot{"mode": {"none", false}, "ignore-hosts": {"corp.invalid\x00", true},
		"use-same-proxy": {"true", false}, "http/use-authentication": {"true", true}}
	for _, scheme := range []string{"http", "https", "ftp", "socks"} {
		s[scheme+"/host"], s[scheme+"/port"] = field{"", false}, field{"0", false}
	}
	s["http/host"], s["http/port"] = field{"old.invalid", true}, field{"8123", true}
	return s
}

// One in-memory atomic store for failures and interleavings that cannot
// reliably be scheduled against the real desktop.
func testDesktop(t *testing.T, live snapshot) (manager, *snapshot) {
	t.Helper()
	m := manager{dir: privateDir(t), desktop: "GNOME", database: "gnome"}
	m.access = func(ctx context.Context, c *change) (snapshot, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if c == nil {
			return live, nil
		}
		if !maps.Equal(live, c.Before) {
			return live, errChanged
		}
		live = c.After
		return nil, nil
	}
	return m, &live
}

func TestManualProxyAddresses(t *testing.T) {
	for _, tc := range []struct {
		desktop snapshot
		address string
		port    int
	}{
		{snapshot{"ProxyType": {"1", true}, "httpProxy": {"http://127.0.0.1 18181", true}, "socksProxy": {"socks5://127.0.0.1:18181", true}}, "127.0.0.1:18181", 18181},
		{snapshot{"ProxyType": {"1", true}, "httpProxy": {"http://user:pass@127.0.0.1:18181", true}}, "", 0},
		{snapshot{"http/host": {"localhost", true}, "http/port": {"18181", true}}, "localhost:18181", 18181},
		{snapshot{"http/host": {"127.0.0.1", true}, "http/port": {"18181", true}, "https/host": {"2001:db8::1", true}, "https/port": {"3128", true}}, "HTTP 127.0.0.1:18181 · HTTPS [2001:db8::1]:3128", 0},
	} {
		if addr, port := tc.desktop.address(); addr != tc.address || port != tc.port {
			t.Errorf("unexpected proxy destination, want %q, local port %d", tc.address, tc.port)
		}
	}
}

func TestManualSwitchAndAutomaticChanges(t *testing.T) {
	for _, mode := range []string{"none", "manual", "auto"} {
		t.Run(mode, func(t *testing.T) {
			s := gnomeDefaults()
			s["mode"] = field{mode, true}
			m, live := testDesktop(t, s)
			set := func(owner string, port int, automatic bool, bypass ...string) Status {
				t.Helper()
				got, err := m.run(t.Context(), owner, &endpoint{port, strings.Join(bypass, ",")}, automatic)
				testutil.NoError(t, err)
				return got
			}
			set("one", 18181, true)
			set("one", 0, true)
			if !maps.Equal(*live, s) {
				t.Fatal("an automatic operation modified an external proxy")
			}
			got := set("one", 18181, false, "localhost", "one.test")
			if !got.Managed || got.LiveBypass != "corp.invalid,localhost,127.0.0.1,::1,one.test" || got.InheritedBypass != "corp.invalid" {
				t.Fatal(got)
			}
			got = set("one", 18181, true, "localhost", "two.test")
			if got.LiveBypass != "corp.invalid,localhost,127.0.0.1,::1,two.test" {
				t.Fatal(got)
			}
			got = set("two", 0, true)
			if got.Managed || got.Port != 18181 {
				t.Fatal("automatic foreign disable succeeded")
			}
			got = set("two", 18182, false, "localhost")
			if !got.Managed || got.Port != 18182 {
				t.Fatal(got)
			}
			if got = set("one", 18183, true); got.Port != 18182 || got.Managed {
				t.Fatal(got)
			}
			got = set("one", 0, false)
			if got.Mode != "none" || got.Managed || !maps.Equal(*live, s.disabled()) {
				t.Fatal("off restored a previous mode or lost dormant settings")
			}
		})
	}
}

func TestExternalEditPermanentlyEndsAutomaticWrites(t *testing.T) {
	for _, key := range []string{"mode", "https/host", "ignore-hosts", "http/port", "http/use-authentication"} {
		t.Run(key, func(t *testing.T) {
			ctx := t.Context()
			m, live := testDesktop(t, gnomeDefaults())
			first := &endpoint{Port: 18181}
			_, err := m.run(ctx, "one", first, false)
			testutil.NoError(t, err)
			matching := *live
			edited := maps.Clone(matching)
			v := edited[key]
			v.User = false // Even an edit that keeps the same effective value.
			edited[key] = v
			*live = edited
			if s, err := m.run(ctx, "another", nil, true); err != nil || s.Managed {
				t.Fatal(s, err)
			}
			*live = matching
			restarted := manager{dir: m.dir, database: m.database, access: m.access}
			for _, want := range []*endpoint{first, {Port: 18182}, {}} {
				got, err := restarted.run(ctx, "one", want, true)
				if err != nil || got.Managed || got.Port != 18181 || !maps.Equal(matching, *live) {
					t.Fatal("external return to an old address restored authority")
				}
			}
			if s, err := restarted.run(ctx, "one", first, false); err != nil || s.Managed {
				t.Fatal("identical external settings claimed without a write")
			}
			_, err = restarted.run(ctx, "one", &endpoint{}, false)
			if err != nil || !maps.Equal(*live, matching.disabled()) {
				t.Fatal("external disable must only touch mode")
			}
		})
	}
}

func TestInterruptedDesktopUpdate(t *testing.T) {
	for _, next := range []endpoint{{Port: 18182}, {18181, "new.test"}, {}} {
		for _, committed := range []bool{false, true} {
			m, live := testDesktop(t, gnomeDefaults())
			_, err := m.run(t.Context(), "one", &endpoint{Port: 18181}, false)
			testutil.NoError(t, err)
			access := m.access
			ctx, cancel := context.WithCancel(t.Context())
			m.access = func(ctx context.Context, c *change) (snapshot, error) {
				if c != nil {
					if committed {
						*live = c.After
					}
					cancel() // The process stops before it can read back.
					return nil, nil
				}
				return access(ctx, c)
			}
			_, err = m.run(ctx, "one", &next, false)
			cancel()
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			m.access = access
			got, err := m.run(t.Context(), "one", &endpoint{Port: -1}, true)
			testutil.NoError(t, err)
			if next.Port == 0 {
				if got.Managed || got.Mode != "none" {
					t.Fatal("interrupted shutdown reversed on restart")
				}
				continue
			}
			want := endpoint{Port: 18181}
			if committed {
				want = next
			}
			if !got.Managed || !maps.Equal(*live, gnomeDefaults().target(want)) {
				t.Fatal("wrong update recovered")
			}
			// Only one side of the interrupted update may survive readback.
			if committed {
				*live = gnomeDefaults().target(endpoint{Port: 18181})
			} else {
				*live = gnomeDefaults().target(next)
			}
			got, err = m.run(t.Context(), "one", &endpoint{}, true)
			if err != nil || got.Mode != "manual" || got.Managed {
				t.Fatal("stale candidate affected a new external setting")
			}
		}
	}
}

func TestFailedDesktopWritesAndNotifications(t *testing.T) {
	ctx := t.Context()
	for _, failure := range []string{"locked", "racing editor", "last comparison", "changed after write", "previous after write", "notification"} {
		t.Run(failure, func(t *testing.T) {
			m, live := testDesktop(t, gnomeDefaults())
			_, err := m.run(ctx, "one", &endpoint{Port: 18181}, false)
			testutil.NoError(t, err)
			access := m.access
			next := endpoint{Port: 18182}
			notifyErr := errors.New("notification failed")
			count := 0
			m.notify = func(context.Context) error { count++; return notifyErr }
			m.access = func(ctx context.Context, c *change) (snapshot, error) {
				if c == nil {
					return access(ctx, c)
				}
				switch failure {
				case "locked":
					return nil, errLocked
				case "racing editor":
					*live = gnomeDefaults().target(next)
				case "last comparison":
					return nil, errChanged // KConfig detects a later file replacement.
				case "previous after write":
					return nil, nil // The old values reappear before readback.
				case "changed after write":
					*live = gnomeDefaults()
					return nil, nil
				}
				return access(ctx, c)
			}
			_, err = m.run(ctx, "one", &next, true)
			want := map[string]error{
				"locked": errLocked, "racing editor": errChanged, "last comparison": errChanged,
				"changed after write": errUnconfirmed, "previous after write": errUnconfirmed,
				"notification": notifyErr,
			}[failure]
			if !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
			m.access = access
			got, err := m.run(ctx, "one", nil, true)
			testutil.NoError(t, err)
			if failure == "notification" {
				if !got.Managed || got.Port != next.Port || count != 1 {
					t.Fatal("committed settings rolled back or notification repeated")
				}
			} else if count != 0 || got.Managed != (failure == "locked") {
				t.Fatal("rejected write kept incorrect permissions")
			}
			*live = gnomeDefaults().target(endpoint{Port: 18181})
			got, err = m.run(ctx, "one", nil, true)
			if err != nil || got.Managed != (failure == "locked") {
				t.Fatal("old authority reappeared")
			}
		})
	}
}

func TestUnrecognizedExternalEditStopsAutomaticChanges(t *testing.T) {
	m, live := testDesktop(t, gnomeDefaults())
	_, err := m.run(t.Context(), "one", &endpoint{Port: 18181}, false)
	testutil.NoError(t, err)
	written, read := *live, m.access
	m.access = func(context.Context, *change) (snapshot, error) { return nil, errDatabase }
	if _, err := m.run(t.Context(), "two", nil, true); !errors.Is(err, errDatabase) {
		t.Fatal("failed to report unsupported database")
	}
	m.access = read
	got, err := m.run(t.Context(), "one", &endpoint{}, true)
	if err != nil || got.Managed || !maps.Equal(*live, written) {
		t.Fatal("automatic changes resumed after an unsupported edit")
	}
}

func TestPrivateDirectoryACLDoesNotStrandAProxy(t *testing.T) {
	base := gnomeDefaults()
	base["mode"] = field{"auto", true}
	m, live := testDesktop(t, base)
	setTestACL(t, m.dir, "d:u:65532:r--")
	if _, err := m.run(t.Context(), "one", &endpoint{Port: 18181}, false); !errors.Is(err, errACL) || !maps.Equal(*live, base) {
		t.Fatal("published a proxy with an unreadable recovery file")
	}
	if _, err := m.run(t.Context(), "one", &endpoint{}, false); err != nil || !maps.Equal(*live, base.disabled()) {
		t.Fatal("turning off an external proxy should not need a recovery file")
	}
}

func TestBrokenReceiptCannotRestoreSettings(t *testing.T) {
	for _, damage := range []string{"missing flag", "duplicate key", "bad permissions", "link"} {
		m, live := testDesktop(t, gnomeDefaults())
		_, err := m.run(t.Context(), "one", &endpoint{Port: 18181}, false)
		testutil.NoError(t, err)
		raw, err := os.ReadFile(m.path())
		testutil.NoError(t, err)
		switch damage {
		case "missing flag":
			raw = bytes.Replace(raw, []byte(",\"user\":true"), nil, 1)
			testutil.NoError(t, os.WriteFile(m.path(), raw, 0600))
		case "duplicate key":
			testutil.NoError(t, os.WriteFile(m.path(), append([]byte("{\"Off\":null,"), raw[1:]...), 0600))
		case "bad permissions":
			testutil.NoError(t, os.Chmod(m.path(), 0644))
		case "link":
			testutil.NoError(t, os.Link(m.path(), m.path()+".link"))
		}
		before := *live
		if s, _ := m.run(t.Context(), "one", &endpoint{Port: 18182}, true); s.Managed || !maps.Equal(*live, before) {
			t.Fatal("automatic update used a broken receipt")
		}
		if _, err := m.run(t.Context(), "one", &endpoint{}, false); err != nil || !maps.Equal(*live, before.disabled()) {
			t.Fatalf("%s: off blocked or restored untrusted settings: %v", damage, err)
		}
	}
}

func TestConcurrentExplicitChangesUseOneBaseline(t *testing.T) {
	m, live := testDesktop(t, gnomeDefaults())
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, err := m.run(t.Context(), fmt.Sprint(i), &endpoint{Port: 20000 + i}, false); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got, err := m.run(t.Context(), "any", &endpoint{}, false)
	if err != nil || got.Mode != "none" || !maps.Equal(*live, gnomeDefaults().disabled()) {
		t.Fatal("concurrent changes lost the original fields")
	}
}

func TestUnsafeValuesAreNeverStoredOrDisplayed(t *testing.T) {
	for _, key := range []string{"http/host", "ignore-hosts"} {
		s := gnomeDefaults()
		s["mode"] = field{"manual", true}
		s[key] = field{"login:private@example.org", true}
		m, _ := testDesktop(t, s)
		status, err := m.run(t.Context(), "owner", &endpoint{Port: 12345}, false)
		if !errors.Is(err, errBackup) || strings.Contains(fmt.Sprint(status, err), "private") {
			t.Fatal("unsafe value saved or displayed")
		}
		if _, err := os.Stat(m.path()); !os.IsNotExist(err) {
			t.Fatal("secret entered a receipt")
		}
	}
	m, _ := testDesktop(t, gnomeDefaults())
	for _, ep := range []endpoint{{Port: -1}, {Port: 65536}, {1, "one,,test"}, {1, "secret@host"}} {
		if _, err := m.run(t.Context(), "owner", &ep, false); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
}

func TestDesktopBypassPreservesExistingDuplicatesAndBoundsAdditions(t *testing.T) {
	ep := endpoint{Bypass: "two,three,localhost"}
	if got := ep.mergeHosts("one,one,two", ","); got != "one,one,two,localhost,127.0.0.1,::1,three" {
		t.Fatalf("KConfig bypass = %q", got)
	}
	const original = "one,two\x00\x00one,two\x00"
	if got := ep.mergeHosts(original, "\x00"); got != original+"localhost\x00127.0.0.1\x00::1\x00two\x00three\x00" || ep.mergeHosts(got, "\x00") != got {
		t.Fatalf("GSettings bypass = %q", got)
	}
	var list []string
	for i := range 2048 {
		list = append(list, fmt.Sprintf("h%06d", i))
	}
	custom := strings.Join(list, ",")
	if !(endpoint{18001, custom}).valid() || (endpoint{18001, custom + ",extra"}).valid() {
		t.Fatal("system bypass budget must count only custom entries")
	}
}
