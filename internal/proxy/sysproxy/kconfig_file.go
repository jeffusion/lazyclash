package sysproxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/store"
)

const maxKConfigSize = 1 << 20

var errKCommit = errors.New("kioslaverc may have changed. Check the Plasma proxy settings before retrying")

// Paths are ordered from lowest priority to the writable user file.
type kconfigPaths []string

func plasmaPaths(config, search string) (kconfigPaths, error) {
	if search == "" {
		search = "/etc/xdg"
	}
	dirs := filepath.SplitList(search)
	for i, dir := range dirs {
		dirs[i] = strings.TrimSuffix(dir, "/")
	}
	// A shell may have dropped an administrator's settings or Plasma's
	// defaults. Avoid overriding a policy hidden by that shell's search path.
	for _, dir := range []string{"/etc/xdg", filepath.Join(config, "kdedefaults")} {
		if !slices.Contains(dirs, dir) {
			if _, err := os.Lstat(filepath.Join(dir, "kioslaverc")); !errors.Is(err, os.ErrNotExist) {
				return nil, errKConfig
			}
		}
	}
	var paths kconfigPaths
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == config {
			return nil, errKConfig
		}
		paths = append(paths, filepath.Join(dir, "kioslaverc"))
	}
	slices.Reverse(paths)
	return append(paths, filepath.Join(config, "kioslaverc")), nil
}

type layer struct {
	path string
	info os.FileInfo
	data []byte
}

func readLayer(path string, local bool) (layer, error) {
	l := layer{path: path}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil || !info.Mode().IsRegular() || local && !writableConfig(path, info) {
		return l, errKConfig
	}
	if local && hasACL(path, "access") {
		return l, errACL
	}
	l.info = info
	l.data, err = store.ReadObserved(path, info, maxKConfigSize)
	if err != nil {
		return l, errKConfig
	}
	return l, nil
}

type plasmaFile struct {
	layers   []layer
	local    kconfig
	settings snapshot
}

func (paths kconfigPaths) read() (plasmaFile, error) {
	var f plasmaFile
	dir := filepath.Dir(paths[len(paths)-1])
	if !ownedPath(dir, os.ModeDir, os.Getuid()) || unix.Access(dir, unix.W_OK|unix.X_OK) != nil {
		return f, errKConfig
	}
	if hasACL(dir, "default") {
		return f, errACL
	}
	f.settings = snapshot{}
	for _, key := range plasmaKeys {
		f.settings[key] = field{"", false}
	}
	f.settings["ProxyType"], f.settings["ReversedException"] = field{"0", false}, field{"false", false}
	for i, path := range paths {
		local := i == len(paths)-1
		l, err := readLayer(path, local)
		if err != nil {
			return f, err
		}
		d, err := parseKConfig(l.data)
		if err != nil {
			return f, err
		}
		for key, value := range d.values {
			f.settings[key] = field{value, local}
		}
		f.layers = append(f.layers, l)
		if local {
			f.local = d
			f.settings[plasmaLayout] = field{d.layout(l.data), false}
		}
	}
	return f, nil
}

// KConfig writers cooperate through QLockFile. Other editors may ignore it.
// Recheck every layer and the actual directory entry just before publication.
func (f plasmaFile) unchanged() error {
	for i, old := range f.layers {
		now, err := readLayer(old.path, i == len(f.layers)-1)
		if err != nil || (now.info == nil) != (old.info == nil) || !bytes.Equal(now.data, old.data) ||
			old.info != nil && (!os.SameFile(now.info, old.info) || now.info.Mode() != old.info.Mode() || !now.info.ModTime().Equal(old.info.ModTime())) {
			return errChanged
		}
	}
	return nil
}

