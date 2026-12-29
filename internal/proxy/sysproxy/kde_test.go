package sysproxy

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

func plasmaDefaults() snapshot {
	base := snapshot{plasmaLayout: {"absent", false}}
	for _, key := range plasmaKeys {
		base[key] = field{"", false}
	}
	base["ProxyType"], base["ReversedException"] = field{"0", false}, field{"false", false}
	return base
}

func TestPlasmaProtectsExistingSettings(t *testing.T) {
	base := plasmaDefaults()
	base["httpProxy"] = field{"http://dormant.invalid 3128", true}
	base["NoProxyFor"] = field{"office.invalid", true}
	if !plasmaCanTakeOver(base) {
		t.Fatal("inactive proxy with a safe dormant endpoint rejected")
	}
	for key, value := range map[string]string{"ProxyType": "2", "httpProxy": "http://token@proxy.invalid",
		"socksProxy": "socks://proxy.invalid/secret", "NoProxyFor": "https://private.invalid/token"} {
		unsafe := maps.Clone(base)
		unsafe[key] = field{value, true}
		if plasmaCanTakeOver(unsafe) {
			t.Fatalf("unowned value accepted for %s", key)
		}
	}
	ep := endpoint{Port: 3000, Bypass: []string{"localhost", "127.0.0.1", "::1"}}
	want := "office.invalid,localhost,127.0.0.1,::1"
	if got := plasmaTarget(base, ep)["NoProxyFor"].Value; got != want {
		t.Fatalf("missing original exclusions: %s", got)
	}
	base["ReversedException"] = field{"true", true}
	if got := plasmaTarget(base, ep)["NoProxyFor"].Value; got != "localhost,127.0.0.1,::1" {
		t.Fatalf("inverted former allowlist: %s", got)
	}
}

