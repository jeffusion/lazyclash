package mihomo

import "testing"

func TestDNSServerSummary(t *testing.T) {
	for raw, want := range map[string]string{
		"": "", "192.0.2.1": "192.0.2.1", "2001:db8::1": "2001:db8::1", "fe80::1%private": "×1", "192.0.2.1:53": "×1", "192.0.2.1#private": "×1", "https://user:pass@private/path?q=token#route": "DoH", "tls://private": "DoT", "quic://private": "DoQ", "private://example": "×1", "private\n192.0.2.1": "×2", "192.0.2.1\x1b": "×1",
	} {
		if got := DNSServerSummary(raw); got != want {
			t.Errorf("summary = %q, want %q", got, want)
		}
	}
}

func TestAppliedDNSServerSummary(t *testing.T) {
	rows := appliedDNSPolicies(configDocument{"dns": map[string]any{"nameserver-policy": dnsPolicy{
		{key: "one.example", value: []any{"https://user:pass@private/path?q=token#route"}},
		{key: "two.example", value: "192.0.2.2"},
		{key: "three.example", value: []any{"private", "private"}},
	}}})
	if len(rows) != 3 || rows[0].ServerSummary != "DoH" || rows[1].ServerSummary != "192.0.2.2" || rows[2].ServerSummary != "" || rows[2].ServerCount != 2 {
		t.Fatal(rows)
	}
}
