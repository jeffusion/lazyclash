package app

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/service/tun"
	"github.com/nelvko/lazyclash/internal/testutil"
	"gopkg.in/yaml.v3"
)

func TestTUNExclusionsMetadataOnly(t *testing.T) {
	for _, active := range []bool{false, true} {
		a, svc := installedApp(t)
		s := attachTUN(t, a, svc)
		s.scope, s.active, s.unauthorized = service.User, active, true
		ctx := t.Context()
		before, err := a.Snapshot(ctx)
		testutil.NoError(t, err)
		if !before.CanEditTUNExclusions() || len(before.TUNExcludeCIDRs) != 0 {
			t.Fatal("default policy is not empty and editable")
		}
		_, cfg, _ := a.paths()
		raw := read(t, cfg)
		list := []string{"10.23.0.0/16"}
		testutil.NoError(t, a.SetObservedTUNExclusions(ctx, list, before.TUNReview()))
		after, err := a.Snapshot(ctx)
		testutil.NoError(t, err)
		if before.Generation == after.Generation || !slices.Equal(list, after.TUNExcludeCIDRs) || after.Capabilities.TUNAuthorized || !bytes.Equal(raw, read(t, cfg)) {
			t.Fatal("unexpected generation, authorization or configuration")
		}
		data, err := json.Marshal(after)
		testutil.NoError(t, err)
		if bytes.Contains(data, []byte(list[0])) {
			t.Fatal("exported private network")
		}
		if err := a.SetObservedTUNExclusions(ctx, nil, before.TUNReview()); err == nil {
			t.Fatal("stale edit accepted")
		}
		testutil.NoError(t, a.SetObservedTUNExclusions(ctx, list, after.TUNReview()))
		testutil.NoError(t, a.SetObservedTUNExclusions(ctx, nil, after.TUNReview()))
		m, _, err := a.load()
		testutil.NoError(t, err)
		if len(m.TUNExcludeCIDRs) != 0 || len(s.actions) != 0 || len(s.events) != 0 || s.active != active {
			t.Fatal("clear failed or changed the live service")
		}
	}
}

func TestTUNExclusionsRequireKnownOff(t *testing.T) {
	a, svc := runningApp(t)
	attachTUN(t, a, svc)
	ctx := t.Context()
	s, err := a.Snapshot(ctx)
	testutil.NoError(t, err)
	for _, response := range []string{`{"mode":"rule"}`, `{"mode":"rule","tun":{"enable":true}}`} {
		serveConfigReadback(a, response)
		if err := a.SetObservedTUNExclusions(ctx, []string{"10.23.0.0/16"}, s.TUNReview()); err == nil {
			t.Fatal("unverified running TUN accepted")
		}
	}
	_, generation, err := a.load()
	testutil.NoError(t, err)
	if generation != s.Generation {
		t.Fatal("failed edit changed generation")
	}
}

func TestTUNExclusionsFollowGeneration(t *testing.T) {
	a, svc := installedApp(t)
	n := attachTUN(t, a, svc)
	ctx := t.Context()
	s, err := a.Snapshot(ctx)
	testutil.NoError(t, err)
	list := []string{"10.23.0.0/16"}
	testutil.NoError(t, a.SetObservedTUNExclusions(ctx, list, s.TUNReview()))
	testutil.NoError(t, a.SetTUN(ctx, true))
	applyFixtureProfile(t, a, "changed")
	s, err = a.Snapshot(ctx)
	testutil.NoError(t, err)
	if s.CanEditTUNExclusions() || a.SetObservedTUNExclusions(ctx, nil, s.TUNReview()) == nil {
		t.Fatal("enabled TUN allowed editing")
	}
	m, _, err := a.load()
	testutil.NoError(t, err)
	if tx, err := a.stageGeneration(s.Generation, m, []byte("dns: {enhanced-mode: fake-ip, fake-ip-range: 10.23.0.1/16}"), nil); err == nil {
		tx.discard()
		t.Fatal("conflicting candidate accepted")
	}
	previous := a.tunNetwork
	a.tunNetwork = nil
	c, err := a.tunPolicy(m, "restart")
	testutil.NoError(t, err)
	if !slices.Equal(c.(tun.Client).ExcludeCIDRs, list) || c.(tun.Client).Operation != "restart" {
		t.Fatal("lost routing policy after reload")
	}
	a.tunNetwork = previous
	n.active, n.policy, n.fail = true, true, "release"
	if err := a.SetTUN(ctx, false); err == nil {
		t.Fatal("injected release failure succeeded")
	}
	m, generation, err := a.load()
	testutil.NoError(t, err)
	if generation != s.Generation || !m.TUN || !n.policy || !slices.Equal(m.TUNExcludeCIDRs, list) {
		t.Fatal("rollback lost prior TUN policy")
	}
	testutil.NoError(t, a.SetTUN(ctx, false))
	m, _, err = a.load()
	testutil.NoError(t, err)
	if !slices.Equal(m.TUNExcludeCIDRs, list) {
		t.Fatal("turning off TUN lost exclusions")
	}
}

func TestTUNExclusionsConcurrentEdit(t *testing.T) {
	a, svc := installedApp(t)
	attachTUN(t, a, svc)
	s, err := a.Snapshot(t.Context())
	testutil.NoError(t, err)
	results := make(chan error, 2)
	for _, cidr := range []string{"10.23.0.0/16", "10.24.0.0/16"} {
		go func() {
			results <- a.SetObservedTUNExclusions(t.Context(), []string{cidr}, s.TUNReview())
		}()
	}
	if first, second := <-results, <-results; (first == nil) == (second == nil) {
		t.Fatalf("expected one stale edit, got %v and %v", first, second)
	}
}

func TestTUNExclusionsRejectConflictButAllowClearing(t *testing.T) {
	a, svc := installedApp(t)
	attachTUN(t, a, svc)
	ctx := t.Context()
	s, err := a.Snapshot(ctx)
	testutil.NoError(t, err)
	list := []string{"10.23.0.0/16"}
	testutil.NoError(t, a.SetObservedTUNExclusions(ctx, list, s.TUNReview()))
	m, base, err := a.loadCurrent()
	testutil.NoError(t, err)
	// A profile applied with TUN off can introduce a new conflicting pool.
	var cfg map[string]any
	testutil.NoError(t, yaml.Unmarshal(base.raw, &cfg))
	cfg["dns"] = map[string]any{"enhanced-mode": "fake-ip", "fake-ip-range": "10.23.0.1/16"}
	raw, err := yaml.Marshal(cfg)
	testutil.NoError(t, err)
	tx, err := a.stageGeneration(base.target, m, raw, nil)
	testutil.NoError(t, err)
	defer tx.discard()
	testutil.NoError(t, tx.publish())
	s, err = a.Snapshot(ctx)
	testutil.NoError(t, err)
	if err := a.SetObservedTUNExclusions(ctx, list, s.TUNReview()); err == nil {
		t.Fatal("accepted conflicting pool")
	}
	testutil.NoError(t, a.SetObservedTUNExclusions(ctx, nil, s.TUNReview()))
}
