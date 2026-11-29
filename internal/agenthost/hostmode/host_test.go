package hostmode

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestSecondHostLosesTheLock(t *testing.T) {
	cfg := shortDir(t)
	paths, _ := startHost(t, cfg, time.Hour)
	tokenBefore, _ := os.ReadFile(paths.Token)

	err := run(context.Background(), runConfig{ConfigDir: cfg, Version: "test", Idle: time.Hour})
	if !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("second host = %v, want ErrAlreadyRunning", err)
	}
	// The loser must not have touched the winner's files.
	if tokenAfter, _ := os.ReadFile(paths.Token); !bytes.Equal(tokenBefore, tokenAfter) {
		t.Error("the second host replaced the token")
	}
	if c, err := dialAddr(context.Background(), paths.Sock); err != nil {
		t.Errorf("the second host removed the socket: %v", err)
	} else {
		c.Close()
	}
}

func TestIdleHostExitsOnItsOwn(t *testing.T) {
	cfg := shortDir(t)
	t.Setenv("XDG_RUNTIME_DIR", cfg)
	errc := make(chan error, 1)
	go func() {
		errc <- run(context.Background(), runConfig{ConfigDir: cfg, Version: "test", Idle: 100 * time.Millisecond})
	}()
	select {
	case err := <-errc:
		if err != nil {
			t.Errorf("run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("an idle host did not exit")
	}
	paths := pathsIn(RunDir(cfg))
	if _, err := os.Lstat(paths.Token); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the token is still there: %v", err)
	}
	if _, err := dialAddr(context.Background(), paths.Sock); !errors.Is(err, ErrNotRunning) {
		t.Errorf("the socket still answers: %v", err)
	}
}

// A connection that never says hello is not a client: it must not hold the
// host up (it is closed after the hello timeout anyway, which this test sets
// far beyond the idle time so only the counting can end the host).
func TestUnauthenticatedConnectionDoesNotDelayTheIdleExit(t *testing.T) {
	cfg := shortDir(t)
	t.Setenv("XDG_RUNTIME_DIR", cfg)
	ready := newReadyBuf()
	errc := make(chan error, 1)
	go func() {
		errc <- run(context.Background(), runConfig{
			ConfigDir: cfg, Version: "test", Idle: 500 * time.Millisecond, HelloTimeout: time.Hour, Ready: ready,
		})
	}()
	select {
	case <-ready.closed:
	case err := <-errc:
		t.Fatalf("host ended before it was ready: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("host never became ready")
	}
	conn, err := dialAddr(context.Background(), pathsIn(RunDir(cfg)).Sock)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	select {
	case err := <-errc:
		if err != nil {
			t.Errorf("run = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a connection that never said hello kept the host from exiting")
	}
}

func TestHostRefusesToStartWithoutPeerCredentials(t *testing.T) {
	if peerCredSupported {
		t.Skip("this platform has them")
	}
	err := run(context.Background(), runConfig{ConfigDir: shortDir(t), Idle: time.Hour})
	if err == nil {
		t.Fatal("the host started without a way to check its peers")
	}
}

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		host    bool
		readyFD int
		wantErr bool
	}{
		{"a normal start", []string{"flint"}, false, 0, false},
		{"a path to open", []string{"flint", "/home/a/proj"}, false, 0, false},
		{"host mode", []string{"flint", "--agent-host"}, true, 0, false},
		{"host mode with a ready fd", []string{"flint", "--agent-host", "--ready-fd=3"}, true, 3, false},
		{"the flag must come first", []string{"flint", "x", "--agent-host"}, false, 0, false},
		{"a bad fd", []string{"flint", "--agent-host", "--ready-fd=x"}, true, 0, true},
		{"fd 1 is not ours to write", []string{"flint", "--agent-host", "--ready-fd=1"}, true, 0, true},
		{"an unknown host flag", []string{"flint", "--agent-host", "--bogus"}, true, 0, true},
		{"the relay", []string{"flint", "--agent-host", "--stdio"}, true, 0, false},
		{"the relay with a ready fd", []string{"flint", "--agent-host", "--stdio", "--ready-fd=3"}, true, 0, true},
		{"stdio without host mode", []string{"flint", "--stdio"}, false, 0, false},
		{"stdio value is not accepted", []string{"flint", "--agent-host", "--stdio=1"}, true, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, a, err := parseArgs(tt.args)
			if host != tt.host || a.readyFD != tt.readyFD || (err != nil) != tt.wantErr {
				t.Errorf("parseArgs = %v, %+v, %v", host, a, err)
			}
			if a.stdio != (tt.name == "the relay") {
				t.Errorf("stdio = %v", a.stdio)
			}
		})
	}
}

func TestNoPeerCredMessage(t *testing.T) {
	tests := []struct {
		goos string
		want string
	}{
		{"windows", "not supported on Windows yet: no command line"},
		{"freebsd", "this system cannot identify a socket's peer: no command line"},
	}
	for _, tt := range tests {
		if got := NoPeerCredMessage(tt.goos, "no command line"); got != tt.want {
			t.Errorf("NoPeerCredMessage(%q) = %q, want %q", tt.goos, got, tt.want)
		}
	}
}
