//go:build unix

package hostmode

import (
	"fmt"
	"io/fs"
	"os"
)

// checkOwner refuses a file or directory that belongs to another user.
func checkOwner(path string, fi fs.FileInfo) error {
	if uid, ok := ownerUID(fi); ok && uid != uint32(os.Getuid()) {
		return fmt.Errorf("%s belongs to user %d, not to us", path, uid)
	}
	return nil
}

// checkPrivate refuses a file or directory that others can access (mode bits).
func checkPrivate(path string, fi fs.FileInfo, _ bool) error {
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s is accessible to others (mode %v)", path, fi.Mode().Perm())
	}
	return nil
}

// repairPrivateDir makes the run directory 0700 when it is not.
func repairPrivateDir(dir string, fi fs.FileInfo) error {
	if fi.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("make the run directory private: %w", err)
		}
	}
	return nil
}
