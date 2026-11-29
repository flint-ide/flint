package hostmode

import (
	"context"
	"os"
	"testing"
	"time"
)

// A window that did not start the host (it was reopened) still learns the
// host's pid when it connects, from the connection and not a command line.
func TestHostPIDLearnedOnConnect(t *testing.T) {
	connected.Store(0)
	spawned.Store(0)
	t.Cleanup(func() { connected.Store(0) })
	dir := shortDir(t)
	_, stop := startHost(t, dir, time.Minute)
	defer func() { _ = stop() }()
	if got := HostPID(); got != 0 {
		t.Fatalf("HostPID before connecting = %d, want 0", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := dialSocket(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.conn.Close()
	// The host runs in this process, so the server's pid is ours.
	if got := HostPID(); got != os.Getpid() {
		t.Errorf("HostPID after connecting = %d, want %d", got, os.Getpid())
	}
}
