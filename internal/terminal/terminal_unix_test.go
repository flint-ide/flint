//go:build unix

package terminal

import (
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestShellRoundTrip(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	if err := m.Start("t1", Options{Cwd: t.TempDir(), Shell: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Write("t1", []byte("echo flint-$((40+2))\nexit 3\n")); err != nil {
		t.Fatal(err)
	}
	if code := waitExit(t, rec); code != 3 {
		t.Errorf("exit code = %d, want 3", code)
	}
	if !strings.Contains(rec.output(), "flint-42") {
		t.Errorf("output %q does not contain command result", rec.output())
	}
	if err := m.Write("t1", []byte("x")); err == nil {
		t.Error("write after exit should fail")
	}
}

func TestEnvironmentAndCwd(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	dir := t.TempDir()
	err := m.Start("t2", Options{Cwd: dir, Shell: "/bin/sh", Args: []string{"-c", "echo $TERM; pwd"}})
	if err != nil {
		t.Fatal(err)
	}
	waitExit(t, rec)
	out := rec.output()
	if !strings.Contains(out, "xterm-256color") {
		t.Errorf("TERM not set: %q", out)
	}
	// macOS temp dirs live behind the /private symlink.
	if !strings.Contains(out, strings.TrimPrefix(dir, "/private")) {
		t.Errorf("cwd not applied: %q (want %s)", out, dir)
	}
}

func TestResizeAndClose(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	if err := m.Start("t3", Options{Shell: "/bin/sh", Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("t3", Options{Shell: "/bin/sh"}); err == nil {
		t.Error("duplicate id should fail")
	}
	if err := m.Resize("t3", 120, 40); err != nil {
		t.Errorf("resize: %v", err)
	}
	m.Close("t3")
	waitExit(t, rec)
	if err := m.Resize("t3", 1, 1); err == nil {
		t.Error("resize after close should fail")
	}
}

func TestCloseAll(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	if err := m.Start("a", Options{Shell: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	m.CloseAll()
	waitExit(t, rec)
}

func TestCwdFollowsCd(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	t.Cleanup(m.CloseAll)
	start, next := t.TempDir(), t.TempDir()
	if err := m.Start("t3", Options{Cwd: start, Shell: "/bin/sh"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Write("t3", []byte("cd '"+next+"' && echo moved\n")); err != nil {
		t.Fatal(err)
	}
	trim := func(p string) string { return strings.TrimPrefix(p, "/private") }
	deadline := time.Now().Add(5 * time.Second)
	for {
		cwd, err := m.Cwd("t3")
		if err == nil && trim(cwd) == trim(next) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cwd = %q, %v; want %s", cwd, err, next)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := m.Cwd("missing"); err == nil {
		t.Error("Cwd of an unknown terminal should fail")
	}
}

func TestWinsizeDefaults(t *testing.T) {
	ws := winsize(0, -1)
	if ws.Cols != 80 || ws.Rows != 24 {
		t.Errorf("winsize defaults = %dx%d", ws.Cols, ws.Rows)
	}
}

func TestResizeSetsWindowSize(t *testing.T) {
	requirePTY(t)
	rec := newRecorder()
	m := NewManager(rec)
	t.Cleanup(m.CloseAll)
	if err := m.Start("t4", Options{Shell: "/bin/sh", Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	if err := m.Resize("t4", 132, 43); err != nil {
		t.Fatal(err)
	}
	s, err := m.get("t4")
	if err != nil {
		t.Fatal(err)
	}
	// Through SyscallConn, as Resize does: pty.Getsize reads Fd() without
	// holding the descriptor and races with a Close from pump.
	rc, err := s.con.(*unixConsole).pty.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var ws *unix.Winsize
	var gerr error
	if err := rc.Control(func(fd uintptr) { ws, gerr = unix.IoctlGetWinsize(int(fd), unix.TIOCGWINSZ) }); err != nil {
		t.Fatal(err)
	}
	if gerr != nil {
		t.Fatal(gerr)
	}
	if ws.Col != 132 || ws.Row != 43 {
		t.Errorf("window size = %dx%d, want 132x43", ws.Col, ws.Row)
	}
}
