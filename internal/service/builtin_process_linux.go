//go:build linux

package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/process"
	"github.com/nelvko/lazyclash/internal/service/tun"
)

type processIdentity struct {
	PID     int    `json:"pid"`
	Start   uint64 `json:"start_ticks"`
	Session int    `json:"session"`
}

func builtinPlatformCheck() error {
	fd, err := unix.PidfdOpen(os.Getpid(), 0)
	if err != nil {
		return fmt.Errorf("builtin service needs Linux pidfd support: %w", err)
	}
	defer unix.Close(fd)
	if err := unix.PidfdSendSignal(fd, 0, nil, 0); err != nil {
		return fmt.Errorf("builtin service cannot verify process identity: %w", err)
	}
	if CurrentScope() == System {
		// An invalid descriptor cannot name a mount. A working syscall reaches
		// path lookup and reports EBADF; old kernels or seccomp can deny it.
		err := unix.MountSetattr(-1, "", unix.AT_EMPTY_PATH, &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_RDONLY})
		if !errors.Is(err, unix.EBADF) {
			return fmt.Errorf("builtin system scope requires permission to use mount_setattr (Linux 5.12 or newer): %v", err)
		}
	}
	return nil
}

func procIdentity(pid int) (processIdentity, error) {
	stat, err := process.ReadStat(pid)
	if err != nil {
		return processIdentity{}, err
	}
	if stat.State == 'Z' || stat.State == 'X' {
		return processIdentity{}, unix.ESRCH
	}
	return processIdentity{PID: pid, Start: stat.StartTicks, Session: stat.SessionID}, nil
}

// Open a pidfd BEFORE checking procfs. If the numeric PID is reused during
// validation, the fd still refers to its original process; signaling cannot
// cross into a new lifetime. A different start tick/session is stale state.
func openIdentity(id processIdentity) (int, error) {
	if id.PID <= 0 {
		return -1, nil
	}
	fd, err := unix.PidfdOpen(id.PID, 0)
	if errors.Is(err, unix.ESRCH) {
		return -1, nil
	}
	// The SID can remain allocated while the leader no longer exists.
	// Linux 6.1 returns EINVAL instead of ESRCH for that number. Only
	// treat it as gone after independently confirming the missing task.
	if errors.Is(err, unix.EINVAL) && id.PID == id.Session {
		if _, lookup := process.ReadStat(id.PID); errors.Is(lookup, os.ErrNotExist) {
			return -1, nil
		}
	}
	if err != nil {
		return -1, err
	}
	current, err := procIdentity(id.PID)
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, unix.ESRCH), err == nil && current != id:
		unix.Close(fd)
		return -1, nil
	case err != nil:
		unix.Close(fd)
		return -1, err
	default:
		return fd, nil
	}
}
func identityAlive(id processIdentity) (bool, error) {
	fd, err := openIdentity(id)
	if fd >= 0 {
		_ = unix.Close(fd)
		return true, nil
	}
	return false, err
}
func waitProcessFD(ctx context.Context, fd int) error {
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := unix.Poll(poll, 50)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
	}
}

// verify the process chosen by identity before a management process sends any
// signal. The supervisor token is distinct from the per-core TUN invocation.
func supervisorFD(s builtinState) (int, error) {
	fd, err := openIdentity(s.Supervisor)
	if fd < 0 {
		return fd, err
	}
	found, err := processToken(s.Supervisor.PID, "LAZYCLASH_WATCH_ID="+s.Token)
	if err != nil {
		unix.Close(fd)
		if errors.Is(err, os.ErrNotExist) {
			return -1, nil
		}
		return -1, err
	}
	if found {
		return fd, nil
	}
	unix.Close(fd)
	stillAlive, err := identityAlive(s.Supervisor)
	if !stillAlive || err != nil {
		return -1, err
	}
	return -1, errors.New("running process does not match the recorded supervisor")
}

func supervisorAlive(state builtinState) (bool, error) {
	fd, err := supervisorFD(state)
	if fd >= 0 {
		_ = unix.Close(fd)
		return true, nil
	}
	return false, err
}

func processToken(pid int, token string) (bool, error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		return false, err
	}
	for _, v := range strings.Split(string(raw), "\x00") {
		if v == token {
			return true, nil
		}
	}
	return false, nil
}

// A file-capability exec clears PR_SET_PDEATHSIG and can make environ
// unreadable. Only for that launch, corroborate the pinned session and
// start time with the exact command, actual privileges and control socket.
// This fallback cannot authorize root to signal an arbitrary process.
func (b *Builtin) approvedOrphan(ctx context.Context, s builtinState) bool {
	if b.ServiceScope() != User || s.Supervisor.PID <= 1 || s.Core.Session != s.Supervisor.PID ||
		s.Core.PID == s.Supervisor.PID || !runToken.MatchString(s.Invocation) {
		return false
	}
	base := filepath.Join(b.Home, "installation")
	record, err := ReadInstance(base)
	if err != nil || !record.Network || record.Backend != BuiltinBackend || record.ID != s.Instance {
		return false
	}
	if err := tun.VerifyProcess(s.Core.PID, os.Geteuid(), true); err != nil {
		return false
	}
	argv, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", s.Core.PID))
	want := strings.Join([]string{BinaryPath(base, true), "-d", b.data(), "-f", BootPath(base), ""}, "\x00")
	if err != nil || !bytes.Equal(argv, []byte(want)) {
		return false
	}
	socket := filepath.Join(b.data(), mihomo.ControlSocketName)
	c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return false
	}
	defer c.Close()
	pid, uid := process.SocketPeer(c.(*net.UnixConn))
	return pid == s.Core.PID && uid == os.Geteuid()
}

func (b *Builtin) stopOrphan(ctx context.Context, s builtinState) error {
	fd, err := openIdentity(s.Core)
	if fd < 0 {
		return err
	}
	defer unix.Close(fd)
	owned, inspectErr := processToken(s.Core.PID, "LAZYCLASH_RUN_ID="+s.Invocation)
	if errors.Is(inspectErr, os.ErrPermission) {
		owned = b.approvedOrphan(ctx, s)
	}
	// For an unverified process wait for parent-death signaling only.
	// A PID, even one in the expected session, is never sufficient.
	if !owned {
		short, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := waitProcessFD(short, fd); err == nil {
			return nil
		}
		return errors.Join(inspectErr, errors.New("orphan core is still alive and its invocation cannot be verified"))
	}
	if err := unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		return err
	}
	grace, cancel := context.WithTimeout(ctx, 3*time.Second)
	err = waitProcessFD(grace, fd)
	cancel()
	if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		if err = unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
			return err
		}
		return waitProcessFD(ctx, fd)
	}
	return err
}

func namespaceIdentity() (boot, pidns, netns string, err error) {
	boot, err = process.BootID()
	if err != nil {
		return
	}
	pidns, err = process.NamespaceID(0, process.PIDNamespace)
	if err != nil {
		return
	}
	netns, err = process.NamespaceID(0, process.NetworkNamespace)
	return
}
