package update

import (
	"net"
	"testing"
)

// requireLoopback skips a test when the environment forbids TCP sockets (a
// sandbox without networking), so httptest does not panic.
func requireLoopback(t *testing.T) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		if l, err = net.Listen("tcp6", "[::1]:0"); err != nil {
			t.Skipf("no loopback sockets here: %v", err)
		}
	}
	_ = l.Close()
}
