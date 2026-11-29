package sandbox

import (
	"encoding/json"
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
	extraOps["openrw"] = func(arg string) (string, error) {
		f, err := os.OpenFile(arg, os.O_RDWR|unix.O_NOCTTY, 0)
		if err != nil {
			return "", err
		}
		return "", f.Close()
	}
	extraOps["caps"] = func(string) (string, error) {
		data, err := os.ReadFile("/proc/self/status")
		var caps []string
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "Cap") && !strings.HasPrefix(line, "CapBnd") {
				caps = append(caps, strings.Join(strings.Fields(line), " "))
			}
		}
		return strings.Join(caps, ", "), err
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
	if !s.SocketFilter && s.landlockABI < 4 {
		sock = "ok"
	}
	expect(t, ops, results, "ok", denied, sock, denied, denied, denied, denied)
	if results[0].Out != st.private {
		t.Errorf("TMPDIR = %q, want %q", results[0].Out, st.private)
	}

	// Terminals on: only where this test itself may open one (not inside
	// a sandbox that forbids them, such as an older Flint's script step).
	// In CI it must: the positive case cannot vanish there.
	hostTTY, err := hostPty(t)
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI=%s: no pseudo-terminals outside the sandbox: %v", os.Getenv("CI"), err)
		}
		t.Skipf("no pseudo-terminals outside the sandbox either: %v", err)
	}
	terminals := st.policy(t, func(r *ScriptRequest) { r.Terminals = true })

	// The computer's /dev/pts, where namespaces are not available: the
	// user's other terminals are reachable too (the documented risk).
	shared := s
	shared.PrivateTerminals = false
	ops = []op{{"pty", ""}, {"openrw", hostTTY}}
	results = st.run(t, terminals, shared, ops...)
	expect(t, ops, results, "ok", "ok")
	if !strings.HasPrefix(results[0].Out, "/dev/pts/") {
		t.Errorf("pty = %q", results[0].Out)
	}

	// A devpts instance of its own: its terminals work, the user's are
	// not there.
	if ok, why := ProbeTerminals(); !ok {
		t.Skipf("no pseudo-terminals of its own here: %s", why)
	}
	own := s
	own.PrivateTerminals = true
	ops = []op{{"pty", ""}, {"openrw", hostTTY}, {"caps", ""}}
	results = st.run(t, terminals, own, ops...)
	if results[1].Err == "" {
		t.Errorf("the computer's terminal %s opened in the sandbox", hostTTY)
	}
	expect(t, ops[:1], results[:1], "ok")
	if !strings.HasPrefix(results[0].Out, "/dev/pts/") {
		t.Errorf("pty = %q", results[0].Out)
	}
	if results[2].Out != noCaps {
		t.Errorf("capabilities = %q, want %q", results[2].Out, noCaps)
	}

	// With its own loopback too: both namespaces in one stage.
	if ok, _ := ProbeLoopback(); ok {
		own.Loopback = true
		ops = []op{{"pty", ""}, {"echo", "127.0.0.1:0"}, {"openrw", hostTTY}}
		results = st.run(t, st.policy(t, func(r *ScriptRequest) { r.Terminals, r.Loopback = true, true }), own, ops...)
		expect(t, ops[:2], results[:2], "ok", "ok")
		if results[2].Err == "" {
			t.Errorf("the computer's terminal %s opened with its own loopback", hostTTY)
		}
	}
}

// noCaps is /proc/self/status's capability lines of a process with none.
const noCaps = "CapInh: 0000000000000000, CapPrm: 0000000000000000, CapEff: 0000000000000000, CapAmb: 0000000000000000"

