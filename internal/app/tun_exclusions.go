package app

import (
	"context"
	"slices"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/service/tun"
)

func NormalizeTUNExclusions(list []string) ([]string, error) {
	return tun.NormalizeExclusions(list)
}

func (s Snapshot) CanEditTUNExclusions() bool {
	return s.Installed && s.Capabilities.TUN.Supported && !s.TUN && s.ServiceError == "" && s.TUNError == "" &&
		(serviceStopped(s.Service) || s.Service.Active && s.Service.State == "active" && s.TUNActual != nil && !*s.TUNActual)
}

// SetObservedTUNExclusions changes only the policy for a future TUN session.
// Publish a new generation so a concurrent confirmation expires even though
// the deployed YAML and the running proxy are unchanged.
func (a *App) SetObservedTUNExclusions(ctx context.Context, list []string, review TUNReview) error {
	if !a.serviceCapabilities().TUN.Supported {
		return diag.New("diagnostic.runtime.tunUnavailable", "Managed TUN requires Linux")
	}
	return a.locked(ctx, func() error {
		m, base, status, err := a.loadManaged(ctx)
		if err != nil {
			return err
		}
		if err := a.checkTUNReview(review, m, base.target, status); err != nil {
			return err
		}
		requireOff := diag.New("diagnostic.runtime.tunExclusionsRequireOff", "Turn off TUN before editing excluded networks")
		if m.TUN || !status.Active && !serviceStopped(status) {
			return requireOff
		}
		if status.Active {
			if status.State != "active" {
				return requireOff
			}
			cfg, err := a.client(m, status.PID).Configuration(ctx)
			if err != nil || cfg.TUN {
				return requireOff
			}
		}
		next, err := NormalizeTUNExclusions(list)
		if err != nil {
			return err
		}
		if err := mihomo.ValidateTUNExclusions(base.raw, next); err != nil {
			return err
		}
		if slices.Equal(next, m.TUNExcludeCIDRs) {
			return nil
		}
		m.TUNExcludeCIDRs = next
		tx, err := a.stageGeneration(base.target, m, base.raw, nil)
		if err != nil {
			return err
		}
		defer tx.discard()
		if err := a.checkProfileProcess(ctx, status); err != nil {
			return err
		}
		return generationUpdate{}.complete(tx, tx.publish())
	})
}

func (a *App) tunPolicy(m manifest, operation string) (tunControl, error) {
	return a.policyNetwork(m.ID, operation, m.TUNExcludeCIDRs)
}

func (a *App) policyNetwork(id, operation string, exclusions []string) (tunControl, error) {
	if a.tunNetwork != nil {
		return a.networkFor(id, operation)
	}
	c, err := a.tunClient(id, operation)
	c.ExcludeCIDRs = exclusions
	return c, err
}

func validateTUNPolicy(m manifest, raw []byte) error {
	if m.TUN {
		if err := mihomo.ValidateTUNExclusions(raw, m.TUNExcludeCIDRs); err != nil {
			return err
		}
	}
	return nil
}
