package sandbox

import (
	"strings"
	"testing"
)

// The allowlist is refused on macOS (sandbox-exec's (allow default) lets
// other programs connect for the agent), by the capability check, by
// BuildAgent and by the launcher.
func TestAgentAllowlistOnDarwin(t *testing.T) {
	if ok, why := ProbeAgentAllowlist(false); ok || why != AllowlistDarwinReason {
		t.Errorf("ProbeAgentAllowlist = %v, %q", ok, why)
	}
	s := needSandboxExec(t)
	pl := newScriptPlace(t)
	p := Policy{GOOS: "darwin", ExtensionDir: pl.worktree, Loopback: true, Forward: []int{5000}}
	if _, _, err := Command("/usr/bin/true", p, s, []string{pl.program}); err == nil || !strings.Contains(err.Error(), "macOS cannot keep") {
		t.Errorf("Command = %v", err)
	}
}
