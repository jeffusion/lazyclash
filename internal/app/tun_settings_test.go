package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestTUNSettingsInheritOnlyUntouchedFieldsAcrossProfiles(t *testing.T) {
	ctx := t.Context()
	a, service := installedApp(t)
	s := attachTUN(t, a, service)
	a.tunIPv6Available = func(context.Context) bool { return true }
	global := []byte("tun: {enable: true, mtu: 1470, device: NativeA, stack: system, strict-route: true, dns-hijack: ['any:53']}\n")
	testutil.NoError(t, editProfileOverrides(t, a, "", global))
	editor, err := a.GetTUNSettings(ctx)
	testutil.NoError(t, err)
	if len(editor.Settings.Fields()) != 0 || editor.Field("mtu") != (TUNField{"1470", mihomo.EditSourceGlobalOverlay}) ||
		editor.Field("auto-route").Source != mihomo.EditSourceNative || !editor.AutoRoute() {
		t.Fatalf("inherited defaults promoted to user settings: %+v", editor)
	}
	testutil.NoError(t, a.SaveTUNSettings(ctx, editor.Generation, editor.Settings))
	m, base, err := a.loadCurrent()
	testutil.NoError(t, err)
	if base.target != editor.Generation || m.TUN {
		t.Fatal("opening and saving an unchanged form altered policy")
	}
	pinned := mihomo.TUNSettings{MTU: 1500, StrictRoute: new(false), DNSHijack: &[]string{}}
	testutil.NoError(t, a.SaveTUNSettings(ctx, editor.Generation, pinned))
	if err := a.SaveTUNSettings(ctx, editor.Generation, mihomo.TUNSettings{}); err == nil {
		t.Fatal("stale draft replaced newer settings")
	}
	testutil.NoError(t, a.SetTUN(ctx, true))
	applyFixtureProfile(t, a, "native")
	scoped := []byte("tun: {enable: false, mtu: 9000, stack: mixed, include-uid: [1001], iproute2-table-index: 2323}\n")
	testutil.NoError(t, editProfileOverrides(t, a, "native", scoped))
	after, err := a.GetTUNSettings(ctx)
	testutil.NoError(t, err)
	if !reflect.DeepEqual(after.Settings, pinned) || after.Field("stack") != (TUNField{"mixed", mihomo.EditSourceOverlay}) ||
		after.Field("mtu") != (TUNField{"1500", mihomo.EditSourceSettings}) || after.Inherited["mtu"].Text != "9000" {
		t.Fatalf("wrong precedence: %+v", after)
	}
	document, err := a.GetProfileDocument(ctx, testProfileID(t, a, "native"), ProfileOverrides)
	testutil.NoError(t, err)
	if !bytes.Equal(document.Bytes, scoped) {
		t.Fatal("conflicting overrides were rewritten")
	}
	preview, err := a.ReadRuntimeConfig(ctx)
	testutil.NoError(t, err)
	m, base, err = a.loadCurrent()
	testutil.NoError(t, err)
	if !bytes.Equal(preview, base.raw) || !m.TUN || s.active || len(s.actions) != 0 {
		t.Fatal("preview differed from deployment or changed service state")
	}
	cfg, err := mihomo.ReadTUNConfig(preview)
	testutil.NoError(t, err)
	if cfg.MTU != 1500 || cfg.StrictRoute || cfg.DNSHijack == nil || len(cfg.DNSHijack) != 0 || cfg.Table != 2323 || cfg.Device != "NativeA" {
		t.Fatalf("lost explicit false, empty sequence or advanced setting: %+v", cfg)
	}
	reset, err := after.Settings.With("mtu", nil)
	testutil.NoError(t, err)
	testutil.NoError(t, a.SaveTUNSettings(ctx, after.Generation, reset))
	after, err = a.GetTUNSettings(ctx)
	testutil.NoError(t, err)
	if after.Field("mtu") != after.Inherited["mtu"] || after.Settings.StrictRoute == nil {
		t.Fatal("single-field reset did not preserve other pins")
	}
	testutil.NoError(t, a.SaveTUNSettings(ctx, after.Generation, mihomo.TUNSettings{}))
	m, base, err = a.loadCurrent()
	testutil.NoError(t, err)
	cfg, err = mihomo.ReadTUNConfig(base.raw)
	testutil.NoError(t, err)
	if !m.TUN || cfg.MTU != 9000 || !cfg.StrictRoute || len(cfg.DNSHijack) != 1 || len(m.TUNSettings.Fields()) != 0 {
		t.Fatal("reset did not return control to the YAML layers")
	}
}

func TestTUNResolveFamilyNeverDeletesAnAuthoredList(t *testing.T) {
	for _, addresses := range []string{"[]", "['fd90:1234::1/126']"} {
		a, service := installedApp(t)
		attachTUN(t, a, service)
		a.tunIPv6Available = func(context.Context) bool { return true }
		testutil.NoError(t, editProfileOverrides(t, a, "", []byte("tun: {inet6-address: "+addresses+"}\n")))
		testutil.NoError(t, a.SetTUN(t.Context(), true))
		m, base, err := a.loadCurrent()
		testutil.NoError(t, err)
		a.tunDeviceFamily = func(string) (bool, bool) { return !m.tunIPv4Only, true }
		got, err := a.resolveTUNConfig(t.Context(), m, base.raw)
		testutil.NoError(t, err)
		if !bytes.Equal(got, base.raw) {
			t.Fatal("changed an explicit IPv6 setting")
		}
	}
}

func TestTUNPermissionRollbackProtectsSameBytesInAnotherFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mihomo")
	b := []byte("test")
	testutil.NoError(t, os.WriteFile(path, b, 0700))
	old, err := os.Stat(path)
	testutil.NoError(t, err)
	testutil.NoError(t, os.Rename(path, path+".before"))
	testutil.NoError(t, os.WriteFile(path, b, 0700))
	if err := removePlainCore(path, digest(b), removalIdentity(old)); err == nil {
		t.Fatal("removed unrelated replacement")
	}
	info, err := os.Stat(path)
	testutil.NoError(t, err)
	testutil.NoError(t, removePlainCore(path, digest(b), removalIdentity(info)))
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("did not remove exact staged file")
	}
}
