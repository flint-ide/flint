//go:build darwin || linux

package clisock

import (
	"errors"
	"flint/internal/agenthost/hostmode"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flint/internal/cli"
)

// fakePin is a pinned process the test ends.
type fakePin struct {
	mu     sync.Mutex
	gone   bool
	closed bool
}

func (p *fakePin) end() { p.mu.Lock(); p.gone = true; p.mu.Unlock() }

func (p *fakePin) Alive() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone || p.closed {
		return errPinGone
	}
	return nil
}

func (p *fakePin) Close() { p.mu.Lock(); p.closed = true; p.mu.Unlock() }

func (p *fakePin) isClosed() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.closed }

func TestPinPIDNoticesTheProcessEnded(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skip("no sleep:", err)
	}
	pin, err := pinPID(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatal(err)
	}
	defer pin.Close()
	if err := pin.Alive(); err != nil {
		t.Fatalf("a running process: %v", err)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if err := pin.Alive(); !errors.Is(err, errPinGone) {
		t.Errorf("an ended process: %v", err)
	}
	if _, err := pinPID(0); err == nil {
		t.Error("pid 0 was pinned")
	}
}

func TestPinPeerOfASocket(t *testing.T) {
	dir := shortDir(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	dialed, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer dialed.Close()
	c, err := ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	pid, err := hostmode.PeerPID(c)
	if err != nil || pid != os.Getpid() {
		t.Fatalf("peer = %d, %v", pid, err)
	}
	pin, err := PinPeer(c, pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := pin.Alive(); err != nil {
		t.Errorf("this process: %v", err)
	}
	pin.Close()
}

// Once the pinned bridge has ended, every later command's caller is unknown
// (refused), without trusting a walk of a pid that may be another process's,
// and the pin is let go with the session.
func TestRemoteWhoFailsClosedWhenTheBridgeEnds(t *testing.T) {
	pin := &fakePin{}
	var walks atomic.Int32
	opened := make(chan RemoteOpen, 1)
	_, p, sess := startRemoteServer(t, func(o *Options) {
		o.PinPeer = func(*net.UnixConn, int) (Pinned, error) { return pin, nil }
		o.RemoteWho = func(int) (cli.Caller, error) { walks.Add(1); return cli.Caller{Remote: true, What: RemoteWhat}, nil }
		inner := o.Remote
		o.Remote = func(ro RemoteOpen) RemoteSession { opened <- ro; return inner(ro) }
	})
	c := dialRaw(t, p)
	c.send(t, openLine(tokenOf(t, p)))
	var ro RemoteOpen
	select {
	case ro = <-opened:
	case <-time.After(3 * time.Second):
		t.Fatal("no session")
	}
	if got := ro.Who(); !got.Remote || got.Unknown {
		t.Fatalf("who while the bridge runs = %+v", got)
	}
	pin.end()
	n := walks.Load()
	if got := ro.Who(); got.Remote || !got.Unknown {
		t.Errorf("who after the bridge ended = %+v", got)
	}
	if walks.Load() != n {
		t.Error("the pid of an ended bridge was walked")
	}
	_ = c.Close()
	select {
	case <-sess.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the session was not closed")
	}
	waitUntil(t, "the pin let go", pin.isClosed)
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