func TestPlasmaConfigDirs(t *testing.T) {
	config := t.TempDir()
	defaults := filepath.Join(config, "kdedefaults")
	for _, value := range []string{"", "/etc/xdg", "/etc/xdg/", "/etc/xdg/xdg-plasma:/etc/xdg", defaults + ":/etc/xdg"} {
		paths, err := plasmaPaths(config, value)
		if err != nil || paths[len(paths)-1] != filepath.Join(config, "kioslaverc") {
			t.Fatalf("invalid path %q %v", value, err)
		}
	}
	for _, value := range []string{config, "relative:/etc/xdg", config + "/../.config:/etc/xdg"} {
		if _, err := plasmaPaths(config, value); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
	testutil.NoError(t, os.Mkdir(defaults, 0700))
	testutil.NoError(t, os.WriteFile(filepath.Join(defaults, "kioslaverc"), []byte("[Proxy Settings]\nProxyType=1\n"), 0600))
	if _, err := plasmaPaths(config, "/etc/xdg"); err == nil {
		t.Fatal("ignored defaults")
	}
}

func TestPlasmaKConfigTransaction(t *testing.T) {
	home, defaults := privateDir(t), t.TempDir()
	local := filepath.Join(home, "kioslaverc")
	system := filepath.Join(defaults, "kioslaverc")
	paths := kconfigPaths{system, local}
	initial := []byte("# user note\n[Other]\nSecret=keep-this-unrelated-value\n\n[Proxy Settings]\nNoProxyFor=office.invalid\n")
	global := []byte("[Proxy Settings]\nhttpProxy=http://old.invalid 3128\n")
	write := func(path string, value []byte) {
		t.Helper()
		testutil.NoError(t, os.WriteFile(path, value, 0600))
	}
	write(local, initial)
	write(system, global)
	inspect := func() snapshot {
		t.Helper()
		observed, err := paths.access(t.Context(), nil)
		testutil.NoError(t, err)
		return observed
	}
	old := inspect()
	if old["httpProxy"] != (field{"http://old.invalid 3128", false}) || old["NoProxyFor"] != (field{"office.invalid", true}) {
		t.Fatal("did not distinguish inherited KConfig fields from user overrides")
	}
	target := plasmaTarget(old, endpoint{18001, []string{"localhost"}})
	unlock, err := lockKConfig(local + ".lock")
	testutil.NoError(t, err)
	if _, err := paths.access(t.Context(), &change{old, target}); err != errLocked {
		t.Fatalf("overwrote a locked KConfig transaction: %v", err)
	}
	unlock()
	if !reflect.DeepEqual(old, inspect()) {
		t.Fatal("native lock contention changed the desktop")
	}
	if _, err := paths.access(t.Context(), &change{old, target}); err != nil {
		t.Fatal(err)
	}
	if got := inspect(); !reflect.DeepEqual(target, got) {
		t.Fatal("KConfig readback differed from the staged transaction")
	}
	appliedFile, err := os.Stat(local)
	testutil.NoError(t, err)
	if got, err := paths.access(t.Context(), &change{old, target}); !errors.Is(err, errChanged) || !reflect.DeepEqual(got, target) {
		t.Fatalf("accepted obsolete snapshot: %v", err)
	}
	if _, err := paths.access(t.Context(), &change{target, old}); err != nil {
		t.Fatal(err)
	}
	restoredFile, err := os.Stat(local)
	if err != nil || restoredFile.ModTime().Unix() == appliedFile.ModTime().Unix() {
		t.Fatal("a long-running libproxy 0.4 factory could retain its cached port")
	}
	restored, err := os.ReadFile(local)
	if err != nil || !bytes.Equal(initial, restored) || !reflect.DeepEqual(old, inspect()) {
		t.Fatal("did not restore inherited values and unrelated content")
	}
	for _, group := range []string{"Proxy Settings", `Proxy\sSettings`, `Proxy\x20Settings`} {
		write(system, []byte("["+group+"]\nProxyType[$i]=0\n"))
		if _, err := paths.access(t.Context(), nil); !errors.Is(err, errUnavailable) {
			t.Fatalf("advertised immutable group %q: %v", group, err)
		}
	}
	write(system, global)
	write(local, []byte("[Proxy\\x20Settings]\nProxyType=1\n"))
	if _, err := paths.access(t.Context(), nil); !errors.Is(err, errUnavailable) {
		t.Fatalf("accepted a user proxy in an escaped group: %v", err)
	}
	write(local, initial)
	testutil.NoError(t, os.Link(local, filepath.Join(home, "linked-kioslaverc")))
	if _, err := paths.access(t.Context(), nil); !errors.Is(err, errUnavailable) {
		t.Fatalf("accepted a linked configuration file: %v", err)
	}
}

func TestPlasmaConcurrentEditor(t *testing.T) {
	for _, which := range []string{"inherited", "replace", "identical replacement", "unlink"} {
		t.Run(which, func(t *testing.T) {
			local := filepath.Join(privateDir(t), "kioslaverc")
			system := filepath.Join(t.TempDir(), "kioslaverc")
			paths := kconfigPaths{system, local}
			if which != "unlink" {
				testutil.NoError(t, os.WriteFile(local, []byte("[Proxy Settings]\nProxyType=0\n"), 0600))
			}
			original, err := paths.read()
			testutil.NoError(t, err)
			target := plasmaTarget(original.settings, endpoint{18133, []string{"localhost"}})
			if which == "unlink" {
				testutil.NoError(t, original.publish(t.Context(), target))
				target = original.settings
			}
			before, err := paths.read()
			testutil.NoError(t, err)
			path := local
			edit := "[Other]\nNote=preserve\n"
			switch which {
			case "inherited":
				path = system
				edit = "[Proxy Settings]\nProxyType[$i]=0\n"
			case "identical replacement":
				edit = ""
			}
			data, err := os.ReadFile(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			data = append(data, edit...)
			testutil.NoError(t, os.WriteFile(path+".external", data, 0600))
			testutil.NoError(t, os.Rename(path+".external", path))
			if err := before.publish(t.Context(), target); !errors.Is(err, errChanged) {
				t.Fatalf("did not detect concurrent edit: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, data) {
				t.Fatal("external file was replaced or removed")
			}
		})
	}
}

func TestPlasmaRejectsAmbiguousOrUnsafeFiles(t *testing.T) {
	for _, data := range []string{
		"[$i]\n[Proxy Settings]\n",
		"[Proxy Settings][$i]\n",
		"[Proxy Settings]\nProxyType[$i]=0\n",
	} {
		if _, err := parseKConfig([]byte(data)); err != errKiosk {
			t.Errorf("missing policy diagnostic for %q: %v", data, err)
		}
	}
	for _, data := range []string{
		"[Proxy Settings]\nProxyType=0\nProxyType=1\n",
		"[Proxy Settings]\n[Proxy Settings]\n",
		"[Other]\nhttpProxy=elsewhere\n",
		"[Proxy Settings]\nhttpProxy[$e]=$PROXY\n",
		"[Proxy Settings]\nProxyType[de]=1\n",
		"[Proxy Settings]\nProxyType[$d]\n",
		"[Proxy Settings]\nNoProxyFor=first\\nsecond\n",
		"[Proxy Settings]\nProxyType=0\x00\n",
	} {
		if _, err := parseKConfig([]byte(data)); err != errKFormat {
			t.Errorf("accepted ambiguous KConfig %q: %v", data, err)
		}
	}
	dir := privateDir(t)
	path := filepath.Join(dir, "kioslaverc")
	other := filepath.Join(dir, "elsewhere")
	testutil.NoError(t, os.WriteFile(other, []byte("external"), 0600))
	testutil.NoError(t, os.Symlink(other, path))
	paths := kconfigPaths{path}
	if _, err := paths.read(); err != errKConfig {
		t.Fatalf("followed a symlink: %v", err)
	}
	testutil.NoError(t, os.Remove(path))
	testutil.NoError(t, os.WriteFile(path, bytes.Repeat([]byte("#"), maxKConfigSize+1), 0600))
	if _, err := paths.read(); err != errKConfig {
		t.Fatalf("accepted oversized file: %v", err)
	}
}

func TestPlasmaLockRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kioslaverc.lock")
	testutil.NoError(t, os.WriteFile(path, []byte("not our lock\n"), 0600))
	if _, err := lockKConfig(path); err != errLocked {
		t.Fatalf("reclaimed another writer's lock: %v", err)
	}
	testutil.NoError(t, os.Remove(path))
	unlock, err := lockKConfig(path)
	testutil.NoError(t, err)
	meta, err := os.ReadFile(path)
	testutil.NoError(t, err)
	unlock()
	// Recreate the metadata of a crashed process without its flock.
	testutil.NoError(t, os.WriteFile(path, meta, 0600))
	unlock, err = lockKConfig(path)
	testutil.NoError(t, err)
	testutil.NoError(t, os.Remove(path))
	testutil.NoError(t, os.WriteFile(path, []byte("replacement\n"), 0600))
	unlock()
	if data, err := os.ReadFile(path); err != nil || string(data) != "replacement\n" {
		t.Fatal("unlock removed a replacement file")
	}
}

func TestQtLockInteroperability(t *testing.T) {
	qt := os.Getenv("LAZYCLASH_TEST_DESKTOP_CLIENT")
	if !filepath.IsAbs(qt) || filepath.Base(qt) != "qt_client" {
		t.Skip("requires the optional qt_client test fixture")
	}
	path := filepath.Join(t.TempDir(), "kioslaverc.lock")
	unlock, err := lockKConfig(path)
	testutil.NoError(t, err)
	err = exec.CommandContext(t.Context(), qt, "--lock", path).Run()
	unlock()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("Qt did not respect the Go lock: %v", err)
	}
	cmd := exec.CommandContext(t.Context(), qt, "--lock", path)
	in, err := cmd.StdinPipe()
	testutil.NoError(t, err)
	out, err := cmd.StdoutPipe()
	testutil.NoError(t, err)
	testutil.NoError(t, cmd.Start())
	defer func() { in.Close(); testutil.NoError(t, cmd.Wait()) }()
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("Qt could not lock: %q %v", line, err)
	}
	if _, err := lockKConfig(path); err != errLocked {
		t.Fatalf("Go did not respect the Qt lock: %v", err)
	}
}

