package tun

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/nelvko/lazyclash/internal/diag"
	"github.com/nelvko/lazyclash/internal/mihomo"
)

// These are lookup hints for absent fields in the native API. They are never
// written to a configuration or used to create routes or rules.
func resources(cfg mihomo.TUNConfig) Resources {
	p := Resources{Device: cfg.Device, Redirect: cfg.AutoRedirect, IPv6: len(cfg.Inet6Address) > 0}
	// With automatic routing off, sing-tun still routes IPv6 traffic
	// explicitly bound to the interface, at a kernel-selected priority.
	// No fixed priority range belongs to that output-interface rule.
	if cfg.AutoRoute || p.IPv6 {
		p.Table = cfg.Table
		if p.Table == 0 {
			p.Table = 2022
		}
	}
	if cfg.AutoRoute {
		// Address sets enable sing-tun's mark mode. Its fallback lookup
		// also reserves a priority outside the main window.
		if cfg.AutoRedirect && (len(cfg.RouteAddressSet) > 0 || len(cfg.RouteExcludeAddressSet) > 0) {
			p.Fallback = cfg.Fallback
			if p.Fallback == 0 {
				p.Fallback = 32768
			}
		}
		p.Rule = cfg.Rule
		if p.Rule == 0 {
			p.Rule = 9000
		}
	}
	return p
}

type routeEntry struct {
	family                  byte
	output                  string
	table, device, priority int
	data                    []byte
}

