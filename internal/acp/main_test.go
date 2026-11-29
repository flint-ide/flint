package acp

import (
	"os"
	"testing"

	"flint/internal/acp/acptest"
	"flint/internal/extensions/sandbox"
)

// TestMain lets the test binary double as the fake agent (see acptest).
func TestMain(m *testing.M) {
	// On Windows agents run only when the user allowed them; these tests start
	// fake agents, so they install that choice (no-op elsewhere).
	sandbox.SetUnconfinedPolicy(func(sandbox.Kind) bool { return true })
	acptest.RunIfAgent()
	os.Exit(m.Run())
}
