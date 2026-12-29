package tun

import (
	"encoding/binary"
	"errors"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Never infer ownership from a rule's priority, table or a public claim.
// Only a local, root-owned committed observation can authorize recovery.
// Auto-redirect has additional firewall state which is left for review.
func (o Owner) cleanSystemRules() error {
	if os.Geteuid() != 0 || o.UID != 0 || o.Phase != Active || o.Redirect || o.Previous != nil ||
		o.Index <= 0 || !hexDigest.MatchString(o.RulesDigest) {
		return errors.New("cannot prove ownership of residual network resources")
	}
	if err := o.linkGone(); err != nil {
		return err
	}
	state, err := o.inspectRoutes()
	if err != nil {
		return err
	}
	if len(state.routes) != 0 || state.fingerprint() != o.RulesDigest {
		return errors.New("remaining policy differs from the system instance's recorded rules")
	}
	// Require the detached interface match as a second independent sign of
	// the crash. Delete the exact returned rule messages, never a range.
	detached := false
	for _, rule := range state.rules {
		if binary.NativeEndian.Uint32(rule.data[8:])&unix.FIB_RULE_IIF_DETACHED != 0 {
			detached = true
		}
	}
	if !detached {
		return errors.New("no detached rule for the stopped system instance")
	}
	for _, rule := range state.rules {
		if err := removeObservedRule(rule); err != nil {
			return err
		}
	}
	return nil
}

func removeObservedRule(rule routeEntry) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	timeout := unix.NsecToTimeval(time.Second.Nanoseconds())
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &timeout); err != nil {
		return err
	}
	b := make([]byte, unix.NLMSG_HDRLEN+len(rule.data))
	binary.NativeEndian.PutUint32(b, uint32(len(b)))
	binary.NativeEndian.PutUint16(b[4:], unix.RTM_DELRULE)
	binary.NativeEndian.PutUint16(b[6:], unix.NLM_F_REQUEST|unix.NLM_F_ACK)
	binary.NativeEndian.PutUint32(b[8:], 1)
	copy(b[unix.NLMSG_HDRLEN:], rule.data)
	if err := unix.Sendto(fd, b, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	var reply [8192]byte
	n, from, err := unix.Recvfrom(fd, reply[:], 0)
	if err != nil {
		return err
	}
	src, ok := from.(*unix.SockaddrNetlink)
	msgs, err := syscall.ParseNetlinkMessage(reply[:n])
	if err != nil || !ok || src.Pid != 0 || len(msgs) != 1 || msgs[0].Header.Seq != 1 ||
		msgs[0].Header.Type != unix.NLMSG_ERROR || len(msgs[0].Data) < 4 {
		return errors.New("cannot confirm residual TUN rule removal")
	}
	if code := int32(binary.NativeEndian.Uint32(msgs[0].Data)); code != 0 {
		return syscall.Errno(-code)
	}
	return nil
}
