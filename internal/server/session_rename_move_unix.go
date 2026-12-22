//go:build unix && !linux && !darwin

package server

import "os"

// renameNoReplace moves oldPath to newPath without overwriting an existing
// destination. Link fails if the destination exists, preserving the
// no-replace guarantee of the rename on platforms without an equivalent
// rename syscall.
func renameNoReplace(oldPath, newPath string) error {
	if err := os.Link(oldPath, newPath); err != nil {
		return err
	}
	if err := os.Remove(oldPath); err != nil {
		_ = os.Remove(newPath)
		return err
	}
	return nil
}
