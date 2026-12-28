//go:build linux

package process

import (
	"net"

	"golang.org/x/sys/unix"
)

// SocketPeer returns the kernel credentials bound to the connected endpoint.
// Missing credentials can never match a managed PID.
func SocketPeer(conn *net.UnixConn) (int, int) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, -1
	}
	pid, uid := 0, -1
	_ = raw.Control(func(fd uintptr) {
		peer, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err == nil {
			pid, uid = int(peer.Pid), int(peer.Uid)
		}
	})
	return pid, uid
}
