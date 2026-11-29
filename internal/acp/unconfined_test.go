package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"flint/internal/extensions/sandbox"
)

// Where the system refuses to run agents (Windows today), Start spawns nothing.
func TestStartRefusedWhereAgentsMayNotRun(t *testing.T) {
	refusal := errors.New("no agents here")
	defer SetUnconfinedCheck(func() error { return refusal })()

	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	fake := filepath.Join(dir, "agent")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ntouch "+ran+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Start(context.Background(), Options{Command: fake, Dir: dir}, newTestHandler())
	if !errors.Is(err, refusal) {
		t.Fatalf("Start = %v, want the refusal", err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the agent ran")
	}
}

// Where Flint has no sandbox (Windows), an agent starts only when the user
// allowed agents; the product check itself is not bypassed.
func TestStartRefusedUntilAllowedOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("agents are confined, not refused, on this system")
	}
	sandbox.SetUnconfinedPolicy(nil)
	t.Cleanup(func() { sandbox.SetUnconfinedPolicy(func(sandbox.Kind) bool { return true }) })
	_, err := Start(context.Background(), Options{Command: filepath.Join(t.TempDir(), "agent.exe")}, newTestHandler())
	if !errors.Is(err, &sandbox.NotAllowedError{Kind: sandbox.KindAgents}) {
		t.Fatalf("Start = %v, want the not-allowed refusal", err)
	}
}
