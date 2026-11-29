package proctree

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

const helperEnv = "FLINT_PROCTREE_HELPER"

// TestMain lets the test binary act as its own helper program: "parent"
// starts a "child" and prints its pid; both then block.
func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "child":
		time.Sleep(time.Minute)
		os.Exit(0)
	case "parent":
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), helperEnv+"=child")
		if err := cmd.Start(); err != nil {
			os.Exit(2)
		}
		os.Stdout.WriteString(strconv.Itoa(cmd.Process.Pid) + "\n")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func startTree(t *testing.T) (parent *exec.Cmd, grandchild int) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), helperEnv+"=parent")
	Isolate(cmd)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Kill(cmd.Process); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("the helper printed no pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || pid <= 0 {
		t.Fatalf("pid %q: %v", line, err)
	}
	return cmd, pid
}

func waitGone(t *testing.T, what string, pid int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !pidGone(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("%s (pid %d) is still running", what, pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestKillEndsTheWholeTree(t *testing.T) {
	tests := []struct {
		name string
		stop func(*os.Process) error
	}{
		{"Kill", Kill},
		{"Terminate", Terminate},
		{"Interrupt", Interrupt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, grandchild := startTree(t)
			if pidGone(grandchild) {
				t.Fatal("the grandchild is not running before the stop")
			}
			if err := tt.stop(cmd.Process); err != nil {
				t.Fatalf("%s = %v", tt.name, err)
			}
			waitGone(t, "the grandchild", grandchild)
			_ = cmd.Wait()
			waitGone(t, "the child", cmd.Process.Pid)
		})
	}
}

func TestKillGoneOrUnstarted(t *testing.T) {
	if err := Kill(nil); err != nil {
		t.Errorf("Kill(nil) = %v", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=NoSuchTest")
	Isolate(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]func(*os.Process) error{"Kill": Kill, "Terminate": Terminate, "Interrupt": Interrupt} {
		if err := f(cmd.Process); err != nil {
			t.Errorf("%s of an exited process = %v", name, err)
		}
		if err := f(nil); err != nil {
			t.Errorf("%s(nil) = %v", name, err)
		}
	}
}
