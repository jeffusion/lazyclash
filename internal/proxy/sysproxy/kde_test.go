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
	home, defaults := t.TempDir(), t.TempDir()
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
	if _, err := paths.access(t.Context(), &change{old, target}); !errors.Is(err, errChanged) {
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
			local := filepath.Join(t.TempDir(), "kioslaverc")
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
	dir := t.TempDir()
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
			home := t.TempDir()
			file := filepath.Join(home, "kioslaverc")
			paths := kconfigPaths{file}
			if tc.exists {
				testutil.NoError(t, os.WriteFile(file, []byte(tc.initial), 0600))
			}
			m := manager{dir: t.TempDir(), desktopSettings: desktopSettings{database: "kioslaverc", canTakeOver: plasmaCanTakeOver,
				target: plasmaTarget, access: func(ctx context.Context, c *change) (snapshot, error) {
					return paths.access(ctx, c)
				}}}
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
