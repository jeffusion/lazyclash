package mihomo

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nelvko/lazyclash/internal/diag"
)

// TUNSettings stores only explicitly pinned fields. Nil means inherit, including
// for lists, where an explicit [] must mask the profile and Mihomo's defaults.
// The switch is deliberately not part of this type.
type TUNSettings struct {
	Device              string    `json:"device,omitempty"`
	Stack               string    `json:"stack,omitempty"`
	MTU                 int       `json:"mtu,omitempty"`
	AutoRoute           *bool     `json:"auto-route,omitempty"`
	AutoRedirect        *bool     `json:"auto-redirect,omitempty"`
	AutoDetectInterface *bool     `json:"auto-detect-interface,omitempty"`
	StrictRoute         *bool     `json:"strict-route,omitempty"`
	DNSMode             string    `json:"dns-mode,omitempty"`
	DNSHijack           *[]string `json:"dns-hijack,omitempty"`
	RouteExcludeAddress *[]string `json:"route-exclude-address,omitempty"`
}

func TUNSettingKeys() []string {
	return []string{"device", "stack", "mtu", "auto-route", "auto-redirect", "auto-detect-interface", "strict-route", "dns-mode", "dns-hijack", "route-exclude-address"}
}

func ValidDevice(name string) bool {
	return name != "" && len(name) <= 15 && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/:") && !strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) })
}

func (s TUNSettings) Validate() error {
	if s.Device != "" && !ValidDevice(s.Device) {
		return diag.New("diagnostic.tun.device", "Enter a Linux interface name of at most 15 bytes without whitespace, slash or colon.")
	}
	if !slices.Contains([]string{"", "mips", "mixed", "system", "gvisor"}, s.Stack) ||
		!slices.Contains([]string{"", "disabled", "native", "hijack"}, s.DNSMode) {
		return invalidGeneralSetting()
	}
	if s.MTU != 0 && (s.MTU < 68 || s.MTU > 65535) {
		return diag.New("diagnostic.tun.mtu", "Enter an MTU from 68 to 65535.")
	}
	if s.DNSHijack != nil {
		for i, v := range *s.DNSHijack {
			transport, address, ok := strings.Cut(v, "://")
			if !ok {
				address = v
			} else if transport != "udp" && transport != "tcp" {
				return invalidHijack(i)
			}
			address = strings.Replace(address, "any:", "0.0.0.0:", 1)
			if a, err := netip.ParseAddrPort(address); err != nil || a.Port() == 0 || a.Addr().Zone() != "" {
				return invalidHijack(i)
			}
		}
	}
	if s.RouteExcludeAddress != nil {
		for i, v := range *s.RouteExcludeAddress {
			if _, err := netip.ParsePrefix(v); err != nil {
				return diag.New("diagnostic.tun.exclude", "Enter an IPv4 or IPv6 network in CIDR notation at entry %d.", i+1)
			}
		}
	}
	return nil
}

func invalidHijack(i int) error {
	return diag.New("diagnostic.tun.hijack", "Check DNS hijack entry %d. Use an IP and port or any:53, optionally with tcp:// or udp://.", i+1)
}

// Fields returns independent values with native YAML scalar and sequence types.
func (s TUNSettings) Fields() map[string]any {
	m := make(map[string]any)
	if s.Device != "" {
		m["device"] = s.Device
	}
	if s.Stack != "" {
		m["stack"] = s.Stack
	}
	if s.MTU != 0 {
		m["mtu"] = s.MTU
	}
	if s.DNSMode != "" {
		m["dns-mode"] = s.DNSMode
	}
	for k, v := range map[string]*bool{"auto-route": s.AutoRoute, "auto-redirect": s.AutoRedirect, "auto-detect-interface": s.AutoDetectInterface, "strict-route": s.StrictRoute} {
		if v != nil {
			m[k] = *v
		}
	}
	for k, items := range map[string]*[]string{"dns-hijack": s.DNSHijack, "route-exclude-address": s.RouteExcludeAddress} {
		if items != nil {
			m[k] = append([]string{}, (*items)...)
		}
	}
	return m
}

// With changes a single field. A nil value releases it to the merged document.
// Empty list input is intentional and differs from releasing the setting.
func (s TUNSettings) With(key string, value *string) (TUNSettings, error) {
	v := ""
	if value != nil {
		v = strings.TrimSpace(*value)
	}
	var toggle *bool
	switch key {
	case "device":
		if value != nil && v == "" {
			return s, invalidGeneralSetting()
		}
		s.Device = v
	case "stack", "dns-mode":
		if value != nil && v == "" {
			return s, invalidGeneralSetting()
		}
		if key == "stack" {
			s.Stack = strings.ToLower(v)
		} else {
			s.DNSMode = strings.ToLower(v)
		}
	case "mtu":
		s.MTU = 0
		if value != nil {
			n, err := strconv.Atoi(v)
			if err != nil || n == 0 {
				return s, diag.New("diagnostic.tun.mtu", "Enter an MTU from 68 to 65535.")
			}
			s.MTU = n
		}
	case "auto-route", "auto-redirect", "auto-detect-interface", "strict-route":
		if value != nil {
			switch v {
			case "true", "on":
				toggle = new(true)
			case "false", "off":
				toggle = new(false)
			default:
				return s, invalidGeneralSetting()
			}
		}
		switch key {
		case "auto-route":
			s.AutoRoute = toggle
		case "auto-redirect":
			s.AutoRedirect = toggle
		case "auto-detect-interface":
			s.AutoDetectInterface = toggle
		case "strict-route":
			s.StrictRoute = toggle
		}
	case "dns-hijack", "route-exclude-address":
		var list *[]string
		if value != nil {
			items := []string{}
			for _, item := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '\n' }) {
				if item = strings.TrimSpace(item); item != "" {
					items = append(items, item)
				}
			}
			list = &items
		}
		if key == "dns-hijack" {
			s.DNSHijack = list
		} else {
			s.RouteExcludeAddress = list
		}
	default:
		return s, errors.New("unknown TUN setting")
	}
	return s, s.Validate()
}

// TUNFieldText is shared by the form and the override diagnostics.
func TUNFieldText(field any) string {
	switch v := field.(type) {
	case nil:
		return ""
	case []string:
		return strings.Join(v, ", ")
	case []any:
		var out []string
		for _, s := range v {
			out = append(out, fmt.Sprint(s))
		}
		return strings.Join(out, ", ")
	default:
		return fmt.Sprint(v)
	}
}
