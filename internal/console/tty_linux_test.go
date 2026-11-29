package console

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// fgHelperEnv makes the test binary report InForeground(0) and exit:
// "parent" as a session leader on its controlling terminal, then starting
// itself as "bg" in a process group of its own (cmd &), which reports too.
const fgHelperEnv = "FLINT_CONSOLE_FG_HELPER"

func TestMain(m *testing.M) {
	switch os.Getenv(fgHelperEnv) {
	case "bg":
		fmt.Printf("bg=%v\n", InForeground(0))
		os.Exit(0)
	case "parent":
		fmt.Printf("fg=%v\n", InForeground(0))
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), fgHelperEnv+"=bg")
		child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
		child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := child.Run(); err != nil {
			fmt.Println("error:", err)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// openPTY opens a pseudo-terminal pair, or skips where they are forbidden.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	if err := unix.IoctlSetPointerInt(int(m.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(m.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return m, s
}

func TestInForeground(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devnull.Close()
	for name, fd := range map[string]int{"a pipe": int(r.Fd()), "/dev/null": int(devnull.Fd()), "a closed descriptor": 1 << 20} {
		if InForeground(fd) {
			t.Errorf("InForeground(%s) is true", name)
		}
	}

	// A terminal that is not this process's controlling terminal.
	_, slave := openPTY(t)
	if InForeground(int(slave.Fd())) {
		t.Error("InForeground(a terminal that is not ours) is true")
	}

	// A session leader on its terminal is in the foreground; a process it
	// starts in a group of its own (cmd &) is not.
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), fgHelperEnv+"=parent")
	cmd.Stdin = slave
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if got := out.String(); got != "fg=true\nbg=false\n" {
		t.Errorf("foreground, background = %q", got)
	}
}
