package tun

import (
	"os"
	"os/exec"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/testutil"
)

// Use an isolated network with a LAN address but initially no off-link route.
// The dummy device has no peer, so the check cannot depend on an Internet host.
func TestTUNAutoIPv6Route(t *testing.T) {
	if os.Getenv("LAZYCLASH_TEST_TUN_IPV6") != "1" {
		t.Skip("set LAZYCLASH_TEST_TUN_IPV6=1 as root in a dedicated Linux VM")
	}
	runtime.LockOSThread()
	testutil.NoError(t, unix.Unshare(unix.CLONE_NEWNET))
	ctx := t.Context()
	const device = "MyTun"
	ip := func(args ...string) {
		t.Helper()
		err := exec.CommandContext(ctx, "ip", args...).Run()
		testutil.NoError(t, err)
	}
	ip("link", "add", "uplink", "type", "dummy")
	ip("link", "set", "uplink", "up")
	ip("-6", "address", "add", "2001:db8:42::10/64", "dev", "uplink", "nodad")
	if IPv6Available(ctx) {
		t.Fatal("a local IPv6 address alone is not an uplink")
	}
	ip("-6", "route", "add", "default", "dev", "uplink")
	if !IPv6Available(ctx) {
		t.Fatal("missed an available IPv6 route")
	}
	ip("-6", "route", "del", "default", "dev", "uplink")
	if IPv6Available(ctx) {
		t.Fatal("reused an IPv6 route after it was removed")
	}

	ip("link", "add", device, "type", "dummy")
	ip("link", "set", device, "up")
	ip("address", "add", "198.18.0.1/30", "dev", device)
	for _, ipv4Only := range []bool{true, false} {
		if !ipv4Only {
			ip("-6", "address", "add", "fdfe:dcba:9876::1/126", "dev", device, "nodad")
		}
		if only, found := DeviceIPv4Only(device); !found || only != ipv4Only {
			t.Fatalf("observed IPv4 only=%t, found=%t", only, found)
		}
	}
}
