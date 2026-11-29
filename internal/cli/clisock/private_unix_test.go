//go:build unix

package clisock

import (
	"os"
	"testing"
)

// assertPrivateFiles: the run directory is 0700, the socket and the token 0600.
func assertPrivateFiles(t *testing.T, p Paths) {
	t.Helper()
	for path, want := range map[string]os.FileMode{p.Dir: 0o700, p.Sock: 0o600, p.Token: 0o600} {
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s has mode %v, want %v", path, fi.Mode().Perm(), want)
		}
	}
}
