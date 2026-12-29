package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/mihomo/controller"
	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/service/tun"
)

// Both publication and rollback run through the existing in-flight request
// fence. A successful HTTP response alone does not commit network ownership.
func (a *App) applyTUNReady(ctx context.Context, c tunControl, m manifest, status service.Status, p *pending, raw *[]byte, before, after []byte) error {
	client := a.controllerClient(m, status.PID)
	if err := a.trackedReload(ctx, status, p, raw, func() (bool, error) {
		return switchTUN(ctx, client, before, after, m.TUN)
	}); err != nil {
		return err
	}
	if err := a.checkProfileProcess(ctx, status); err != nil {
		return err
	}
	if err := confirmTUN(ctx, client, c, status.PID, m.TUN); err != nil {
		return err
	}
	if err := a.waitReady(ctx, m); err != nil {
		return err
	}
	return a.checkProfileProcess(ctx, status)
}

func switchTUN(ctx context.Context, client controller.Client, before, after []byte, enabled bool) (bool, error) {
	if before != nil && mihomo.TUNSwitchOnly(before, after) {
		return client.PatchTUN(ctx, enabled)
	}
	return client.ApplyPayload(ctx, after)
}

func confirmTUN(ctx context.Context, client controller.Client, c tunControl, pid int, enabled bool) error {
	actual, err := client.Configuration(ctx)
	if err != nil {
		return err
	}
	if actual.TUN != enabled {
		return diag.New("diagnostic.tun.listener", "Mihomo did not change its TUN listener. Check device conflicts, permissions and the core log.")
	}
	if !enabled {
		return c.Release(ctx)
	}
	if actual.TUNConfig.NeedsDNS() {
		if err := client.ConfirmDNS(ctx); err != nil {
			return err
		}
	}
	return c.Commit(ctx, pid, actual.TUNConfig)
}

// restoreSavedTUN runs only after the ordinary proxy is ready. A refused
// reservation has no API side effects. An uncertain request keeps its
// reservation until the manager has fenced the process.
func (a *App) restoreSavedTUN(ctx context.Context, m manifest, base deployedConfig, status service.Status) error {
	pid := status.PID
	only := a.detectTUNIPv4Only(ctx, m)
	c, err := a.networkFor(m.ID, tun.NewOperation(), only)
	if err != nil {
		return err
	}
	if err := c.Check(ctx); err != nil {
		return err
	}
	// The boot file and its temporary field changes belong to the deployed
	// generation, even when a new route observation changes the payload.
	off := m
	off.TUN = false
	var desired []byte
	if only == m.tunIPv4Only {
		desired = base.raw
	} else {
		m.tunIPv4Only = only
		desired, err = a.tunConfig(ctx, &m, base.raw)
		if err != nil {
			return err
		}
	}
	cfg, err := mihomo.ReadTUNConfig(desired)
	if err != nil {
		return err
	}
	boot, err := a.tunConfig(ctx, &off, base.raw)
	if err != nil {
		return err
	}
	if err := c.Lock(ctx, pid, status.Invocation, cfg); err != nil {
		return err
	}
	defer c.Unlock()
	if err := c.Prepare(ctx); err != nil {
		return err
	}
	client := a.controllerClient(m, pid)
	replied, err := switchTUN(ctx, client, boot, desired, true)
	if err == nil {
		err = confirmTUN(ctx, client, c, pid, true)
	}
	if err == nil || !replied {
		return err
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if withdraw := c.Withdraw(cleanup); withdraw != nil {
		return errors.Join(err, withdraw)
	}
	_, restore := client.ApplyPayload(cleanup, boot)
	if restore == nil {
		restore = confirmTUN(cleanup, client, c, pid, false)
	}
	if restore != nil {
		return fmt.Errorf("TUN activation failed and the previous proxy could not be confirmed: %w", errors.Join(err, restore))
	}
	return err
}

// A granted service always starts from boot.yaml with TUN off. A PUT with
// an empty body would silently revert a later generation to that file.
// Serialize every full reload of an active tunnel, including profile edits,
// because Mihomo can replace the interface and change its kernel index.
func (a *App) reloadNative(ctx context.Context, m manifest, pid int, raw []byte, request func([]byte) (bool, error)) (bool, error) {
	if raw == nil {
		current, deployed, err := a.readCurrent(ctx)
		if err != nil {
			return true, err
		}
		if current.ID != m.ID || !current.networkAdmin {
			return true, generationChanged()
		}
		raw = deployed.raw
	}
	if !m.TUN {
		return request(raw)
	}
	if pid <= 1 {
		status, err := a.Service.Inspect(ctx)
		if err != nil {
			return true, err
		}
		pid = status.PID
	}
	owner, err := tun.Current()
	if err != nil {
		return true, err
	}
	client := a.controllerClient(m, pid)
	if owner.PID != pid || owner.Instance != m.ID || owner.Service != a.Name {
		// A subscription refresh must not acquire TUN for a dormant policy.
		// Preserve a temporary GEO payload while restoring ordinary DNS.
		m.TUN = false
		ordinary, err := a.tunConfig(ctx, &m, raw)
		if err != nil {
			return true, err
		}
		off, err := mihomo.DormantTUN(raw, ordinary)
		if err != nil {
			return true, err
		}
		return request(off)
	}
	if !m.changedFamily {
		raw, err = a.resolveTUNConfig(ctx, m, raw)
		if err != nil {
			return true, err
		}
	}
	cfg, err := mihomo.ReadTUNConfig(raw)
	if err != nil {
		return true, err
	}
	c, err := a.networkFor(m.ID, "", m.tunIPv4Only)
	if err != nil {
		return true, err
	}
	if err := c.Lock(ctx, pid, "", cfg); err != nil {
		return true, err
	}
	defer c.Unlock()
	if err := c.Prepare(ctx); err != nil {
		return true, err
	}
	replied, err := request(raw)
	if err != nil {
		return replied, err
	}
	return replied, confirmTUN(ctx, client, c, pid, true)
}
