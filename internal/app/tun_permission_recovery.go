package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/service/tun"
	"github.com/nelvko/lazyclash/internal/store"
)

func (a *App) checkPermissionJournal(j permissionJournal, expected []byte) error {
	if _, err := readRecoveryJournal(filepath.Join(a.Home, permissionJournalName), expected); err != nil {
		return err
	}
	if err := a.checkGenerationJournals(permissionJournalName); err != nil {
		return err
	}
	if !tun.ValidOperation(j.Request.Operation) || j.Request.Size != 0 || j.Request.Recover || j.Request.Service != a.Name || !service.ValidInstanceID(j.Request.Instance) ||
		j.Old == j.New || j.Before != (j.Request.Previous != "") || j.After == j.Request.Revoke || j.Before != j.After && os.Geteuid() != 0 && j.PlainIdentity == "" || !j.Before && !j.After || j.Removing && j.After ||
		j.Phase != "requested" && j.Phase != "staged" && j.Phase != "verified" {
		return generationChanged()
	}
	base := filepath.Join(a.Home, "installation")
	record, err := service.ReadInstance(base)
	if err != nil || record.ID != j.Request.Instance || record.Backend != a.backendName() ||
		record.Network != j.Before && record.Network != j.After {
		return errors.Join(err, generationChanged())
	}
	target, err := os.Readlink(filepath.Join(base, "current"))
	if err != nil || target != j.Old && target != j.New {
		return errors.Join(err, generationChanged())
	}
	for name, guard := range map[string]string{j.Old: j.OldGuard, j.New: j.NewGuard} {
		got, err := a.generationGuard(name)
		if err != nil || got != guard {
			return errors.Join(err, generationChanged())
		}
		raw, err := store.Read(filepath.Join(base, name, "manifest.json"))
		var m manifest
		if err != nil || json.Unmarshal(raw, &m) != nil || m.ID != record.ID || m.Backend != record.Backend {
			return generationChanged()
		}
		if name == j.New {
			if a.tunApproval(m) != j.Request.Approval || !j.After && m.TUN || !j.Before && !m.TUN {
				return generationChanged()
			}
		} else if j.Before && m.BinarySHA != j.Request.Previous || j.Before != j.After && a.tunApproval(m) != j.Request.Approval {
			// A grant or revocation keeps the same image. Only an approved
			// replacement transaction can change the executable digest.
			return generationChanged()
		}
	}
	return nil
}

func (a *App) setNetworkRegistration(ctx context.Context, j permissionJournal, enabled bool) error {
	base := filepath.Join(a.Home, "installation")
	path := filepath.Join(base, service.InstanceFile)
	raw, err := store.Read(path)
	if err != nil {
		return err
	}
	var record service.InstanceRecord
	if json.Unmarshal(raw, &record) != nil || record.ID != j.Request.Instance || record.Backend != a.backendName() ||
		record.Network != j.Before && record.Network != j.After {
		return generationChanged()
	}
	if record.Network != enabled {
		record.Network = enabled
		next, _ := json.Marshal(record)
		if err := store.Replace(path, next, raw, 0600); err != nil {
			return err
		}
	}
	if s, ok := a.Service.(*service.Systemd); ok && j.Before != j.After {
		if err := s.SetNetwork(ctx, enabled); err != nil {
			return err
		}
	}
	return a.verifyService(ctx)
}

func (a *App) recoverPermission(ctx context.Context, expected []byte) error {
	return a.resolvePermission(ctx, expected, false)
}

// RecoverTUNPermission is the only entry that can ask sudo to finish
// interrupted root-side staging. Normal startup and doctor remain unprivileged.
func (a *App) RecoverTUNPermission(ctx context.Context) error {
	return a.withInstanceLocks(ctx, func(bool) error {
		return a.resolvePermission(ctx, nil, true)
	})
}

