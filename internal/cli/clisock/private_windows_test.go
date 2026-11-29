//go:build windows

package clisock

import (
	"os"
	"strings"
	"testing"

	"flint/internal/agenthost/hostmode"
	"flint/internal/winpipe"
)

// assertPrivateFiles: the token is a private file (hostmode checks the owner
// and the access list when it reads it), the run directory exists, and the
// server listens on a named pipe.
func assertPrivateFiles(t *testing.T, p Paths) {
	t.Helper()
	if _, err := hostmode.ReadToken(p.Token); err != nil {
		t.Errorf("the token is not private: %v", err)
	}
	if fi, err := os.Lstat(p.Dir); err != nil || !fi.IsDir() {
		t.Errorf("run directory: %v, %v", fi, err)
	}
	if !strings.HasPrefix(p.Sock, winpipe.Prefix+"flint-") || !strings.HasSuffix(p.Sock, "-cli") {
		t.Errorf("the command line listens on %q", p.Sock)
	}
}
