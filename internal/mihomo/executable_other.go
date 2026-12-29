//go:build !linux

package mihomo

import (
	"errors"
	"os/exec"
)

// Other hosts are used for portable tests and builds, not runtime management.
// Linux file capabilities have no meaning on these hosts.
func checkFileCapabilities(string) error { return nil }

func CheckApprovedExecutable(string, int) error { return errors.New("file capabilities require Linux") }
func runProbe(cmd *exec.Cmd) error              { return cmd.Run() }
