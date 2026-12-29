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
	"reflect"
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

func checkConfigACLs(t *testing.T, file string, read func() error) {
	t.Helper()
	tool, err := exec.LookPath("setfacl")
	if err != nil {
		t.Skip("optional POSIX ACL tools not installed")
	}
	dir := filepath.Dir(file)
	testutil.NoError(t, read())
	for _, tc := range []struct{ path, acl string }{
		{file, "u:65532:r--"}, {dir, "d:u:65532:r--"},
	} {
		if err := exec.CommandContext(t.Context(), tool, "-m", tc.acl, tc.path).Run(); err != nil {
			t.Skip("POSIX ACLs not available on this filesystem")
		}
		if err := read(); err != errACL {
			t.Fatal("accepted a configuration that would change access on replacement")
		}
		testutil.NoError(t, exec.CommandContext(t.Context(), tool, "-b", tc.path).Run())
	}
}

type fakeDesktop struct {
	live        snapshot
	beforeWrite func()
	afterWrite  func()
}

func newFake(t *testing.T) (manager, *fakeDesktop) {
	t.Helper()
	s := snapshot{"mode": {"none", false}, "ignore-hosts": {[]any{"corp.invalid"}, true},
		"use-same-proxy": {true, false}, "http.use-authentication": {true, true}}
	for _, scheme := range []string{"http", "https", "ftp", "socks"} {
		s[scheme+".host"], s[scheme+".port"] = field{"", false}, field{float64(0), false}
	}
	s["http.host"], s["http.port"] = field{"old.invalid", true}, field{float64(8123), true}
	f := &fakeDesktop{live: s}
	m := manager{dir: filepath.Join(t.TempDir(), "sysproxy"), desktop: "GNOME", desktopSettings: gsettingsBackend(session{family: "gnome"})}
	m.access = f.backend
	return m, f
}

func (f *fakeDesktop) backend(ctx context.Context, req *change) (snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if req == nil {
		return maps.Clone(f.live), nil
	}
	if f.beforeWrite != nil {
		f.beforeWrite()
	}
	if !reflect.DeepEqual(f.live, req.Before) {
		return maps.Clone(f.live), errChanged
	}
	f.live = maps.Clone(req.After)
	if f.afterWrite != nil {
		f.afterWrite()
	}
	return nil, nil
}

func TestBypassEditAtSamePortRecoversAndRespectsExternalChanges(t *testing.T) {
	for _, after := range []bool{false, true} {
		m, f := newFake(t)
		ctx := t.Context()
		before := maps.Clone(f.live)
		old, updated := []string{"localhost", "old.test"}, []string{"localhost", "new.test"}
		testutil.NoError(t, m.update(ctx, "owner", 7897, old, false))
		m.access = func(ctx context.Context, c *change) (snapshot, error) {
			if c != nil {
				if after {
					_, _ = f.backend(ctx, c)
				}
				return nil, context.Canceled
			}
			return f.backend(ctx, nil)
		}
		if err := m.update(ctx, "owner", 7897, updated, true); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		m.access = f.backend
		testutil.NoError(t, m.update(ctx, "owner", 7897, updated, true))
		s, err := m.inspect(ctx, "owner")
		if err != nil || !s.Applied || s.LiveBypass != "corp.invalid,localhost,new.test" || s.InheritedBypass != "corp.invalid" {
			t.Fatalf("same-port readback %+v %v", s, err)
		}
		if after {
			f.live["ignore-hosts"] = field{[]any{"external.test"}, true}
			before = maps.Clone(f.live)
			testutil.NoError(t, m.update(ctx, "owner", 7897, old, true))
		}
		if err := m.update(ctx, "owner", 0, nil, false); err != nil || !reflect.DeepEqual(f.live, before) {
			t.Fatalf("restoration or external edit lost: %v", err)
		}
	}
}

