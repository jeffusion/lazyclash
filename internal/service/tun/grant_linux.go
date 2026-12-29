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

// Authorize binds a single interactive sudo to the requested digest.
// The terminal returns to the caller before any prerequisite GEO repair.
// Only Stage sends the image, after the application journal is durable.
func (r Change) Authorize(ctx context.Context, source string) (_ Authorization, err error) {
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
	auth := &foregroundAuthorization{}
	defer func() {
		if err != nil {
			err = errors.Join(err, auth.Close())
		}
	}()
	if !r.Revoke {
		auth.file, err = os.Open(source)
		if err != nil {
			return nil, err
		}
		stat, err := auth.file.Stat()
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
	auth.size = r.Size
	if err := auth.start(ctx, cmd); err != nil {
		return nil, err
	}
	return auth, nil
}

type foregroundAuthorization struct {
	pending *foregroundApproval
	out     io.Reader
	file    *os.File
	size    int64
}

func (a *foregroundAuthorization) start(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	a.pending = &foregroundApproval{cmd: cmd, in: in}
	a.out = out
	return a.expect("approved\n", nil)
}

// Read only fixed responses. The privileged process never takes a path,
// command or capability list from the calling user.
func (a *foregroundAuthorization) expect(response string, err error) error {
	buf := make([]byte, len(response))
	if err == nil {
		_, err = io.ReadFull(a.out, buf)
	}
	if err == nil && string(buf) == response {
		return nil
	}
	if waitErr := a.Close(); waitErr != nil {
		return AuthorizationError(waitErr)
	}
	return errors.Join(err, errors.New("incomplete network authorization"))
}

func (a *foregroundAuthorization) Stage(ctx context.Context) (Permission, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := a.pending
	if p == nil {
		return nil, errors.New("network authorization already used")
	}
	_, err := p.in.Write([]byte{1})
	if err == nil && a.file != nil {
		_, err = io.CopyN(p.in, a.file, a.size)
	}
	if err := a.expect("ready\n", err); err != nil {
		return nil, err
	}
	a.pending = nil // Finish now owns the final commit or rollback.
	return p, nil
}

func (a *foregroundAuthorization) Close() error {
	if a.file != nil {
		a.file.Close()
		a.file = nil
	}
	if p := a.pending; p != nil {
		a.pending = nil
		return p.Finish(false)
	}
	return nil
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
	// Approve the exact digest before the caller publishes any independent
	// database repair. Rehash the bytes in the protected directory before
	// setting an ACL or file capability. EOF here leaves no staged grant.
	identity, err := account(uid)
	if err != nil {
		return err
	}
	if !change.Revoke {
		if err := change.verifySource(ctx, uid); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(os.Stdout, "approved"); err != nil {
		return err
	}
	if proceed, err := permissionDecision(ctx); err != nil || !proceed {
		return err
	}
	if !callerUID(pid, uid) {
		return errors.New("cannot confirm the approved calling user")
	}
	return change.publish(ctx, uid, identity)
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

func (r Change) stage(ctx context.Context, uid int, dir, identity string, source io.Reader) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "mihomo")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, copyErr := io.CopyN(io.MultiWriter(f, h), source, r.Size)
	if err := errors.Join(copyErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != r.SHA256 {
		return diag.New("diagnostic.release.digest", "Mihomo does not match the official SHA-256 digest. Download the release again.")
	}
	if err := ctx.Err(); err != nil {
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
func (r Change) publish(ctx context.Context, uid int, identity string) (result error) {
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
	if id, err := account(uid); err != nil || id != identity {
		return errors.Join(err, errors.New("the approved account changed before publication"))
	}
	p := protectedChange{Request: r, Account: identity}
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
		if err := r.stage(ctx, uid, candidate, identity, os.Stdin); err != nil {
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
	commit, result = permissionDecision(ctx)
	return result
}

func permissionDecision(ctx context.Context) (bool, error) {
	answer := make(chan bool, 1)
	go func() {
		var choice [1]byte
		_, err := io.ReadFull(os.Stdin, choice[:])
		answer <- err == nil && choice[0] == 1
	}()
	select {
	case choice := <-answer:
		return choice, nil
	case <-ctx.Done():
		return false, ctx.Err()
	case <-time.After(10 * time.Minute):
		return false, errors.New("timed out waiting for the core permission transaction")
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
