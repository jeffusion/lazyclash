package tun

import (
	"bytes"
	"encoding/binary"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestNativeTUNDriverRequiresBothDriverAndMode(t *testing.T) {
	for _, tc := range []struct {
		driver, mode string
		want         bool
	}{
		{"tun", "tun", true}, {"tun", "tap", false}, {"tun", "", false},
		{"dummy", "tun", false}, {"tun", "tun0", false},
	} {
		var info unix.EthtoolDrvinfo
		copy(info.Driver[:], tc.driver)
		copy(info.Bus_info[:], tc.mode)
		if tunDriver(&info) != tc.want {
			t.Errorf("driver %q, mode %q: want %v", tc.driver, tc.mode, tc.want)
		}
	}
}

func TestNativeAutomaticAndManualRouteEvidence(t *testing.T) {
	cfg := mihomo.TUNConfig{Device: "Native0", Inet6Address: []string{"fd00:1::1/126"}, Table: 2351, Rule: 9600}
	manual := resources(cfg)
	manual.Index = 9
	if manual.Rule != 0 || manual.Table != 2351 {
		t.Fatal("claimed an automatic policy for an explicit-output rule")
	}
	out := routeEntry{family: unix.AF_INET6, table: 2351, output: cfg.Device, priority: 32765}
	manualRoute := routeEntry{family: unix.AF_INET6, table: 2351, device: 9}
	manualState := routing{routes: []routeEntry{manualRoute}, rules: []routeEntry{out}}
	testutil.NoError(t, manualState.verify(manual))
	cfg.AutoRoute = true
	auto := resources(cfg)
	auto.Index = 5
	testutil.NoError(t, manualState.checkRetired(auto, manual))
	testutil.NoError(t, manualState.checkConflicts(Owner{Resources: manual}, auto))
	if err := manualState.checkConflicts(Owner{}, auto); err == nil {
		t.Error("accepted another interface's route")
	}
	if err := manualState.checkRetired(manual, auto); err == nil {
		t.Error("retained a manual rule on automatic transition")
	}
	for _, output := range []string{"", "unrelated"} {
		manualState.rules[0].output = output
		if err := manualState.verify(manual); err == nil {
			t.Fatal("accepted unscoped IPv6 lookup")
		}
	}
	state := routing{}
	for _, family := range []byte{unix.AF_INET, unix.AF_INET6} {
		state.routes = append(state.routes, routeEntry{family: family, device: 5, table: auto.Table})
		state.rules = append(state.rules, routeEntry{family: family, priority: auto.Rule, table: auto.Table})
	}
	testutil.NoError(t, state.verify(auto))
	if err := state.checkRetired(auto, manual); err == nil {
		t.Fatal("automatic policy remained during a manual transition")
	}
	state.rules = state.rules[:1]
	if err := state.verify(auto); err == nil {
		t.Fatal("accepted missing IPv6 rule")
	}
	auto.IPv6 = false
	testutil.NoError(t, state.verify(auto))
	state.routes[0].device = 8
	if err := state.verify(auto); err == nil {
		t.Fatal("accepted route through a foreign interface")
	}
	cfg.AutoRoute = false
	cfg.Inet6Address = []string{}
	if p := resources(cfg); p.Rule != 0 || p.Table != 0 || p.IPv6 {
		t.Fatalf("manual IPv4 routing must not reserve a table: %+v", p)
	}
}

func TestNativeCleanupFingerprintAllowsOnlyLinkDetachmentAndOrder(t *testing.T) {
	a := make([]byte, 32)
	b := make([]byte, 32)
	a[0] = unix.AF_INET
	b[0] = unix.AF_INET6
	a0, b0 := bytes.Clone(a), bytes.Clone(b)
	r := routing{rules: []routeEntry{{data: a}, {data: b}}}
	want := r.fingerprint()
	if !hexDigest.MatchString(want) || !bytes.Equal(a, a0) || !bytes.Equal(b, b0) {
		t.Fatal("fingerprint mutated original rule evidence")
	}
	r.rules[0], r.rules[1] = r.rules[1], r.rules[0]
	binary.NativeEndian.PutUint32(b[8:], unix.FIB_RULE_IIF_DETACHED)
	if r.fingerprint() != want {
		t.Fatal("device detachment or rule ordering changed identity")
	}
	b[21]++
	if r.fingerprint() == want {
		t.Fatal("changed rule attributes were ignored")
	}
	r.rules = r.rules[:1]
	if r.fingerprint() == want || (routing{}).fingerprint() != "" {
		t.Fatal("partial or empty evidence counted as owned policy")
	}
}

func TestNativeAutoRouteUsesConfiguredTableAndDetectsPriorityOverlap(t *testing.T) {
	p := resources(mihomo.TUNConfig{AutoRoute: true, Table: 2525, Rule: 9660})
	if p.Rule != 9660 || p.Table != 2525 || p.rulePriority(9659) || !p.rulePriority(9660) || !p.rulePriority(9670) || p.rulePriority(9671) {
		t.Fatal("mismatched native priority window")
	}
	r := routing{rules: []routeEntry{{priority: 9664, table: 123}}}
	if err := r.checkConflicts(Owner{}, p); err == nil {
		t.Fatal("foreign priority not detected")
	}
	if err := (Resources{Device: "lo"}).linkGone(); err == nil {
		t.Fatal("accepted occupied device name")
	}
}

func TestAutoRedirectFallbackPriorityRequiresAddressSets(t *testing.T) {
	cfg := mihomo.TUNConfig{AutoRoute: true, AutoRedirect: true}
	if p := resources(cfg); p.Fallback != 0 || p.rulePriority(32768) {
		t.Fatal("reserved a fallback without mark mode")
	}
	cfg.RouteAddressSet = []string{"route-fixture"}
	p := resources(cfg)
	if !p.rulePriority(32768) || p.rulePriority(32769) {
		t.Fatal("missing default mark-mode priority")
	}
	cfg.RouteAddressSet = nil
	cfg.RouteExcludeAddressSet = []string{"exclude-fixture"}
	cfg.Fallback = 12000
	p = resources(cfg)
	if !p.rulePriority(12000) || p.rulePriority(32768) {
		t.Fatal("ignored configured mark-mode priority")
	}
	conflict := routing{rules: []routeEntry{{priority: 12000, table: 9876}}}
	if conflict.checkConflicts(Owner{}, p) == nil {
		t.Fatal("accepted a fallback that could delete another lookup")
	}
	cfg.AutoRedirect = false
	if ordinary := resources(cfg); ordinary.Fallback != 0 || conflict.checkRetired(p, ordinary) == nil {
		t.Fatal("ignored remaining fallback lookup after disabling redirect")
	}
}

func TestNativeReloadRollbackRetainsBothLayouts(t *testing.T) {
	original := Resources{Table: 2123, Index: 74, Device: "FromCore", NativeName: true, IPv6: true}
	proposal := Resources{Table: 2444, Rule: 9100, Device: "Other"}
	interrupted := Owner{Resources: proposal, Previous: &original, Phase: Preparing}
	back := Resources{Table: original.Table, IPv6: true}
	prior, err := interrupted.previousFor(back)
	testutil.NoError(t, err)
	if *prior != proposal {
		t.Fatal("rollback lost its candidate")
	}
	prior, err = interrupted.previousFor(proposal)
	testutil.NoError(t, err)
	if *prior != original {
		t.Fatal("retry lost the previous listener")
	}
	if _, err = interrupted.previousFor(Resources{Table: 2555, Rule: 9921, Device: "Third"}); err == nil {
		t.Fatal("third transition displaced unresolved resources")
	}
	state := routing{
		routes: []routeEntry{{table: original.Table, device: original.Index}},
		rules:  []routeEntry{{table: original.Table, family: unix.AF_INET6, output: original.Device}},
	}
	testutil.NoError(t, state.checkConflicts(interrupted, back))
	state.routes[0].device++
	if state.checkConflicts(interrupted, back) == nil {
		t.Fatal("accepted unrelated device in previous table")
	}
}

func TestNativeLinkSnapshotProtectsExistingInterfaces(t *testing.T) {
	existing, err := (Owner{}).checkDevice("")
	testutil.NoError(t, err)
	for index, name := range existing {
		if _, err := (Owner{}).checkDevice(name); err == nil {
			t.Fatal("accepted occupied device")
		}
		active := Owner{Phase: Active, Resources: Resources{Device: name, Index: index}}
		other, err := active.checkDevice(name)
		testutil.NoError(t, err)
		if _, ok := other[index]; ok {
			t.Fatal("excluded our own interface from reuse")
		}
		active.Index++
		if _, err := active.checkDevice(name); err == nil {
			t.Fatal("reused interface name with a different index")
		}
		return
	}
	t.Skip("namespace has no interfaces")
}

func TestActiveObservationRequiresMatchingListenerAndPolicy(t *testing.T) {
	cfg := mihomo.TUNConfig{Device: "Actual0", AutoRoute: true, AutoRedirect: true, Table: 32123, Rule: 9100, Inet6Address: []string{"fd00::1/126"}}
	record := resources(cfg)
	record.Index, record.NativeName = 5, true
	testutil.NoError(t, record.matchListener(cfg))
	for _, change := range []func(*mihomo.TUNConfig){
		func(c *mihomo.TUNConfig) { c.Device = "Another" },
		func(c *mihomo.TUNConfig) { c.Table++ },
		func(c *mihomo.TUNConfig) { c.Rule++ },
		func(c *mihomo.TUNConfig) { c.AutoRedirect = false },
		func(c *mihomo.TUNConfig) { c.Inet6Address = nil },
	} {
		next := cfg
		change(&next)
		if record.matchListener(next) == nil {
			t.Errorf("accepted a different live routing configuration %+v", next)
		}
	}
	r := routing{rules: []routeEntry{{data: make([]byte, 32)}}}
	want := r.fingerprint()
	testutil.NoError(t, r.verifyFingerprint(want))
	// The original route could still work after a new rule bypassed it.
	r.rules = append(r.rules, routeEntry{data: make([]byte, 32)})
	if r.verifyFingerprint(want) == nil {
		t.Fatal("unexpected extra policy rule was reported healthy")
	}
}
