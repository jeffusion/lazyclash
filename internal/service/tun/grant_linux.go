package tun

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/mihomo/release"
	"github.com/nelvko/lazyclash/internal/service/internal/syscmd"
	"github.com/nelvko/lazyclash/internal/store"
)

func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func parseUID(id string) (int, error) {
	n, err := strconv.ParseUint(id, 10, 32)
	if err != nil || n == 1<<32-1 || id != strconv.Itoa(int(n)) {
		return 0, errors.New("invalid TUN account")
	}
	return int(n), nil
}

func account(uid int) (string, error) {
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return "", err
	}
	return hash(u.Uid + "\x00" + u.Username + "\x00" + u.HomeDir + "\x00" + u.Gid), nil
}

func sudoUID() (int, error) {
	uid, err := parseUID(os.Getenv("SUDO_UID"))
	if err != nil || uid == 0 {
		return 0, errors.New("a user TUN grant requires sudo from the target account")
	}
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil || u.Username != os.Getenv("SUDO_USER") {
		return 0, errors.New("cannot confirm sudo caller")
	}
	return uid, nil
}

// Check each parent before descending. None of the paths used by the privileged entry
// come from a request. In particular sudo must never execute a home install.
func trustedDir(path string, create bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("invalid privileged directory")
	}
	if path != "/" {
		if err := trustedDir(filepath.Dir(path), create); err != nil {
			return err
		}
	}
	fi, err := os.Lstat(path)
	if create && errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(path, 0755); err == nil {
			if err := os.Chmod(path, 0755); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrExist) {
			return err
		}
		fi, err = os.Lstat(path)
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode().Perm()&0022 != 0 || fi.Sys().(*syscall.Stat_t).Uid != 0 {
		return fmt.Errorf("unsafe TUN directory %s", path)
	}
	return nil
}

func trustedFile(path string, executable bool) error {
	if err := trustedDir(filepath.Dir(path), false); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Mode()&(os.ModeSetuid|os.ModeSetgid|0022) != 0 || fi.Sys().(*syscall.Stat_t).Uid != 0 || executable && fi.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("unsafe TUN file %s", path)
	}
	return nil
}

type receipt struct {
	Approval
	Account   string `json:"account"`
	Operation string `json:"operation"`
}

func receiptFor(uid int) (receipt, error) {
	return receiptAt(uid, filepath.Dir(mihomo.ProtectedCore(uid)))
}

func receiptAt(uid int, dir string) (receipt, error) {
	var r receipt
	path := filepath.Join(dir, "approval.json")
	if err := trustedFile(path, false); err != nil {
		return r, err
	}
	raw, err := store.Read(path)
	if err != nil {
		return r, err
	}
	identity, err := account(uid)
	if err != nil || json.Unmarshal(raw, &r) != nil || !r.Identity.valid() || !hexDigest.MatchString(r.SHA256) ||
		!ValidOperation(r.Operation) || identity != r.Account {
		return receipt{}, errors.New("network authorization does not match the installed account")
	}
	return r, nil
}

// The caller separately checks the executable digest against the manifest.
func (a Approval) Check(uid int) error {
	if uid == 0 {
		return errors.New("system core authorization is provided by its service manager")
	}
	r, err := receiptFor(uid)
	if err != nil || r.Approval != a {
		return diag.New("diagnostic.tun.binding", "The TUN grant no longer matches the user, installation or core. Authorize TUN again.")
	}
	return mihomo.CheckApprovedExecutable(mihomo.ProtectedCore(uid), uid)
}

func (a Approval) verifySource(ctx context.Context, uid int) error {
	if !mihomo.ValidVersionToken(a.Version) || !hexDigest.MatchString(a.SHA256) {
		return errors.New("invalid core approval")
	}
	if a.Asset != "" {
		return release.VerifyOfficialCore(ctx, a.Version, a.Asset, a.SHA256)
	}
	if release.KnownCore(a.Version, a.SHA256) {
		return nil
	}
	// Use the administrator's terminal. Neither redirected input, a command
	// argument nor a writable manifest can approve a custom privileged image.
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errors.New("a custom core requires explicit approval on an administrator terminal")
	}
	defer tty.Close()
	fmt.Fprintf(tty, "\nCustom Mihomo %s for UID %d (%s)\nSHA-256  %s\nGrant CAP_NET_ADMIN to this image for host-wide network control?\nType authorize to approve [cancel] ", a.Version, uid, a.Service, a.SHA256)
	answer, err := bufio.NewReader(io.LimitReader(tty, 32)).ReadString('\n')
	if err != nil || strings.TrimSpace(answer) != "authorize" {
		return errors.New("custom core authorization cancelled")
	}
	return ctx.Err()
}

