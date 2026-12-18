//go:build unix

package workflows

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// script writes an executable shell script and returns its path.
func script(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(tempDir(t), "notify")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunWaitingCommand(t *testing.T) {
	t.Setenv("WAITING_TEST_SECRET", "must-not-be-inherited")
	out := filepath.Join(tempDir(t), "out")
	// The arguments arrive as written (no shell reads them), the payload on
	// standard input, and the environment is the small one.
	cmd := script(t, `{ printf '%s\n' "$#" "$1" "$2" "${WAITING_TEST_SECRET-unset}" "$PWD"; cat; } > "$3"; echo noise; echo more noise >&2`)
	payload := []byte(`{"event":"run.waiting"}`)
	if err := runWaitingCommand(t.Context(), []string{cmd, "$(touch pwned); `id`", "two words", out}, payload); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	lines := strings.Split(string(raw), "\n")
	want := []string{"3", "$(touch pwned); `id`", "two words", "unset"}
	if len(lines) != 6 || strings.Join(lines[:4], "|") != strings.Join(want, "|") || lines[5] != string(payload) {
		t.Fatalf("the command got %q", lines)
	}
	if got, _ := filepath.EvalSymlinks(lines[4]); got != home {
		t.Errorf("it ran in %s, want the home folder %s", lines[4], home)
	}
	var p map[string]any
	if err := json.Unmarshal([]byte(lines[5]), &p); err != nil {
		t.Errorf("standard input was not the payload: %v", err)
	}
}

func TestRunWaitingCommandFailures(t *testing.T) {
	secret := "ghp_" + strings.Repeat("b", 36)
	failing := script(t, "cat >/dev/null; echo 'no route with token "+secret+"' >&2; echo second line >&2; exit 7")
	err := runWaitingCommand(t.Context(), []string{failing}, []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "notify: exit status 7: no route with token") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "second line") {
		t.Errorf("the error is not redacted to one line: %v", err)
	}

	// A flood on standard error is dropped, not kept.
	flood := script(t, "head -c 300000 /dev/zero | tr '\\0' x >&2; exit 1")
	if err := runWaitingCommand(t.Context(), []string{flood}, []byte("{}")); err == nil || len(err.Error()) > 400 {
		t.Errorf("flood: err = %.80v (%d bytes)", err, len(err.Error()))
	}

	if err := runWaitingCommand(t.Context(), []string{"flint-no-such-notifier"}, []byte("{}")); err == nil || !strings.Contains(err.Error(), "not found on PATH") {
		t.Errorf("missing program: %v", err)
	}
	// A bare name is never taken from the working folder.
	if err := runWaitingCommand(t.Context(), []string{filepath.Join(tempDir(t), "missing")}, []byte("{}")); err == nil {
		t.Error("a missing absolute path ran")
	}
}

func TestRunWaitingCommandTimeout(t *testing.T) {
	// The script starts a child that outlives it and holds its output: the
	// deadline ends both, and the call returns.
	marker := filepath.Join(tempDir(t), "late")
	hang := script(t, "(sleep 30; touch "+marker+") & sleep 30")
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := runWaitingCommand(ctx, []string{hang}, []byte("{}"))
	if err == nil || !strings.Contains(err.Error(), "did not end within") {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("the timeout took %s", took)
	}
}
