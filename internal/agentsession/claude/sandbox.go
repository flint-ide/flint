package claude

import (
	"path/filepath"
)

// sandboxData are the folders and files of Claude Code's configuration
// folder that it writes while it runs: transcripts, todos, shell snapshots,
// file history, plans, logs and its refreshed login. Everything else there
// (settings, hooks, commands, agents, skills, plugins, CLAUDE.md) stays
// read-only for a confined chat: the user's unconfined chats run it.
var sandboxData = []string{
	"projects", "todos", "shell-snapshots", "statsig", "session-env", "file-history", "plans", "debug",
	".credentials.json",
}

// SandboxState implements agentsession.StateDirs: $CLAUDE_CONFIG_DIR (else
// ~/.claude) and its data.
func (d *Driver) SandboxState(home string, env func(string) string) (string, []string) {
	return SandboxState(home, env)
}

// SandboxState is Driver.SandboxState without a driver.
func SandboxState(home string, env func(string) string) (string, []string) {
	root := env("CLAUDE_CONFIG_DIR")
	if !filepath.IsAbs(root) {
		root = filepath.Join(home, ".claude")
	}
	root = filepath.Clean(root)
	data := make([]string, len(sandboxData))
	for i, name := range sandboxData {
		data[i] = filepath.Join(root, name)
	}
	return root, data
}
