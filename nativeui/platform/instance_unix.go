//go:build unix

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// instanceLock is a lock file held with flock(2), as Wails v3.1.0's
// createLockFile (pkg/application/single_instance_darwin_shared.go): the
// kernel drops it when the process ends, so a crash leaves no stale lock.
type instanceLock struct{ f *os.File }

func acquireInstanceLock(dir, id string) (instanceLock, bool, error) {
	f, err := os.OpenFile(filepath.Join(dir, id+".lock"), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return instanceLock{}, false, fmt.Errorf("single instance: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if err == syscall.EWOULDBLOCK {
			return instanceLock{}, false, nil
		}
		return instanceLock{}, false, fmt.Errorf("single instance: lock: %w", err)
	}
	return instanceLock{f: f}, true, nil
}

// release unlocks and closes the file. The file itself stays: removing it
// would let a third launch lock a new file while a second still waits on
// the old one.
func (l instanceLock) release() {
	if l.f != nil {
		_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
		_ = l.f.Close()
	}
}

// instanceDir is a directory only this user can use: flint-<uid> in
// $XDG_RUNTIME_DIR (Linux; already per-user) or in the temporary directory
// ($TMPDIR, per-user on macOS as NSTemporaryDirectory, which Wails used;
// /tmp elsewhere, hence the checks).
func instanceDir() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" || !filepath.IsAbs(base) {
		base = os.TempDir()
	}
	uid := os.Getuid()
	dir := filepath.Join(base, "flint-"+strconv.Itoa(uid))
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return "", fmt.Errorf("single instance: %w", err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("single instance: %w", err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || !ok || int(st.Uid) != uid || fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("single instance: %s is not a private directory of this user", dir)
	}
	return dir, nil
}
