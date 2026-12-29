package mihomo

import (
	"strings"
	"testing"

	"github.com/nelvko/lazyclash/internal/diag"
)

func TestValidateTUNExclusions(t *testing.T) {
	const conflict = "diagnostic.runtime.tunExclusionsFakeIP"
	const unknown = "diagnostic.runtime.tunExclusionsPoolUnknown"
	for _, tc := range []struct{ name, dns, cidr, code string }{
		{"mapping default", "{}", "198.18.100.0/24", ""},
		{"fake default", "{enhanced-mode: FAKE-IP}", "198.18.100.0/24", conflict},
		{"adjacent", "{enhanced-mode: fake-ip}", "198.19.0.0/16", ""},
		{"custom covers exclusion", "{enable: false, enhanced-mode: fake-ip, fake-ip-range: 10.0.1.1/16}", "10.0.2.0/24", conflict},
		{"custom replaces default", "{enhanced-mode: fake-ip, fake-ip-range: 10.0.1.1/16}", "198.18.100.0/24", ""},
		{"IPv6 supernet", "{enhanced-mode: fake-ip, fake-ip-range6: 'fd12::1/64'}", "fd12::/48", conflict},
		{"only IPv6", "{enhanced-mode: fake-ip, fake-ip-range: '', fake-ip-range6: 'fd12::1/64'}", "198.18.100.0/24", ""},
		{"mapping interface", "{enhanced-mode: redir-host, fake-ip-range: 10.1.2.1/16}", "10.1.2.2/32", "diagnostic.runtime.tunExclusionsInterface"},
		{"mapping interface parent", "{fake-ip-range: 10.1.2.9/16}", "10.1.2.8/29", "diagnostic.runtime.tunExclusionsInterface"},
		{"mapping interface adjacent", "{fake-ip-range: 10.1.2.9/16}", "10.1.2.12/30", ""},
		{"mapping interface empty exclusions", "{fake-ip-range: 10.1.2.9/16}", "", ""},
		{"mapping unused pool", "{enhanced-mode: redir-host, fake-ip-range: 10.1.2.1/16}", "10.1.3.0/24", ""},
		{"wrong family", "{enhanced-mode: fake-ip, fake-ip-range6: 10.1.2.1/16}", "10.1.3.0/24", unknown},
		{"empty pools", "{enhanced-mode: fake-ip, fake-ip-range: ''}", "10.1.3.0/24", unknown},
		{"malformed", "{enhanced-mode: fake-ip, fake-ip-range: [private]}", "10.1.3.0/24", unknown},
		{"clear", "[private", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var list []string
			if tc.cidr != "" {
				list = []string{tc.cidr}
			}
			err := ValidateTUNExclusions([]byte("dns: "+tc.dns), list)
			if tc.code == "" && err == nil {
				return
			}
			if d, ok := err.(*diag.Error); !ok || d.Code != tc.code || len(d.Args) > 0 || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), tc.cidr) {
				t.Fatalf("unexpected diagnostic: %v", err)
			}
		})
	}
}
