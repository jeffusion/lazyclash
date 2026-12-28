package sysproxy

import (
	"context"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/nelvko/lazyclash/internal/proxy"
)

const (
	plasmaLayout             = "_file_layout"
	errKConfig   unavailable = "cannot safely update kioslaverc. Check ownership, permissions and XDG_CONFIG_DIRS"
	errKiosk     unavailable = "Plasma proxy settings are locked. Check the kioslaverc policy or use the terminal proxy"
	errKFormat   unavailable = "cannot safely interpret kioslaverc. Check for duplicate or specially encoded proxy settings"
	errLocked    unavailable = "kioslaverc is busy. Close the Plasma proxy settings panel and retry"
)

var plasmaKeys = []string{"ProxyType", "httpProxy", "httpsProxy", "ftpProxy", "socksProxy", "NoProxyFor", "ReversedException"}

func plasmaSettings(s session) desktopSettings {
	return desktopSettings{database: "kioslaverc", canTakeOver: plasmaCanTakeOver, target: plasmaTarget,
		access: func(ctx context.Context, c *change) (snapshot, error) {
			paths, err := plasmaPaths(s.config, os.Getenv("XDG_CONFIG_DIRS"))
			if err != nil {
				return nil, err
			}
			return paths.access(ctx, c)
		},
		refresh: func(ctx context.Context) error {
			// An empty protocol reloads all KIO workers. Qt/libproxy also
			// watch the file. A failed notification can be retried separately.
			bus, err := openBus(ctx, s.bus)
			if err == nil {
				defer bus.Close()
				err = bus.Emit("/KIO/Scheduler", "org.kde.KIO.Scheduler.reparseSlaveConfiguration", "")
			}
			if err != nil {
				return errors.New("could not notify running KDE applications to reload their proxy")
			}
			return nil
		},
	}
}

func plasmaCanTakeOver(s snapshot) bool {
	if len(s) != len(plasmaKeys)+1 || s["ProxyType"].Value != "0" || s[plasmaLayout].User {
		return false
	}
	layout, ok := s[plasmaLayout].Value.(string)
	if !ok {
		return false
	}
	switch layout {
	case "absent", "file", "group":
	default:
		hash, found := strings.CutPrefix(strings.TrimPrefix(layout, "group-"), "unterminated:")
		if _, err := hex.DecodeString(hash); !found || len(hash) != 64 || err != nil {
			return false
		}
	}
	for _, key := range plasmaKeys {
		value, ok := s[key].Value.(string)
		if !ok || strings.ContainsAny(value, "@\r\n\x00\\") {
			return false
		}
		if strings.HasSuffix(key, "Proxy") && value != "" {
			// A dormant URL containing a token, path, or query cannot be
			// placed in the restoration journal. KDE separates ports by space.
			address := strings.ReplaceAll(value, " ", ":")
			if !strings.Contains(address, "://") {
				address = "http://" + address
			}
			u, err := url.Parse(address)
			if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
				return false
			}
		}
	}
	switch strings.ToLower(s["ReversedException"].Value.(string)) {
	case "false", "0", "no", "off", "true", "1", "yes", "on":
		return !strings.Contains(s["NoProxyFor"].Value.(string), "://")
	}
	return false
}

func plasmaTarget(original snapshot, ep endpoint) snapshot {
	port := ep.Port
	base := original["NoProxyFor"].Value.(string)
	var hosts []string
	// A reversed list names sites to proxy. It cannot be merged with
	// ordinary bypass entries without inverting the user's exceptions.
	switch strings.ToLower(original["ReversedException"].Value.(string)) {
	case "false", "0", "off", "no":
		if base != "" {
			hosts = strings.Split(base, ",")
		}
	}
	for _, host := range ep.Bypass {
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	address := proxy.Host + " " + strconv.Itoa(port)
	http, socks := field{"http://" + address, true}, field{"socks://" + address, true}
	return snapshot{plasmaLayout: {"group", false}, "ProxyType": {"1", true}, "httpProxy": http, "httpsProxy": http, "ftpProxy": http,
		"socksProxy": socks, "NoProxyFor": {strings.Join(hosts, ","), true}, "ReversedException": {"false", true}}
}
