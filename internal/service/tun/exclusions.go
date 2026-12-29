package tun

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// NormalizeExclusions preserves the first occurrence of each destination.
// Never round a host address down to a wider network implicitly.
func NormalizeExclusions(values []string) ([]string, error) {
	if len(values) > 16 {
		return nil, errors.New("at most 16 TUN exclusion CIDRs are allowed")
	}
	var out []string
	for i, value := range values {
		p, err := netip.ParsePrefix(strings.TrimSpace(value))
		if err != nil || p.Bits() == 0 || p.Addr().Is4In6() || p != p.Masked() {
			return nil, fmt.Errorf("TUN exclusion %d must be an IPv4 or IPv6 network CIDR with a nonzero prefix and no host bits", i+1)
		}
		if p.Overlaps(subnet4) || p.Overlaps(subnet6) {
			return nil, fmt.Errorf("TUN exclusion %d overlaps a reserved TUN network", i+1)
		}
		if cidr := p.String(); !slices.Contains(out, cidr) {
			out = append(out, cidr)
		}
	}
	return out, nil
}

func validExclusions(values []string) bool {
	normalized, err := NormalizeExclusions(values)
	return err == nil && slices.Equal(values, normalized)
}
