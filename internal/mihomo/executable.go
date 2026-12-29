package mihomo

import (
	"os"
	"path/filepath"
	"strconv"

	"github.com/nelvko/lazyclash/internal/diag"
)

// SafeExecutable rejects privilege-bearing binaries before version checks or
// configuration validation run outside systemd's NoNewPrivileges boundary.
// This is a preflight check, not isolation from a hostile process of the same
// UID replacing paths concurrently. Managed deployments use private paths.
func SafeExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return diag.New("diagnostic.executable.inspect", "cannot inspect Mihomo executable")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return diag.New("diagnostic.executable.regular", "Mihomo must be a regular executable file")
	}
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return diag.New("diagnostic.executable.setuid", "refusing a setuid or setgid Mihomo executable; install an unprivileged binary")
	}
	return checkFileCapabilities(path)
}

const ProtectedCores = "/var/lib/lazyclash/cores"

func ProtectedCore(uid int) string {
	return filepath.Join(ProtectedCores, strconv.Itoa(uid), "mihomo")
}

// The only exception to the ordinary probe policy is an installed protected
// file. Probe children still have no_new_privs, even with this exception.
func checkProbeExecutable(path string) error {
	if uid := os.Geteuid(); uid > 0 && path == ProtectedCore(uid) {
		return CheckApprovedExecutable(path, uid)
	}
	return SafeExecutable(path)
}
