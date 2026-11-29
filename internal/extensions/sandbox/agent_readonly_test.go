package sandbox

import (
	"slices"
	"strings"
	"testing"
)

// A workspace chat's request: the folder itself, no git of its own to
// write, and its .git read-only.
func workspaceRequest(change func(r *AgentRequest)) AgentRequest {
	return agentRequest(func(r *AgentRequest) {
		r.Worktrees = []AgentWorktree{{Path: "/home/me/code/app"}}
		r.ReadOnly = []string{"/home/me/code/app/.git"}
		if change != nil {
			change(r)
		}
	})
}

func TestBuildAgentWorkspace(t *testing.T) {
	p, what, err := BuildAgent(workspaceRequest(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p.Write, "/home/me/code/app") || what["/home/me/code/app"] != "worktree" {
		t.Errorf("the folder is not writable: %v", p.Write)
	}
	if !slices.Equal(p.ReadOnly, []string{"/home/me/code/app/.git"}) {
		t.Errorf("ReadOnly = %v", p.ReadOnly)
	}
	for _, closed := range []string{"/home/me/.ssh", "/home/me/.config/flint", "/run/user/1000/flint-1234", "/home/me/.claude/settings.json"} {
		if containsPath(p.Write, closed) || containsPath(p.Read, closed) && closed != "/home/me/.claude/settings.json" {
			t.Errorf("%s is open", closed)
		}
	}
	// On Linux the launcher mounts .git read-only before Landlock.
	rules := p.LinuxRules(6, true)
	if !slices.Equal(rules.ReadOnly, p.ReadOnly) {
		t.Errorf("LinuxRules.ReadOnly = %v", rules.ReadOnly)
	}
	// On macOS the profile denies it, in any letter case, after the folder is allowed.
	p.GOOS = "darwin"
	prof, err := p.DarwinProfile()
	if err != nil {
		t.Fatal(err)
	}
	allow := strings.Index(prof, "(allow file-write*")
	deny := strings.Index(prof, "(deny file-write*\n  (subpath \"/home/me/code/app/.git\")")
	if allow < 0 || deny < allow || !strings.Contains(prof, "[gG][iI][tT]") {
		t.Errorf("profile does not deny .git after the folder:\n%s", prof)
	}
}

func TestBuildAgentReadOnlyRefused(t *testing.T) {
	tests := []struct {
		name   string
		change func(r *AgentRequest)
		err    string
	}{
		{"outside the worktree", func(r *AgentRequest) { r.ReadOnly = []string{"/home/me/code/lib/.git"} }, "not inside a worktree"},
		{"the worktree itself", func(r *AgentRequest) { r.ReadOnly = []string{"/home/me/code/app"} }, "not inside a worktree"},
		{"missing", func(r *AgentRequest) { r.ReadOnly = []string{"/home/me/code/app/.hg"} }, "doesn't exist"},
		{"a link", func(r *AgentRequest) { r.ReadOnly = []string{"/bin"} }, "symbolic link"},
		{"relative", func(r *AgentRequest) { r.ReadOnly = []string{".git"} }, "not absolute"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := BuildAgent(workspaceRequest(tt.change)); err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("err = %v, want %q", err, tt.err)
			}
		})
	}
}

func TestBuildAgentCaches(t *testing.T) {
	m := agentMachine
	m.dirs = map[string][]string{}
	for k, v := range agentMachine.dirs {
		m.dirs[k] = v
	}
	m.dirs["/home/me/.cache"] = []string{"go-build", "Flint"}
	m.dirs["/home/me/.cache/go-build"] = nil
	m.dirs["/home/me/.cache/Flint"] = []string{"agent-caches"}
	m.dirs["/home/me/.cache/Flint/agent-caches"] = []string{"npm"}
	m.dirs["/home/me/.cache/Flint/agent-caches/npm"] = nil
	p, what, err := BuildAgent(agentRequest(func(r *AgentRequest) {
		r.Resolve, r.ReadDir = m.resolve, m.readDir
		r.Caches = []string{"/home/me/.cache/go-build", "/home/me/.cache/Flint/agent-caches/npm", "/home/me/.cache/pip", "/home/me/.config/yarn", "/home/me/.claude/cache"}
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"/home/me/.cache/go-build", "/home/me/.cache/Flint/agent-caches/npm"} {
		if !slices.Contains(p.Write, c) || what[c] != "cache" {
			t.Errorf("%s: kind %q, write %v", c, what[c], p.Write)
		}
	}
	notes := strings.Join(p.Notes, "\n")
	for _, part := range []string{"~/.cache/pip is not granted: it doesn't exist", "the build cache ~/.config/yarn", "the build cache ~/.claude/cache"} {
		if !strings.Contains(notes, part) {
			t.Errorf("notes lack %q:\n%s", part, notes)
		}
	}
	for _, left := range []string{"/home/me/.config/yarn", "/home/me/.claude/cache"} {
		if containsPath(p.Write, left) {
			t.Errorf("%s is granted", left)
		}
	}
}
