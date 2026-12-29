package app

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/process"
)

type DNSProbeResult struct {
	Status, Answer string
	Elapsed        time.Duration
}

func ProbeDNS(name string, tun bool) (string, string) {
	system, core := ProbeDNSIPv4(name, tun)
	return system.Answer, core.Answer
}

// Probe the running resolver only. Never send test queries to draft upstreams.
func ProbeDNSIPv4(name string, tun bool) (DNSProbeResult, DNSProbeResult) {
	if !mihomo.ValidDNSName(name) {
		return DNSProbeResult{Status: "failed"}, DNSProbeResult{Status: "skipped"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if !tun {
		return probeIPv4(ctx, name, net.DefaultResolver.LookupNetIP), DNSProbeResult{Status: "skipped"}
	}
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var dial net.Dialer
		return dial.DialContext(ctx, network, "198.18.0.2:53")
	}}
	system := make(chan DNSProbeResult, 1)
	go func() { system <- probeIPv4(ctx, name, net.DefaultResolver.LookupNetIP) }()
	core := probeIPv4(ctx, name, r.LookupNetIP)
	return <-system, core
}

func probeIPv4(ctx context.Context, name string, lookup func(context.Context, string, string) ([]netip.Addr, error)) DNSProbeResult {
	start := time.Now()
	ips, err := lookup(ctx, "ip4", name+".")
	result := DNSProbeResult{Elapsed: time.Since(start), Status: "empty"}
	if err != nil {
		var dnsErr *net.DNSError
		switch {
		case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &dnsErr) && dnsErr.Timeout():
			result.Status = "timeout"
		case dnsErr != nil && dnsErr.IsNotFound:
		default:
			result.Status = "failed"
		}
		return result
	}
	var out []string
	for _, ip := range ips {
		if ip.Is4() {
			out = append(out, ip.String())
		}
	}
	if len(out) > 0 {
		result.Status = "ok"
		result.Answer = strings.Join(out, ", ")
	}
	return result
}

// DNSInterfaces only suggests links visible to the running process. If the
// namespace cannot be verified the editor still allows manual input.
func DNSInterfaces(pid int) []string {
	if pid <= 0 || !process.SharesNetworkNamespace(pid) {
		return nil
	}
	links, err := net.Interfaces()
	if err != nil {
		return nil
	}
	return dnsInterfaceNames(links)
}

var managedDNSLink = regexp.MustCompile(`^lc[0-9a-f]{12}$`)

func dnsInterfaceNames(links []net.Interface) []string {
	var names []string
	for _, link := range links {
		if link.Flags&(net.FlagUp|net.FlagLoopback) != net.FlagUp || !mihomo.ValidDNSInterface(link.Name) || managedDNSLink.MatchString(link.Name) {
			continue
		}
		names = append(names, link.Name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}