func TestReconcileCannotAcquireOrReplaceAnExternalProxy(t *testing.T) {
	ctx := t.Context()
	m, f := newFake(t)
	original := maps.Clone(f.live)
	update := func(owner string, port int, automatic bool) error {
		return m.update(ctx, owner, port, []string{"localhost"}, automatic)
	}
	if err := update("one", 17890, true); err != nil || !reflect.DeepEqual(original, f.live) {
		t.Fatalf("unowned reconcile: %v", err)
	}
	testutil.NoError(t, update("one", 17890, false))
	if got := f.live["ignore-hosts"]; !reflect.DeepEqual(got.Value, []any{"corp.invalid", "localhost"}) {
		t.Fatalf("lost user's previous exceptions")
	}
	if err := update("two", 17891, false); !errors.Is(err, errChanged) {
		t.Fatalf("foreign acquisition: %v", err)
	}
	testutil.NoError(t, update("two", 0, true))
	testutil.NoError(t, update("one", -1, true))
	s, err := m.inspect(ctx, "one")
	if err != nil || !s.Applied || s.Port != 17890 {
		t.Fatalf("changed another owner's proxy: %+v, %v", s, err)
	}
	f.live["https.port"] = field{float64(3128), true}
	edit := maps.Clone(f.live)
	testutil.NoError(t, update("one", 17891, true))
	s, err = m.inspect(ctx, "one")
	if err != nil || !s.Owned || !s.Conflict || s.Applied {
		t.Fatalf("stale desktop reported applied: %+v %v", s, err)
	}
	if err := update("one", 0, false); err != nil || !reflect.DeepEqual(edit, f.live) {
		t.Fatalf("release overwrote external configuration: %v", err)
	}
	if err := update("two", 17891, false); !errors.Is(err, errChanged) {
		t.Fatalf("took over externally enabled proxy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "gnome.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale owner remains: %v", err)
	}
}

func TestClearingUnappliedDesktopRecordKeepsOriginalSettings(t *testing.T) {
	ctx := t.Context()
	m, f := newFake(t)
	original := maps.Clone(f.live)
	testutil.NoError(t, m.update(ctx, "one", 17890, nil, false))
	f.live = original // The desktop has already returned to its original settings.
	f.beforeWrite = func() { t.Fatal("cleanup must not write desktop settings") }
	testutil.NoError(t, m.update(ctx, "two", 0, nil, false))
	s, err := m.inspect(ctx, "one")
	if err != nil || !s.Owned || s.Applied || s.Conflict {
		t.Fatalf("another instance cleared the record: %+v, %v", s, err)
	}
	testutil.NoError(t, m.update(ctx, "one", 0, nil, false))
	if s, err := m.inspect(ctx, "one"); err != nil || s.Owned || s.Conflict {
		t.Fatalf("record remains after cleanup: %+v, %v", s, err)
	}
}

func TestExplicitReacquisitionUsesCurrentDefaults(t *testing.T) {
	m, f := newFake(t)
	f.live["ignore-hosts"] = field{[]any{"old-default.test"}, false}
	original := maps.Clone(f.live)
	testutil.NoError(t, m.update(t.Context(), "one", 18001, nil, false))
	f.live = original
	f.live["ignore-hosts"] = field{[]any{"new-default.test"}, false}
	testutil.NoError(t, m.update(t.Context(), "one", 18002, nil, false))
	if !reflect.DeepEqual(f.live["ignore-hosts"], field{[]any{"new-default.test"}, true}) {
		t.Fatal("reacquisition used a stale inherited value")
	}
	testutil.NoError(t, m.update(t.Context(), "one", 0, nil, false))
	if !reflect.DeepEqual(f.live, original) {
		t.Fatal("disable did not restore current defaults")
	}
}

func TestConcurrentOwnersCannotBothAcquire(t *testing.T) {
	m, f := newFake(t)
	original := maps.Clone(f.live)
	results := make(chan error, 2)
	for _, owner := range []string{"first", "second"} {
		go func() { results <- m.update(t.Context(), owner, 18001, nil, false) }()
	}
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, errChanged) || b != nil {
		t.Fatalf("expected one acquisition and one conflict: %v %v", a, b)
	}
	for _, owner := range []string{"first", "second"} {
		testutil.NoError(t, m.update(t.Context(), owner, 0, nil, false))
	}
	if !reflect.DeepEqual(f.live, original) {
		t.Fatal("lost original settings under contention")
	}
}

