package tun

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/process"
	"github.com/nelvko/lazyclash/internal/store"
)

const ownerDirectory = "/var/lib/lazyclash/owners"
const maxRecord = 16384

// The administration transaction creates a separate slot for each UID.
// Only the owner can publish to its slot and no user controls its parent.
func ensureOwnerDirectory(uid int) error {
	if err := trustedDir(ownerDirectory, true); err != nil {
		return err
	}
	path := filepath.Join(ownerDirectory, strconv.Itoa(uid))
	if err := os.Mkdir(path, 0755); err == nil {
		if err := os.Chmod(path, 0755); err != nil {
			return err
		}
		if err := os.Chown(path, uid, -1); err != nil {
			return err
		}
		return store.SyncDir(ownerDirectory)
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	return ownerSlot(path, uid)
}

func retireOwnerDirectory(uid int) error {
	if err := trustedDir(ownerDirectory, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return removeEmptySlot(ownerDirectory, uid)
}

// Never recurse into a user-writable directory. Unexpected contents may
// include evidence of an unfinished network operation in another namespace.
func removeEmptySlot(parent string, uid int) error {
	path := filepath.Join(parent, strconv.Itoa(uid))
	if err := unix.Rmdir(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cannot retire TUN ownership directory %s: %w", path, err)
	}
	return store.SyncDir(parent)
}

func ownerSlot(path string, uid int) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode().Perm() != 0755 || int(st.Sys().(*syscall.Stat_t).Uid) != uid {
		return fmt.Errorf("unsafe TUN coordination directory for UID %d", uid)
	}
	return nil
}

func localRegistry() (registry, error) {
	ns, err := process.NamespaceID(0, process.NetworkNamespace)
	if err != nil {
		return registry{}, err
	}
	pidNS, err := process.NamespaceID(0, process.PIDNamespace)
	if err != nil {
		return registry{}, err
	}
	boot, err := process.BootID()
	if err != nil {
		return registry{}, err
	}
	return registry{directory: ownerDirectory, namespace: ns, pidNamespace: pidNS, boot: boot}, nil
}

func (r registry) path(uid int) string {
	id := strings.TrimSuffix(strings.TrimPrefix(r.namespace, "net:["), "]")
	return filepath.Join(r.directory, strconv.Itoa(uid), "net-"+id+".json")
}

func (r registry) read(uid int) (Owner, []byte, error) {
	path := r.path(uid)
	if err := ownerSlot(filepath.Dir(path), uid); err != nil {
		// An interrupted first grant may have retired an empty slot
		// before the manager repeats the stop hook. No record remains.
		if errors.Is(err, os.ErrNotExist) {
			return Owner{}, nil, nil
		}
		return Owner{}, nil, err
	}
	// A peer controls its own entries. Never follow a symlink, wait on a
	// named pipe or allow a terminal to become our controlling terminal.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return Owner{}, nil, nil
	}
	if err != nil {
		return Owner{}, nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Owner{}, nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0644 || st.Size() > maxRecord || int(st.Sys().(*syscall.Stat_t).Uid) != uid {
		return Owner{}, nil, fmt.Errorf("unsafe TUN owner record for UID %d", uid)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil {
		return Owner{}, nil, err
	}
	var o Owner
	if int64(len(raw)) != st.Size() || json.Unmarshal(raw, &o) != nil || !o.valid() || o.UID != uid || o.Namespace != r.namespace {
		return Owner{}, nil, fmt.Errorf("invalid TUN ownership record for UID %d", uid)
	}
	return o, raw, nil
}

func (o Owner) valid() bool {
	return o.Identity.valid() && o.PID > 1 && o.PID <= math.MaxInt32 && o.StartTicks > 0 &&
		o.PIDNamespace != "" && o.Boot != "" && ValidOperation(o.Operation) &&
		(o.Phase == Preparing || o.Phase == Closing || o.Phase == Active && o.Index > 0 && o.Device != "") &&
		(o.InvocationHash == "" || hexDigest.MatchString(o.InvocationHash)) && o.Resources.valid() && (o.Previous == nil || o.Previous.valid())
}

func (p Resources) valid() bool {
	return p.Index >= 0 && (p.Device == "" || mihomo.ValidDevice(p.Device)) && p.Table >= 0 && p.Rule >= 0 && p.Fallback >= 0
}

func (r registry) alive(o Owner) (bool, error) {
	if o.PIDNamespace != r.pidNamespace {
		return false, diag.New("diagnostic.tun.pidNamespace", "Cannot verify the TUN owner from this PID namespace. Check the original instance before retrying.")
	}
	return o.matchProcess(process.ReadStat(o.PID))
}

func (o Owner) matchProcess(st process.Stat, err error) (bool, error) {
	// With hidepid=2, even an active owner's /proc entry can return ENOENT.
	// Signal 0 delivers nothing. It can distinguish a hidden PID from a
	// missing one, but never proves identity for local commit or cleanup.
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		switch unix.Kill(o.PID, 0) {
		case unix.ESRCH:
			return false, nil
		case nil, unix.EPERM:
			if o.UID != os.Geteuid() {
				return true, nil
			}
		}
	}
	if err != nil {
		return false, err
	}
	return st.State != 'Z' && st.State != 'X' && st.StartTicks == o.StartTicks, nil
}

func invocationHash(id string) string {
	if id == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
}

// The manager cannot inspect every possible native firewall backend from a
// user session. After an unclean exit the absence of routes alone does not
// prove that auto-redirect has gone away. Only the original stop hook has a
// wait result. A clean exit by a subsequent proxy cannot clear that claim.
func (o Owner) afterExit(completed string) error {
	if err := o.released(); err != nil {
		return err
	}
	if (o.Redirect || o.Previous != nil && o.Previous.Redirect) &&
		(completed == "" || o.InvocationHash != invocationHash(completed)) {
		return diag.New("diagnostic.tun.firewall", "Cannot confirm that TUN auto-redirect was released. An administrator must check the firewall and TUN ownership record.")
	}
	return nil
}

// Live owners include in-flight requests. A dead PID on its own never
// releases the namespace: the native listener can leave policy rules behind.
func (r registry) find() (Owner, error) {
	entries, err := os.ReadDir(r.directory)
	if errors.Is(err, os.ErrNotExist) {
		return Owner{}, nil
	}
	if err != nil {
		return Owner{}, err
	}
	var found Owner
	for _, entry := range entries {
		uid, err := parseUID(entry.Name())
		if err != nil {
			continue
		}
		o, raw, err := r.read(uid)
		if err != nil {
			return Owner{}, err
		}
		if raw == nil || o.Boot != r.boot {
			continue
		}
		live, err := r.alive(o)
		if err != nil {
			return o, err
		}
		if !live {
			if err := o.afterExit(""); err != nil {
				return o, &ResidualError{err}
			}
			continue
		}
		if found.PID != 0 {
			return o, errors.New("multiple TUN reservations require administrator review")
		}
		found = o
	}
	return found, nil
}

// Current is a read-only observation. A writer must always recheck while
// holding the network namespace descriptor.
func Current() (Owner, error) {
	r, err := localRegistry()
	if err != nil {
		return Owner{}, err
	}
	if err := trustedDir(r.directory, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Owner{}, nil
		}
		return Owner{}, err
	}
	return r.find()
}

