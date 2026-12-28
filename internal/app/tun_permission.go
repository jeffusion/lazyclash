package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/service"
	"github.com/nelvko/lazyclash/internal/service/tun"
	"github.com/nelvko/lazyclash/internal/store"
)

type permissionJournal struct {
	Old, New           string
	OldGuard, NewGuard string
	PlainIdentity      string
	Before, After      bool
	Active, Removing   bool
	Process            reloadProcess
	Request            tun.Change
	Phase              string
}

// TUNAuthorization is a foreground use case. The TUI lends its controlling
// terminal for this entire operation. Passwords never enter application state.
func (a *App) TUNAuthorization(ctx context.Context, revoke bool, review TUNReview) error {
	if !a.serviceCapabilities().TUN.Supported {
		return errors.New("network authorization requires Linux")
	}
	return a.locked(ctx, func() error {
		m, base, status, err := a.loadManaged(ctx)
		if err != nil {
			return err
		}
		if err := a.checkTUNReview(review, m, base.target, status); err != nil {
			return err
		}
		if (review.Authorized || review.NeedsRepair) != m.networkAdmin || revoke && !m.networkAdmin || !revoke && review.Authorized {
			return errors.New("network authorization changed. Review the current installation")
		}
		return a.changePermission(ctx, m, base, status, revoke, false)
	})
}

