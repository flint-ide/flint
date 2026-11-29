package acpdriver

import (
	"context"
	"errors"
	"testing"

	"flint/internal/acp"
)

// Headless runs (commit messages, inline edits, review) and probes of a custom
// agent start no process where the system refuses to run agents.
func TestHeadlessAndProbeRefusedWhereAgentsMayNotRun(t *testing.T) {
	refusal := errors.New("no agents here")
	defer acp.SetUnconfinedCheck(func() error { return refusal })()

	opts := Options{Name: "fake", Command: "no-such-agent"}
	ctx := context.Background()
	if _, err := Headless(ctx, opts, t.TempDir(), "hi"); !errors.Is(err, refusal) {
		t.Errorf("Headless = %v, want the refusal", err)
	}
	if _, err := Probe(ctx, opts, t.TempDir()); !errors.Is(err, refusal) {
		t.Errorf("Probe = %v, want the refusal", err)
	}
}
