package acp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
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
