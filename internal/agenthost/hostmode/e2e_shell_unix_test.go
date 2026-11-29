//go:build unix

package hostmode_test

import (
	"os"
	"syscall"
	"testing"

	"flint/internal/terminal"
)

func sayOptions(cwd, say string, hold bool) terminal.Options {
	script := "echo " + say
	if hold {
		script += "; sleep 60"
	}
	return terminal.Options{Cwd: cwd, Shell: "/bin/sh", Args: []string{"-c", script}}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func killPID(pid int) { _ = syscall.Kill(pid, syscall.SIGKILL) }

// tempCfg is a short config directory: a socket path is limited to about 100 bytes.
func tempCfg(t *testing.T) string {
	t.Helper()
	cfg, err := os.MkdirTemp("/tmp", "fh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cfg) })
	return cfg
}