func (a *App) changePermission(ctx context.Context, m manifest, base deployedConfig, status service.Status, revoke, removing bool) error {
	if serviceChanging(status) || !status.Active && !serviceStopped(status) {
		return errors.New("service state is changing")
	}
	if !revoke && a.hasLiveListeners() {
		if err := tun.CheckDevice(); err != nil {
			return err
		}
	}
	if !revoke && status.Active {
		owner, err := tun.Current()
		if err != nil {
			return err
		}
		if a.foreignTUN(owner, m.ID) {
			return &tun.OccupiedError{Owner: owner}
		}
	}
	next := m
	next.networkAdmin = !revoke
	next.TUN = !revoke
	next.tunIPv4Only = next.TUN && a.detectTUNIPv4Only(ctx, m)
	cfg, err := a.tunConfig(ctx, &next, base.raw)
	if err != nil {
		return err
	}
	bin, _, _ := a.paths()
	if m.networkAdmin && os.Geteuid() != 0 {
		// A plain copy also permits revocation after a lost xattr. Never
		// probe a damaged file-capability executable directly.
		dir, err := os.MkdirTemp(a.Home, ".permission-probe-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		copyPath := filepath.Join(dir, "mihomo")
		if err := copyBinary(ctx, bin, copyPath); err != nil {
			return err
		}
		bin = copyPath
	}
	sum, err := fileDigestContext(ctx, bin)
	if err != nil || sum != m.BinarySHA {
		return errors.Join(err, errors.New("Mihomo changed before authorization"))
	}
	version, err := a.binaryVersion(ctx, bin)
	if err != nil || version != m.Version {
		return errors.Join(err, errors.New("cannot confirm the installed Mihomo version"))
	}
	candidate, err := a.prepareGeoCandidate(ctx, bin, cfg)
	if err != nil {
		return err
	}
	defer candidate.Close()
	if candidate.filesChanged() {
		if err := a.validateGeoCandidateConfig(ctx, bin, base.raw, candidate); err != nil {
			return err
		}
		if err := a.publishPreparedGeo(ctx, base.target, m, base.raw, status, candidate); err != nil {
			return err
		}
		m, base, status, err = a.loadManaged(ctx)
		if err != nil {
			return err
		}
		next.GeoSources = m.GeoSources
	}
	return a.publishPermission(ctx, m, next, base, cfg, bin, status, removing)
}

// The privileged side owns only the protected core directory. User files,
// generation publication, service changes and readiness remain in this
// transaction, which can also be resumed without running sudo again.
func (a *App) publishPermission(ctx context.Context, old, next manifest, base deployedConfig, cfg []byte, source string, status service.Status, removing bool) (result error) {
	allowOccupied := old.networkAdmin && next.networkAdmin && a.dormantUpgrade(ctx, old, status)
	tx, err := a.stageApply(base.target, next, cfg, nil)
	if err != nil {
		return err
	}
	defer tx.discard()
	if err := a.checkGenerationOwner(tx.Old, ""); err != nil {
		return err
	}
	req := tun.Change{Approval: a.tunApproval(next), Operation: tun.NewOperation(), Revoke: !next.networkAdmin}
	if old.networkAdmin {
		req.Previous = old.BinarySHA
	}
	j := permissionJournal{Old: tx.Old, New: tx.New, OldGuard: tx.OldGuard, NewGuard: tx.NewGuard, Before: old.networkAdmin, After: next.networkAdmin, Active: status.Active, Process: profileProcess(status), Request: req, Removing: removing, Phase: "requested"}
	if j.Before != j.After && os.Geteuid() != 0 {
		// Bind cleanup to this installation's original binary on grant and
		// to the verified, private probe copy on revoke. A same-byte file
		// already at the destination must never be treated as our own.
		info, err := os.Lstat(source)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return generationChanged()
		}
		j.PlainIdentity = removalIdentity(info)
		if req.Revoke {
			ordinary := service.BinaryPath(filepath.Dir(tx.current), false)
			if _, err := os.Lstat(ordinary); !errors.Is(err, os.ErrNotExist) {
				return errors.Join(err, errors.New("ordinary core path is already occupied"))
			}
		}
	}
	path := filepath.Join(a.Home, permissionJournalName)
	save := func(phase string) error {
		j.Phase = phase
		raw, err := json.Marshal(j)
		if err != nil {
			return err
		}
		if err := store.Replace(path, raw, tx.raw, 0600); err != nil {
			return err
		}
		tx.adoptJournal(permissionJournalName, raw)
		return nil
	}
	if err := save("requested"); err != nil {
		return err
	}
	var permission tun.Permission
	defer func() {
		if result == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if permission != nil {
			// A failed readiness check can follow a successful activation.
			// Keep the image and ownership slot available to the stop hook.
			if j.Phase != "requested" {
				stopErr := a.checkPermissionJournal(j, tx.raw)
				if stopErr == nil {
					_, stopErr = a.stopPermissionReplacement(cleanup, j)
				}
				result = errors.Join(result, stopErr)
			}
			result = errors.Join(result, permission.Finish(false))
		}
		if err := a.recoverPermission(cleanup, tx.raw); err != nil {
			result = errors.Join(result, fmt.Errorf("network authorization recovery remains pending: %w", err))
			return
		}
		tx.retain = false
	}()
	if req.Revoke && os.Geteuid() != 0 {
		ordinary := service.BinaryPath(filepath.Dir(tx.current), false)
		// Both paths are on the instance filesystem. Link publishes the
		// already verified copy atomically and refuses an occupied path.
		if err := os.Link(source, ordinary); err != nil {
			return err
		}
		if err := store.SyncDir(filepath.Dir(ordinary)); err != nil {
			return err
		}
	}
	permission, err = beginPermission(ctx, req, source)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.checkProfileProcess(ctx, status); err != nil {
		return err
	}
	if err := a.checkPermissionJournal(j, tx.raw); err != nil {
		return err
	}
	if err := save("staged"); err != nil {
		return err
	}
	if status.Active {
		if err := a.Service.Action(ctx, "stop"); err != nil {
			return err
		}
		stopped, err := a.Service.Inspect(ctx)
		if err != nil || !serviceStopped(stopped) {
			return errors.Join(err, errors.New("cannot confirm that the old core exited"))
		}
	}
	if old.networkAdmin {
		c, err := a.networkFor(old.ID, "", old.tunIPv4Only)
		if err != nil {
			return err
		}
		if err := c.Cleanup(ctx, ""); err != nil {
			return err
		}
	}
	if err := a.setNetworkRegistration(ctx, j, j.After); err != nil {
		return err
	}
	if err := tx.publish(); err != nil {
		return err
	}
	confirmed, _, err := a.load()
	if err != nil {
		return err
	}
	if confirmed.networkAdmin != next.networkAdmin || confirmed.BinarySHA != next.BinarySHA {
		return generationChanged()
	}
	if next.networkAdmin && os.Geteuid() != 0 {
		if err := req.Approval.Check(os.Geteuid()); err != nil {
			return err
		}
	}
	if removing {
		// Check every removal prerequisite while the exact protected file
		// and the old generation are still available for rollback. A later
		// unlink still requires the full, fresh stopped service receipt.
		stopped, err := a.verifiedStatus(ctx)
		if err != nil || !serviceStopped(stopped) {
			return errors.Join(err, removalStateUnknown())
		}
		registration, err := a.Service.Registration()
		if err != nil || registration.Identity == "" {
			return errors.Join(err, removalChanged())
		}
		if _, err := a.inspectRemoval(ctx, confirmed, registration, true); err != nil {
			return err
		}
	} else if status.Active {
		if err := a.Service.Action(ctx, "start"); err != nil {
			return err
		}
		if err := a.confirmPermission(ctx, confirmed, tx.New, allowOccupied); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.checkPermissionJournal(j, tx.raw); err != nil {
		return err
	}
	if err := a.checkGenerationOwner(tx.New, permissionJournalName); err != nil {
		return err
	}
	if err := save("verified"); err != nil {
		return err
	}
	err = permission.Finish(true)
	permission = nil
	if err != nil {
		return err
	}
	if err := a.finishPermission(j, tx.raw, true); err != nil {
		return err
	}
	a.retainGenerations(tx.Old, tx.files)
	return nil
}

// Only an already dormant policy may stay dormant on an upgrade. Both
// observations require a different live owner, not a failed activation.
func (a *App) dormantUpgrade(ctx context.Context, m manifest, status service.Status) bool {
	if !m.TUN || !status.Active {
		return false
	}
	owner, err := tun.Current()
	if err != nil || !a.foreignTUN(owner, m.ID) || owner.Phase != tun.Active {
		return false
	}
	cfg, err := a.controllerClient(m, status.PID).Configuration(ctx)
	return err == nil && !cfg.TUN
}

func (a *App) foreignTUN(o tun.Owner, id string) bool {
	return o.PID != 0 && (o.UID != os.Geteuid() || o.Instance != id || o.Service != a.Name)
}

func (a *App) confirmPermission(ctx context.Context, m manifest, generation string, allowOccupied bool) error {
	if err := a.waitReady(ctx, m); err != nil {
		return err
	}
	status, err := a.verifiedStatus(ctx)
	if err != nil {
		return err
	}
	uid, err := a.coreUID()
	if err != nil {
		return err
	}
	if err := tun.VerifyProcess(status.PID, uid, m.networkAdmin); err != nil {
		return err
	}
	client := a.controllerClient(m, status.PID)
	version, err := client.Version(ctx)
	if err != nil || mihomo.CompareVersions(version, m.Version, mihomo.ChannelStable) != mihomo.UpdateCurrent {
		return errors.Join(err, errors.New("cannot confirm the authorized core version"))
	}
	cfg, err := client.Configuration(ctx)
	if err != nil {
		return err
	}
	if cfg.TUN != m.TUN {
		if m.TUN {
			if owner, e := tun.Current(); e != nil {
				return e
			} else if a.foreignTUN(owner, m.ID) {
				if allowOccupied && owner.Phase == tun.Active {
					return nil
				}
				return &tun.OccupiedError{Owner: owner}
			}
			if cause := a.activationFailure(status.PID, generation, m); cause != nil {
				return cause
			}
		}
		return diag.New("diagnostic.tun.listener", "Mihomo did not change its TUN listener. Check device conflicts, permissions and the core log.")
	}
	if m.TUN {
		c, err := a.networkFor(m.ID, "", m.tunIPv4Only)
		if err != nil {
			return err
		}
		active, err := c.Active(ctx, status.PID, cfg.TUNConfig)
		if err != nil || !active {
			return errors.Join(err, errors.New("cannot confirm the native TUN listener"))
		}
	}
	return nil
}

func beginPermission(ctx context.Context, req tun.Change, source string) (permission tun.Permission, err error) {
	begin := func() error {
		var err error
		permission, err = req.Begin(ctx, source)
		return err
	}
	if ask, ok := ctx.Value(permissionPromptKey{}).(func(func() error) error); ok {
		err = ask(begin)
	} else {
		err = begin()
	}
	return permission, err
}

type permissionPromptKey struct{}

// WithPermissionPrompt allows a frontend to suspend rendering only while
// an administrator command needs the controlling terminal.
func WithPermissionPrompt(ctx context.Context, ask func(func() error) error) context.Context {
	return context.WithValue(ctx, permissionPromptKey{}, ask)
}
