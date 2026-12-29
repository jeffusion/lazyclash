package terminal

import (
	"os"
	"sync"

	"github.com/nelvko/lazyclash/internal/process"
)

// sudo normally drops SSH_TTY, SSH_CONNECTION and SSH_CLIENT. Recover
// the transport hint once, before the first paint. Process names are
// untrusted and only affect terminal rendering and input handling.
var sudoOverSSH = sync.OnceValue(func() bool {
	return hasSSHParent(os.Getppid(), process.ReadStat)
})

func hasSSHParent(pid int, read func(int) (process.Stat, error)) bool {
	// A login can include shells, wrappers and sudo's PTY monitor.
	for depth := 0; pid > 1 && depth < 16; depth++ {
		stat, err := read(pid)
		if err != nil {
			return false
		}
		switch stat.Comm {
		case "sshd", "sshd-session", "dropbear":
			return true
		}
		pid = stat.ParentPID
	}
	return false
}
