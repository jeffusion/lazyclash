package tun

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/process"
)

const admin = uint64(1 << unix.CAP_NET_ADMIN)

func processStatus(pid int) (map[string]uint64, error) {
	if pid <= 1 {
		return nil, errors.New("missing core process identity")
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return nil, err
	}
	values := make(map[string]uint64)
	for line := range strings.SplitSeq(string(b), "\n") {
		name, s, ok := strings.Cut(line, ":")
		if !ok || (!strings.HasPrefix(name, "Cap") && name != "NoNewPrivs") {
			continue
		}
		val, err := strconv.ParseUint(strings.TrimSpace(s), 16, 64)
		if err != nil {
			return nil, err
		}
		values[name] = val
	}
	if _, ok := values["CapEff"]; !ok {
		return nil, errors.New("process capabilities unavailable")
	}
	return values, nil
}

// CheckDevice never opens or allocates a tunnel. CAP_NET_ADMIN does not
// grant DAC access to /dev/net/tun. On minimal systems without udev this
// device can be present but accessible only to root.
func CheckDevice() error {
	const path = "/dev/net/tun"
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFCHR || unix.Major(uint64(st.Rdev)) != 10 || unix.Minor(uint64(st.Rdev)) != 200 {
		return diag.New("diagnostic.tun.missingDevice", "The Linux TUN device /dev/net/tun is unavailable. Check the tun module and device access.")
	}
	// A root check cannot establish access for the dedicated identity.
	// Reject root-only permissions here. ACLs and service-specific device
	// restrictions are finally verified by the actual listener.
	if (os.Geteuid() == 0 && st.Uid == 0 && st.Mode&0060 != 0060 && st.Mode&0006 != 0006) ||
		(os.Geteuid() != 0 && unix.Access(path, unix.R_OK|unix.W_OK) != nil) {
		return diag.New("diagnostic.tun.deviceAccess", "The non-root Mihomo account needs read and write access to /dev/net/tun. Check device permissions.")
	}
	return nil
}

// CheckLaunch is called inside the service manager's actual launch environment.
func CheckLaunch() error {
	values, err := processStatus(os.Getpid())
	if err != nil {
		return err
	}
	if values["CapBnd"]&admin == 0 {
		return diag.New("diagnostic.tun.launchBounding", "The service capability bounding set excludes CAP_NET_ADMIN. Check the service manager and container limits.")
	}
	if os.Geteuid() != 0 && values["NoNewPrivs"] != 0 {
		return diag.New("diagnostic.tun.launchPrivileges", "NoNewPrivileges prevents the user service from acquiring CAP_NET_ADMIN. Check the service manager and unit settings.")
	}
	return nil
}

// VerifyProcess checks the actual core, including its real/effective/saved
// UIDs. The controller independently verifies the peer PID and UID.
func VerifyProcess(pid, uid int, authorized bool) error {
	if uid < 1 || !callerUID(pid, uid) {
		return errors.New("Mihomo process does not belong to the expected non-root account")
	}
	values, err := processStatus(pid)
	if err != nil {
		return err
	}
	var want uint64
	if authorized {
		want = admin
	}
	if values["CapEff"] != want || values["CapPrm"] != want || values["CapBnd"]&want != want ||
		(values["CapAmb"]|values["CapInh"])&^want != 0 {
		return diag.New("diagnostic.tun.processPermission", "Mihomo process capabilities changed. Check CAP_NET_ADMIN, the service bounding set and nosuid.")
	}
	// Linux can hide /proc/PID/ns after a file-capability exec. In that case
	// the peer checks and inspection of network resources remain mandatory.
	ns, err := process.NamespaceID(pid, process.NetworkNamespace)
	if err != nil && !errors.Is(err, os.ErrPermission) {
		return err
	}
	if err == nil {
		self, err := process.NamespaceID(0, process.NetworkNamespace)
		if err != nil || ns != self {
			return errors.New("Mihomo is in another network namespace")
		}
	}
	return nil
}
