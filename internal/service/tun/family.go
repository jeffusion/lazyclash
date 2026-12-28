package tun

import (
	"context"
	"net"
	"net/netip"

	"github.com/nelvko/lazyclash/internal/mihomo"
)

// IPv6Available asks the kernel to select a source for an off-link IPv6
// destination before the managed interface exists. Connecting a datagram
// socket to a literal address neither resolves a name nor sends a packet.
// An address alone (e.g. a LAN ULA) doesn't imply the host has a route.
func IPv6Available(ctx context.Context) bool {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp6", "[2606:4700:4700::1111]:443")
	if err != nil {
		return false
	}
	defer conn.Close()
	return usableIPv6Source(conn.LocalAddr().(*net.UDPAddr).AddrPort().Addr())
}

func usableIPv6Source(addr netip.Addr) bool {
	return addr.Is6() && !addr.Is4In6() && addr.IsGlobalUnicast() && !subnet6.Contains(addr)
}

// DeviceIPv4Only observes the family chosen before this device was created.
// The worker separately verifies the ownership, addresses and routes. Never
// probe the upstream through a running TUN or use this observation as a grant.
func DeviceIPv4Only(service string) (only, found bool) {
	r, err := mihomo.ManagedTUN(service)
	if err != nil {
		return false, false
	}
	link, err := net.InterfaceByName(r.Device)
	if err != nil {
		return false, false
	}
	addrs, err := link.Addrs()
	if err != nil {
		return false, false
	}
	var v4, v6 bool
	for _, addr := range addrs {
		p, err := netip.ParsePrefix(addr.String())
		if err == nil {
			v4 = v4 || p.Addr() == subnet4.Addr()
			v6 = v6 || p.Addr() == subnet6.Addr()
		}
	}
	return !v6, v4
}