func (paths kconfigPaths) access(ctx context.Context, c *change) (snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c != nil {
		unlock, err := lockKConfig(paths[len(paths)-1] + ".lock")
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	f, err := paths.read()
	if err != nil {
		return nil, err
	}
	if c == nil {
		return f.settings, f.unchanged()
	}
	if !reflect.DeepEqual(f.settings, c.Before) {
		return f.settings, errChanged
	}
	return nil, f.publish(ctx, c.After)
}

func (f plasmaFile) publish(ctx context.Context, after snapshot) error {
	l := f.layers[len(f.layers)-1]
	data := f.local.render(after)
	if len(data) > maxKConfigSize {
		return errKConfig
	}
	dir := filepath.Dir(l.path)
	mode := os.FileMode(0600)
	if l.info != nil {
		mode = l.info.Mode().Perm()
	}
	// Preserve files created, chmod'ed or reformatted by someone else.
	empty := kconfig{group: -1}
	remove := after[plasmaLayout].Value == "absent" && len(data) == 0 && mode == 0600 && bytes.Equal(l.data, empty.render(f.settings))
	var tmp string
	if !remove {
		file, err := os.CreateTemp(dir, ".kioslaverc-*")
		if err != nil {
			return errKConfig
		}
		tmp = file.Name()
		defer os.Remove(tmp)
		// Preserve the original readers. A replacement normally inherits
		// the process or directory group, which can be different.
		if l.info != nil && mode&0070 != 0 {
			err = file.Chown(-1, int(l.info.Sys().(*syscall.Stat_t).Gid))
		}
		if err == nil {
			_, err = file.Write(data)
		}
		if err == nil {
			err = file.Chmod(mode)
		}
		// libproxy 0.4 compares whole-second mtimes. Distinguish rapid
		// replacements without sleeping while holding both locks.
		if now := time.Now(); err == nil && l.info != nil && l.info.ModTime().Unix() == now.Unix() {
			err = os.Chtimes(tmp, now, now.Add(-time.Second))
		}
		if err == nil {
			err = file.Sync()
		}
		if errors.Join(err, file.Close()) != nil {
			return errKConfig
		}
	}
	if err := f.unchanged(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	switch {
	case remove:
		err = os.Remove(l.path)
	case l.info == nil:
		err = renameNewConfig(tmp, l.path)
		if err == unix.ENOSYS || err == unix.EINVAL || err == unix.ENOTSUP {
			// Older filesystems have no RENAME_NOREPLACE. Keep exclusive
			// creation and unlink the staging name before the directory sync.
			err = os.Link(tmp, l.path)
			if err == nil && os.Remove(tmp) != nil {
				return errKCommit
			}
		}
	default:
		err = os.Rename(tmp, l.path)
	}
	if err != nil {
		return errKConfig
	}
	// Once published, a failed directory sync must keep the staged journal.
	if err := store.SyncDir(dir); err != nil {
		return errKCommit
	}
	return nil
}

// Qt 5/6 QLockFile uses exclusive creation, flock and five newline-separated
// fields. Publish the metadata and lock together. Only reclaim a lock marked
// by this component and no longer held by a live writer.
func lockKConfig(path string) (func(), error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".kioslaverc-lock-*")
	if err != nil {
		return nil, errKConfig
	}
	defer os.Remove(file.Name())
	hostname, _ := os.Hostname()
	exe, _ := os.Executable()
	machine, _ := os.ReadFile("/etc/machine-id")
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	id := fmt.Sprintf("%d\n%s\n%s\n%s\n%s\nlazyclash\n", os.Getpid(), filepath.Base(exe), hostname, bytes.TrimSpace(machine), bytes.TrimSpace(boot))
	if _, err = file.WriteString(id); err != nil || unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		file.Close()
		return nil, errKConfig
	}
	if err = os.Link(file.Name(), path); errors.Is(err, os.ErrExist) && staleLock(path, hostname) {
		err = os.Link(file.Name(), path)
	}
	if err != nil {
		file.Close()
		if errors.Is(err, os.ErrExist) {
			return nil, errLocked
		}
		return nil, errKConfig
	}
	return func() {
		unlinkLock(file, path)
		file.Close()
	}, nil
}

func staleLock(path, hostname string) bool {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	if unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return false
	}
	info, err := file.Stat()
	if err != nil || !owned(info, 0, os.Getuid()) || info.Size() > 4096 {
		return false
	}
	data := make([]byte, info.Size())
	if n, err := file.Read(data); err != nil || n != len(data) {
		return false
	}
	lines := strings.Split(string(data), "\n")
	return len(lines) == 7 && lines[2] == hostname && lines[5] == "lazyclash" && unlinkLock(file, path)
}

func unlinkLock(file *os.File, path string) bool {
	info, err := file.Stat()
	named, statErr := os.Lstat(path)
	return err == nil && statErr == nil && os.SameFile(info, named) && os.Remove(path) == nil
}
