package sandbox

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A script step as an ordinary test suite needs it, for real on this
// kernel: a pseudo-terminal, a server on its own loopback and a private
// temporary folder, while keys and Flint's folder stay closed. Skipped
// without Landlock; the loopback cases are skipped where this system cannot
// make a network namespace (ProbeLoopback says why).

func init() {
	extraOps["pty"] = openPty
	extraOps["exit"] = func(arg string) (string, error) {
		code, _ := strconv.Atoi(arg)
		os.Exit(code)
		return "", nil
	}
	extraOps["raise"] = func(string) (string, error) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(5 * time.Second)
		return "", errors.New("still alive")
	}
	extraOps["pidsleep"] = func(arg string) (string, error) {
		if err := os.WriteFile(arg, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			return "", err
		}
		time.Sleep(30 * time.Second)
		return "", nil
	}
}

// openPty opens a new pseudo-terminal as a terminal library does: the
// multiplexer, unlock, its number, then its terminal.
func openPty(string) (string, error) {
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer ptmx.Close()
	fd := int(ptmx.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return "", fmt.Errorf("unlock: %w", err)
	}
	n, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err != nil {
		return "", fmt.Errorf("number: %w", err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return "", err
	}
	return tty.Name(), tty.Close()
}

// testStep is a script step's place with Flint's folder under /tmp, as in
// the dogfooding run, and the step's own temporary folder there.
type testStep struct {
	scriptPlace
	private string
}

func newTestStep(t *testing.T) testStep {
	t.Helper()
	base, err := os.MkdirTemp("/tmp", "flint-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	t.Setenv("TMPDIR", base) // newScriptPlace's t.TempDir: under /tmp
	t.Setenv("GOTMPDIR", base)
	st := testStep{scriptPlace: newScriptPlace(t)}
	st.private, err = os.MkdirTemp("/tmp", "flint-step-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(st.private) })
	return st
}

func (st testStep) policy(t *testing.T, change func(r *ScriptRequest)) Policy {
	t.Helper()
	r := ScriptRequest{
		GOOS: "linux", Home: st.home, ConfigDir: st.config,
		Worktree: st.worktree, PrivateTemp: st.private, TempDirs: []string{"/tmp"},
		Resolve: filepath.EvalSymlinks, ReadDir: DirNames,
	}
	if change != nil {
		change(&r)
	}
	p, err := BuildScript(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(p.Notes, "\n"), "the temporary folder /tmp is not granted") {
		t.Fatalf("/tmp holds the configuration folder but is granted: %v", p.Notes)
	}
	return p
}

// run starts the helper confined, with the step's TMPDIR.
func (st testStep) run(t *testing.T, p Policy, s Support, ops ...op) []result {
	t.Helper()
	pl := place{program: st.program}
	return tryAllEnv(t, pl, p, s, []string{"TMPDIR=" + st.private, "HOME=" + st.home}, ops...)
}

func TestScriptStepSandboxForTestSuites(t *testing.T) {
	s := needLandlock(t)
	st := newTestStep(t)
	denied := "permission denied"

	// Off: no sockets, no terminals; the private folder is TMPDIR.
	ops := []op{
		{"tmpdir", ""},
		{"pty", ""},
		{"echo", "127.0.0.1:0"},
		{"read", st.settings}, // Flint's folder, under /tmp
		{"read", st.key},
		{"write", filepath.Join(st.home, "new")},
		{"write", filepath.Join(filepath.Dir(st.private), "elsewhere-"+filepath.Base(st.private))}, // /tmp itself is not granted
	}
	results := st.run(t, st.policy(t, nil), s, ops...)
	sock := denied
	if !s.seccomp && s.landlockABI < 4 {
		sock = "ok"
	}
	expect(t, ops, results, "ok", denied, sock, denied, denied, denied, denied)
	if results[0].Out != st.private {
		t.Errorf("TMPDIR = %q, want %q", results[0].Out, st.private)
	}

	// Terminals on: only where this test itself may open one (not inside
	// a sandbox that forbids them, such as an older Flint's script step).
	if _, err := openPty(""); err != nil {
		t.Skipf("no pseudo-terminals outside the sandbox either: %v", err)
	}
	ops = []op{{"pty", ""}}
	results = st.run(t, st.policy(t, func(r *ScriptRequest) { r.Terminals = true }), s, ops...)
	expect(t, ops, results, "ok")
	if !strings.HasPrefix(results[0].Out, "/dev/pts/") {
		t.Errorf("pty = %q", results[0].Out)
	}
}

func TestScriptStepOwnLoopback(t *testing.T) {
	s := needLandlock(t)
	ok, why := ProbeLoopback()
	if !ok {
		if why == "" {
			t.Fatal("ProbeLoopback says no without a reason")
		}
		t.Skipf("no loopback of its own here: %s", why)
	}
	s.Loopback = true
	st := newTestStep(t)
	host := listener(t) // on the computer's own loopback
	ops := []op{
		{"echo", "127.0.0.1:0"},
		{"udp", "10.255.255.1:9"},
		{"tcp", "192.0.2.1:80"},
		{"tcp", host},
		{"tmpdir", ""},
		{"read", st.settings},
		{"read", st.key},
		{"write", filepath.Join(st.home, "new")},
		{"unix", "/run/does-not-matter.sock"},
	}
	if _, err := os.Stat("/proc/net/if_inet6"); err == nil {
		ops = append(ops, op{"echo", "[::1]:0"})
	}
	results := st.run(t, st.policy(t, func(r *ScriptRequest) { r.Loopback = true }), s, ops...)
	want := []string{"ok", "network is unreachable", "network is unreachable", "connection refused", "ok", "permission denied", "permission denied", "permission denied", "ok"}
	if s.seccomp {
		want[8] = "permission denied" // no Unix sockets without sandboxLocalSockets
	} else {
		want[8] = "no such file"
	}
	if len(ops) > len(want) {
		want = append(want, "ok")
	}
	expect(t, ops, results, want...)
	if results[0].Out != "echo hello" {
		t.Errorf("echo = %q", results[0].Out)
	}

	// Exit statuses come back through the namespace stage.
	p := st.policy(t, func(r *ScriptRequest) { r.Loopback = true })
	_, err := startHelper(t, st.program, p, s, nil, op{"exit", "3"})
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Errorf("exit 3: %v", err)
	}
	_, err = startHelper(t, st.program, p, s, nil, op{"raise", ""})
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
		t.Errorf("death by SIGTERM: %v", err)
	}

	// Stopping the process group ends both stages.
	pidFile := filepath.Join(st.worktree, "pid")
	cmd := helperCommand(t, st.program, p, s, nil, op{"pidsleep", pidFile})
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(string(data))
	}
	if pid == 0 {
		_ = cmd.Process.Kill()
		t.Fatal("the program did not start")
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		t.Fatal("stopping the process group did not end the launcher")
	}
	for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the program %d outlived its launcher", pid)
		}
	}
}

