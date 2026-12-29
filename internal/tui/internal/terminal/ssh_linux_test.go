package terminal

import (
	"os"
	"testing"

	"github.com/nelvko/lazyclash/internal/process"
)

func TestSSHBehindSudo(t *testing.T) {
	for name, remote := range map[string]bool{
		"sshd": true, "sshd-session": true, "dropbear": true,
		"kitty": false, "ssh": false, "sshd-helper": false,
	} {
		t.Run(name, func(t *testing.T) {
			parents := []string{name, "bash", "sudo", "sudo"}
			got := hasSSHParent(5, func(pid int) (process.Stat, error) {
				if pid <= 1 || pid > 5 {
					t.Fatal("looked beyond the session")
				}
				return process.Stat{Comm: parents[pid-2], ParentPID: pid - 1}, nil
			})
			if got != remote {
				t.Fatalf("remote = %t, want %t", got, remote)
			}
		})
	}
	if hasSSHParent(5, func(int) (process.Stat, error) { return process.Stat{}, os.ErrNotExist }) {
		t.Fatal("missing parent treated as an SSH server")
	}
}
