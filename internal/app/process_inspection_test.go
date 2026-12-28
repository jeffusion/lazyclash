package app

import (
	"context"
	"errors"
	"testing"

	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/testutil"
)

type startInspector struct {
	*preferenceService
	process, full, verified int
	failed                  error
}

func (s *startInspector) InspectProcess(ctx context.Context) (service.Status, error) {
	s.process++
	if s.failed != nil {
		return service.Status{}, s.failed
	}
	return s.preferenceService.Inspect(ctx)
}

func (s *startInspector) Inspect(ctx context.Context) (service.Status, error) {
	s.full++
	current, err := s.preferenceService.Inspect(ctx)
	current.LingerKnown, current.Linger = true, true
	return current, err
}

func (s *startInspector) Verify(ctx context.Context, bin, config, data string) error {
	s.verified++
	return s.preferenceService.Verify(ctx, bin, config, data)
}

func TestServiceProcessChecksKeepOwnershipAndLinger(t *testing.T) {
	a, svc := installedApp(t)
	probe := &startInspector{preferenceService: &preferenceService{fakeService: svc}}
	a.Service = probe
	ctx := t.Context()
	plan, err := a.PrepareRuntimeSettings(ctx, availableSettings(t))
	testutil.NoError(t, err)
	applyFixtureSettings(t, ctx, a, plan)
	if probe.full != 0 || probe.process < 2 || probe.verified < 2 {
		t.Fatalf("settings checks: %d process, %d full, %d verified", probe.process, probe.full, probe.verified)
	}
	probe.process, probe.verified = 0, 0
	probe.persistentErr = errors.New("linger not confirmed")
	testutil.NoError(t, a.Control(ctx, "start"))
	if probe.full != 0 || probe.process < 3 || probe.verified == 0 || !svc.active {
		t.Fatalf("manual startup: %d process, %d full, %d verified, active %t", probe.process, probe.full, probe.verified, svc.active)
	}
	s, err := a.Snapshot(ctx)
	testutil.NoError(t, err)
	if probe.full == 0 || !s.Service.LingerKnown || !s.Service.Linger {
		t.Fatal("status used incomplete service information")
	}
	if err := a.SetAutostart(ctx, true); !errors.Is(err, probe.persistentErr) || probe.enabled {
		t.Fatalf("enabled autostart without persistence: %v", err)
	}
	probe.persistentErr = nil
	probe.process, probe.full = 0, 0
	testutil.NoError(t, a.SetAutostart(ctx, true))
	if probe.full == 0 || probe.process != 0 || !probe.enabled {
		t.Fatalf("autostart: %d process, %d full, enabled %t", probe.process, probe.full, probe.enabled)
	}
}

func TestServiceProcessErrorsPreventStart(t *testing.T) {
	for _, stage := range []string{"verify", "inspect"} {
		t.Run(stage, func(t *testing.T) {
			a, svc := installedApp(t)
			probe := &startInspector{preferenceService: &preferenceService{fakeService: svc}}
			a.Service = probe
			failed := errors.New("service unavailable")
			if stage == "verify" {
				svc.verifyErr = failed
			} else {
				probe.failed = failed
			}
			err := a.Control(t.Context(), "start")
			if !errors.Is(err, failed) || len(svc.actions) > 0 || probe.full > 0 {
				t.Fatalf("started or ignored failed service check: %v (full %d)", err, probe.full)
			}
			if stage == "verify" && probe.process > 0 {
				t.Fatal("inspected process after ownership verification failed")
			}
		})
	}
}