func plasmaManager(t *testing.T, paths kconfigPaths) manager {
	t.Helper()
	m := manager{dir: privateDir(t), desktopSettings: plasmaSettings(session{})}
	m.access = paths.access
	m.refresh = func(context.Context) error { return nil }
	return m
}

func TestPlasmaInitializationIsAnIndependentChoice(t *testing.T) {
	const group = "[Proxy Settings]\n"
	const off = "ProxyType=0\n"
	const other = "# comment\n[Other]\nValue=keep\n"
	const hosts = "# preserve\nNoProxyFor=office.invalid\n"
	for _, tc := range []struct {
		name, before, want string
	}{
		{"missing file", "", group + off},
		{"non-proxy file", other, other + group + off},
		{"inherited", other + group + hosts, other + group + off + hosts},
		{"existing off", group + hosts + off, group + hosts + off},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(privateDir(t), "kioslaverc")
			mode := os.FileMode(0600)
			if tc.before != "" {
				mode = 0640
				testutil.NoError(t, os.WriteFile(file, []byte(tc.before), 0600))
				testutil.NoError(t, os.Chmod(file, mode))
			}
			m := plasmaManager(t, kconfigPaths{file})
			notified := 0
			m.refresh = func(context.Context) error { notified++; return nil }
			ctx := t.Context()
			check := func(inherits bool) {
				t.Helper()
				status, err := m.inspect(ctx, "owner")
				if err != nil || !status.Available || status.Conflict || status.Owned || status.PlasmaInherits != inherits {
					t.Fatalf("unexpected baseline: %+v %v", status, err)
				}
				if _, err := os.Lstat(m.path()); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("an inactive desktop retained an ownership record")
				}
			}
			check(tc.before != tc.want)
			testutil.NoError(t, m.initializePlasma(ctx))
			for i := 0; i <= 2; i++ {
				check(false)
				got, err := os.ReadFile(file)
				testutil.NoError(t, err)
				info, err := os.Lstat(file)
				testutil.NoError(t, err)
				if string(got) != tc.want || info.Mode().Perm() != mode {
					t.Fatalf("cycle %d: %q, permissions %v", i, got, info.Mode())
				}
				if i == 2 {
					break
				}
				if i == 0 {
					testutil.NoError(t, m.initializePlasma(ctx))
					info2, err := os.Lstat(file)
					testutil.NoError(t, err)
					if !os.SameFile(info, info2) || notified > 1 || (notified == 1) != (tc.before != tc.want) {
						t.Fatal("initialization rewrote or re-announced an existing off mode")
					}
				}
				testutil.NoError(t, m.update(ctx, "owner", 18001, []string{"localhost"}, false))
				testutil.NoError(t, m.update(ctx, "owner", 18002, []string{"localhost"}, true))
				testutil.NoError(t, m.update(ctx, "owner", 0, nil, false))
			}
		})
	}
}

