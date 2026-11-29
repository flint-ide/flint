//go:build windows

package hostmode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"flint/internal/agenthost/client"
	"flint/internal/winpipe"
)

func TestHostFilesWhileRunningAndAfterStopping(t *testing.T) {
	cfg := shortDir(t)
	paths, stop := startHost(t, cfg, time.Hour)

	if !strings.HasPrefix(paths.Sock, winpipe.Prefix+"flint-") {
		t.Errorf("the host listens on %q, want a flint pipe", paths.Sock)
	}
	if want := filepath.Join(cfg, "run"); paths.Dir != want {
		t.Errorf("run directory = %q, want %q", paths.Dir, want)
	}
	for _, path := range []string{paths.Lock, paths.Token} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("%s: %v", filepath.Base(path), err)
		}
	}
	// What a client does first: the directory and the token are private.
	if _, err := readToken(paths.Token); err != nil {
		t.Errorf("the token is not readable as a private file: %v", err)
	}
	fi, err := os.Lstat(paths.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPrivate(paths.Dir, fi, true); err != nil {
		t.Errorf("the run directory is not private: %v", err)
	}

	if err := stop(); err != nil {
		t.Errorf("run = %v", err)
	}
	if _, err := os.Lstat(paths.Token); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the token is still there: %v", err)
	}
	if _, err := dialAddr(context.Background(), paths.Sock); !errors.Is(err, ErrNotRunning) {
		t.Errorf("the pipe still answers: %v", err)
	}
	l, err := acquireLock(paths.Lock)
	if err != nil {
		t.Fatalf("the lock was not released: %v", err)
	}
	l.release()
}

// A client finds the host through its pipe and says hello with the token.
func TestDialSaysHelloOverThePipe(t *testing.T) {
	cfg := shortDir(t)
	startHost(t, cfg, time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := Dial(ctx, cfg, client.Config{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := c.Hello(); got.Pid != os.Getpid() || got.Version != "test" {
		t.Errorf("hello = %+v", got)
	}
}

func TestLockIsExclusive(t *testing.T) {
	path := filepath.Join(shortDir(t), "host.lock")
	first, err := acquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireLock(path); !errors.Is(err, ErrAlreadyRunning) {
		t.Errorf("second lock = %v, want ErrAlreadyRunning", err)
	}
	first.release()
	again, err := acquireLock(path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	again.release()
}

func TestPrepareDirIsPrivateAndRefusesAFile(t *testing.T) {
	dir := filepath.Join(shortDir(t), "a", "run")
	if err := prepareDir(dir); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPrivate(dir, fi, true); err != nil {
		t.Errorf("a fresh run directory is not private: %v", err)
	}
	file := filepath.Join(shortDir(t), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDir(file); err == nil {
		t.Error("prepareDir accepted a file")
	}
}

// A token written in a private directory is private; one anyone could read is
// refused.
func TestTokenFileInheritsPrivacyAndAnExtraEntryIsRefused(t *testing.T) {
	dir := filepath.Join(shortDir(t), "run")
	if err := prepareDir(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, tokenName)
	token, err := writeToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := readToken(path); err != nil || got != token {
		t.Fatalf("readToken = %q, %v", got, err)
	}
	// Add an entry for Everyone: the file is no longer a secret.
	everyone, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	user, _ := winpipe.CurrentUser()
	sd, err := windows.SecurityDescriptorFromString("D:PAI(A;;FA;;;" + user.String() + ")(A;;FR;;;" + everyone.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, _ := sd.DACL()
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := readToken(path); err == nil {
		t.Error("readToken accepted a token Everyone can read")
	}
}

func TestHostCreationFlags(t *testing.T) {
	const base = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW
	for _, tt := range []struct {
		name      string
		breakaway bool
		want      uint32
	}{
		{"breaking away from the job", true, base | windows.CREATE_BREAKAWAY_FROM_JOB},
		{"the retry inside the job", false, base},
	} {
		if got := hostCreationFlags(tt.breakaway); got != tt.want {
			t.Errorf("%s: flags = %#x, want %#x", tt.name, got, tt.want)
		}
	}
}

// The test binary is the host (FLINT_TEST_AGENT_HOST, see TestMain): its
// readiness line comes back through the inherited handle named in
// --ready-fd, and the client then finds the host on its pipe.
func TestSpawnReadinessThroughInheritedHandle(t *testing.T) {
	cfg := shortDir(t)
	t.Setenv("FLINT_CONFIG_DIR", cfg)
	t.Setenv("FLINT_TEST_AGENT_HOST", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	c, err := Spawn(ctx, cfg, client.Config{Version: "spawn-test"})
	if err != nil {
		t.Fatal(err)
	}
	pid := c.Hello().Pid
	t.Cleanup(func() {
		_ = c.Close()
		if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
			_ = windows.TerminateProcess(h, 1)
			windows.CloseHandle(h)
		}
	})
	if pid == 0 || pid == os.Getpid() {
		t.Errorf("host pid = %d", pid)
	}
}
