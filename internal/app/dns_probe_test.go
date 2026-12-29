package app

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"testing"
)

func TestDNSProbeIPv4(t *testing.T) {
	for _, tc := range []struct {
		err            error
		status, answer string
	}{
		{nil, "ok", "192.0.2.1"}, {context.DeadlineExceeded, "timeout", ""}, {&net.DNSError{IsTimeout: true}, "timeout", ""}, {&net.DNSError{IsNotFound: true}, "empty", ""}, {errors.New("private"), "failed", ""},
	} {
		result := probeIPv4(t.Context(), "example.test", func(_ context.Context, network, host string) ([]netip.Addr, error) {
			if network != "ip4" || host != "example.test." {
				t.Fatal(network, host)
			}
			return []netip.Addr{netip.MustParseAddr("::1"), netip.MustParseAddr("192.0.2.1")}, tc.err
		})
		if result.Status != tc.status || result.Answer != tc.answer || result.Elapsed < 0 {
			t.Fatal(result)
		}
	}
	if sys, core := ProbeDNSIPv4("invalid..", true); sys.Status != "failed" || core.Status != "skipped" {
		t.Fatal(sys, core)
	}
}

func TestDNSInterfaces(t *testing.T) {
	if len(DNSInterfaces(0)) != 0 {
		t.Fatal("missing process")
	}
	links := []net.Interface{{Name: "down"}, {Name: "lo", Flags: net.FlagUp | net.FlagLoopback}}
	for _, name := range []string{"wg0", "lc0123456789ab", "eth0", "bad#", "eth0"} {
		links = append(links, net.Interface{Name: name, Flags: net.FlagUp})
	}
	if got := dnsInterfaceNames(links); !slices.Equal(got, []string{"eth0", "wg0"}) {
		t.Fatal(got)
	}
}
