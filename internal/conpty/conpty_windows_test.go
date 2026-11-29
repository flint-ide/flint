//go:build windows

package conpty

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

const helperEnv = "FLINT_CONPTY_HELPER"

// TestMain turns the test binary into the programs the tests run in a console.
func TestMain(m *testing.M) {
	if mode := os.Getenv(helperEnv); mode != "" {
		helper(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func helper(mode string) {
	switch mode {
	case "echo": // prints each input line back
		buf := make([]byte, 256)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				return
			}
			fmt.Printf("got:%s\r\n", strings.TrimSpace(string(buf[:n])))
		}
	case "size": // prints the console's window size on each input
		buf := make([]byte, 64)
		for {
			if _, err := os.Stdin.Read(buf); err != nil {
				return
			}
			var info windows.ConsoleScreenBufferInfo
			if err := windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info); err != nil {
				fmt.Printf("err:%v\r\n", err)
				continue
			}
			fmt.Printf("size:%dx%d\r\n", info.Window.Right-info.Window.Left+1, info.Window.Bottom-info.Window.Top+1)
		}
	case "closemarker": // writes a file when the console is closed
		marker := os.Getenv("FLINT_CONPTY_MARKER")
		cb := syscall.NewCallback(func(ctrl uint32) uintptr {
			if ctrl == windows.CTRL_CLOSE_EVENT {
				_ = os.WriteFile(marker, []byte("closed"), 0o600)
				os.Exit(0)
			}
			return 0
		})
		k32 := windows.NewLazySystemDLL("kernel32.dll")
		k32.NewProc("SetConsoleCtrlHandler").Call(cb, 1)
		fmt.Print("ready\r\n")
		time.Sleep(time.Minute)
	case "tree": // starts a grandchild and blocks
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), helperEnv+"=block")
		if err := child.Start(); err != nil {
			fmt.Printf("err:%v\r\n", err)
			return
		}
		fmt.Printf("child:%d\r\n", child.Process.Pid)
		time.Sleep(time.Minute)
	case "leave": // starts a grandchild and exits at once
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), helperEnv+"=block")
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		fmt.Printf("child:%d\r\n", child.Process.Pid)
	case "block":
		time.Sleep(time.Minute)
	case "exit3":
		os.Exit(3)
	}
}

func startHelper(t *testing.T, mode string, extra ...string) *Console {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c, err := Start([]string{exe}, t.TempDir(), append(os.Environ(), append([]string{helperEnv + "=" + mode}, extra...)...), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// readUntil collects output until it contains want, or fails after a timeout.
func readUntil(t *testing.T, c *Console, want string) string {
	t.Helper()
	var got bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for !strings.Contains(got.String(), want) {
			n, err := c.Read(buf)
			got.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for %q; output so far %q", want, got.String())
	}
	if !strings.Contains(got.String(), want) {
		t.Fatalf("output %q does not contain %q", got.String(), want)
	}
	return got.String()
}

func pidGone(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code != 259 // STILL_ACTIVE
}

func waitGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if pidGone(pid) {
			return
		}
	}
	t.Fatalf("process %d still running", pid)
}

func system32(name string) string {
	dir, _ := windows.GetSystemDirectory()
	return filepath.Join(dir, name)
}

func TestStartOutputAndExit(t *testing.T) {
	c, err := Start([]string{system32("cmd.exe"), "/d", "/c", "echo flint-ok"}, "", os.Environ(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	out, err := io.ReadAll(c) // EOF once the program has exited and its output is drained
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "flint-ok") {
		t.Errorf("output = %q", out)
	}
	if code, _ := c.Wait(); code != 0 {
		t.Errorf("exit code = %d", code)
	}
}

func TestExitCode(t *testing.T) {
	c := startHelper(t, "exit3")
	_, _ = io.Copy(io.Discard, c)
	if code, _ := c.Wait(); code != 3 {
		t.Errorf("exit code = %d, want 3", code)
	}
}

func TestInput(t *testing.T) {
	c := startHelper(t, "echo")
	if _, err := c.Write([]byte("hello\r")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, c, "got:hello")
}

func TestResize(t *testing.T) {
	c := startHelper(t, "size")
	if err := c.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	_, _ = c.Write([]byte("\r"))
	readUntil(t, c, "size:100x30")
}

func TestHangUpSendsCloseEvent(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	c := startHelper(t, "closemarker", "FLINT_CONPTY_MARKER="+marker)
	readUntil(t, c, "ready")
	c.HangUp()
	waitGone(t, c.Pid())
	if data, err := os.ReadFile(marker); err != nil || string(data) != "closed" {
		t.Errorf("marker = %q, %v", data, err)
	}
}

func childPID(t *testing.T, out string) int {
	t.Helper()
	i := strings.Index(out, "child:")
	if i < 0 {
		t.Fatalf("no child in %q", out)
	}
	rest := out[i+len("child:"):]
	if j := strings.IndexAny(rest, "\r\n"); j >= 0 {
		rest = rest[:j]
	}
	pid, err := strconv.Atoi(strings.TrimSpace(rest))
	if err != nil {
		t.Fatalf("child pid in %q: %v", out, err)
	}
	return pid
}

func TestKillEndsTheTree(t *testing.T) {
	c := startHelper(t, "tree")
	child := childPID(t, readUntil(t, c, "child:"))
	// the process list sees both
	procs, err := c.Processes()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]Proc{}
	for _, p := range procs {
		seen[p.PID] = p
	}
	if _, ok := seen[c.Pid()]; !ok {
		t.Errorf("Processes %v lacks the shell %d", procs, c.Pid())
	}
	if p, ok := seen[child]; !ok || p.PPID != c.Pid() || p.Start == 0 {
		t.Errorf("Processes %v: child %d = %+v", procs, child, p)
	}
	if err := c.Kill(); err != nil {
		t.Fatal(err)
	}
	waitGone(t, c.Pid())
	waitGone(t, child)
}

func TestCloseKillsLeftovers(t *testing.T) {
	c := startHelper(t, "leave")
	child := childPID(t, readUntil(t, c, "child:"))
	_, _ = c.Wait() // the shell left by itself; its grandchild runs on
	if pidGone(child) {
		t.Fatal("the grandchild should outlive its parent until Close")
	}
	c.Close()
	waitGone(t, child)
}

// Kill racing Close (the hang-up timer fires as the shell exits) must never
// use the job handle Close has closed. Run with -race.
func TestKillRacesClose(t *testing.T) {
	for range 20 {
		c := startHelper(t, "leave")
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = c.Kill()
				_, _ = c.Processes()
			}()
		}
		wg.Add(1)
		go func() { defer wg.Done(); c.Close() }()
		wg.Wait()
		if err := c.Kill(); err != nil {
			t.Fatalf("Kill after Close = %v, want nil", err)
		}
		c.jobMu.RLock()
		job := c.job
		c.jobMu.RUnlock()
		if job != 0 {
			t.Fatal("Close left the job handle set")
		}
	}
}

func TestResizeAfterExitIsAnError(t *testing.T) {
	c := startHelper(t, "leave")
	_, _ = c.Wait()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c.pcMu.Lock()
		closed := c.pcClosed
		c.pcMu.Unlock()
		if closed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the pseudo-console was not closed after the exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := c.Resize(90, 20); err == nil {
		t.Fatal("Resize after the pseudo-console closed should fail, not touch a freed handle")
	}
	c.Close()
}

func TestStartRefusesARelativeProgram(t *testing.T) {
	if _, err := Start([]string{"cmd.exe"}, "", nil, 80, 24); err == nil {
		t.Error("a relative program must be refused")
	}
}
