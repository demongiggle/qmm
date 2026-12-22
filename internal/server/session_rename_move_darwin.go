//go:build darwin

package server

import "golang.org/x/sys/unix"

// renameNoReplace moves oldPath to newPath without overwriting an existing
// destination.
func renameNoReplace(oldPath, newPath string) error {
	return unix.RenameatxNp(unix.AT_FDCWD, oldPath, unix.AT_FDCWD, newPath, unix.RENAME_EXCL)
}
