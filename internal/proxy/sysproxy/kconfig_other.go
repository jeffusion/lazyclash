//go:build !linux

package sysproxy

import "golang.org/x/sys/unix"

// The desktop backend is Linux-only. Other platforms can run the file tests.
func renameNewConfig(tmp, path string) error { return unix.ENOSYS }
