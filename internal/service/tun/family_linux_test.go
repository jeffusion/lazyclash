package tun

import (
	"os"
	"runtime"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/mihomo"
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
	l := Lifecycle{Name: "lazyclash-test"}
	ip := func(args ...string) {
		t.Helper()
		_, err := l.command(ctx, args...)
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

	r, err := mihomo.ManagedTUN(l.Name)
	testutil.NoError(t, err)
	ip("link", "add", r.Device, "type", "dummy")
	ip("link", "set", r.Device, "up")
	ip("address", "add", mihomo.TUNIPv4, "dev", r.Device)
	for _, ipv4Only := range []bool{true, false} {
		if !ipv4Only {
			ip("-6", "address", "add", mihomo.TUNIPv6, "dev", r.Device, "nodad")
		}
		if only, found := DeviceIPv4Only(l.Name); !found || only != ipv4Only {
			t.Fatalf("observed IPv4 only=%t, found=%t", only, found)
		}
	}
}