// Use read-only rtnetlink dumps in the caller's network namespace. In
// particular this does not invoke a privileged ip executable or parse
// localized output. rtmsg and fib_rule_hdr both precede attributes by 12 bytes.
func dumpRoutes(rules bool) ([]routeEntry, error) {
	request, reply := unix.RTM_GETROUTE, uint16(unix.RTM_NEWROUTE)
	if rules {
		request, reply = unix.RTM_GETRULE, unix.RTM_NEWRULE
	}
	raw, err := syscall.NetlinkRIB(request, unix.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	messages, err := syscall.ParseNetlinkMessage(raw)
	if err != nil {
		return nil, err
	}
	var result []routeEntry
	for _, m := range messages {
		if m.Header.Flags&unix.NLM_F_DUMP_INTR != 0 {
			return nil, errors.New("routes changed during TUN verification")
		}
		if m.Header.Type != reply {
			continue
		}
		if len(m.Data) < unix.SizeofRtMsg {
			return nil, errors.New("truncated network routing information")
		}
		e := routeEntry{family: m.Data[0], table: int(m.Data[4]), data: m.Data}
		if e.family != unix.AF_INET && e.family != unix.AF_INET6 {
			continue
		}
		m.Header.Type = unix.RTM_NEWROUTE
		attrs, err := syscall.ParseNetlinkRouteAttr(&m)
		if err != nil {
			return nil, err
		}
		for _, a := range attrs {
			if rules && a.Attr.Type == unix.FRA_OIFNAME {
				e.output = unix.ByteSliceToString(a.Value)
			}
			if len(a.Value) != 4 {
				continue
			}
			value := int(binary.NativeEndian.Uint32(a.Value))
			switch {
			case rules && a.Attr.Type == unix.FRA_PRIORITY:
				e.priority = value
			case !rules && a.Attr.Type == unix.RTA_OIF:
				e.device = value
			case rules && a.Attr.Type == unix.FRA_TABLE || !rules && a.Attr.Type == unix.RTA_TABLE:
				e.table = value
			}
		}
		result = append(result, e)
	}
	return result, nil
}

type routing struct{ rules, routes []routeEntry }

func (p Resources) inspectRoutes() (routing, error) {
	var r routing
	if p.Table == 0 {
		return r, nil
	}
	routes, err := dumpRoutes(false)
	if err != nil {
		return r, err
	}
	rules, err := dumpRoutes(true)
	if err != nil {
		return r, err
	}
	for _, entry := range routes {
		if entry.table == p.Table {
			r.routes = append(r.routes, entry)
		}
	}
	for _, e := range rules {
		if e.table == p.Table || p.rulePriority(e.priority) {
			r.rules = append(r.rules, e)
		}
	}
	return r, nil
}

func (p Resources) rulePriority(priority int) bool {
	return p.Rule > 0 && priority >= p.Rule && priority <= p.Rule+10 || p.Fallback > 0 && priority == p.Fallback
}

func (r routing) empty() bool { return len(r.rules) == 0 && len(r.routes) == 0 }

func (r routing) verify(p Resources) error {
	if p.Table == 0 {
		return nil
	}
	for _, entry := range r.routes {
		if entry.device != p.Index {
			return fmt.Errorf("TUN routing table %d has a conflicting interface", p.Table)
		}
	}
	if p.Rule == 0 {
		// Only sockets explicitly bound to this device may use the
		// manual IPv6 route. An ordinary catch-all would be a conflict.
		if !p.IPv6 || len(r.rules) != 1 || r.rules[0].output != p.Device || r.rules[0].family != unix.AF_INET6 ||
			!slices.ContainsFunc(r.routes, func(e routeEntry) bool { return e.family == unix.AF_INET6 && e.table == p.Table }) {
			return errors.New("cannot verify the TUN IPv6 output-interface rule")
		}
		return nil
	}
	for _, family := range []byte{unix.AF_INET, unix.AF_INET6} {
		if family == unix.AF_INET6 && !p.IPv6 {
			continue
		}
		matches := func(e routeEntry) bool { return e.table == p.Table && e.family == family }
		if !slices.ContainsFunc(r.routes, matches) || !slices.ContainsFunc(r.rules, matches) {
			return fmt.Errorf("missing TUN routes or policy rules for %s in table %d", map[byte]string{unix.AF_INET: "IPv4", unix.AF_INET6: "IPv6"}[family], p.Table)
		}
	}
	return nil
}

func deviceConflict(name string) error {
	return diag.New("diagnostic.tun.deviceConflict", "Network device %q is still present or in use.", name)
}

// With an implicit name, only Mihomo knows which interface it will open.
// Record pre-existing indices so a successful readback cannot claim a
// third-party device. Never write an inferred name into the user's YAML.
func (o Owner) checkDevice(name string) (map[int]string, error) {
	links, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	existing := make(map[int]string)
	for _, link := range links {
		known := func(p Resources) bool {
			return p.Device == link.Name && (p.Index == link.Index || p.Index == 0 && o.Phase == Preparing)
		}
		pendingDefault := o.Phase == Preparing && o.Device == "" && o.Previous != nil && o.Previous.NativeName && o.Previous.Device == link.Name
		if known(o.Resources) || o.Previous != nil && known(*o.Previous) || pendingDefault {
			continue
		}
		if link.Name == name {
			return nil, deviceConflict(name)
		}
		existing[link.Index] = link.Name
	}
	return existing, nil
}

// On retry or rollback keep both sides of a pending switch until the
// readback proves that the old resources are gone. A third layout would
// discard the only surviving evidence of one of the first two.
func (o Owner) previousFor(next Resources) (*Resources, error) {
	matches := func(p Resources) bool {
		return (p.Device == next.Device || p.NativeName && next.Device == "") &&
			p.Table == next.Table && p.Rule == next.Rule && p.Fallback == next.Fallback && p.Redirect == next.Redirect
	}
	if o.Previous == nil || matches(*o.Previous) {
		return &o.Resources, nil
	}
	if matches(o.Resources) {
		return o.Previous, nil
	}
	return nil, errors.New("another TUN configuration change is still pending")
}

// sing-tun removes a whole window of priorities on reconfiguration. If
// another VPN added a rule there, do not ask Mihomo to replace the listener.
// The controller supplies routing options and the resolved device name.
// Only the committed observation has an ifindex and knows whether the
// device name was originally omitted from YAML.
func (p Resources) matchListener(cfg mihomo.TUNConfig) error {
	actual := resources(cfg)
	actual.Index, actual.NativeName = p.Index, p.NativeName
	if actual != p {
		return diag.New("diagnostic.tun.routeChanged", "Mihomo's active TUN device or routing settings differ from the managed configuration.")
	}
	return nil
}

func (o Owner) checkRuleOwnership() error {
	if o.Phase != Active || o.RulesDigest == "" {
		return nil
	}
	state, err := o.inspectRoutes()
	if err != nil {
		return err
	}
	return state.verifyFingerprint(o.RulesDigest)
}

// An empty set can be safely withdrawn. Reporting it as active still
// requires verify to find every expected family and lookup.
func (r routing) verifyFingerprint(digest string) error {
	if digest != "" && len(r.rules) > 0 && r.fingerprint() != digest {
		return diag.New("diagnostic.tun.policyConflict", "The active TUN policy rules have changed. Check for another VPN before switching TUN.")
	}
	return nil
}

func (p Resources) linkGone() error {
	if p.Device == "" {
		return nil
	}
	links, err := net.Interfaces()
	if err != nil {
		return err
	}
	for _, link := range links {
		if link.Name == p.Device || p.Index != 0 && link.Index == p.Index {
			return deviceConflict(link.Name)
		}
	}
	return nil
}

func (p Resources) released() error {
	if err := p.linkGone(); err != nil {
		return err
	}
	state, err := p.inspectRoutes()
	if err != nil {
		return err
	}
	if !state.empty() {
		return diag.New("diagnostic.tun.residual", "TUN network resources remain (table %d, rule priority %d). Administrator review required.", p.Table, p.Rule)
	}
	return nil
}

func (o Owner) released() error {
	if err := o.Resources.released(); err != nil {
		return err
	}
	if o.Previous != nil {
		return o.Previous.released()
	}
	return nil
}

// Linux tun_get_drvinfo reports the same driver for TUN and TAP. Its
// bus_info identifies the mode. Query a socket in our own network namespace:
// a sysfs mount inherited across setns may still show the outer devices.
func tunDriver(info *unix.EthtoolDrvinfo) bool {
	return unix.ByteSliceToString(info.Driver[:]) == "tun" && unix.ByteSliceToString(info.Bus_info[:]) == "tun"
}

func (p Resources) verifyLink(cfg *mihomo.TUNConfig) (int, error) {
	if !mihomo.ValidDevice(p.Device) {
		return 0, errors.New("Mihomo did not report a TUN device")
	}
	link, err := net.InterfaceByName(p.Device)
	if err != nil {
		return 0, err
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	defer unix.Close(fd)
	driver, err := unix.IoctlGetEthtoolDrvinfo(fd, link.Name)
	if err != nil {
		return 0, fmt.Errorf("cannot verify the TUN device driver: %w", err)
	}
	if !tunDriver(driver) {
		return 0, errors.New("the reported interface is not a TUN device")
	}
	if link.Flags&net.FlagUp == 0 || p.Index != 0 && link.Index != p.Index {
		return 0, errors.New("TUN interface is down or changed")
	}
	if cfg != nil {
		if cfg.MTU != 0 && cfg.MTU != link.MTU {
			return 0, diag.New("diagnostic.tun.mtuChanged", "The TUN interface MTU differs from the value reported by Mihomo.")
		}
		addresses, err := link.Addrs()
		if err != nil {
			return 0, err
		}
		for _, addr := range slices.Concat(cfg.Inet4Address, cfg.Inet6Address) {
			prefix, err := netip.ParsePrefix(addr)
			if err != nil || !slices.ContainsFunc(addresses, func(a net.Addr) bool { return a.String() == prefix.String() }) {
				return 0, diag.New("diagnostic.tun.addrChanged", "The TUN interface is missing an address reported by Mihomo.")
			}
		}
	}
	return link.Index, nil
}

// A system instance can clean up after SIGKILL only if the complete set of
// rules is identical to its own post-activation observation. No user-owned
// record is evidence for a privileged cleanup. Kernel detached flags are
// dynamic when the TUN disappears.
func (r routing) fingerprint() string {
	if len(r.rules) == 0 {
		return ""
	}
	var sums [][32]byte
	for _, entry := range r.rules {
		data := bytes.Clone(entry.data)
		flags := binary.NativeEndian.Uint32(data[8:])
		binary.NativeEndian.PutUint32(data[8:], flags&^(unix.FIB_RULE_IIF_DETACHED|unix.FIB_RULE_OIF_DETACHED))
		sums = append(sums, sha256.Sum256(data))
	}
	slices.SortFunc(sums, func(a, b [32]byte) int { return bytes.Compare(a[:], b[:]) })
	h := sha256.New()
	for _, s := range sums {
		h.Write(s[:])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// A failed reload may already have changed the interface index. Only a
// reservation bound to this same live process can admit that in-flight link.
// Recheck the device and OIF rule, including the previous committed table.
func (r routing) checkConflicts(old Owner, next Resources) error {
	current := old.Resources
	var prior Resources
	if old.Phase == Preparing && old.Previous != nil {
		prior = *old.Previous
		if current.Device == "" && prior.NativeName {
			current.Device = prior.Device
		}
		if current.Index == 0 && current.Device != "" {
			current.Index, _ = current.verifyLink(nil)
		}
	}
	for _, e := range r.routes {
		ownsRoute := func(p Resources) bool {
			return p.Index > 0 && e.device == p.Index && e.table == p.Table
		}
		if !ownsRoute(current) && !ownsRoute(prior) {
			return diag.New("diagnostic.tun.tableInUse", "TUN route table %d is already in use.", next.Table)
		}
	}
	for _, e := range r.rules {
		ownsRule := func(p Resources) bool {
			return p.rulePriority(e.priority) || p.Index > 0 && p.Device != "" && e.output == p.Device &&
				e.family == unix.AF_INET6 && e.table == p.Table
		}
		if !ownsRule(current) && !ownsRule(prior) {
			return diag.New("diagnostic.tun.ruleInUse", "TUN policy rule %d is already in use.", e.priority)
		}
	}
	return nil
}

func (r routing) checkRetired(old, next Resources) error {
	if old.Table != next.Table && len(r.routes) > 0 {
		return errors.New("previous TUN routing table remains active")
	}
	for _, e := range r.rules {
		if old.Table != next.Table && e.table == old.Table || old.rulePriority(e.priority) && !next.rulePriority(e.priority) ||
			old.Rule == 0 && old.Device == e.output && next.Rule != 0 {
			return errors.New("previous TUN routing policy remains active")
		}
	}
	return nil
}
