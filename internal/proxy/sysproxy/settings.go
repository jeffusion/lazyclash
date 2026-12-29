package sysproxy

import (
	"maps"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/nelvko/lazyclash/internal/proxy"
)

// Values use their desktop text form. GSettings' ignore-hosts keeps its
// NUL-terminated entries so a comma or empty entry is never lost.
type field struct {
	Value string `json:"value"`
	User  bool   `json:"user"`
}

type snapshot map[string]field

type change struct {
	Before, After snapshot
}

// After resetting an override its inherited value may have changed.
func sameOverrides(a, b snapshot) bool {
	return maps.EqualFunc(a, b, func(x, y field) bool {
		return x.User == y.User && (!x.User || x.Value == y.Value)
	})
}

func (s snapshot) mode() string {
	if v, ok := s["ProxyType"]; ok {
		switch v.Value {
		case "0":
			return "none"
		case "1":
			return "manual"
		case "2":
			return "auto"
		case "3":
			return "wpad"
		case "4":
			return "environment"
		}
	} else {
		switch v := s["mode"].Value; v {
		case "none", "manual", "auto":
			return v
		}
	}
	return ""
}

func (s snapshot) disabled() snapshot {
	off := maps.Clone(s)
	if _, ok := off["ProxyType"]; ok {
		off["ProxyType"] = field{"0", true}
	} else {
		off["mode"] = field{"none", true}
	}
	return off
}

func (s snapshot) target(ep endpoint) snapshot {
	if _, ok := s["ProxyType"]; ok {
		return plasmaTarget(s, ep)
	}
	return gsettingsTarget(s, ep)
}

// Reject incomplete or unsafe backups. PAC URLs and authentication data are
// outside the write set. Turning an external proxy off needs no backup.
func (s snapshot) safeBaseline() bool {
	if s.mode() != "none" {
		return false
	}
	if _, kde := s["ProxyType"]; kde {
		return s.safePlasma()
	}
	if !s["mode"].User || len(s) != len(proxyKeys) {
		return false
	}
	for _, spec := range proxyKeys {
		entry, ok := s[spec.name]
		if !ok {
			return false
		}
		v := entry.Value
		switch spec.kind {
		case "s":
			if spec.name != "mode" && v != "" && !safeHost(v) {
				return false
			}
		case "b":
			if v != "true" && v != "false" {
				return false
			}
		case "i":
			if _, err := strconv.ParseUint(v, 10, 16); err != nil {
				return false
			}
		case "as":
			if v != "" && (!strings.HasSuffix(v, "\x00") || strings.Contains(v, "@") || strings.Contains(v, "://")) {
				return false
			}
		}
	}
	return true
}

// Return a port only when the configured destinations agree on a local
// endpoint. Matching it is a display decision, never permission to write.
func (s snapshot) address() (string, int) {
	_, kde := s["ProxyType"]
	var common string
	var local int
	var labels []string
	for _, scheme := range []string{"http", "https", "socks", "ftp"} {
		var host string
		var port int
		if kde {
			value := s[scheme+"Proxy"].Value
			if value == "" {
				continue
			}
			host, port = plasmaAddress(value)
		} else {
			host = s[scheme+"/host"].Value
			if host == "" {
				continue
			}
			if !safeHost(host) {
				return "", 0
			}
			// The dconf reader already validated the port range.
			port, _ = strconv.Atoi(s[scheme+"/port"].Value)
		}
		if port == 0 {
			return "", 0
		}
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		if len(labels) == 0 {
			common = addr
			if host == proxy.Host || strings.EqualFold(host, "localhost") {
				local = port
			}
		} else if addr != common {
			common, local = "", 0
		}
		labels = append(labels, strings.ToUpper(scheme)+" "+addr)
	}
	if common != "" {
		return common, local
	}
	return strings.Join(labels, " · "), 0
}

func safeHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for _, ch := range host {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}

func (s snapshot) bypass() (string, bool) {
	if v, ok := s["NoProxyFor"]; ok {
		return proxy.DisplayBypass(v.Value)
	}
	return proxy.DisplayBypass(s.ignoreHosts(","))
}

// Preserve native order and duplicates. Only index the bounded additions.
func (e endpoint) mergeHosts(base, separator string) string {
	additions := proxy.Bypass
	if e.Bypass != "" {
		additions += "," + e.Bypass
	}
	remaining := make(map[string]bool, proxy.BypassCount(additions))
	for v := range strings.SplitSeq(additions, ",") {
		remaining[v] = true
	}
	for host := range strings.SplitSeq(base, separator) {
		delete(remaining, host)
	}
	if len(remaining) == 0 {
		return base
	}
	// KConfig separates entries with commas. GSettings terminates every
	// entry with NUL. Preserve the native prefix without splitting or
	// re-encoding it, including empty strings and embedded commas.
	var out strings.Builder
	out.Grow(len(base) + len(additions) + 1)
	out.WriteString(base)
	for host := range strings.SplitSeq(additions, ",") {
		if !remaining[host] {
			continue
		}
		if separator == "," && out.Len() != 0 {
			out.WriteByte(',')
		}
		out.WriteString(host)
		if separator == "\x00" {
			out.WriteByte(0)
		}
		delete(remaining, host)
	}
	return out.String()
}
