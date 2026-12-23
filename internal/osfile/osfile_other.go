//go:build !unix && !windows

package osfile

import (
	"errors"
	"os"
)

// OpenRegular checks with Lstat first: without O_NOFOLLOW this is the best
// available, and not race-free.
func OpenRegular(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotRegular
	}
	return os.Open(path)
}

// LinkCount is not available here.
func LinkCount(string) (uint32, error) {
	return 0, errors.New("link counts are not available on this system")
}

// Lock is not available here.
func Lock(string) (unlock func(), err error) {
	return nil, errors.New("file locks are not available on this system")
}
