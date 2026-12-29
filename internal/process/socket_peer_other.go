//go:build !linux

package process

import "net"

// Managed systemd services run on Linux. A live socket on another platform
// cannot be identified as belonging to one of these services.
func SocketPeer(*net.UnixConn) (int, int) { return 0, -1 }