// hostPty opens a pseudo-terminal outside the sandbox, as the user's other
// terminal, until the test ends, and returns its path.
func hostPty(t *testing.T) (string, error) {
	t.Helper()
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	t.Cleanup(func() { ptmx.Close() })
	fd := int(ptmx.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return "", err
	}
	n, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("/dev/pts/%d", n), nil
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
	if s.SocketFilter {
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

	// No capability is left to the program, whoever started Flint.
	capsOps := []op{{"caps", ""}}
	results = st.run(t, st.policy(t, func(r *ScriptRequest) { r.Loopback = true }), s, capsOps...)
	if results[0].Out != noCaps {
		t.Errorf("capabilities as uid %d = %q, want %q", os.Getuid(), results[0].Out, noCaps)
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

func TestNamespaceReason(t *testing.T) {
	for out, want := range map[string]string{
		"flint: sandbox launcher: namespaces of its own: fork/exec /proc/self/exe: operation not permitted": "unprivileged user namespaces are not allowed",
		"flint: sandbox launcher: its own loopback: SIOCSIFFLAGS: operation not permitted":                  "could not be brought up (SIOCSIFFLAGS: operation not permitted)",
		"flint: sandbox launcher: namespaces of its own: fork/exec /proc/self/exe: no space left on device": "unprivileged user namespaces are not allowed",
		"flint: sandbox launcher: its own pseudo-terminals: devpts: operation not permitted":                "devpts instance of its own could not be mounted (devpts: operation not permitted)",
		"":                           "exit status 126",
		"flint: sandbox launcher: x": "x",
	} {
		if got := namespaceReason(out, errors.New("exit status 126")); !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}

// The loopback level as a desktop user has it: a launcher that is not root
// still brings its loopback up (CAP_NET_ADMIN, passed to stage 2) and
// mounts its devpts (CAP_SYS_ADMIN), and the program it runs has no
// capability left. Run as root, the test starts a
// copy of itself as nobody; it is skipped only where that is impossible.
func TestOwnLoopbackAsNonRoot(t *testing.T) {
	s := needLandlock(t)
	if ok, why := ProbeLoopback(); !ok {
		t.Skipf("no loopback of its own here: %s", why)
	}
	s.Loopback = true
	s.PrivateTerminals, _ = ProbeTerminals()
	hostTTY, err := hostPty(t)
	if err != nil {
		t.Skipf("no pseudo-terminals: %v", err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "flint-nonroot-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	program := self
	var cred *syscall.Credential
	if os.Getuid() == 0 {
		// nobody must reach the binary: Go's build folders are root's.
		program = filepath.Join(dir, "sandbox.test")
		data, err := os.ReadFile(self)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(program, data, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		cred = &syscall.Credential{Uid: 65534, Gid: 65534}
	}
	p := Policy{GOOS: "linux", ExtensionDir: filepath.Dir(program), ExecFiles: Interpreters(program, ""), Loopback: true, Terminals: true}
	args, env, err := Command(program, p, s, []string{program})
	if err != nil {
		t.Fatal(err)
	}
	ops := []op{{"echo", "127.0.0.1:0"}, {"caps", ""}, {"openrw", hostTTY}, {"pty", ""}}
	raw, _ := json.Marshal(ops)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append([]string{helperEnv + "=" + string(raw)}, env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if cred != nil && strings.Contains(stderr.String(), namespaceFailure) {
			t.Skipf("this system lets root, not nobody, make user namespaces: %s", stderr.String())
		}
		t.Fatalf("as uid %d: %v: %s", os.Getuid(), err, stderr.String())
	}
	var results []result
	if err := json.Unmarshal(out, &results); err != nil || len(results) != len(ops) {
		t.Fatalf("helper output %q: %v", out, err)
	}
	expect(t, ops[:2], results[:2], "ok", "ok")
	if s.PrivateTerminals {
		expect(t, ops[3:], results[3:], "ok")
	} else {
		t.Log("no pseudo-terminals of its own here")
	}
	if results[0].Out != "echo hello" {
		t.Errorf("echo = %q", results[0].Out)
	}
	if results[1].Out != noCaps {
		t.Errorf("capabilities = %q, want %q", results[1].Out, noCaps)
	}
	if results[2].Err == "" && cred != nil {
		t.Errorf("the computer's terminal %s opened as nobody", hostTTY)
	}
}

// Terminals get a devpts of their own only where the system can make one
// (Support.PrivateTerminals) and only when they are asked for.
func TestPrivateTerminalsInSpec(t *testing.T) {
	for _, tt := range []struct {
		terminals, private, want bool
	}{
		{false, false, false},
		{false, true, false},
		{true, false, false},
		{true, true, true},
	} {
		p := Policy{GOOS: "linux", ExtensionDir: "/w", Terminals: tt.terminals}
		spec, err := wrap(p, Support{Available: true, landlockABI: 6, PrivateTerminals: tt.private}, []string{"/bin/true"})
		if err != nil {
			t.Fatal(err)
		}
		if spec.Linux.PrivateTerminals != tt.want {
			t.Errorf("terminals %v, system can %v: private %v, want %v", tt.terminals, tt.private, spec.Linux.PrivateTerminals, tt.want)
		}
	}
}