func lockNamespace(ctx context.Context) (*os.File, error) {
	f, err := os.Open("/proc/self/ns/net")
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			f.Close()
			return nil, err
		}
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EINTR) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (c *Client) Unlock() {
	if c.lock != nil {
		c.lock.Close()
		c.lock = nil
	}
}

func (c *Client) publish(o Owner) error {
	if c.lock == nil {
		return errors.New("TUN operation lock required")
	}
	uid := os.Geteuid()
	old, raw, err := c.registry.read(uid)
	if err != nil {
		return err
	}
	if c.Owns(c.current) && c.current.PID != 0 && !reflect.DeepEqual(old, c.current) {
		return errors.New("TUN reservation changed during the operation")
	}
	if raw != nil && old.Boot == c.registry.boot && (!c.Owns(old) || old.PID != c.pid || old.StartTicks != c.current.StartTicks) {
		live, err := c.registry.alive(old)
		if err != nil {
			return err
		}
		if live {
			return &OccupiedError{old}
		}
		if err := old.afterExit(""); err != nil {
			return err
		}
	}
	if o.PID == 0 {
		if raw == nil {
			return nil
		}
		if err := store.Remove(c.registry.path(uid), raw); err != nil {
			return err
		}
	} else {
		if !o.valid() || !c.Owns(o) {
			return errors.New("invalid TUN reservation")
		}
		data, err := json.Marshal(o)
		if err != nil {
			return err
		}
		if err := store.ReplaceWithLimit(c.registry.path(uid), data, raw, 0644, maxRecord); err != nil {
			return err
		}
	}
	c.current = o
	return nil
}
