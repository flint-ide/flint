package codex

import (
	"testing"

	"flint/internal/agentsession"
)

// A profile only tightens the thread's approval policy and sandbox.
func TestNarrowed(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		p                        agentsession.Profile
		approval, sandbox        string
		wantApproval, wantSandbx string
	}{
		{"no profile", agentsession.Profile{}, "on-request", "workspace-write", "on-request", "workspace-write"},
		{"limits only", agentsession.Profile{MaxTurns: 3}, "on-request", "workspace-write", "on-request", "workspace-write"},
		{"read-only", agentsession.Profile{Tools: []string{"read", "commands"}}, "on-request", "workspace-write", "on-request", "read-only"},
		{"no commands", agentsession.Profile{Tools: []string{"read", "edit"}}, "on-request", "workspace-write", "untrusted", "workspace-write"},
		{"scope", agentsession.Profile{Scope: []string{"src/**"}}, "on-request", "workspace-write", "untrusted", "workspace-write"},
		{"approvals", agentsession.Profile{AutoApprove: []string{"reads"}}, "on-request", "workspace-write", "untrusted", "workspace-write"},
		{"none", agentsession.Profile{ApproveNone: true, Tools: []string{"read"}}, "never", "danger-full-access", "untrusted", "read-only"},
	} {
		a, s := narrowed(tc.p, tc.approval, tc.sandbox)
		if a != tc.wantApproval || s != tc.wantSandbx {
			t.Errorf("%s: narrowed = %q %q, want %q %q", tc.name, a, s, tc.wantApproval, tc.wantSandbx)
		}
	}
	if d := New(Options{Profile: agentsession.Profile{MaxTurns: 2}}); d.Profile().MaxTurns != 2 {
		t.Error("the driver does not report its profile")
	}
}