func (a *App) resolvePermission(ctx context.Context, expected []byte, allowPrompt bool) error {
	path := filepath.Join(a.Home, permissionJournalName)
	raw, err := readRecoveryJournal(path, expected)
	if errors.Is(err, os.ErrNotExist) && expected == nil {
		return nil
	}
	if err != nil {
		return err
	}
	var j permissionJournal
	if err := json.Unmarshal(raw, &j); err != nil {
		return generationChanged()
	}
	if err := a.checkPermissionJournal(j, raw); err != nil {
		return err
	}
	resumeGrant := false
	if uid := os.Geteuid(); uid != 0 {
		if pending, err := tun.PendingApproval(uid); err != nil {
			return err
		} else if pending {
			if !allowPrompt {
				return tun.PendingApprovalError()
			}
			// An interrupted first grant may still own the network. Release
			// that launch before the administrator retires its UID slot. The
			// protected journal alone determines whether the grant committed.
			if !j.Before && j.Phase != "requested" {
				status, err := a.stopPermissionReplacement(ctx, j)
				if err != nil {
					return err
				}
				resumeGrant = j.Active && !status.Active
			}
			if err := j.Request.RecoverStaging(ctx); err != nil {
				return err
			}
			if err := a.checkPermissionJournal(j, raw); err != nil {
				return err
			}
		}
	}
	if j.Phase == "requested" {
		// No manager command is possible before the staged marker.
		return a.finishPermission(j, raw, false)
	}
	committed := j.Phase == "verified"
	if os.Geteuid() != 0 {
		published, err := j.Request.Published(os.Geteuid())
		if err != nil {
			return err
		}
		if published && !committed {
			return errors.New("a protected network transaction needs administrator review")
		}
		committed = committed && published
	}
	if committed {
		if resumeGrant {
			if err := a.resumePermission(ctx, j, false); err != nil {
				return err
			}
		}
		return a.finishPermission(j, raw, true)
	}
	status, err := a.stopPermissionReplacement(ctx, j)
	if err != nil {
		return err
	}
	if err := a.setNetworkRegistration(ctx, j, j.Before); err != nil {
		return err
	}
	current := filepath.Join(a.Home, "installation", "current")
	target, err := os.Readlink(current)
	if err != nil {
		return err
	}
	if target == j.New {
		if err := store.Switch(current, j.Old, j.New); err != nil {
			return err
		}
	} else if target != j.Old {
		return generationChanged()
	}
	if err := a.resumePermission(ctx, j, status.Active); err != nil {
		return err
	}
	return a.finishPermission(j, raw, false)
}

// Stop only the new launch. The old core may still be serving requests if
// the manager failed before restarting, or sudo was cancelled.
func (a *App) stopPermissionReplacement(ctx context.Context, j permissionJournal) (service.Status, error) {
	if err := a.requireService(); err != nil {
		return service.Status{}, err
	}
	status, err := a.Service.Inspect(ctx)
	if err != nil {
		return service.Status{}, err
	}
	if serviceChanging(status) || status.Active && (!j.Active || j.Process != profileProcess(status)) {
		// Restart=on-failure may have queued another activation between
		// a failed first launch and rollback. Fence it before republishing.
		if err := a.verifyService(ctx); err != nil {
			return service.Status{}, err
		}
		if err := a.Service.Action(ctx, "stop"); err != nil {
			return service.Status{}, err
		}
		status, err = a.Service.Inspect(ctx)
		if err != nil || !serviceStopped(status) {
			return service.Status{}, errors.Join(err, errors.New("could not confirm that the replacement core exited"))
		}
	}
	return status, nil
}

func (a *App) resumePermission(ctx context.Context, j permissionJournal, active bool) error {
	m, _, err := a.load()
	if err != nil {
		return err
	}
	if j.Active && !active {
		// A separate emergency Stop may have run while the previous
		// permission transaction was waiting for administrator recovery.
		stopped, err := a.stopIntent()
		if err != nil {
			return err
		}
		intent, _, err := a.loadRuntimeRecord(m)
		if err != nil && stopped == nil {
			return err
		}
		if stopped == nil && (!intent.Desired.Known || intent.Desired.Running) {
			if err := a.Service.Action(ctx, "start"); err != nil {
				return err
			}
			if err := a.waitReady(ctx, m); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *App) finishPermission(j permissionJournal, raw []byte, commit bool) error {
	if err := a.checkPermissionJournal(j, raw); err != nil {
		return err
	}
	target, network := j.Old, j.Before
	if commit {
		target, network = j.New, j.After
	}
	if err := a.checkGenerationOwner(target, permissionJournalName); err != nil {
		return err
	}
	base := filepath.Join(a.Home, "installation")
	record, err := service.ReadInstance(base)
	if err != nil || record.Network != network {
		return errors.Join(err, generationChanged())
	}
	if os.Geteuid() != 0 && network && j.Before != j.After {
		// Either the old plain binary was superseded by a grant, or the
		// unprivileged copy prepared for revocation is no longer required.
		if err := removePlainCore(filepath.Join(base, "mihomo"), j.Request.SHA256, j.PlainIdentity); err != nil {
			return err
		}
	}
	if !network && j.Phase != "requested" {
		boot := service.BootPath(base)
		data, err := store.Read(boot)
		if err == nil {
			if err := store.Remove(boot, data); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := a.saveTUNFailure(0, "", nil); err != nil {
			return err
		}
	}
	return store.Remove(filepath.Join(a.Home, permissionJournalName), raw)
}

func removePlainCore(path, want, identity string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if removalIdentity(info) != identity {
		return errors.New("ordinary core path was replaced during network authorization")
	}
	if err := mihomo.SafeExecutable(path); err != nil {
		return err
	}
	sum, err := fileDigest(path)
	if err != nil || sum != want {
		return errors.Join(err, errors.New("plain core changed during network authorization"))
	}
	now, err := os.Lstat(path)
	if err != nil || !os.SameFile(now, info) {
		return errors.Join(err, generationChanged())
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	return store.SyncDir(filepath.Dir(path))
}
