//go:build windows

package terminal

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const helperEnv = "FLINT_TERMINAL_HELPER"

// TestMain turns the test binary into the programs the tests run in a tab.
func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "":
		os.Exit(m.Run())
	case "stubborn": // ignores the close event, like a shell that traps SIGHUP
		cb := syscall.NewCallback(func(ctrl uint32) uintptr {
			time.Sleep(time.Hour)
			return 1
		})
		windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler").Call(cb, 1)
		os.Stdout.WriteString("ready\r\n")
		time.Sleep(time.Hour)
	case "block":
		time.Sleep(time.Hour)
	}
	os.Exit(0)
}

func cmdExe() string {
	dir, _ := windows.GetSystemDirectory()
	return filepath.Join(dir, "cmd.exe")
}

func waitOutput(t *testing.T, rec *recorder, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !strings.Contains(rec.output(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("no %q in output %q", want, rec.output())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestStartRunsAShellAndReportsItsExit(t *testing.T) {
	rec := newRecorder()
	m := NewManager(rec)
	if err := m.Start("t1", Options{Cwd: t.TempDir(), Shell: cmdExe(), Args: []string{"/d"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Write("t1", []byte("echo hi\r")); err != nil {
		t.Fatal(err)
	}
	waitOutput(t, rec, "hi")
	if err := m.Write("t1", []byte("exit 3\r")); err != nil {
		t.Fatal(err)
	}
	if code := waitExit(t, rec); code != 3 {
		t.Errorf("exit code = %d, want 3", code)
	}
	if err := m.Write("t1", []byte("x")); err == nil {
		t.Error("write after exit should fail")
	}
}

func TestResizeAndDuplicate(t *testing.T) {
	rec := newRecorder()
	m := NewManager(rec)
	// Closing hangs up the console; a cmd.exe that lingers is killed after the
	// grace period, which must be shorter than waitExit's wait (the default 5s
	// grace equals it).
	m.SetKillGrace(time.Second)
	if err := m.Start("t3", Options{Shell: cmdExe(), Args: []string{"/d"}, Cols: 100, Rows: 30}); err != nil {
		t.Fatal(err)
	}
	if err := m.Start("t3", Options{Shell: cmdExe()}); err == nil {
		t.Error("duplicate id should fail")
	}
	if err := m.Resize("t3", 120, 40); err != nil {
		t.Errorf("resize: %v", err)
	}
	m.Close("t3")
	waitExit(t, rec)
}

// Closing a tab whose shell ignores the close ends it after the grace period,
// and not before: the Windows twin of the Unix SIGHUP test.
func TestCloseKillsAShellThatIgnoresHangUp(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rec := newRecorder()
	m := NewManager(rec)
	m.SetKillGrace(500 * time.Millisecond)
	if err := m.Start("stubborn", Options{Shell: exe, Env: []string{helperEnv + "=stubborn"}}); err != nil {
		t.Fatal(err)
	}
	waitOutput(t, rec, "ready")
	start := time.Now()
	m.Close("stubborn")
	waitExit(t, rec)
	if took := time.Since(start); took < 400*time.Millisecond {
		t.Errorf("the shell ended after %v, before the grace period", took)
	}
}

// A command running in the tab is its title.
func TestTitleFollowsAChildOfTheShell(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	rec := newRecorder()
	m := NewManager(rec)
	t.Cleanup(m.CloseAll)
	if err := m.Start("t", Options{Shell: cmdExe(), Args: []string{"/d"}, Env: []string{helperEnv + "=block"}}); err != nil {
		t.Fatal(err)
	}
	_ = m.Write("t", []byte(`"`+exe+`"`+" -test.run=NONE\r"))
	want := strings.TrimSuffix(strings.ToLower(filepath.Base(exe)), ".exe")
	deadline := time.After(15 * time.Second)
	for {
		select {
		case info := <-rec.titles:
			if strings.HasPrefix(info.Command, want) {
				return
			}
		case <-deadline:
			t.Fatalf("no title naming %q", want)
		}
	}
}

func TestCloseAll(t *testing.T) {
	rec := newRecorder()
	m := NewManager(rec)
	// Windows gives a console program up to about 5 s after CTRL_CLOSE_EVENT,
	// as long as DefaultKillGrace: a shorter grace makes the kill land inside
	// waitExit's wait instead of racing it.
	m.SetKillGrace(time.Second)
	if err := m.Start("a", Options{Shell: cmdExe()}); err != nil {
		t.Fatal(err)
	}
	m.CloseAll()
	waitExit(t, rec)
}

func TestStartRefusesAMissingShell(t *testing.T) {
	m := NewManager(newRecorder())
	if err := m.Start("x", Options{Shell: `C:\definitely\missing.exe`}); err == nil {
		t.Error("a missing shell must be a start error")
	}
}