func TestPlasmaInitializationRespectsSettingsAndOwnership(t *testing.T) {
	ctx := t.Context()
	nonKDE, _ := newFake(t)
	if err := nonKDE.initializePlasma(ctx); err != errDesktop {
		t.Fatal("initialization was not restricted to Plasma")
	}
	const group = "[Proxy Settings]\n"
	const original = group + "  NoProxyFor = office.invalid \r\n# untouched"
	for _, tc := range []struct {
		name, global, local string
	}{
		{"manual", "", group + "ProxyType=1\n"},
		{"PAC", group + "ProxyType=2\n", original},
		{"WPAD", group + "ProxyType=3\n", original},
		{"system", "", group + "ProxyType=4\n"},
		{"locked", group + "ProxyType[$i]=0\n", original},
		{"policy", "[Proxy Settings][$i]\n", original},
		{"unreadable", "", group + "ProxyType=0\nProxyType=0\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(privateDir(t), "kioslaverc")
			defaults := filepath.Join(privateDir(t), "kioslaverc")
			m := plasmaManager(t, kconfigPaths{defaults, file})
			testutil.NoError(t, os.WriteFile(defaults, []byte(tc.global), 0600))
			testutil.NoError(t, os.WriteFile(file, []byte(tc.local), 0600))
			state, err := m.inspect(ctx, "owner")
			if err != nil || state.PlasmaInherits || m.initializePlasma(ctx) == nil {
				t.Fatalf("accepted a protected configuration: %+v %v", state, err)
			}
			got, err := os.ReadFile(file)
			if err != nil || string(got) != tc.local {
				t.Fatal("initialized a protected desktop")
			}
		})
	}
	file := filepath.Join(privateDir(t), "kioslaverc")
	testutil.NoError(t, os.WriteFile(file, []byte(original), 0600))
	m := plasmaManager(t, kconfigPaths{file})
	testutil.NoError(t, m.update(ctx, "other", 18001, nil, false))
	testutil.NoError(t, os.WriteFile(file, []byte(original), 0600))
	if err := m.initializePlasma(ctx); !errors.Is(err, errChanged) {
		t.Fatal("another owner's receipt did not prevent initialization")
	}
	testutil.NoError(t, m.update(ctx, "other", 0, nil, false))
	unlock, err := lockKConfig(file + ".lock")
	testutil.NoError(t, err)
	if err := m.initializePlasma(ctx); err != errLocked {
		t.Fatal("initialization ignored the native lock")
	}
	unlock()
	testutil.NoError(t, os.Chmod(file, 0400))
	if err := m.initializePlasma(ctx); err != errKConfig {
		t.Fatal("read-only mode did not prevent initialization")
	}
	testutil.NoError(t, os.Chmod(file, 0600))
	failure := errors.New("notification failed after commit")
	m.refresh = func(context.Context) error { return failure }
	if err := m.initializePlasma(ctx); err != failure {
		t.Fatal("lost notification failure")
	}
	// Retrying after publication must not restore the inherited value, stage a
	// takeover or notify twice. Even non-canonical spacing stays byte-exact.
	testutil.NoError(t, m.initializePlasma(ctx))
	got, err := os.ReadFile(file)
	if err != nil || string(got) != group+"ProxyType=0\n  NoProxyFor = office.invalid \r\n# untouched" {
		t.Fatalf("unrelated bytes changed: %q", got)
	}
	if _, err := os.Lstat(m.path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a failed notification authorized future writes")
	}
}

