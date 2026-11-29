//go:build windows

package proctree

import (
	"os"
	"os/exec"
	"testing"
)

func TestParentOfThisProcess(t *testing.T) {
	p, err := Parent(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if p.PID != os.Getpid() || p.UID != SameUser || p.SID != 0 || p.TTY {
		t.Errorf("Parent = %+v", p)
	}
	if _, err := Parent(0); err == nil {
		t.Error("Parent(0) succeeded")
	}
}

// The parent of a child we started is this process.
func TestParentOfAChild(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=NONE", "-test.timeout=30s")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()
	p, err := Parent(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if p.PPID != os.Getpid() || p.UID != SameUser {
		t.Errorf("Parent(child) = %+v, want parent %d and the same user", p, os.Getpid())
	}
}
