package mihomo

import (
	"net/netip"
	"strings"

	"github.com/nelvko/lazyclash/internal/diag"
	"gopkg.in/yaml.v3"
)

// ValidateTUNExclusions checks the deployed DNS settings as they will be used
// by managed TUN, which forces DNS and IPv6 on. Ignore upstream details.
func ValidateTUNExclusions(raw []byte, exclusions []string) error {
	if len(exclusions) == 0 {
		return nil
	}
	var cfg struct {
		DNS struct {
			Mode string `yaml:"enhanced-mode"`
			IPv4 string `yaml:"fake-ip-range"`
			IPv6 string `yaml:"fake-ip-range6"`
		}
	}
	// Mihomo config/config.go defaults to DNSMapping with only a v4 range.
	const defaultIPv4 = "198.18.0.1/16"
	cfg.DNS.Mode, cfg.DNS.IPv4 = "redir-host", defaultIPv4
	unknown := diag.New("diagnostic.runtime.tunExclusionsPoolUnknown", "Cannot verify the Fake-IP pools")
	if yaml.Unmarshal(raw, &cfg) != nil {
		return unknown
	}
	mode := strings.ToLower(cfg.DNS.Mode)
	if mode != "fake-ip" && mode != "redir-host" && mode != "normal" {
		return unknown
	}
	// parseTun derives the IPv4 interface /30 from the configured range,
	// even outside fake-ip mode. An explicit empty string disables that pool.
	address := netip.MustParsePrefix(defaultIPv4).Addr()
	var reserved []netip.Prefix
	for family, value := range []string{cfg.DNS.IPv4, cfg.DNS.IPv6} {
		if value == "" {
			continue
		}
		pool, err := netip.ParsePrefix(value)
		if err != nil || pool.Addr().Is4() != (family == 0) || pool.Addr().Is4In6() {
			return unknown
		}
		if family == 0 {
			address = pool.Addr()
		}
		if mode == "fake-ip" {
			reserved = append(reserved, pool)
		}
	}
	if mode == "fake-ip" && len(reserved) == 0 {
		return unknown
	}
	iface := netip.PrefixFrom(address, 30)
	for _, cidr := range exclusions {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			return unknown
		}
		for _, pool := range reserved {
			if prefix.Overlaps(pool) {
				return diag.New("diagnostic.runtime.tunExclusionsFakeIP", "An excluded network overlaps a Fake-IP pool")
			}
		}
		if prefix.Overlaps(iface) {
			return diag.New("diagnostic.runtime.tunExclusionsInterface", "An excluded network overlaps the TUN interface subnet")
		}
	}
	return nil
}