func TestPlasmaInitializationCannotOverwriteConcurrentEdit(t *testing.T) {
	const external = "[Proxy Settings]\nProxyType=2\n"
	for _, when := range []string{"before", "after", "cancel"} {
		t.Run(when, func(t *testing.T) {
			file := filepath.Join(privateDir(t), "kioslaverc")
			m := plasmaManager(t, kconfigPaths{file})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			access := m.access
			m.access = func(ctx context.Context, c *change) (snapshot, error) {
				if c != nil && when == "cancel" {
					cancel()
				}
				if c != nil && when == "before" {
					testutil.NoError(t, os.WriteFile(file, []byte(external), 0600))
				}
				s, err := access(ctx, c)
				if c != nil && when == "after" {
					testutil.NoError(t, err)
					testutil.NoError(t, os.WriteFile(file, []byte(external), 0600))
				}
				return s, err
			}
			m.refresh = func(context.Context) error { t.Fatal("notified despite unconfirmed edit"); return nil }
			err := m.initializePlasma(ctx)
			got, readErr := os.ReadFile(file)
			if when == "cancel" {
				if !errors.Is(err, context.Canceled) || !errors.Is(readErr, os.ErrNotExist) {
					t.Fatalf("canceled initialization published a file: %v %v", err, readErr)
				}
			} else if !errors.Is(err, errChanged) || string(got) != external {
				t.Fatalf("did not protect concurrent edit: %q %v", got, err)
			}
			if _, err := os.Lstat(m.path()); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("an incomplete initialization left a receipt")
			}
		})
	}
}

