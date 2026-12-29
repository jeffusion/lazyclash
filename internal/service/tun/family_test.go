package tun

import (
	"net/netip"
	"testing"
)

func TestUsableIPv6Source(t *testing.T) {
	for _, tc := range []struct {
		address string
		want    bool
	}{
		{"192.0.2.10", false},
		{"::ffff:192.0.2.10", false},
		{"::", false},
		{"::1", false},
		{"fe80::1%eth0", false},
		{"ff02::1", false},
		{"fdfe:dcba:9876::1", false},
		{"2001:db8::10", true},
		{"fd12:3456::10", true}, // A routed ULA may be the source behind NAT66.
	} {
		if got := usableIPv6Source(netip.MustParseAddr(tc.address)); got != tc.want {
			t.Errorf("source %s usable = %t", tc.address, got)
		}
	}
}
