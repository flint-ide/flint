package codex

import (
	"path/filepath"
	"runtime"

	"flint/internal/agentsession"
)

// goos is the system innerSandbox decides for (tests replace it).
var goos = runtime.GOOS

// sandboxData are what Codex writes in its home while it runs: sessions,
// logs, history and caches. A confined chat gets its own, in a private
// folder; it never writes the user's, from which unconfined chats resume.
var sandboxData = []string{"sessions", "archived_sessions", "log", "history.jsonl", "version.json", "models_cache.json"}

// SandboxHome implements agentsession.StateDirs: $CODEX_HOME (else
// ~/.codex) and its login file.
func (d *Driver) SandboxHome(home string, env func(string) string) agentsession.EngineHome {
	return SandboxHome(home, env)
}

// SandboxHome is Driver.SandboxHome without a driver.
func SandboxHome(home string, env func(string) string) agentsession.EngineHome {
	root := env("CODEX_HOME")
	if !filepath.IsAbs(root) {
		root = filepath.Join(home, ".codex")
	}
	return agentsession.EngineHome{
		Name: "codex", Env: "CODEX_HOME", Root: filepath.Clean(root),
		Data: sandboxData, Login: []string{"auth.json"},
	}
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

// SandboxNetwork implements agentsession.NetworkHosts: OpenAI's API and the
// ChatGPT login.
func (d *Driver) SandboxNetwork() ([]string, []string) {
	return []string{"api.openai.com", "auth.openai.com", "chatgpt.com"}, nil
}
