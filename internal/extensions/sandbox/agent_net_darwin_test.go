package sandbox

import (
	"net"
	"path/filepath"
	"strconv"
	"testing"
)

// An agent with the allowlist on macOS: only the forwarded localhost ports.
// This is the test that decides whether "allowlist" can be offered on
// macOS (docs/design/agent-network.md): if the port rule does not hold, it
// must be refused there instead.
func TestAgentAllowlistOnDarwin(t *testing.T) {
	s := needSandboxExec(t)
	pl := newScriptPlace(t)
	allowed := listener(t)
	other := listener(t)
	_, port, _ := net.SplitHostPort(allowed)
	n, _ := strconv.Atoi(port)
	p, _, err := BuildAgent(AgentRequest{
		GOOS: "darwin", Home: pl.home, ConfigDir: pl.config,
		Worktrees: []AgentWorktree{{Path: pl.worktree}},
		Allowlist: true, Forward: []int{n},
		Resolve: filepath.EvalSymlinks, ReadDir: DirNames,
	})
	if err != nil {
		t.Fatal(err)
	}
	ops := []op{{"tcp", allowed}, {"tcp", other}, {"tcp", "192.0.2.1:80"}, {"listen", ""}}
	results := tryAll(t, place{program: pl.program}, p, s, ops...)
	expect(t, ops, results, "ok", "operation not permitted", "operation not permitted", "ok")
}
