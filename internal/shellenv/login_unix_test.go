//go:build unix

package shellenv

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A login shell that leaves a background process holding its stdout must not
// keep the PATH import waiting for that process.
func TestLoginDoesNotWaitForBackgroundProcesses(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	shell := filepath.Join(dir, "shell")
	script := "#!/bin/sh\nsleep 30 &\necho $! > " + pidFile + "\nprintf '\\n" + marker + "/from/login\\n'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if data, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	t.Setenv("SHELL", shell)
	start := time.Now()
	got, _ := login()
	if took := time.Since(start); took > timeout {
		t.Errorf("login took %v", took)
	}
	if got != "/from/login" {
		t.Errorf("login path = %q", got)
	}
}

// What only the startup files export (KUBECONFIG in .zshrc) is found with
// Lookup, and Flint's own value wins.
func TestLookupFindsWhatTheLoginShellExports(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "shell")
	script := "#!/bin/sh\nexport FLINT_T_KUBECONFIG=/work/kube=a:/b FLINT_T_BOTH=login\nexport FLINT_T_LINES='one\ntwo'\nexec /bin/sh -c \"$2\"\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	_, env := login()
	Wait()
	saved := loginEnv
	loginEnv = env
	t.Cleanup(func() { loginEnv = saved })
	t.Setenv("FLINT_T_BOTH", "own")
	for name, want := range map[string]string{"FLINT_T_KUBECONFIG": "/work/kube=a:/b", "FLINT_T_BOTH": "own", "FLINT_T_LINES": "one"} {
		if got, ok := Lookup(name); !ok || got != want {
			t.Errorf("Lookup(%s) = %q, %v, want %q", name, got, ok, want)
		}
	}
	if v, ok := Lookup("FLINT_T_MISSING"); ok {
		t.Errorf("a missing variable = %q", v)
	}
	if _, set := os.LookupEnv("FLINT_T_KUBECONFIG"); set {
		t.Error("the login shell's variables leaked into Flint's environment")
	}
}
