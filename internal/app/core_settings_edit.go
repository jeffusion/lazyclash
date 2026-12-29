package app

import (
	"context"
	"encoding/json"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/service"
)

// CoreSettingsEdit holds one change against the generation the user saw.
// Exactly one of IPv6 ("on" or "off"), KeepAlive and DNS may be set.
type CoreSettingsEdit struct {
	Generation string
	IPv6       string
	KeepAlive  *mihomo.KeepAliveSettings
	DNS        *mihomo.DNSOverride
}

func (e CoreSettingsEdit) singleSetting() bool {
	if e.IPv6 != "" {
		return e.KeepAlive == nil && e.DNS == nil
	}
	return (e.KeepAlive == nil) != (e.DNS == nil)
}

// CoreRestartConfirmation binds a restart to the reviewed edit, installed
// generation, running process and validated GEO files.
type CoreRestartConfirmation struct{ guard string }

func staleCoreEdit() error {
	return diag.New("diagnostic.settings.coreEditChanged", "The configuration or running core changed. Reopen the settings and try again.")
}

// SaveCoreSettings publishes all fields together. A non-nil result means
// nothing was published and the caller must confirm before restarting.
func (a *App) SaveCoreSettings(ctx context.Context, edit CoreSettingsEdit, confirmation *CoreRestartConfirmation) (*CoreRestartConfirmation, error) {
	var required *CoreRestartConfirmation
	err := a.locked(ctx, func() error {
		m, base, err := a.loadCurrent()
		if err != nil {
			return err
		}
		required, err = a.saveCoreSettingsLocked(ctx, m, base, edit, confirmation)
		return err
	})
	return required, err
}

func (a *App) saveCoreSettingsLocked(ctx context.Context, m manifest, base deployedConfig, edit CoreSettingsEdit, confirmation *CoreRestartConfirmation) (*CoreRestartConfirmation, error) {
	if base.target != edit.Generation || !edit.singleSetting() {
		return nil, staleCoreEdit()
	}
	change := generationUpdate{apply: controller.Client.Reload}
	cfg, err := a.coreEditConfig(ctx, base.raw, &m, edit, &change)
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		if confirmation != nil {
			return nil, staleCoreEdit()
		}
		return nil, nil
	}
	candidate, err := a.checkCoreChange(ctx, m, cfg)
	if err != nil {
		return nil, err
	}
	defer candidate.Close()
	var required *CoreRestartConfirmation
	change.authorize = func(status service.Status, restart bool) (bool, error) {
		if !restart {
			if confirmation != nil {
				return false, staleCoreEdit()
			}
			return true, nil
		}
		generation, err := a.generationGuard(base.target)
		if err != nil {
			return false, err
		}
		identity, err := json.Marshal([]any{
			a.Home, a.Name, generation, status.State, profileProcess(status),
			edit, digest(cfg), candidate.Before, candidate.After, candidate.Sources,
		})
		if err != nil {
			return false, err
		}
		guard := digest(identity)
		if confirmation == nil {
			required = &CoreRestartConfirmation{guard}
			return false, nil
		}
		if confirmation.guard != guard {
			return false, staleCoreEdit()
		}
		return true, nil
	}
	err = a.publishProfileRefreshUpdate(ctx, base.target, m, cfg, candidate, change)
	return required, err
}

func (a *App) coreEditConfig(ctx context.Context, raw []byte, m *manifest, edit CoreSettingsEdit, change *generationUpdate) ([]byte, error) {
	if edit.IPv6 != "" {
		next, err := m.CoreSettings.With("ipv6", edit.IPv6)
		if err != nil || next == m.CoreSettings {
			return nil, err
		}
		m.CoreSettings = next
		cfg, err := mihomo.WithGeneralSettings(raw, next)
		if err != nil || !m.TUN {
			return cfg, err
		}
		current := a.activeTUNIPv4Only(*m)
		m.tunIPv4Only = a.detectTUNIPv4Only(ctx, *m)
		if current != m.tunIPv4Only {
			// Changing the address family requires recreating the device and routes.
			change.apply = nil
		}
		return mihomo.WithTUNFamily(cfg, m.tunIPv4Only)
	}

	if edit.KeepAlive != nil {
		next, err := m.CoreSettings.WithKeepAlive(*edit.KeepAlive)
		if err != nil || next == m.CoreSettings {
			return nil, err
		}
		m.CoreSettings = next
		return mihomo.WithGeneralSettings(raw, next)
	}
	next := *edit.DNS
	if !next.Enabled {
		// Read-only fields retain their last saved values.
		next = m.DNSOverride
		next.Enabled = false
	}
	next, err := next.Normalize()
	if err != nil || next == m.DNSOverride {
		return nil, err
	}
	// Rebuild from the applied inputs, never the current library or the
	// effective YAML. Clearing an option must recover the exact prior layer.
	m.DNSOverride = next
	built, err := a.buildAppliedRecipe(ctx, *m)
	if err != nil {
		return nil, err
	}
	m.EditNotices = built.notices
	return built.config, nil
}
