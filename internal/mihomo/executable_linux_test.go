//go:build linux

package mihomo

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/testutil"
)

func TestFileCapabilityRejectedBeforeExecution(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	bin := filepath.Join(dir, "mihomo")
	testutil.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\ntouch '"+marker+"'\necho 'Mihomo Meta v1.19.33 linux amd64'\n"), 0700))
	// VFS_CAP_REVISION_2 plus EFFECTIVE, with CAP_NET_ADMIN in permitted.
	capability := make([]byte, 20)
	binary.LittleEndian.PutUint32(capability[0:4], 0x02000001)
	binary.LittleEndian.PutUint32(capability[4:8], 1<<12)
	if err := unix.Setxattr(bin, "security.capability", capability, 0); err != nil {
		t.Skipf("requires a filesystem and test user permitted to set file capabilities: %v", err)
	}
	if _, err := BinaryVersion(t.Context(), bin); err == nil || !strings.Contains(err.Error(), "file capabilities") {
		t.Fatalf("capability-bearing version command accepted: %v", err)
	}
	if err := Validate(t.Context(), bin, filepath.Join(dir, "config.yaml"), dir); err == nil || !strings.Contains(err.Error(), "file capabilities") {
		t.Fatalf("capability-bearing validation accepted: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("capability-bearing executable ran before rejection")
	}
}

func TestProbeIsolatesNoNewPrivilegesFromInteractiveAuthorization(t *testing.T) {
	// Read the calling thread's actual flag. Older kernels can have prctl
	// support without reporting NoNewPrivs in /proc/self/status.
	flag := func() int {
		v, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
		testutil.NoError(t, err)
		return v
	}
	const child = "LAZYCLASH_TEST_PROBE_CHILD"
	if os.Getenv(child) == "1" {
		if flag() != 1 {
			t.Fatal("version and validation probes must set no_new_privs")
		}
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	before := flag()
	cmd := exec.CommandContext(t.Context(), "/proc/self/exe", "-test.run=^TestProbeIsolatesNoNewPrivilegesFromInteractiveAuthorization$")
	cmd.Env = append(os.Environ(), child+"=1")
	testutil.NoError(t, runProbe(cmd))
	if flag() != before {
		t.Fatal("a probe changed privilege acquisition on the caller's thread")
	}
}
