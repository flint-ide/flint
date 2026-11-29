//go:build unix

package osfile

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// OpenRegular opens path read-only if, at the moment it is opened, it is a
// regular file and not a symbolic link. It never blocks on a FIFO or a
// device. The caller reads from the returned file only.
func OpenRegular(path string) (*os.File, error) {
	// O_NONBLOCK: opening a FIFO doesn't wait for a writer. O_NOFOLLOW: a
	// link as the last component is refused. The Stat then refuses whatever
	// else is not regular.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ELOOP) { // O_NOFOLLOW met a symbolic link
		return nil, fmt.Errorf("%w: %s", ErrNotRegular, path)
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("%w: %s", ErrNotRegular, path)
	}
	return f, nil
}

// LinkCount is the number of hard links to the file at path (not following
// a final symbolic link).
func LinkCount(path string) (uint32, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("no link count for %s", path)
	}
	return uint32(st.Nlink), nil
}
