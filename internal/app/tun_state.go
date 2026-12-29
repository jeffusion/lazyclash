package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/service/tun"
	"github.com/nelvko/lazyclash/internal/store"
)

type tunFailure struct {
	PID        int
	Generation string
	Reason     string
}

// A failed cold activation is informational. Never persist source YAML,
// controller bodies, peer-provided error strings or subscription URLs.
func (a *App) saveTUNFailure(pid int, target string, cause error) error {
	path := filepath.Join(a.Home, "tun-status.json")
	raw, err := store.Read(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var busy *tun.OccupiedError
	if cause == nil || errors.As(cause, &busy) {
		// Occupancy comes from a live registry lookup. Saving a peer name
		// here would keep reporting a conflict after that peer released it.
		if raw == nil {
			return nil
		}
		return store.Remove(path, raw)
	}
	reason := ""
	var diagnostic *diag.Error
	if errors.As(cause, &diagnostic) {
		reason = diagnostic.Code
	}
	data, err := json.Marshal(tunFailure{pid, target, reason})
	if err != nil {
		return err
	}
	return store.Replace(path, data, raw, 0600)
}

// Only known codes have a presentation. Never render a free-form string
// from a stale status file or a message supplied by the controller.
func (f tunFailure) diagnostic() error {
	switch f.Reason {
	case "diagnostic.tun.missingDevice", "diagnostic.tun.deviceAccess":
		return diag.New("diagnostic.tun.restoreDevice", "Check that Mihomo can read and write /dev/net/tun before retrying TUN.")
	case "diagnostic.tun.tableInUse", "diagnostic.tun.ruleInUse", "diagnostic.tun.policyConflict", "diagnostic.tun.deviceConflict":
		return diag.New("diagnostic.tun.restoreConflict", "A device, route table or policy rule is in use. Check other VPNs before retrying TUN.")
	case "diagnostic.tun.dns":
		return diag.New("diagnostic.tun.restoreDNS", "Mihomo DNS was unavailable. Check DNS settings before retrying TUN.")
	case "diagnostic.tun.ipv6Unavailable":
		return diag.New("diagnostic.tun.ipv6Unavailable", "The configured TUN IPv6 addresses require IPv6 and a working IPv6 route.")
	}
	return diag.New("diagnostic.tun.restoreFailed", "TUN could not be restored. Check permissions, interfaces, routes and the core log.")
}

// The activation hook can run in another process. Use its reason only for
// that exact launch and generation, including before a failed grant rolls
// back. The name must come from the verified config, never from the error.
func (a *App) activationFailure(pid int, generation string, m manifest) error {
	raw, err := store.Read(filepath.Join(a.Home, "tun-status.json"))
	var f tunFailure
	if err != nil || json.Unmarshal(raw, &f) != nil || pid <= 1 || f.PID != pid || f.Generation != generation {
		return nil
	}
	if f.Reason == "diagnostic.tun.deviceConflict" {
		if data, err := a.readGenerationConfig(generation, m.SHA); err == nil {
			if cfg, err := mihomo.ReadTUNConfig(data); err == nil && mihomo.ValidDevice(cfg.Device) {
				return diag.New("diagnostic.tun.deviceConflict", "Network device %q is still present or in use.", cfg.Device)
			}
		}
	}
	return f.diagnostic()
}

func (a *App) describeTUN(out *Snapshot, m manifest) {
	if !out.Installed || !out.Capabilities.TUN.Supported {
		return
	}
	c, err := a.networkFor(m.ID, "", out.TUNIPv4Only)
	if err == nil {
		authErr := c.VerifyAuthorization()
		out.Capabilities.TUNAuthorized = authErr == nil
		if m.networkAdmin {
			err = authErr
		}
		if out.Capabilities.TUNAuthorized && out.Service.Active && a.hasLiveListeners() {
			uid, e := a.coreUID()
			if e == nil {
				e = tun.VerifyProcess(out.Service.PID, uid, true)
			}
			if e != nil {
				out.Capabilities.TUNAuthorized = false
				err = e
			}
		}
	}
	out.Capabilities.TUNNeedsRepair = m.networkAdmin && !out.Capabilities.TUNAuthorized
	if a.tunNetwork != nil {
		return
	}
	owner, ownerErr := tun.Current()
	if owner.PID != 0 {
		out.TUNOwner = &owner
		out.TUNOccupied = a.foreignTUN(owner, m.ID)
	}
	switch {
	case out.Capabilities.TUNNeedsRepair:
		if err == nil {
			err = diag.New("diagnostic.tun.repair", "The core no longer has the expected network permission. Check the installation and authorize TUN again.")
		}
	case ownerErr != nil:
		err = ownerErr
		out.TUNNetworkError = true
	case out.TUNOccupied && m.TUN:
		err = &tun.OccupiedError{Owner: owner}
	case m.TUN && out.Service.Active && out.TUNActual != nil && !*out.TUNActual:
		err = a.activationFailure(out.Service.PID, out.Generation, m)
	}
	if err != nil {
		out.TUNDiagnostic = err
		out.TUNError = err.Error()
	}
}
