package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nelvko/lazyclash/internal/testutil"
)

// Only run in a disposable systemd user session. An admission rule can
// reject proxy traffic without making the managed process unhealthy.
func TestAccessRulesWithRealSystemdMihomo(t *testing.T) {
	binary := os.Getenv("LAZYCLASH_TEST_SYSTEMD_MIHOMO")
	if binary == "" {
		t.Skip("requires a disposable systemd login, the fixture and Mihomo")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("LAZYCLASH_TEST_SYSTEMD_MIHOMO must be an absolute path")
	}
	ctx := t.Context()
	a := installSystemdTestCore(t, "lazyclash-access-", binary)
	edit := func(change func(*RuntimeSettings)) {
		t.Helper()
		before, err := a.GetRuntimeSettings(ctx)
		testutil.NoError(t, err)
		after := before
		change(&after)
		plan, err := a.PrepareRuntimeSettingsEdit(ctx, before, after)
		testutil.NoError(t, err)
		applyFixtureSettings(t, ctx, a, plan)
	}
	ports := availableSettings(t)
	edit(func(s *RuntimeSettings) {
		s.MixedPort, s.ControllerPort = ports.MixedPort, ports.ControllerPort
	})
	testutil.NoError(t, a.Control(ctx, "start"))

	check := func(lan bool, allowed, denied []string) {
		t.Helper()
		m, _, status, err := a.loadManaged(ctx)
		testutil.NoError(t, err)
		cfg, err := a.client(m, status.PID).Configuration(ctx)
		testutil.NoError(t, err)
		slices.Sort(cfg.LANAllowedIPs)
		slices.Sort(cfg.LANDisallowedIPs)
		if cfg.AllowLAN == nil || *cfg.AllowLAN != lan || cfg.BindAddress == nil || *cfg.BindAddress != "[::1]" {
			t.Fatalf("running core did not confirm allow-lan=%t with bind-address=[::1]", lan)
		}
		if cfg.LANAllowedIPs == nil || cfg.LANDisallowedIPs == nil ||
			!slices.Equal(cfg.LANAllowedIPs, allowed) || !slices.Equal(cfg.LANDisallowedIPs, denied) {
			t.Fatalf("running access rules: allow %v, deny %v", cfg.LANAllowedIPs, cfg.LANDisallowedIPs)
		}
	}
	edit(func(s *RuntimeSettings) {
		s.BindAddress = "::1"
		s.LANAllowedIPs = ""
		s.LANDisallowedIPs = "127.0.0.1/32"
	})
	check(false, nil, []string{"127.0.0.1/32"})
	edit(func(s *RuntimeSettings) { s.AllowLAN = true })
	check(true, nil, []string{"127.0.0.1/32"})
	edit(func(s *RuntimeSettings) {
		s.AllowLAN = false
		s.LANAllowedIPs = "0.0.0.0/0\n::/0"
		s.LANDisallowedIPs = ""
	})
	check(false, []string{"0.0.0.0/0", "::/0"}, nil)
}
