//go:build linux

package mihomo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/diag"
)

func checkFileCapabilities(path string) error {
	_, err := unix.Getxattr(path, "security.capability", nil)
	if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if err != nil {
		return diag.New("diagnostic.executable.capabilitiesInspect", "cannot inspect Mihomo file capabilities; refusing to execute an unverified binary")
	}
	return diag.New("diagnostic.executable.capabilities", "refusing a Mihomo executable with file capabilities; install an unprivileged binary")
}

const (
	accessACL        = "system.posix_acl_access"
	fileCapabilities = "security.capability"
)

// Linux UAPI linux/posix_acl_xattr.h. The owning group has no access.
// The mask permits exactly the named user's r-x entry.
func coreACL(uid int, directory bool) []byte {
	const undefined = ^uint32(0)
	owner := uint16(5)
	if directory {
		owner = 7
	}
	b := binary.LittleEndian.AppendUint32(nil, 2)
	for _, e := range []struct {
		tag, perm uint16
		id        uint32
	}{
		{1, owner, undefined}, {2, 5, uint32(uid)}, {4, 0, undefined}, {16, 5, undefined}, {32, 0, undefined},
	} {
		b = binary.LittleEndian.AppendUint16(b, e.tag)
		b = binary.LittleEndian.AppendUint16(b, e.perm)
		b = binary.LittleEndian.AppendUint32(b, e.id)
	}
	return b
}

// linux/capability.h vfs_cap_data revision 2, effective flag, permitted
// CAP_NET_ADMIN only. Neither inheritable word nor the high word has bits.
func netAdminCapability() []byte {
	b := make([]byte, 20)
	binary.LittleEndian.PutUint32(b, 0x02000001)
	binary.LittleEndian.PutUint32(b[4:], 1<<unix.CAP_NET_ADMIN)
	return b
}

func matchAttribute(path, key string, want []byte) bool {
	b := make([]byte, len(want))
	n, err := unix.Lgetxattr(path, key, b)
	return err == nil && n == len(b) && bytes.Equal(b, want)
}

// PrepareApprovedExecutable is used only in root-private staging. Publish the
// complete directory only after the pinned bytes and both ACLs have passed.
func PrepareApprovedExecutable(dir string, uid int) error {
	if os.Geteuid() != 0 || uid <= 0 || filepath.Dir(filepath.Dir(dir)) != ProtectedCores {
		return errors.New("invalid protected staging directory")
	}
	path := filepath.Join(dir, "mihomo")
	for _, target := range []string{dir, path} {
		if err := os.Chown(target, 0, 0); err != nil {
			return err
		}
		if err := unix.Lsetxattr(target, accessACL, coreACL(uid, target == dir), 0); err != nil {
			return errors.Join(diag.New("diagnostic.tun.setACL", "Cannot set the per-user ACL. Check POSIX ACL support on the protected filesystem."), err)
		}
	}
	if err := unix.Lsetxattr(path, fileCapabilities, netAdminCapability(), unix.XATTR_CREATE); err != nil {
		return errors.Join(diag.New("diagnostic.tun.setCapability", "Cannot grant CAP_NET_ADMIN. Check file capability support on the protected filesystem and the administrator’s capability limits."), err)
	}
	return checkApprovedFile(path, uid)
}

func CheckApprovedExecutable(path string, uid int) error {
	if uid <= 0 || path != ProtectedCore(uid) {
		return errors.New("unexpected protected Mihomo path")
	}
	return checkApprovedFile(path, uid)
}

func checkApprovedFile(path string, uid int) error {
	for p := path; ; p = filepath.Dir(p) {
		var st unix.Stat_t
		if err := unix.Lstat(p, &st); err != nil {
			return err
		}
		dir := p != path
		kind := uint32(unix.S_IFREG)
		if dir {
			kind = unix.S_IFDIR
		}
		if st.Uid != 0 || uint32(st.Mode)&unix.S_IFMT != kind || st.Mode&0022 != 0 {
			return diag.New("diagnostic.tun.owner", "The protected Mihomo path or its owner has changed. Check the root-owned installation.")
		}
		if p == path || p == filepath.Dir(path) {
			if st.Gid != 0 || st.Mode&07000 != 0 || !dir && st.Nlink != 1 || !matchAttribute(p, accessACL, coreACL(uid, dir)) {
				return diag.New("diagnostic.tun.acl", "The protected Mihomo permissions or per-user ACL changed. Authorize TUN again.")
			}
		}
		if p == "/" {
			break
		}
	}
	if !matchAttribute(path, fileCapabilities, netAdminCapability()) {
		return diag.New("diagnostic.tun.fileCapabilities", "The protected Mihomo must have exactly CAP_NET_ADMIN=ep. Authorize TUN again.")
	}
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return err
	}
	if stat.Flags&(unix.ST_NOSUID|unix.ST_NOEXEC) != 0 {
		return diag.New("diagnostic.tun.mount", "The protected Mihomo filesystem has nosuid or noexec. File capabilities cannot be used.")
	}
	return nil
}

// Only the disposable thread and its exec'd child inherit no_new_privs.
// Returning from a locked goroutine retires the thread, so a later interactive
// sudo invocation is not accidentally sandboxed along with the probe.
func runProbe(cmd *exec.Cmd) error {
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			started <- err
			return
		}
		started <- cmd.Start()
	}()
	if err := <-started; err != nil {
		return err
	}
	return cmd.Wait()
}
