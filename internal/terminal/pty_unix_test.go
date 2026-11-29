//go:build unix

package terminal

import (
	"os"
	"testing"
)

// requirePTY skips a test when the environment forbids pseudo-terminals (a
// sandbox without access to /dev/ptmx), so it reports a skip, not a failure.
func requirePTY(t *testing.T) {
	t.Helper()
	f, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}
	_ = f.Close()
}