func TestInvalidTargetsNeverReachDesktop(t *testing.T) {
	m, _ := newFake(t)
	m.access = func(context.Context, *change) (snapshot, error) {
		t.Fatal("invalid input reached the backend")
		return nil, nil
	}
	for _, ep := range []endpoint{
		{-1, nil}, {65536, nil}, {80, []string{""}}, {80, []string{"a,b"}},
		{80, []string{"x\nProxyType=0"}}, {80, []string{"user@private.test"}},
	} {
		if m.update(t.Context(), "owner", ep.Port, ep.Bypass, false) == nil {
			t.Fatal("invalid proxy target accepted")
		}
	}
}

func TestInterruptedPortChangeRecoversFromObservedTransaction(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(map[bool]string{true: "after_commit", false: "before_commit"}[committed], func(t *testing.T) {
			m, f := newFake(t)
			original := maps.Clone(f.live)
			testutil.NoError(t, m.update(t.Context(), "owner", 18001, nil, false))
			backend := m.access
			m.access = func(ctx context.Context, req *change) (snapshot, error) {
				if req != nil {
					if committed {
						_, _ = backend(ctx, req)
					}
					return nil, context.Canceled
				}
				return backend(ctx, req)
			}
			if err := m.update(t.Context(), "owner", 18002, nil, true); !errors.Is(err, context.Canceled) {
				t.Fatalf("write failure: %v", err)
			}
			m.access = backend
			s, err := m.inspect(t.Context(), "owner")
			want := map[bool]int{true: 18002, false: 18001}[committed]
			if err != nil || !s.Applied || s.Port != want {
				t.Fatalf("restart observed %+v %v, wanted port %d", s, err, want)
			}
			testutil.NoError(t, m.update(t.Context(), "owner", 18003, nil, true))
			if err := m.update(t.Context(), "owner", 0, nil, false); err != nil || !reflect.DeepEqual(original, f.live) {
				t.Fatalf("rollback after restart: %v", err)
			}
		})
	}
}

func TestExternalChangeBetweenReadAndWriteSurvivesFailedEnable(t *testing.T) {
	m, f := newFake(t)
	f.beforeWrite = func() { f.live["mode"] = field{"auto", true} }
	if err := m.update(t.Context(), "owner", 18001, nil, false); !errors.Is(err, errChanged) {
		t.Fatalf("expected compare failure: %v", err)
	}
	f.beforeWrite = nil
	if err := m.update(t.Context(), "owner", 0, nil, false); err != nil || f.live["mode"].Value != "auto" {
		t.Fatalf("external PAC mode lost: %v", err)
	}
}

func TestObservedPortChangeProtectsExternalReturnToPreviousPort(t *testing.T) {
	for _, when := range []string{"after_snapshot", "during_snapshot", "during_automatic_update"} {
		t.Run(when, func(t *testing.T) {
			ctx := t.Context()
			m, f := newFake(t)
			const oldPort, newPort = 18001, 18002
			testutil.NoError(t, m.update(ctx, "owner", oldPort, nil, false))
			old := maps.Clone(f.live)
			// The desktop applied the new port, but the process did not
			// reach its final journal update.
			m.access = func(ctx context.Context, c *change) (snapshot, error) {
				s, err := f.backend(ctx, c)
				if err == nil && c != nil {
					err = context.Canceled
				}
				return s, err
			}
			if err := m.update(ctx, "owner", newPort, nil, true); !errors.Is(err, context.Canceled) {
				t.Fatalf("expected an interrupted change: %v", err)
			}
			m.access = func(ctx context.Context, c *change) (snapshot, error) {
				s, err := f.backend(ctx, c)
				if when != "after_snapshot" && c == nil {
					f.live = maps.Clone(old)
				}
				return s, err
			}
			if when == "during_automatic_update" {
				testutil.NoError(t, m.update(ctx, "owner", newPort, nil, true))
			} else {
				s, err := m.inspect(ctx, "owner")
				if err != nil || !s.Applied || s.Port != newPort {
					t.Fatalf("could not confirm committed port: %+v, %v", s, err)
				}
			}
			m.access = f.backend
			if when == "after_snapshot" {
				f.live = maps.Clone(old)
			}
			testutil.NoError(t, m.update(ctx, "owner", newPort, nil, true))
			s, err := m.inspect(ctx, "owner")
			if err != nil || !s.Conflict || s.Applied || !reflect.DeepEqual(old, f.live) {
				t.Fatalf("automatic reconciliation reclaimed an external edit: %+v, %v", s, err)
			}
		})
	}
}