// Begin stages a single protected replacement. sudo reads passwords only
// from its controlling terminal. The pipe carries binary bytes and one
// commit decision. No user path is opened by the privileged process.
func (r Change) Begin(ctx context.Context, source string) (Permission, error) {
	if !r.Identity.valid() || !ValidOperation(r.Operation) {
		return nil, errors.New("invalid network permission request")
	}
	if os.Geteuid() == 0 {
		if !r.Revoke {
			if err := r.verifySource(ctx, 0); err != nil {
				return nil, err
			}
			if err := ensureOwnerDirectory(0); err != nil {
				return nil, err
			}
		}
		return localPermission{}, nil
	}
	var file *os.File
	if !r.Revoke {
		var err error
		file, err = os.Open(source)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		stat, err := file.Stat()
		if err != nil || !stat.Mode().IsRegular() {
			return nil, errors.New("invalid core for authorization")
		}
		r.Size = stat.Size()
	}
	if !r.valid() {
		return nil, errors.New("invalid TUN grant or image size")
	}
	sudo, err := syscmd.LookPath("sudo")
	if err != nil {
		return nil, err
	}
	// After staging, cancellation is a rollback decision, not a signal to
	// kill sudo while the old file is in its private backup directory.
	cmd, err := r.approvalCommand(context.WithoutCancel(ctx), sudo)
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	if file != nil {
		_, err = io.CopyN(in, file, r.Size)
	}
	var ready [6]byte
	if err == nil {
		_, err = io.ReadFull(out, ready[:])
	}
	if err != nil || string(ready[:]) != "ready\n" {
		in.Close()
		if waitErr := cmd.Wait(); waitErr != nil {
			return nil, AuthorizationError(waitErr)
		}
		return nil, errors.Join(err, errors.New("incomplete network authorization"))
	}
	return &foregroundApproval{cmd: cmd, in: in}, nil
}

type foregroundApproval struct {
	cmd *exec.Cmd
	in  io.WriteCloser
}

func (p *foregroundApproval) Finish(commit bool) error {
	var writeErr error
	if commit {
		_, writeErr = p.in.Write([]byte{1})
	}
	p.in.Close()
	return errors.Join(writeErr, p.cmd.Wait())
}

func runApproval(ctx context.Context, raw string) error {
	if os.Getuid() != 0 || os.Geteuid() != 0 || len(raw) > 2048 {
		return errors.New("invalid administrator invocation")
	}
	uid, err := sudoUID()
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(os.Getenv("LAZYCLASH_APPROVAL_PID"))
	if err != nil || pid < 2 || !callerUID(pid, uid) {
		return errors.New("cannot verify the calling user's real UID")
	}
	var change Change
	if json.Unmarshal([]byte(raw), &change) != nil {
		return errors.New("invalid network authorization parameters")
	}
	if change.Recover && change.Size == 0 && change.Identity.valid() && ValidOperation(change.Operation) {
		return change.recoverStaging(uid)
	}
	if !change.valid() {
		return errors.New("invalid network authorization parameters")
	}
	return change.publish(ctx, uid)
}

func callerUID(pid, uid int) bool {
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(status), "\n") {
		if strings.HasPrefix(line, "Uid:") {
			fields := strings.Fields(line)
			return len(fields) == 5 && fields[1] == strconv.Itoa(uid) && fields[1] == fields[2] && fields[1] == fields[3] && fields[1] == fields[4]
		}
	}
	return false
}

func (r Change) stage(ctx context.Context, uid int, dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "mihomo")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, copyErr := io.CopyN(io.MultiWriter(f, h), os.Stdin, r.Size)
	if err := errors.Join(copyErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != r.SHA256 {
		return diag.New("diagnostic.release.digest", "Mihomo does not match the official SHA-256 digest. Download the release again.")
	}
	if err := r.verifySource(ctx, uid); err != nil {
		return err
	}
	identity, err := account(uid)
	if err != nil {
		return err
	}
	data, _ := json.Marshal(receipt{r.Approval, identity, r.Operation})
	if err := writeStagedFile(filepath.Join(dir, "approval.json"), data, 0644); err != nil {
		return err
	}
	if err := mihomo.PrepareApprovedExecutable(dir, uid); err != nil {
		return err
	}
	if err := store.SyncDir(dir); err != nil {
		return err
	}
	return store.SyncDir(filepath.Dir(dir))
}

