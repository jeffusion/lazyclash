package tun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/service/internal/syscmd"
	"github.com/nelvko/lazyclash/internal/store"
)

// The root-side journal is independent of the user's generation journal.
// Only the foreground sudo invocation may exchange or retire these inodes.
type protectedChange struct {
	Request Change
	Account string
	Old     receipt
}

func stagingDir(uid int) string {
	return filepath.Join(mihomo.ProtectedCores, ".transaction-"+strconv.Itoa(uid))
}

func PendingApproval(uid int) (bool, error) {
	if uid < 1 {
		return false, nil
	}
	err := trustedDir(stagingDir(uid), false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func reserveStaging(uid int, create bool) (*os.File, error) {
	work := stagingDir(uid)
	if create {
		if err := os.Mkdir(work, 0700); err != nil {
			if errors.Is(err, os.ErrExist) {
				return nil, PendingApprovalError()
			}
			return nil, err
		}
	}
	if err := trustedDir(work, false); err != nil {
		return nil, err
	}
	f, err := os.Open(work)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.Join(PendingApprovalError(), err)
	}
	got, statErr := f.Stat()
	current, err := os.Lstat(work)
	if statErr != nil || err != nil || !os.SameFile(got, current) || current.Mode().Perm() != 0700 {
		f.Close()
		return nil, errors.New("protected staging directory changed")
	}
	return f, nil
}

// Write a new file inside the private staging directory. The whole directory
// is published only after all of its files and the parent are durable.
func writeStagedFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

func (p protectedChange) record(work string) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	partial := filepath.Join(work, "writing")
	if err := writeStagedFile(partial, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(partial, filepath.Join(work, "pending")); err != nil {
		return err
	}
	return errors.Join(store.SyncDir(work), store.SyncDir(mihomo.ProtectedCores))
}

func (p protectedChange) swap(uid int, forward bool) error {
	work := stagingDir(uid)
	from, to := filepath.Join(work, "core"), filepath.Dir(mihomo.ProtectedCore(uid))
	mode := uint(unix.RENAME_NOREPLACE)
	if !p.Request.Revoke && p.Request.Previous != "" {
		mode = unix.RENAME_EXCHANGE
	} else if p.Request.Revoke == forward {
		from, to = to, from
	}
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, mode)
}

// Leave the root marker in place on any error. In particular the old inode
// must have lost its capability before the transaction can be called complete.
func retireStaging(uid int) error {
	work := stagingDir(uid)
	if err := retireCandidate(filepath.Join(work, "core")); err != nil {
		return err
	}
	// The private transaction directory serializes grants for this UID.
	// Once revoked (or a first grant rolled back), an account must no
	// longer have a writable slot in the global ownership registry.
	if _, err := os.Lstat(filepath.Dir(mihomo.ProtectedCore(uid))); errors.Is(err, os.ErrNotExist) {
		if err := retireOwnerDirectory(uid); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := store.SyncDir(work); err != nil {
		return err
	}
	for _, name := range []string{"writing", "pending", "committed"} {
		path := filepath.Join(work, name)
		if err := trustedFile(path, false); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	if err := os.Remove(work); err != nil {
		return err
	}
	return store.SyncDir(mihomo.ProtectedCores)
}

func (p protectedChange) published(current receipt) (bool, error) {
	target := receipt{p.Request.Approval, p.Account, p.Request.Operation}
	if p.Request.Revoke {
		target = receipt{}
	}
	switch current {
	case p.Old:
		return false, nil
	case target:
		return true, nil
	default:
		return false, errors.New("protected core changed outside this transaction")
	}
}

// Recovery cannot supply an image, choose a directory, issue a new grant or
// decide which side wins. That decision is already recorded under root.
func (r Change) RecoverStaging(ctx context.Context) error {
	if os.Geteuid() == 0 || !r.Identity.valid() || !ValidOperation(r.Operation) {
		return errors.New("invalid user network authorization recovery")
	}
	sudo, err := syscmd.LookPath("sudo")
	if err != nil {
		return err
	}
	r.recoveryRequest()
	cmd, err := r.approvalCommand(ctx, sudo)
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	return AuthorizationError(cmd.Run())
}

func (r *Change) recoveryRequest() {
	r.Recover = true
	r.Size = 0
}

func (r Change) recoverStaging(uid int) error {
	f, err := reserveStaging(uid, false)
	if err != nil {
		return err
	}
	defer f.Close()
	work := stagingDir(uid)
	var p protectedChange
	committed := false
	path := filepath.Join(work, "pending")
	if err := trustedFile(path, false); errors.Is(err, os.ErrNotExist) {
		committed, path = true, filepath.Join(work, "committed")
		if err := trustedFile(path, false); errors.Is(err, os.ErrNotExist) {
			// Neither a candidate nor a backup may exist without a marker.
			if _, err := os.Lstat(filepath.Join(work, "core")); !errors.Is(err, os.ErrNotExist) {
				return errors.New("unidentified protected TUN backup, manual inspection required")
			}
			return retireStaging(uid)
		} else if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	data, err := store.Read(path)
	if err != nil || json.Unmarshal(data, &p) != nil || !p.Request.valid() {
		return errors.Join(err, errors.New("invalid root network authorization record"))
	}
	expected := p.Request
	expected.recoveryRequest()
	id, err := account(uid)
	if err != nil || expected != r || id != p.Account {
		return errors.New("network approval does not belong to this account or transaction")
	}
	current, err := receiptFor(uid)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(filepath.Dir(mihomo.ProtectedCore(uid))); !errors.Is(err, os.ErrNotExist) {
			return errors.New("protected installation has no approval receipt")
		}
		current = receipt{}
	} else if err != nil {
		return err
	}
	published, err := p.published(current)
	if err != nil {
		return err
	}
	if !published && committed {
		return errors.New("committed network approval is missing")
	}
	if published && !committed {
		if p.Request.Previous != "" {
			backup, err := receiptAt(uid, filepath.Join(work, "core"))
			if err != nil || backup != p.Old {
				return errors.New("cannot verify previous protected core")
			}
		}
		if err := p.swap(uid, false); err != nil {
			return fmt.Errorf("restore protected core: %w", err)
		}
	}
	if err := errors.Join(store.SyncDir(work), store.SyncDir(mihomo.ProtectedCores)); err != nil {
		return err
	}
	return retireStaging(uid)
}
