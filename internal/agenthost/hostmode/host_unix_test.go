//go:build unix

package hostmode

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHostFilesWhileRunningAndAfterStopping(t *testing.T) {
	cfg := shortDir(t)
	paths, stop := startHost(t, cfg, time.Hour)

	for path, mode := range map[string]os.FileMode{paths.Lock: 0o600, paths.Token: 0o600, paths.Sock: 0o600} {
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(path), err)
		}
		if fi.Mode().Perm() != mode {
			t.Errorf("%s mode = %v, want %v", filepath.Base(path), fi.Mode().Perm(), mode)
		}
	}
	if fi, err := os.Stat(filepath.Dir(paths.Sock)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("run dir = %v, %v", fi, err)
	}

	if err := stop(); err != nil {
		t.Errorf("run = %v", err)
	}
	for _, path := range []string{paths.Sock, paths.Token} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there: %v", filepath.Base(path), err)
		}
	}
	// The lock is free again, and its file stays: removing it would let two
	// hosts hold "the" lock on different inodes.
	l, err := acquireLock(paths.Lock)
	if err != nil {
		t.Fatalf("the lock was not released: %v", err)
	}
	l.release()
}