func TestOwnLoopbackNeedsSupport(t *testing.T) {
	p := Policy{GOOS: "linux", ExtensionDir: "/w", Loopback: true}
	_, _, err := Command("/flint", p, Support{Available: true, landlockABI: 6, LoopbackReason: "no user namespaces"}, []string{"/bin/true"})
	if err == nil || !strings.Contains(err.Error(), "no user namespaces") {
		t.Errorf("err = %v", err)
	}
	if _, _, err := Command("/flint", p, Support{Available: true, landlockABI: 6, Loopback: true}, []string{"/bin/true"}); err != nil {
		t.Error(err)
	}
}

func TestLoopbackReason(t *testing.T) {
	for out, want := range map[string]string{
		"flint: sandbox launcher: a network namespace of its own: fork/exec /proc/self/exe: operation not permitted": "unprivileged user namespaces are not allowed",
		"flint: sandbox launcher: its own loopback: SIOCSIFFLAGS: permission denied":                                 "unprivileged user namespaces are not allowed",
		"flint: sandbox launcher: a network namespace of its own: fork/exec /proc/self/exe: no space left on device": "unprivileged user namespaces are not allowed",
		"":                           "exit status 126",
		"flint: sandbox launcher: x": "x",
	} {
		if got := loopbackReason(out, errors.New("exit status 126")); !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}
