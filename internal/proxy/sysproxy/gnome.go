package sysproxy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	dconfWriter             = "ca.desrt.dconf"
	errWriter   unavailable = "the dconf writer is unavailable. Check the desktop dconf service or sign in again"
	errDDE      unavailable = "cannot confirm Deepin proxy settings. Check the DDE Network1 service"
)

// All supported GSettings desktops share the /system/proxy/ database.
// The bus-activated writer resolves its own configuration directory. Do
// not let a shell-only override redirect the read side of a transaction.
func gsettingsBackend(s session) desktopSettings {
	return desktopSettings{
		database: "gnome", canTakeOver: gsettingsCanTakeOver, target: gsettingsTarget,
		access: func(ctx context.Context, c *change) (snapshot, error) {
			if s.writerMissing {
				return nil, errWriter
			}
			if s.config != filepath.Join(os.Getenv("HOME"), ".config") {
				return nil, errProfile
			}
			return s.dconf(ctx, c)
		},
	}
}

func (s session) dconf(ctx context.Context, c *change) (snapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil && s.family != "deepin" {
		return s.readDconf()
	}
	bus, err := openBus(ctx, s.bus)
	if err != nil {
		return nil, errBus
	}
	defer bus.Close()
	var blob []byte
	if c != nil {
		blob, err = changeset(c)
		if err != nil {
			return nil, err
		}
	}
	now, err := s.readDconf()
	if err != nil {
		return nil, err
	}
	if s.family == "deepin" && !matchesDDE(ctx, bus, now) {
		return nil, errDDE
	}
	if c == nil {
		return now, nil
	}
	// Change commits the entire group and notifies existing GSettings
	// clients. dconf has no compare-and-swap, so compare just before it.
	if !reflect.DeepEqual(now, c.Before) {
		return nil, errChanged
	}
	if len(blob) == 0 {
		return nil, nil
	}
	var tag string
	err = bus.Object(dconfWriter, "/ca/desrt/dconf/Writer/user").CallWithContext(ctx, dconfWriter+".Writer.Change", 0, blob).Store(&tag)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("could not apply the GSettings proxy transaction")
	}
	return nil, nil
}

// Older DDE installations can have the same schemas but a different
// control-panel backend. Confirm the current service's non-secret values.
func matchesDDE(ctx context.Context, bus *dbus.Conn, values snapshot) bool {
	const service = "org.deepin.dde.Network1"
	var owner string
	if bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, service).Store(&owner) != nil {
		return false
	}
	obj := bus.Object(owner, "/org/deepin/dde/Network1")
	call := func(method string, args ...any) *dbus.Call {
		return obj.CallWithContext(ctx, service+"."+method, dbus.FlagNoAutoStart, args...)
	}
	var mode, list string
	if call("GetProxyMethod").Store(&mode) != nil || values["mode"].Value != mode {
		return false
	}
	var hosts []string
	for _, host := range values["ignore-hosts"].Value.([]any) {
		hosts = append(hosts, host.(string))
	}
	if call("GetProxyIgnoreHosts").Store(&list) != nil || list != strings.Join(hosts, ", ") {
		return false
	}
	for _, scheme := range []string{"http", "https", "ftp", "socks"} {
		var host, port string
		if call("GetProxy", scheme).Store(&host, &port) != nil || values[scheme+".host"].Value != host ||
			port != strconv.Itoa(int(values[scheme+".port"].Value.(float64))) {
			return false
		}
	}
	return true
}