func TestProxyReadbackFailureDoesNotReportSuccess(t *testing.T) {
	m, f := newFake(t)
	f.afterWrite = func() { f.live["https.port"] = field{float64(3000), true} }
	if err := m.update(t.Context(), "owner", 18001, nil, false); err == nil {
		t.Fatal("write accepted without observing the requested group of settings")
	}
	// Undo the external edit before a separate inspection. The failed
	// readback already observed it and must have retired the target.
	f.live["https.port"] = field{float64(18001), true}
	if s, err := m.inspect(t.Context(), "owner"); err != nil || s.Applied || !s.Conflict {
		t.Fatalf("partial readback: %+v, %v", s, err)
	}
}

func TestCredentialBearingDormantProxyIsNotRecorded(t *testing.T) {
	m, f := newFake(t)
	f.live["http.host"] = field{"user:secret@proxy.invalid", true}
	if err := m.update(t.Context(), "owner", 18001, nil, false); !errors.Is(err, errChanged) {
		t.Fatalf("accepted unsafe dormant host: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.dir, "gnome.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected recovery record")
	}
}

func TestUntrustedRecordCannotRestoreDesktop(t *testing.T) {
	m, f := newFake(t)
	testutil.NoError(t, m.update(t.Context(), "owner", 18001, nil, false))
	path := filepath.Join(m.dir, "gnome.json")
	want := maps.Clone(f.live)
	reject := func() {
		t.Helper()
		if err := m.update(t.Context(), "owner", 0, nil, false); err == nil || !reflect.DeepEqual(f.live, want) {
			t.Fatalf("release with unsafe record: %v", err)
		}
	}
	testutil.NoError(t, os.Chmod(path, 0644))
	reject()
	testutil.NoError(t, os.Chmod(path, 0600))
	testutil.NoError(t, os.Link(path, path+".copy"))
	reject()
	testutil.NoError(t, os.Remove(path+".copy"))
	testutil.NoError(t, m.update(t.Context(), "owner", 0, nil, false))
}

func TestDamagedOwnershipRecordLeavesSettingsVisibleAndUntouched(t *testing.T) {
	m, f := newFake(t)
	testutil.NoError(t, m.update(t.Context(), "owner", 18001, nil, false))
	want := maps.Clone(f.live)
	testutil.NoError(t, os.WriteFile(filepath.Join(m.dir, "gnome.json"), []byte("{}"), 0600))
	status, err := m.inspect(t.Context(), "owner")
	if !status.Available || status.Applied || err == nil {
		t.Fatalf("corrupt recovery state reported as %+v, %v", status, err)
	}
	if err := m.update(t.Context(), "owner", 0, nil, false); err == nil || !reflect.DeepEqual(f.live, want) {
		t.Fatalf("release with damaged state: %v", err)
	}
}

func TestOwnedDesktopBecomingReadOnlyReportsPartialFailure(t *testing.T) {
	m, f := newFake(t)
	testutil.NoError(t, m.update(t.Context(), "owner", 18001, nil, false))
	m.access = func(context.Context, *change) (snapshot, error) { return nil, errUnavailable }
	if err := m.update(t.Context(), "owner", 0, nil, true); !errors.Is(err, errUnavailable) {
		t.Fatalf("unconfirmed restoration reported as %v", err)
	}
	if s, err := m.inspect(t.Context(), "owner"); s.Available || !errors.Is(err, errUnavailable) {
		t.Fatalf("read-only desktop still advertised: %+v, %v", s, err)
	}
	testutil.NoError(t, m.update(t.Context(), "another", 0, nil, true))
	m.access = f.backend
	if s, err := m.inspect(t.Context(), "owner"); err != nil || !s.Applied {
		t.Fatalf("ownership lost after failure: %+v, %v", s, err)
	}
}

func TestFailedClientNotificationRetriesAfterRestart(t *testing.T) {
	for _, release := range []bool{false, true} {
		t.Run(map[bool]string{false: "apply", true: "release"}[release], func(t *testing.T) {
			m, f := newFake(t)
			ctx := t.Context()
			original := maps.Clone(f.live)
			notifyErr := errors.New("bus unavailable")
			calls := 0
			m.refresh = func(context.Context) error { calls++; return nil }
			testutil.NoError(t, m.update(ctx, "owner", 18001, nil, false))
			m.refresh = func(context.Context) error { calls++; return notifyErr }
			port := 18002
			if release {
				port = 0
			}
			if err := m.update(ctx, "owner", port, nil, false); !errors.Is(err, notifyErr) {
				t.Fatalf("notification failure: %v", err)
			}
			status, err := m.inspect(ctx, "owner")
			if err != nil || !status.Owned || !status.RefreshPending {
				t.Fatalf("lost pending notification: %+v %v", status, err)
			}
			m.refresh = func(context.Context) error { calls++; return nil }
			testutil.NoError(t, m.update(ctx, "owner", 18002, nil, true))
			status, err = m.inspect(ctx, "owner")
			if err != nil || status.RefreshPending || calls != 3 || release != !status.Owned {
				t.Fatalf("after retry: %+v %v, calls %d", status, err, calls)
			}
			if release && !reflect.DeepEqual(original, f.live) || !release && status.Port != port {
				t.Fatal("retry selected the wrong settings")
			}
		})
	}
}

func TestDesktopJournalFollowsSettingsDatabase(t *testing.T) {
	m, f := newFake(t)
	ctx := t.Context()
	original := maps.Clone(f.live)
	testutil.NoError(t, m.update(ctx, "one", 18001, nil, false))
	other, _ := newFake(t)
	other.dir = m.dir
	other.database = "kioslaverc"
	if got, err := other.inspect(ctx, "one"); err != nil || got.Owned {
		t.Fatalf("unrelated desktop store inherited ownership: %+v %v", got, err)
	}
	shared := m
	shared.desktop = "Cinnamon"
	if got, err := shared.inspect(ctx, "one"); err != nil || !got.Applied || got.Desktop != "Cinnamon" {
		t.Fatalf("shared dconf lost ownership: %+v %v", got, err)
	}
	if err := shared.update(ctx, "two", 18002, nil, false); !errors.Is(err, errChanged) {
		t.Fatalf("second instance took over shared settings: %v", err)
	}
	if err := shared.update(ctx, "one", 0, nil, false); err != nil || !reflect.DeepEqual(f.live, original) {
		t.Fatalf("release from second desktop: %v", err)
	}
}

func TestObservedExternalEditEndsWriteAuthority(t *testing.T) {
	for _, observe := range []string{"inspect", "reconcile", "before_write", "readback"} {
		t.Run(observe, func(t *testing.T) {
			m, f := newFake(t)
			ctx := t.Context()
			testutil.NoError(t, m.update(ctx, "owner", 18001, nil, false))
			old := maps.Clone(f.live)
			edit := func() { f.live["mode"] = field{"auto", true} }
			switch observe {
			case "inspect":
				edit()
				s, err := m.inspect(ctx, "owner")
				if err != nil || !s.Conflict || !s.Owned {
					t.Fatalf("external PAC not reported: %+v %v", s, err)
				}
			case "reconcile":
				edit()
				testutil.NoError(t, m.update(ctx, "owner", 18002, nil, true))
			case "before_write", "readback":
				if observe == "before_write" {
					f.beforeWrite = edit
				} else {
					f.afterWrite = edit
				}
				if err := m.update(ctx, "owner", 18002, nil, true); err == nil {
					t.Fatal("write raced with an external edit")
				}
				f.beforeWrite, f.afterWrite = nil, nil
			}
			// A control panel can restore the very same values later. That
			// is still an external configuration, even across restarts.
			f.live = maps.Clone(old)
			testutil.NoError(t, m.update(ctx, "owner", 18002, nil, true))
			testutil.NoError(t, m.update(ctx, "owner", 0, nil, false))
			if !reflect.DeepEqual(f.live, old) {
				t.Fatal("an observed external edit did not end ownership")
			}
		})
	}
}

func TestNotificationFailureCannotReclaimPreviousEndpoint(t *testing.T) {
	for _, port := range []int{0, 18002} {
		m, f := newFake(t)
		ctx := t.Context()
		m.refresh = func(context.Context) error { return nil }
		testutil.NoError(t, m.update(ctx, "owner", 18001, nil, false))
		old := maps.Clone(f.live)
		notifyErr := errors.New("notification failed")
		m.refresh = func(context.Context) error { return notifyErr }
		if err := m.update(ctx, "owner", port, nil, false); !errors.Is(err, notifyErr) {
			t.Fatal(err)
		}
		f.live = maps.Clone(old)
		m.refresh = func(context.Context) error { return nil }
		testutil.NoError(t, m.update(ctx, "owner", 18003, nil, true))
		testutil.NoError(t, m.update(ctx, "owner", 0, nil, false))
		if !reflect.DeepEqual(f.live, old) {
			t.Errorf("reclaimed previous endpoint after confirmed change to %d", port)
		}
	}
}

func TestInterruptedReleaseCannotBecomeAnEnable(t *testing.T) {
	for _, committed := range []bool{false, true} {
		m, f := newFake(t)
		ctx := t.Context()
		original := maps.Clone(f.live)
		testutil.NoError(t, m.update(ctx, "owner", 18001, nil, false))
		m.access = func(ctx context.Context, req *change) (snapshot, error) {
			if req == nil {
				return f.backend(ctx, nil)
			}
			if committed {
				_, _ = f.backend(ctx, req)
			}
			return nil, context.Canceled
		}
		if err := m.update(ctx, "owner", 0, nil, false); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		m.access = f.backend
		if status, err := m.inspect(ctx, "owner"); err != nil || status.Restoring == committed {
			t.Fatalf("interrupted release not identified: %+v %v", status, err)
		}
		testutil.NoError(t, m.update(ctx, "owner", -1, nil, true))
		status, err := m.inspect(ctx, "owner")
		if err != nil || status.Owned || !reflect.DeepEqual(f.live, original) {
			t.Errorf("interrupted release (committed=%t): %+v, %v", committed, status, err)
		}
	}
}

func TestRejectedWriteDoesNotReserveAnEndpoint(t *testing.T) {
	for _, old := range []int{0, 18001} {
		m, f := newFake(t)
		ctx := t.Context()
		target := m.target(f.live, endpoint{Port: 18002})
		if old != 0 {
			testutil.NoError(t, m.update(ctx, "owner", old, nil, false))
		}
		f.beforeWrite = func() { f.live = maps.Clone(target) }
		if err := m.update(ctx, "owner", 18002, nil, false); !errors.Is(err, errChanged) {
			t.Fatal(err)
		}
		f.beforeWrite = nil
		s, err := m.inspect(ctx, "owner")
		if err != nil || !s.Conflict || s.Applied || s.Owned != (old != 0) {
			t.Errorf("rejected target became ours: %+v %v", s, err)
		}
		testutil.NoError(t, m.update(ctx, "owner", 0, nil, false))
		if !reflect.DeepEqual(f.live, target) {
			t.Errorf("release overwrote the external target after rejecting write from %d", old)
		}
	}
}

func TestIncompleteOverrideCannotResetAUserValue(t *testing.T) {
	m, f := newFake(t)
	testutil.NoError(t, m.update(t.Context(), "owner", 18001, nil, false))
	path := m.path()
	raw, err := os.ReadFile(path)
	testutil.NoError(t, err)
	// The rest of the record still decodes, but the true flag is lost.
	broken := bytes.Replace(raw, []byte(`"old.invalid","user":true`), []byte(`"old.invalid"`), 1)
	if bytes.Equal(raw, broken) {
		t.Fatal("missing fixture field")
	}
	testutil.NoError(t, os.WriteFile(path, broken, 0600))
	before := maps.Clone(f.live)
	if err := m.update(t.Context(), "owner", 0, nil, false); err == nil || !reflect.DeepEqual(before, f.live) {
		t.Fatal("a missing override flag reset a user setting")
	}
}

func TestDesktopBypassPreservesExistingDuplicatesAndBoundsAdditions(t *testing.T) {
	base := []string{"one", "one", "two"}
	got := mergeHosts(base, []string{"two", "three", "three"})
	if !reflect.DeepEqual(got, []string{"one", "one", "two", "three"}) || len(base) != 3 {
		t.Fatalf("bypass merge = %v", got)
	}
	list := []string{"localhost", "127.0.0.1", "::1"}
	for i := range 2048 {
		list = append(list, fmt.Sprintf("h%06d", i))
	}
	if !(endpoint{18001, list}).valid() || (endpoint{18001, append(list, "extra")}).valid() {
		t.Fatal("system bypass budget must count only custom entries")
	}
}
