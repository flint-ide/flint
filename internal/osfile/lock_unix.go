//go:build unix

package osfile

import (
	"errors"
	"os"
	"syscall"
)

// Lock takes an exclusive lock on the file at path, waiting for whoever
// holds it, and returns what releases it. The file is created 0600 and
// stays; a symbolic link is refused. The system drops the lock when the
// process dies, so a crash never leaves one behind.
func Lock(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, &os.PathError{Op: "lock", Path: path, Err: err}
	}
	return func() { f.Close() }, nil
}
