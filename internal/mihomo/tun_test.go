package mihomo

import (
	"github.com/nelvko/lazyclash/internal/testutil"

	"testing"
)

func TestTUNRequiresManagedAuthorizationAndUsesPrivateResources(t *testing.T) {
	raw, err := Build(buildOptions(DefaultProfile))
	testutil.NoError(t, err)
	first, err := ManagedTUN("lazyclash-first")
	testutil.NoError(t, err)
	second, _ := ManagedTUN("lazyclash-second")
	if first == second || len(first.Device) > 15 || first.Rule+10 >= 32766 {
		t.Fatalf("invalid resource allocation: %+v %+v", first, second)
	}
	enabled, err := WithTUN(raw, "lazyclash-first", false)
	testutil.NoError(t, err)
	cfg, err := decodeConfig(enabled)
	testutil.NoError(t, err)
	tun := cfg["tun"].(map[string]any)
	if tun["device"] != first.Device || tun["iproute2-table-index"] != nil || tun["iproute2-rule-index"] != nil || tun["stack"] != "gvisor" || tun["auto-route"] != false || tun["auto-redirect"] != false || tun["dns-mode"] != "disabled" {
		t.Fatalf("unexpected TUN policy: %#v", tun)
	}
	disabled, err := WithoutTUN(enabled)
	testutil.NoError(t, err)
	if applied, err := ReadAppliedConfig(disabled, "", GeneralSettings{}); err != nil || applied.TUN {
		t.Fatalf("disable TUN: %v %v", applied.TUN, err)
	}
	if _, err := WithTUN(raw, "../../foreign", false); err == nil {
		t.Fatal("invalid service identity accepted")
	}
}

func TestBuildPreservesExplicitTUNPolicyAcrossProfileBuild(t *testing.T) {
	raw, err := Build(BuildOptions{Base: []byte("tun: {enable: false, device: foreign}\nrules: [\"MATCH,DIRECT\"]\n"), Controller: "127.0.0.1:9097", Secret: "test-secret", MixedPort: 7897, Mode: "direct", TUN: true, ServiceName: "lazyclash-test"})
	testutil.NoError(t, err)
	if applied, err := ReadAppliedConfig(raw, "", GeneralSettings{}); err != nil || !applied.TUN {
		t.Fatalf("TUN lost during build: %v %v", applied.TUN, err)
	}
	if mode, err := ConfigMode(raw); err != nil || mode != "direct" {
		t.Fatalf("mode lost during build: %q %v", mode, err)
	}
}

func TestTUNIPv4OnlyAcrossRewrites(t *testing.T) {
	opts := buildOptions("ipv6: true\ndns: {enable: false, ipv6: true, enhanced-mode: fake-ip}\ntun: {enable: true, inet6-address: ['2001:db8::1/126']}")
	opts.TUN, opts.TUNIPv4Only, opts.ServiceName = true, true, "lazyclash-test"
	opts.General = DefaultGeneralSettings()
	opts.General.IPv6 = "on"
	opts.Overrides = []byte("ipv6: true\n")
	raw, report, err := BuildWithReport(opts)
	testutil.NoError(t, err)
	if report.Ownership["ipv6"].Effective != EditSourceSettings || report.Ownership["dns.enable"].Effective != EditSourceTUN {
		t.Fatal("incorrect TUN ownership in preview")
	}
	check := func(raw []byte, enabled, only bool) {
		t.Helper()
		applied, err := ReadAppliedConfig(raw, "", opts.General)
		testutil.NoError(t, err)
		cfg, err := decodeConfig(raw)
		testutil.NoError(t, err)
		tun := cfg["tun"].(map[string]any)
		dns := cfg["dns"].(map[string]any)
		if applied.TUN != enabled || applied.TUNIPv4Only != (enabled && only) || cfg["ipv6"] != (opts.General.IPv6 == "on") {
			t.Fatal("TUN and effective IPv6 settings disagree")
		}
		if dns["ipv6"] != true || enabled && dns["enable"] != true {
			t.Fatal("TUN changed the inherited DNS preference or disabled DNS")
		}
		addresses, present := tun["inet6-address"].([]any)
		if present != enabled || (tun["inet4-address"] != nil) != enabled {
			t.Fatal("missing explicit managed address family")
		}
		if enabled && (only && len(addresses) != 0 || !only && (len(addresses) != 1 || addresses[0] != TUNIPv6)) {
			t.Fatal("wrong managed IPv6 addresses")
		}
	}
	check(raw, true, true)
	opts.General.LogLevel = "warning"
	opts.General.IPv6 = "off"
	raw, err = WithGeneralSettings(raw, opts.General)
	testutil.NoError(t, err)
	check(raw, true, true)
	opts.Base = raw
	raw, err = EffectiveListeners(opts)
	testutil.NoError(t, err)
	check(raw, true, true)
	raw, err = WithTUN(raw, opts.ServiceName, false)
	testutil.NoError(t, err)
	check(raw, true, true)
	opts.General.IPv6 = "on"
	raw, err = WithGeneralSettings(raw, opts.General)
	testutil.NoError(t, err)
	raw, err = WithTUNFamily(raw, false)
	testutil.NoError(t, err)
	check(raw, true, false)
	raw, err = WithTUN(raw, opts.ServiceName, true)
	testutil.NoError(t, err)
	check(raw, true, true)
	raw, err = WithoutTUN(raw)
	testutil.NoError(t, err)
	check(raw, false, true)
	opts.TUN = false
	raw, err = Build(opts)
	testutil.NoError(t, err)
	check(raw, false, true)
}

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
			opts.TUN, opts.TUNIPv4Only, opts.ServiceName = true, true, "lazyclash-test"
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
