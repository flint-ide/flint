package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Where the system refuses to run agents (Windows today), nothing starts.
func TestRefusedWhereAgentsMayNotRun(t *testing.T) {
	refusal := errors.New("no agents here")
	old := checkUnconfined
	checkUnconfined = func() error { return refusal }
	t.Cleanup(func() { checkUnconfined = old })

	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	fake := filepath.Join(dir, "claude"+exeSuffix)
	if err := os.WriteFile(fake, []byte("#!/bin/sh\ntouch "+ran+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Path: fake}
	tests := []struct {
		name string
		call func() error
	}{
		{"headless", func() error {
			_, err := Headless(context.Background(), Claude, cfg, dir, "hi", "", "", false)
			return err
		}},
		{"interactive", func() error { _, err := InteractiveCommand(Claude, cfg, "hi", false); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, refusal) {
				t.Errorf("error = %v, want the refusal", err)
			}
		})
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the agent ran")
	}
}

// Typed agents stay refused where Flint cannot type into terminals (Windows),
// even when agents themselves are allowed there.
func TestInteractiveRefusedWhereTypingIsRefused(t *testing.T) {
	refusal := errors.New("no typing here")
	old := checkTyped
	checkTyped = func() error { return refusal }
	t.Cleanup(func() { checkTyped = old })
	if _, err := InteractiveCommand(Claude, Config{}, "hi", false); !errors.Is(err, refusal) {
		t.Errorf("error = %v, want the refusal", err)
	}
}
