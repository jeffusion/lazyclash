package sysproxy

import "golang.org/x/sys/unix"

// Install the first file without replacing a concurrent editor's file or
// leaving a second link if the process dies immediately after publication.
func renameNewConfig(tmp, path string) error {
	return unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, path, unix.RENAME_NOREPLACE)
}
