//go:build !linux

package terminal

func sudoOverSSH() bool { return false }