// No directory or file chosen by the caller participates in publication.
// Exchange the whole directory (receipt, ACLs and image) on the same mount.
func (r Change) publish(ctx context.Context, uid int) (result error) {
	if err := trustedDir(mihomo.ProtectedCores, true); err != nil {
		return err
	}
	lock, err := reserveStaging(uid, true)
	if err != nil {
		return err
	}
	defer lock.Close()
	work := stagingDir(uid)
	candidate := filepath.Join(work, "core")
	retain := false
	defer func() {
		if !retain {
			result = errors.Join(result, retireStaging(uid))
		}
	}()
	id, err := account(uid)
	if err != nil {
		return err
	}
	p := protectedChange{Request: r, Account: id}
	if r.Previous != "" {
		p.Old, err = receiptFor(uid)
		if err != nil || p.Old.Identity != r.Identity || p.Old.SHA256 != r.Previous || p.Old.Operation == r.Operation {
			return diag.New("diagnostic.tun.binding", "The TUN grant no longer matches the user, installation or core. Authorize TUN again.")
		}
		if err := trustedFile(mihomo.ProtectedCore(uid), false); err != nil {
			return err
		}
	} else if _, err := os.Lstat(filepath.Dir(mihomo.ProtectedCore(uid))); !errors.Is(err, os.ErrNotExist) {
		return errors.New("user already has a protected Mihomo installation")
	}
	if err := p.record(work); err != nil {
		return err
	}
	if !r.Revoke {
		if err := r.stage(ctx, uid, candidate); err != nil {
			return err
		}
		if err := ensureOwnerDirectory(uid); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.swap(uid, true); err != nil {
		return err
	}
	commit := false
	defer func() {
		if commit {
			// Commit by a single durable rename before deleting the backup.
			if err := os.Rename(filepath.Join(work, "pending"), filepath.Join(work, "committed")); err != nil {
				result = errors.Join(result, err)
				commit = false
			}
		}
		if !commit {
			if err := p.swap(uid, false); err != nil {
				retain = true
				result = errors.Join(result, fmt.Errorf("restore protected core: %w", err))
				return
			}
		}
		if err := errors.Join(store.SyncDir(work), store.SyncDir(mihomo.ProtectedCores)); err != nil {
			retain = true
			result = errors.Join(result, err)
		}
	}()
	if err := store.SyncDir(mihomo.ProtectedCores); err != nil {
		return err
	}
	if err := store.SyncDir(work); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(os.Stdout, "ready"); err != nil {
		return err
	}
	answer := make(chan bool, 1)
	go func() {
		var choice [1]byte
		_, err := io.ReadFull(os.Stdin, choice[:])
		answer <- err == nil && choice[0] == 1
	}()
	select {
	case commit = <-answer:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Minute):
		return errors.New("timed out waiting for the core permission transaction")
	}
}

// Explicitly drop privileges on the old inode before unlinking, including
// when another process still has a read descriptor for the old image.
func retireCandidate(dir string) error {
	if err := trustedDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	path := filepath.Join(dir, "mihomo")
	if err := trustedFile(path, false); err == nil {
		if err := unix.Lremovexattr(path, "security.capability"); err != nil && !errors.Is(err, unix.ENODATA) {
			return err
		}
		if err := os.Chmod(path, 0600); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "approval.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(dir)
}

// Published resolves the small crash window between the local verified
// journal and the foreground administrator's commit. An existing private
// transaction directory means its outcome cannot yet be trusted.
func (r Change) Published(uid int) (bool, error) {
	if uid < 1 || !r.Identity.valid() || !ValidOperation(r.Operation) {
		return false, errors.New("invalid network operation identity")
	}
	if pending, err := PendingApproval(uid); err != nil || pending {
		return false, errors.Join(err, PendingApprovalError())
	}
	current, err := receiptFor(uid)
	if errors.Is(err, os.ErrNotExist) {
		if _, e := os.Lstat(filepath.Dir(mihomo.ProtectedCore(uid))); !errors.Is(e, os.ErrNotExist) {
			return false, errors.New("protected core is missing its approval record")
		}
		if r.Revoke {
			return true, nil
		}
		if r.Previous == "" {
			return false, nil
		}
	}
	if err != nil {
		return false, err
	}
	if current.Approval == r.Approval && current.Operation == r.Operation && !r.Revoke {
		return true, nil
	}
	if current.Identity == r.Identity && current.SHA256 == r.Previous {
		return false, nil
	}
	return false, errors.New("protected core changed outside the requested transaction")
}
