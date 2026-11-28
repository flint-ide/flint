package codex

import (
	"path/filepath"
	"runtime"
)

// goos is the system innerSandbox decides for (tests replace it).
var goos = runtime.GOOS

// sandboxData are the folders and files of Codex's home that it writes while
// it runs: sessions, logs, history and its refreshed login. config.toml (MCP
// servers, notify), AGENTS.md, prompts, rules and skills stay read-only for
// a confined chat: the user's unconfined chats run them.
var sandboxData = []string{"sessions", "archived_sessions", "log", "history.jsonl", "auth.json"}

// SandboxState implements agentsession.StateDirs: $CODEX_HOME (else
// ~/.codex) and its data.
func (d *Driver) SandboxState(home string, env func(string) string) (string, []string) {
	return SandboxState(home, env)
}

// SandboxState is Driver.SandboxState without a driver.
func SandboxState(home string, env func(string) string) (string, []string) {
	root := env("CODEX_HOME")
	if !filepath.IsAbs(root) {
		root = filepath.Join(home, ".codex")
	}
	root = filepath.Clean(root)
	data := make([]string, len(sandboxData))
	for i, name := range sandboxData {
		data[i] = filepath.Join(root, name)
	}
	return root, data
}

// innerSandbox is the sandbox and approval policy Codex's thread starts
// with. On macOS a confined Codex cannot start its own Seatbelt sandbox
// inside Flint's (sandbox-exec does not nest): Flint's replaces it, and
// Codex asks before every command it does not know to be read-only, which
// Flint's approval policy answers as for any command. Elsewhere Codex keeps
// its own inside Flint's (Landlock domains stack).
func innerSandbox(goos string, confined bool, sandbox, approval string) (string, string) {
	if confined && goos == "darwin" {
		return "danger-full-access", "untrusted"
	}
	return sandbox, approval
}
