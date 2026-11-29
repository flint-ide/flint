package claude

import (
	"path/filepath"

	"flint/internal/agentsession"
)

// sandboxData are what Claude Code writes in its configuration folder while
// it runs: transcripts, todos, shell snapshots, session environments, file
// history, plans, logs and prompt history. A confined chat gets its own,
// in a private folder; it never writes the user's, which the user's
// unconfined chats source (shell snapshots, session environments) and
// resume from (transcripts, file history).
var sandboxData = []string{
	"projects", "todos", "shell-snapshots", "statsig", "session-env", "file-history", "plans", "debug",
	"history.jsonl", "ide",
}

// SandboxHome implements agentsession.StateDirs: $CLAUDE_CONFIG_DIR (else
// ~/.claude), its login file, and ~/.claude.json, which Claude Code keeps
// in $CLAUDE_CONFIG_DIR when that is set.
func (d *Driver) SandboxHome(home string, env func(string) string) agentsession.EngineHome {
	return SandboxHome(home, env)
}

// SandboxHome is Driver.SandboxHome without a driver.
func SandboxHome(home string, env func(string) string) agentsession.EngineHome {
	root := env("CLAUDE_CONFIG_DIR")
	global := filepath.Join(home, ".claude.json")
	if filepath.IsAbs(root) {
		global = filepath.Join(filepath.Clean(root), ".claude.json")
	} else {
		root = filepath.Join(home, ".claude")
	}
	return agentsession.EngineHome{
		Name: "claude", Env: "CLAUDE_CONFIG_DIR", Root: filepath.Clean(root),
		Data: sandboxData, Login: []string{".credentials.json"},
		Seed: map[string]string{".claude.json": global},
	}
}

// SandboxNetwork implements agentsession.NetworkHosts: the model API and what
// the login refresh uses, and no telemetry, error reports or auto-update,
// which a limited network would only refuse.
func (d *Driver) SandboxNetwork() ([]string, []string) {
	return []string{"api.anthropic.com", "console.anthropic.com", "platform.claude.com", "claude.ai"},
		[]string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1"}
}
