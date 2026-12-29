package mihomo

import (
	"bytes"
	"reflect"
	"slices"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestTUNIPv4OnlyRequiresExplicitEmptyIPv6Addresses(t *testing.T) {
	for _, tc := range []struct {
		tun  string
		only bool
	}{
		{"enable: true", false},
		{"enable: true, inet6-address: null", false},
		{"enable: true, inet6-address: ['fdfe:dcba:9876::1/126']", false},
		{"enable: true, inet6-address: []", true},
		{"enable: false, inet6-address: []", false},
	} {
		for _, ipv6 := range []string{"true", "false"} {
			raw := []byte("ipv6: " + ipv6 + "\ntun: {" + tc.tun + "}")
			applied, err := ReadAppliedConfig(raw, "", DefaultGeneralSettings())
			testutil.NoError(t, err)
			if applied.TUNIPv4Only != tc.only {
				t.Errorf("ipv6=%s, tun={%s}: IPv4 only=%v", ipv6, tc.tun, applied.TUNIPv4Only)
			}
		}
	}
	if _, err := ReadAppliedConfig([]byte("tun: {enable: true, inet6-address: '[]'}"), "", DefaultGeneralSettings()); err == nil {
		t.Fatal("accepted a scalar instead of an IPv6 prefix list")
	}
}

func TestTUNIPv4OnlyKeepsIndependentIPv6Settings(t *testing.T) {
	for _, global := range []string{"on", "off"} {
		for _, dns := range []string{"on", "off"} {
			opts := buildOptions("dns: {enable: true, enhanced-mode: fake-ip}")
			opts.TUN, opts.TUNIPv4Only = true, true
			opts.General = DefaultGeneralSettings()
			opts.General.IPv6 = global
			opts.DNSOverride = DNSOverride{Enabled: true, IPv6: dns}
			raw, err := Build(opts)
			testutil.NoError(t, err)
			cfg, err := decodeConfig(raw)
			testutil.NoError(t, err)
			if cfg["ipv6"] != (global == "on") || cfg["dns"].(map[string]any)["ipv6"] != (dns == "on") {
				t.Errorf("IPv4-only TUN overrode global=%s, DNS=%s", global, dns)
			}
		}
	}
}

func TestTUNSettingsFollowNativeLayers(t *testing.T) {
	opts := buildOptions(`tun:
  enable: false
  stack: system
  mtu: 1400
  auto-route: true
  include-uid: [1001]
  future-option: {keep: 1}
`)
	opts.GlobalOverride = []byte("tun: {enable: true, stack: mixed, device: MyTun, mtu: 9000, future-option: {extra: 2}}\n")
	opts.Overrides = []byte("tun: {stack: gvisor, auto-redirect: false, dns-hijack: ['any:53']}\n")
	opts.TUNSettings = TUNSettings{MTU: 1500, AutoRedirect: new(false), DNSHijack: new([]string{})}
	raw, report, err := BuildWithReport(opts)
	testutil.NoError(t, err)
	plain, err := Build(opts)
	testutil.NoError(t, err)
	if !bytes.Equal(raw, plain) || !slices.Equal(report.Managed, []string{"tun.dns-hijack", "tun.enable", "tun.mtu"}) {
		t.Fatalf("preview or conflicts differ: %v", report.Managed)
	}
	cfg, err := decodeConfig(raw)
	testutil.NoError(t, err)
	want := map[string]any{"device": "MyTun", "enable": false, "stack": "gvisor", "mtu": 1500, "auto-route": true, "auto-redirect": false, "dns-hijack": []any{}, "include-uid": []any{1001}, "future-option": map[string]any{"keep": 1, "extra": 2}}
	if !reflect.DeepEqual(cfg["tun"], want) {
		t.Fatalf("merged TUN: %#v", cfg["tun"])
	}
	for field, source := range map[string]EditSource{"enable": EditSourceTUN, "stack": EditSourceOverlay, "device": EditSourceGlobalOverlay, "mtu": EditSourceSettings, "auto-route": EditSourceBase, "include-uid": EditSourceBase, "strict-route": EditSourceNative} {
		if got := report.Ownership["tun."+field].Effective; got != source {
			t.Errorf("%s source %q want %q", field, got, source)
		}
	}
	opts.TUNSettings, err = opts.TUNSettings.With("mtu", nil)
	testutil.NoError(t, err)
	if v := builtConfig(t, opts)["tun"].(map[string]any)["mtu"]; v != 9000 {
		t.Fatalf("restoring one field lost global value %v", v)
	}
	opts.TUN = true
	opts.TUNSettings = TUNSettings{}
	_, report, err = BuildWithReport(opts)
	testutil.NoError(t, err)
	if len(report.Managed) != 0 || report.TUNFields["enable"] != true {
		t.Fatalf("equal switch flagged as conflict: %v", report.Managed)
	}
}

func TestNativeTUNDoesNotSupplyDeviceRoutingStackOrDNSUpstreams(t *testing.T) {
	opts := buildOptions("mode: rule")
	opts.TUN = true
	cfg := builtConfig(t, opts)
	if !reflect.DeepEqual(cfg["tun"], map[string]any{"enable": true}) || !reflect.DeepEqual(cfg["dns"], map[string]any{"enable": true, "listen": ""}) {
		t.Fatalf("unexpected defaults: %#v %#v", cfg["tun"], cfg["dns"])
	}
	opts.TUNIPv4Only = true
	tun := builtConfig(t, opts)["tun"].(map[string]any)
	if list, ok := tun["inet6-address"].([]any); !ok || len(list) != 0 {
		t.Fatalf("unavailable IPv6 not suppressed: %#v", tun)
	}
	opts.TUNIPv4Only = false
	opts.Base = []byte("tun: {dns-hijack: [], dns-mode: disabled, inet6-address: []}")
	cfg = builtConfig(t, opts)
	if cfg["dns"].(map[string]any)["enable"] != false || cfg["tun"].(map[string]any)["inet6-address"] == nil {
		t.Fatal("explicit empty lists were lost")
	}
	opts.Base = []byte("tun: {inet6-address: ['2001:db8::1/126']}")
	cfg = builtConfig(t, opts)
	if cfg["tun"].(map[string]any)["inet6-address"].([]any)[0] != "2001:db8::1/126" {
		t.Fatal("explicit IPv6 address lost")
	}
	opts.TUNIPv4Only = true
	if _, err := Build(opts); err == nil {
		t.Fatal("unusable explicit IPv6 address accepted")
	}
}

func TestTUNSwitchOnlyRequiresNoCoupledChanges(t *testing.T) {
	for _, tc := range []struct {
		src  string
		only bool
	}{
		{"mode: rule", false},
		{"dns: {enable: true, nameserver: [192.0.2.1]}", true},
		{"tun: {dns-hijack: [], dns-mode: disabled}", true},
	} {
		opts := buildOptions(tc.src)
		off, err := Build(opts)
		testutil.NoError(t, err)
		opts.TUN = true
		on, err := Build(opts)
		testutil.NoError(t, err)
		if TUNSwitchOnly(off, on) != tc.only || TUNSwitchOnly(on, off) != tc.only || TUNSwitchOnly(on, on) {
			t.Errorf("patch decision for %s", tc.src)
		}
		opts.TUNIPv4Only = true
		v4, err := Build(opts)
		testutil.NoError(t, err)
		if TUNSwitchOnly(off, v4) {
			t.Fatal("changing address family needs full reload")
		}
	}
}

func TestTUNSettingInput(t *testing.T) {
	for _, key := range TUNSettingKeys() {
		value := map[string]string{"device": "UserTun", "mtu": "1500", "stack": "gVisor", "dns-mode": "native", "dns-hijack": "any:53, tcp://any:53", "route-exclude-address": "10.0.0.0/8\nfd00::/8"}[key]
		if value == "" {
			value = "off"
		}
		s, err := (TUNSettings{}).With(key, &value)
		testutil.NoError(t, err)
		if fields := s.Fields(); len(fields) != 1 || fields[key] == nil {
			t.Errorf("edit %v: %v", key, fields)
		}
		s, err = s.With(key, nil)
		testutil.NoError(t, err)
		if len(s.Fields()) != 0 {
			t.Errorf("release %v", key)
		}
	}
	for key, val := range map[string]string{"device": "foo/bar", "stack": "other", "mtu": "3", "dns-mode": "unknown", "dns-hijack": "not a host", "route-exclude-address": "10.0.0.1", "auto-route": "no", "enable": "true"} {
		if _, err := (TUNSettings{}).With(key, &val); err == nil {
			t.Errorf("accepted invalid %s", key)
		}
	}
	for _, src := range []string{"tun: {file-descriptor: 3}", "tun: {auto-route: false, auto-redirect: true}", "tun: []", "listeners: [{type: TUN}]"} {
		opts := buildOptions(src)
		opts.TUN = true
		if _, err := Build(opts); err == nil {
			t.Errorf("accepted invalid tun layer %s", src)
		}
	}
}

func TestTUNImpactPreviewAndReadbackUseTheSameDNSDefaults(t *testing.T) {
	for _, tc := range []struct {
		fields                   string
		manual, system, resolver bool
	}{
		{"", false, true, true},
		{"dns-hijack: []", false, true, true},
		{"auto-route: false, dns-hijack: []", true, false, false},
		{"auto-route: false, dns-mode: native, dns-hijack: []", true, true, true},
		{"dns-mode: hijack, dns-hijack: []", false, true, true},
		{"dns-mode: disabled, dns-hijack: []", false, false, false},
		{"dns-mode: unknown, dns-hijack: []", false, true, true},
		{"dns-mode: unknown, auto-route: false, dns-hijack: []", true, false, false},
		{"dns-mode: disabled, dns-hijack: [any:53]", false, false, true},
	} {
		raw := []byte("tun: {enable: false, " + tc.fields + "}")
		view, err := ReadAppliedConfig(raw, "", DefaultGeneralSettings())
		testutil.NoError(t, err)
		cfg, err := ReadTUNConfig(raw)
		testutil.NoError(t, err)
		if view.TUNImpact.ManualRoutes != tc.manual || view.TUNImpact.SystemDNS != tc.system || cfg.NeedsDNS() != tc.resolver {
			t.Fatalf("%q: preview=%+v resolver=%v", tc.fields, view.TUNImpact, cfg.NeedsDNS())
		}
	}
}

func TestTUNEquivalentOverrideValuesDoNotWarn(t *testing.T) {
	opts := buildOptions("mode: rule")
	opts.Overrides = []byte(`tun:
  stack: gVisor
  device: Meta
  route-exclude-address: ["fd00:0000::/8", "192.0.2.0/24"]
  dns-hijack: ["tcp://any:53", "any:53"]
`)
	opts.TUNSettings = TUNSettings{
		Stack: "gvisor", Device: "meta",
		RouteExcludeAddress: new([]string{"192.0.2.0/24", "fd00::/8"}),
		DNSHijack:           new([]string{"any:53", "tcp://any:53"}),
	}
	_, report, err := BuildWithReport(opts)
	testutil.NoError(t, err)
	if !slices.Equal(report.Managed, []string{"tun.device"}) {
		t.Fatalf("only device names differed: %v", report.Managed)
	}
	if report.Ownership["tun.stack"].Effective != EditSourceSettings || report.TUNFields["stack"] != "gvisor" {
		t.Fatal("equivalent values must retain the selected source")
	}
}

func TestTUNReadbackNormalizesPrefixesWithoutLosingHostOrPrefixLength(t *testing.T) {
	request := TUNConfig{Inet6Address: []string{"fd00:0000:0000:0000::1/126"}, RouteExcludeAddress: []string{"2001:0db8::/32"}}
	actual := TUNConfig{Inet6Address: []string{"fd00::1/126"}, RouteExcludeAddress: []string{"2001:db8::/32"}}
	if !request.Matches(actual) {
		t.Error("rejected equivalent IPv6 prefix spellings")
	}
	for _, address := range []string{"fd00::2/126", "fd00::1/127"} {
		actual.Inet6Address = []string{address}
		if request.Matches(actual) {
			t.Errorf("accepted a different interface address %s", address)
		}
	}
}

func TestTUNRestorePreservesOrdinaryPolicyWithoutRecipe(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		only        bool
	}{
		{"defaults", "mode: rule\n", true},
		{"omitted DNS switch", "dns: {nameserver: [system], enhanced-mode: redir-host}\n", true},
		{"explicit false", "dns: {enable: false, ipv6: false, enhanced-mode: fake-ip}\n", true},
		{"explicit true and empty addresses", "dns: {enable: true}\ntun: {inet6-address: [], device: BlueTun}\n", true},
		{"explicit IPv6 addresses", "tun: {inet6-address: ['fd00:21::1/126']}\n", false},
		{"null block", "dns: null\ntun: {inet6-address: null}\n", true},
		{"null switch", "dns: {enable: null}\n", true},
		{"no interception", "dns: {enable: false}\ntun: {dns-hijack: [], dns-mode: disabled}\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := buildOptions(tc.input)
			before, err := Build(opts)
			testutil.NoError(t, err)
			opts.TUN, opts.TUNIPv4Only = true, tc.only
			active, view, err := BuildWithReport(opts)
			testutil.NoError(t, err)
			// Activation from an ordinary deployment must capture the same
			// substitutions as a build that still had all pinned inputs.
			var restore TUNRestore
			opts.Base = before
			again, err := restore.Reapply(opts)
			testutil.NoError(t, err)
			if restore != view.TUNRestore || !bytes.Equal(active, again) {
				t.Fatal("emergency activation differs from the profile build")
			}
			restored, err := restore.Reapply(BuildOptions{Base: active})
			testutil.NoError(t, err)
			if restore != (TUNRestore{}) || !bytes.Equal(before, restored) {
				t.Fatal("a temporary DNS or IPv6 change outlived TUN")
			}
		})
	}
}

func TestTUNRestoreReprobesOnlyAutomaticAddresses(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		opts := buildOptions("dns: {enable: false}\n")
		if explicit {
			opts.Overrides = []byte("tun: {inet6-address: []}")
		}
		before, err := Build(opts)
		testutil.NoError(t, err)
		opts.TUN, opts.TUNIPv4Only = true, true
		data, view, err := BuildWithReport(opts)
		testutil.NoError(t, err)
		for _, only := range []bool{false, true, false} {
			opts.Base, opts.TUNIPv4Only = data, only
			data, err = view.TUNRestore.Reapply(opts)
			testutil.NoError(t, err)
			cfg, err := ReadTUNConfig(data)
			testutil.NoError(t, err)
			if (cfg.Inet6Address != nil) != (only || explicit) {
				t.Errorf("wrong address policy after route change (authored=%t, IPv4-only=%t)", explicit, only)
			}
		}
		restored, err := view.TUNRestore.Reapply(BuildOptions{Base: data})
		testutil.NoError(t, err)
		if !bytes.Equal(restored, before) {
			t.Error("family changes replaced the ordinary DNS or address policy")
		}
	}
}