func TestPlasmaFileRestoration(t *testing.T) {
	for _, tc := range []struct {
		name, initial, appendText, want string
		exists, reformat, remove        bool
	}{
		{name: "originally absent", remove: true},
		{name: "external group", appendText: "[Other]\nKey=value\n", want: "[Other]\nKey=value\n"},
		{name: "external group member", appendText: "OtherKey=mine\n", want: "[Proxy Settings]\nOtherKey=mine\n"},
		{name: "externally reformatted", reformat: true},
		{name: "originally empty", exists: true},
		{name: "originally unrelated", exists: true, initial: "# hi\n[Other]\nkey=1\n", want: "# hi\n[Other]\nkey=1\n"},
		{name: "missing newline", exists: true, initial: "# keep", want: "# keep"},
		{name: "unterminated group", exists: true, initial: "[Proxy Settings]", want: "[Proxy Settings]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := privateDir(t)
			file := filepath.Join(home, "kioslaverc")
			paths := kconfigPaths{file}
			if tc.exists {
				testutil.NoError(t, os.WriteFile(file, []byte(tc.initial), 0600))
			}
			m := plasmaManager(t, paths)
			testutil.NoError(t, m.update(t.Context(), "fixture", 18327, []string{"localhost"}, false))
			raw, err := os.ReadFile(file)
			testutil.NoError(t, err)
			if tc.reformat || tc.appendText != "" {
				if tc.reformat {
					raw = bytes.Replace(raw, []byte("ProxyType=1"), []byte("ProxyType =1"), 1)
				}
				testutil.NoError(t, os.WriteFile(file, append(raw, tc.appendText...), 0600))
			}
			testutil.NoError(t, m.update(t.Context(), "fixture", 0, nil, false))
			raw, err = os.ReadFile(file)
			if tc.remove && errors.Is(err, os.ErrNotExist) {
				return
			}
			if tc.remove || err != nil || string(raw) != tc.want {
				t.Fatalf("restored file exists=%t content=%q, want exists=%t content=%q", err == nil, raw, !tc.remove, tc.want)
			}
		})
	}
}

func TestKConfigAgreesWithQtOnKeyBoundaries(t *testing.T) {
	// KConfig's QByteArrayView trims ASCII spacing only. These are two
	// distinct keys and neither spelling may hide the active proxy.
	data := []byte("[Proxy Settings]\n\u00a0ProxyType=0\n ProxyType =1\n")
	doc, err := parseKConfig(data)
	if err != nil || doc.values["ProxyType"] != "1" {
		t.Fatalf("wrong ProxyType: %v, %v", doc.values, err)
	}
	if _, err := parseKConfig([]byte("[][$i]\n[Proxy Settings]\nProxyType=0\n")); err != errKiosk {
		t.Fatal("empty group hid a file-wide KConfig lock")
	}
}

func TestPlasmaRejectsSharedWriteAccess(t *testing.T) {
	for _, where := range []string{"config", "file"} {
		dir := privateDir(t)
		path := filepath.Join(dir, "kioslaverc")
		testutil.NoError(t, os.WriteFile(path, []byte("[Proxy Settings]\nProxyType=0\n"), 0600))
		if where == "config" {
			testutil.NoError(t, os.Chmod(dir, 0770))
		} else {
			testutil.NoError(t, os.Chmod(dir, 0755))
			testutil.NoError(t, os.Chmod(path, 0666))
		}
		if _, err := (kconfigPaths{path}).read(); err != errKConfig {
			t.Errorf("accepted shared write access to %s: %v", where, err)
		}
	}
}

func TestPlasmaDoesNotFlattenACLs(t *testing.T) {
	dir := privateDir(t)
	file := filepath.Join(dir, "kioslaverc")
	testutil.NoError(t, os.WriteFile(file, []byte("[Proxy Settings]\nProxyType=0\n"), 0600))
	paths := kconfigPaths{file}
	checkConfigACLs(t, file, func() error {
		_, err := paths.read()
		return err
	})
}
