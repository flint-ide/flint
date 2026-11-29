package workflows

import (
	"strings"
	"testing"

	"flint/internal/feature"
)

func TestSandboxHint(t *testing.T) {
	loopback := &feature.Sandbox{Network: feature.NetworkLoopback}
	cases := []struct {
		name  string
		sb    *feature.Sandbox
		res   feature.RunResult
		parts []string
	}{
		{"sandboxed and failed, no cause found", loopback, feature.RunResult{Code: 1},
			[]string{"This step ran in a sandbox: ", "its network is its own loopback", "Settings ▸ Workflows"}},
		{"loopback asked for, none granted", loopback, feature.RunResult{Code: 1, SandboxNetwork: feature.NetworkOff}, []string{"its network is none"}},
		{"loopback asked for and granted", loopback, feature.RunResult{Code: 1, SandboxNetwork: feature.NetworkLoopback}, []string{"its network is its own loopback"}},
		{"no network", &feature.Sandbox{Network: feature.NetworkOff}, feature.RunResult{Code: 1}, []string{"its network is none"}},
		{"full network", &feature.Sandbox{Network: feature.NetworkOn}, feature.RunResult{Code: 1}, []string{"its network is full"}},
		{"one line per cause", loopback, feature.RunResult{Code: 1, SandboxCauses: []feature.SandboxCause{
			{Kind: "terminal"}, {Kind: "unixSocket"}, {Kind: "write", Path: "~/.npm"},
		}}, []string{
			"This step ran in a sandbox.\n",
			"\nIt could not open a pseudo-terminal (/dev/ptmx): turn on “Pseudo-terminals in the sandbox” (workflows.sandboxTerminals)",
			"\nIt could not open a Unix socket: turn on “Unix sockets in the sandbox” (sandboxLocalSockets).",
			"\nIt could not write ~/.npm, outside the folders it may write: add that folder under “Extra folders a script may write” (sandboxWritable).",
		}},
		{"socket", &feature.Sandbox{Network: feature.NetworkOff}, feature.RunResult{Code: 1, SandboxCauses: []feature.SandboxCause{{Kind: "socket"}}},
			[]string{"set to None", `(sandboxNetwork: "loopback") allows local test servers`}},
		{"socket where the loopback is not available", loopback, feature.RunResult{Code: 1, SandboxCauses: []feature.SandboxCause{{Kind: "socket", Note: "no user namespaces"}}},
			[]string{`its own loopback is not available here (no user namespaces), so only “Full network” (sandboxNetwork: "on") allows it.`}},
		{"network", loopback, feature.RunResult{Code: 1, SandboxCauses: []feature.SandboxCause{{Kind: "network"}}},
			[]string{`beyond its own loopback`, `(sandboxNetwork: "on")`}},
		{"protected", loopback, feature.RunResult{Code: 1, SandboxCauses: []feature.SandboxCause{{Kind: "protected", Path: "~/.ssh/id_ed25519"}}},
			[]string{"It could not use ~/.ssh/id_ed25519: keys, credentials, history and Flint's folder stay closed"}},
		{"sandboxed and passed", loopback, feature.RunResult{}, nil},
		{"not sandboxed and failed", nil, feature.RunResult{Code: 1}, nil},
		{"sandboxed and stopped", loopback, feature.RunResult{Code: 1, Stopped: true}, nil},
		{"sandboxed and did not start", loopback, feature.RunResult{Error: "no such program"}, nil},
	}
	for _, c := range cases {
		got := sandboxHint(c.sb, c.res)
		if (got != "") != (c.parts != nil) {
			t.Errorf("%s: hint %q", c.name, got)
		}
		for _, part := range c.parts {
			if !strings.Contains(got, part) {
				t.Errorf("%s: hint %q lacks %q", c.name, got, part)
			}
		}
	}
}

func TestOutcomeHintPlacement(t *testing.T) {
	// The test step (script, on-fail: code) is started after plan and code.
	start := func() Run {
		r := newTestRun()
		for range 2 {
			r = start(t, r, 101).Passed("ok", 102)
		}
		return start(t, r, 103)
	}
	res := feature.RunResult{Code: 2, Output: "boom", SandboxCauses: []feature.SandboxCause{{Kind: "terminal"}}}
	hint := sandboxHint(&feature.Sandbox{}, res)
	failed := scriptOutcome(res)
	failed.hint = hint

	// The step's attempts are spent: the run fails and the user reads the hint after the reason.
	r := failed.apply(start(), policy{maxAttempts: 1}, 5)
	if r.State != StateFailed || r.Error != "it exited with code 2\n"+hint {
		t.Errorf("failed run: %s %q", r.State, r.Error)
	}

	// Sent back automatically: the agent's feedback has no hint, the log has it.
	r = failed.apply(start(), policy{maxAttempts: 3}, 5)
	if r.State == StateFailed || strings.Contains(r.Feedback, "sandbox") {
		t.Errorf("sent back: %s feedback %q", r.State, r.Feedback)
	}
	if n := len(r.Log); n == 0 || r.Log[n-1].Text != hint {
		t.Errorf("log %+v", r.Log)
	}
}
