//go:build !linux

package process

import "os"

func Listeners(int, map[int]bool) ([]Listener, error) {
	return nil, os.ErrNotExist
}

func AccountListeners(int, map[int]bool) ([]Listener, error) { return nil, os.ErrNotExist }
func SharesNetworkNamespace(pid int) bool                    { return false }

func RunsVerifiedExecutable(pid int, path string, verified os.FileInfo) bool { return false }
