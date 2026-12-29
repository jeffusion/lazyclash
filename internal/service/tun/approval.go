package tun

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os/exec"
	"regexp"

	"github.com/nelvko/lazyclash/internal/diag"
)

var (
	instanceID  = regexp.MustCompile(`^[a-f0-9]{24}$`)
	operationID = regexp.MustCompile(`^[a-f0-9]{32}$`)
	serviceName = regexp.MustCompile(`^lazyclash-[a-zA-Z0-9-]{1,190}$`)
	hexDigest   = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func ValidOperation(s string) bool { return operationID.MatchString(s) }
func NewOperation() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type Identity struct {
	Service  string `json:"service"`
	Instance string `json:"instance"`
}

func (i Identity) valid() bool {
	return serviceName.MatchString(i.Service) && instanceID.MatchString(i.Instance)
}

// Approval describes the installed or staged core. There is no caller-supplied
// target path, execution command, UID, ACL or capability set.
type Approval struct {
	Identity
	Version string `json:"version"`
	Asset   string `json:"asset,omitempty"`
	SHA256  string `json:"sha256"`
}

type Change struct {
	Approval
	Operation string `json:"operation"`
	Previous  string `json:"previous,omitempty"`
	Revoke    bool   `json:"revoke,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Recover   bool   `json:"recover,omitempty"`
}

func (r Change) valid() bool {
	return !r.Recover && r.Identity.valid() && ValidOperation(r.Operation) && hexDigest.MatchString(r.SHA256) &&
		(r.Previous == "" || hexDigest.MatchString(r.Previous)) &&
		(r.Revoke && r.Previous == r.SHA256 && r.Size == 0 || !r.Revoke && r.Size > 0 && r.Size <= 256<<20)
}

// Keep privileged stderr on the administrator's terminal. Return only a
// fixed diagnostic category to the TUI when handing back that terminal.
// Codes 65, 69 and 73 are reserved by the bootstrap script.
const (
	exitACL = 74 + iota
	exitCapability
	exitMount
	exitRelease
	exitDigest
	exitBinding
)

func ApprovalExitCode(err error) int {
	if err == nil {
		return 0
	}
	var d *diag.Error
	if errors.As(err, &d) {
		switch d.Code {
		case "diagnostic.tun.setACL":
			return exitACL
		case "diagnostic.tun.setCapability":
			return exitCapability
		case "diagnostic.tun.mount":
			return exitMount
		case "diagnostic.release.trust":
			return exitRelease
		case "diagnostic.release.digest":
			return exitDigest
		case "diagnostic.tun.binding":
			return exitBinding
		}
	}
	return 1
}

func AuthorizationError(err error) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	switch exit.ExitCode() {
	case exitACL:
		return diag.New("diagnostic.tun.setACL", "Cannot set the per-user ACL. Check POSIX ACL support on the protected filesystem.")
	case exitCapability:
		return diag.New("diagnostic.tun.setCapability", "Cannot grant CAP_NET_ADMIN. Check file capability support on the protected filesystem and the administrator’s capability limits.")
	case exitMount:
		return diag.New("diagnostic.tun.mount", "The protected Mihomo filesystem has nosuid or noexec. File capabilities cannot be used.")
	case exitRelease:
		return diag.New("diagnostic.release.trust", "Cannot verify the official Mihomo release. Check direct HTTPS access to the GitHub release API and retry.")
	case exitDigest:
		return diag.New("diagnostic.release.digest", "Mihomo does not match the official SHA-256 digest. Download the release again.")
	case exitBinding:
		return diag.New("diagnostic.tun.binding", "The TUN grant no longer matches the user, installation or core. Authorize TUN again.")
	case 65:
		return diag.New("diagnostic.runtime.tunDigest", "The binary failed verification. Installation stopped. Download the official release again.")
	case 69:
		return diag.New("diagnostic.runtime.tunDownload", "Could not fetch the release digest. Check system curl and access to GitHub, then retry.")
	case 73:
		return diag.New("diagnostic.runtime.tunInstall", "Cannot prepare the protected authorization directory. Check ownership and permissions.")
	}
	return diag.New("diagnostic.runtime.tunDenied", "TUN authorization was cancelled or failed. Check the administrator prompt and permissions.")
}

// Authorization is for one specific image and installation. Before Stage,
// the protected installation has not changed and no recovery record is
// needed. Close abandons any unused approval.
type Authorization interface {
	Stage(context.Context) (Permission, error)
	Close() error
}

// Permission is scoped to one foreground management transaction. A failed
// operation or closed stdin restores the previous protected directory.
type Permission interface {
	Finish(commit bool) error
}

type localPermission struct{}

func (localPermission) Stage(ctx context.Context) (Permission, error) {
	return localPermission{}, ctx.Err()
}
func (localPermission) Close() error      { return nil }
func (localPermission) Finish(bool) error { return nil }

var unavailable = errors.New("network authorization requires Linux")

// RunApproval handles only the one-shot root entry launched by sudo.
func RunApproval(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("invalid approval request")
	}
	return runApproval(ctx, args[0])
}

func PendingApprovalError() error {
	return diag.New("diagnostic.tun.pendingApproval", "A protected core update is incomplete. Wait for the administrator prompt to finish. If interrupted, run lazyclash doctor --recover-permission from the original account.")
}
