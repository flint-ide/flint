package hostmode

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"testing"
	"time"
)

// shortDir is a directory for a test's config: on Unix a short path under /tmp
// (a socket path is limited to about 100 bytes), elsewhere the test's own.
func shortDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return t.TempDir()
	}
	dir, err := os.MkdirTemp("/tmp", "fh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// readyBuf is a Ready writer that tells when the host said it listens.
type readyBuf struct {
	bytes.Buffer
	closed chan struct{}
}

func newReadyBuf() *readyBuf { return &readyBuf{closed: make(chan struct{})} }

func (r *readyBuf) Close() error { close(r.closed); return nil }

// startHost runs a host in this process on a config dir of its own and waits
// until it listens. The returned func stops it and returns what run returned.
func startHost(t *testing.T, configDir string, idle time.Duration) (paths Paths, stop func() error) {
	t.Helper()
	return startHostWith(t, runConfig{ConfigDir: configDir, Version: "test", Idle: idle})
}

// startHostWith is startHost with the whole configuration (Ready is set here).
func startHostWith(t *testing.T, cfg runConfig) (paths Paths, stop func() error) {
	t.Helper()
	configDir := cfg.ConfigDir
	t.Setenv("XDG_RUNTIME_DIR", configDir) // Linux: keep the run dir inside the temp dir
	ready := newReadyBuf()
	cfg.Ready = ready
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		errc <- run(ctx, cfg)
	}()
	select {
	case <-ready.closed:
	case err := <-errc:
		cancel()
		t.Fatalf("host ended before it was ready: %v", err)
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("host never became ready")
	}
	if ready.String() != "ready\n" {
		t.Errorf("readiness message = %q", ready.String())
	}
	paths = pathsIn(RunDir(configDir))
	var stopped bool
	stop = func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		select {
		case err := <-errc:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("host did not stop")
			return nil
		}
	}
	t.Cleanup(func() { _ = stop() })
	return paths, stop
}
