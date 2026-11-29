package sandbox

import (
	"slices"
	"strings"
	"testing"
)

var agentMachine = machine{
	dirs: map[string][]string{
		"/":                                      {"bin", "etc", "home", "run", "tmp", "usr", "var"},
		"/home":                                  {"me"},
		"/home/me":                               {".cache", ".claude", ".claude.json", ".codex", ".config", ".local", ".ssh", "code"},
		"/home/me/.local":                        {"bin"},
		"/home/me/.claude":                       {".credentials.json", "projects", "settings.json", "hooks"},
		"/home/me/.config":                       {"flint", "nvim"},
		"/home/me/code":                          {"app", "app.worktrees", "lib", "lib.worktrees"},
		"/home/me/code/app":                      {".git", "main.go"},
		"/home/me/code/app/.git":                 {"config", "hooks", "objects", "refs", "logs", "worktrees"},
		"/home/me/code/app/.git/refs/heads":      {"main", "agent"},
		"/home/me/code/app/.git/logs/refs/heads": {"main", "agent"},
		"/home/me/code/app/.git/worktrees":       {"fix"},
		"/home/me/code/app.worktrees":            {"fix"},
		"/home/me/code/lib/.git":                 {"objects", "refs", "worktrees"},
		"/home/me/code/lib/.git/worktrees":       {"fix"},
		"/home/me/code/lib.worktrees":            {"fix"},
		"/run":                                   {"user"},
		"/run/user":                              {"1000"},
		"/run/user/1000":                         {"flint-1234"},
		"/tmp":                                   {},
		"/opt/claude-config":                     {},
	},
	links: map[string]string{"/bin": "/usr/bin"},
}

func appWorktree() AgentWorktree {
	return AgentWorktree{Path: "/home/me/code/app.worktrees/fix", GitWrite: []string{
		"/home/me/code/app/.git/worktrees/fix", "/home/me/code/app/.git/objects", "/home/me/code/app/.git/refs/heads/agent", "/home/me/code/app/.git/logs/refs/heads/agent",
	}}
}

func agentRequest(change func(r *AgentRequest)) AgentRequest {
	r := AgentRequest{
		GOOS: "linux", Home: "/home/me", ConfigDir: "/home/me/.config/flint", RunDir: "/run/user/1000/flint-1234",
		Worktrees: []AgentWorktree{appWorktree()}, TempDirs: []string{"/tmp"},
		State:       []string{"/home/me/.claude/.credentials.json"},
		EngineRoots: []string{"/home/me/.claude", "/opt/claude-config"},
		Resolve:     agentMachine.resolve, ReadDir: agentMachine.readDir,
	}
	if change != nil {
		change(&r)
	}
	return r
}

func TestBuildAgent(t *testing.T) {
	base := []string{
		"/home/me/code/app.worktrees/fix", "/home/me/code/app/.git/worktrees/fix", "/home/me/code/app/.git/objects",
		"/home/me/code/app/.git/refs/heads/agent", "/home/me/code/app/.git/logs/refs/heads/agent", "/tmp",
		"/home/me/.claude/.credentials.json",
	}
	tests := []struct {
		name         string
		change       func(r *AgentRequest)
		write        []string // before /dev/tty
		localSockets bool
		noteParts    []string
		err          string
	}{
		{name: "worktree, git's parts, temporary and data folders", write: base},
		{name: "a joint group's other worktrees and their git",
			change: func(r *AgentRequest) {
				r.Worktrees = append(r.Worktrees, AgentWorktree{Path: "/home/me/code/lib.worktrees/fix", GitWrite: []string{"/home/me/code/lib/.git/worktrees/fix", "/home/me/code/lib/.git/objects"}})
			},
			write: append(base[:5:5], "/home/me/code/lib.worktrees/fix", "/home/me/code/lib/.git/worktrees/fix", "/home/me/code/lib/.git/objects", "/tmp", "/home/me/.claude/.credentials.json")},
		{name: "local sockets when asked",
			change: func(r *AgentRequest) { r.LocalSockets = true }, write: base, localSockets: true},
		{name: "user folders; one missing, protected, holding one or too wide is left out",
			change: func(r *AgentRequest) {
				r.Writable = []string{"/home/me/.cache", "/home/me/nothing", "/home/me/.ssh", "/home/me/.config", "/home/me"}
			},
			write: append(slices.Clone(base), "/home/me/.cache"),
			noteParts: []string{"~/nothing is not granted: it doesn't exist", "~/.ssh is not granted: it is inside ~/.ssh",
				"~/.config is not granted: it contains ~/.config/flint", "/home/me is not granted: it is too wide"}},
		{name: "user folders that are, hold or sit in the agents' configuration are left out",
			change: func(r *AgentRequest) {
				r.Writable = []string{"/home/me/.claude/projects", "/home/me/.codex", "/home/me/.local/bin", "/home/me/.local", "/opt/claude-config", "/home/me/.config/nvim"}
			},
			write: base,
			noteParts: []string{"~/.claude/projects is not granted: it is, holds or is inside ~/.claude,", "~/.codex is not granted: it is, holds or is inside ~/.codex,",
				"~/.local/bin is not granted", "~/.local is not granted: it contains", "/opt/claude-config is not granted",
				"~/.config/nvim is not granted: it is, holds or is inside ~/.config,"}},
		{name: "a missing data folder is left out with a note",
			change: func(r *AgentRequest) { r.State = append(r.State, "/home/me/.claude/todos") },
			write:  base, noteParts: []string{"the agent's data ~/.claude/todos is not granted: it doesn't exist"}},
		{name: "a worktree in a protected place is an error",
			change: func(r *AgentRequest) { r.Worktrees = []AgentWorktree{{Path: "/home/me/.config/flint"}} }, err: "cannot be granted"},
		{name: "a missing worktree is an error",
			change: func(r *AgentRequest) { r.Worktrees = []AgentWorktree{{Path: "/home/me/code/gone"}} }, err: "doesn't exist"},
		{name: "no worktree is an error",
			change: func(r *AgentRequest) { r.Worktrees = nil }, err: "no worktree"},
		{name: "a workspace folder that is a version-controlled configuration folder is an error",
			change: func(r *AgentRequest) { r.Worktrees = []AgentWorktree{{Path: "/home/me/.claude", Workspace: true}} },
			err:    "the workspace folder /home/me/.claude cannot be granted: it is, holds or is inside ~/.claude"},
		{name: "a workspace folder inside ~/.config is an error",
			change: func(r *AgentRequest) { r.Worktrees = []AgentWorktree{{Path: "/home/me/.config/nvim", Workspace: true}} },
			err:    "it is, holds or is inside ~/.config"},
		{name: "a workspace folder that holds an engine's folder is an error",
			change: func(r *AgentRequest) {
				r.Worktrees = []AgentWorktree{{Path: "/home/me/code/app", Workspace: true}}
				r.EngineRoots = append(r.EngineRoots, "/home/me/code/app/main.go")
			},
			err: "configuration that runs outside the sandbox"},
		{name: "a missing git folder is an error",
			change: func(r *AgentRequest) {
				r.Worktrees[0].GitWrite = append(r.Worktrees[0].GitWrite, "/home/me/code/app/.git/reftable")
			},
			err: "git's folder /home/me/code/app/.git/reftable doesn't exist"},
		{name: "a git folder that holds a protected place is an error",
			change: func(r *AgentRequest) { r.Worktrees[0].GitWrite = []string{"/home/me"} }, err: "too wide"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, what, err := BuildAgent(agentRequest(tt.change))
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if want := append(slices.Clone(tt.write), "/dev/tty"); !slices.Equal(p.Write, want) {
				t.Errorf("Write =\n%v\nwant\n%v", p.Write, want)
			}
			if !p.Network || p.LocalSockets != tt.localSockets || !p.ExecAny || len(p.DenyWrite) != 0 {
				t.Errorf("policy %+v", p)
			}
			if p.ExtensionDir != "/home/me/code/app.worktrees/fix" {
				t.Errorf("ExtensionDir = %s", p.ExtensionDir)
			}
			if what["/home/me/code/app/.git/objects"] != "git" || what["/home/me/.claude/.credentials.json"] != "state" || what["/tmp"] != "temp" || what[p.ExtensionDir] != "worktree" {
				t.Errorf("what = %v", what)
			}
			for _, closed := range []string{"/home/me/code/app/.git/hooks", "/home/me/code/app/.git/config", "/home/me/code/app/.git", "/home/me/code/app",
				"/home/me/code/app/.git/refs/heads/main", "/home/me/code/app/.git/packed-refs", "/home/me/code/app/.git/refs/tags",
				"/home/me/.claude/settings.json", "/home/me/.claude.json", "/home/me/.claude/projects", "/home/me/.claude/shell-snapshots"} {
				if containsPath(p.Write, closed) {
					t.Errorf("%s is writable", closed)
				}
			}
			for _, secret := range []string{"/home/me/.ssh", "/home/me/.config/flint", "/run/user/1000/flint-1234"} {
				if containsPath(p.Read, secret) || containsPath(p.Write, secret) {
					t.Errorf("%s is granted", secret)
				}
			}
			if !containsPath(p.Read, "/home/me/.claude/settings.json") {
				t.Errorf("the agent cannot read its configuration: %v", p.Read)
			}
			notes := strings.Join(p.Notes, "\n")
			for _, part := range tt.noteParts {
				if !strings.Contains(notes, part) {
					t.Errorf("notes lack %q:\n%s", part, notes)
				}
			}
			if len(tt.noteParts) == 0 && notes != "" {
				t.Errorf("unexpected notes:\n%s", notes)
			}
			rules := p.LinuxRules(6, true)
			if rules.HandledNet != 0 {
				t.Errorf("TCP is closed: %+v", rules)
			}
			unix := slices.Contains(rules.SocketFamilies, afUnix) || !rules.SocketFilter
			if unix != tt.localSockets || rules.Scoped&scopeAbstractUnix == 0 {
				t.Errorf("local sockets %v, want %v: %+v", unix, tt.localSockets, rules)
			}
			if !tt.localSockets && !slices.Contains(rules.SocketFamilies, afInet) {
				t.Errorf("Internet sockets are closed: %+v", rules)
			}
		})
	}
}

func TestBuildAgentDarwin(t *testing.T) {
	m := machine{dirs: map[string][]string{
		"/Users/me":                         {".ssh", ".claude", "Library", "code"},
		"/Users/me/.claude":                 {"projects"},
		"/Users/me/code":                    {"app", "app.worktrees"},
		"/Users/me/code/app/.git":           {"objects", "refs", "worktrees"},
		"/Users/me/code/app/.git/worktrees": {"fix"},
		"/Users/me/code/app.worktrees":      {"fix"},
		"/private/tmp":                      {},
	}, links: map[string]string{"/tmp": "/private/tmp"}}
	config := "/Users/me/Library/Application Support/flint"
	p, _, err := BuildAgent(AgentRequest{
		GOOS: "darwin", Home: "/Users/me", ConfigDir: config,
		Worktrees: []AgentWorktree{{Path: "/Users/me/code/app.worktrees/fix", GitWrite: []string{"/Users/me/code/app/.git/worktrees/fix", "/Users/me/code/app/.git/objects", "/Users/me/code/app/.git/refs"}}},
		TempDirs:  []string{"/tmp"}, State: []string{"/Users/me/.claude/projects"},
		Resolve: m.resolve, ReadDir: func(string) ([]string, error) { t.Fatal("macOS lists no folder"); return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.DarwinProfile()
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		"(subpath \"/Users/me/code/app.worktrees/fix\")", "(subpath \"/Users/me/code/app/.git/objects\")", "(subpath \"/private/tmp\")",
		"(subpath \"/Users/me/.claude/projects\")", "(deny file-read-data\n  (subpath \"/Users/me/Library/Application Support/flint\")",
		"(subpath \"/Users/me/Library/Keychains\")",
	} {
		if !strings.Contains(s, part) {
			t.Errorf("profile lacks %q:\n%s", part, s)
		}
	}
	for _, part := range []string{"(deny network*)", "(deny process-exec*)", "(regex"} {
		if strings.Contains(s, part) {
			t.Errorf("profile has %q:\n%s", part, s)
		}
	}
}

func TestBuildAgentAllowlist(t *testing.T) {
	tests := []struct {
		name      string
		allowlist bool
		forward   []int
		err       string
	}{
		{name: "open: the network, nothing forwarded"},
		{name: "allowlist: a loopback and the forwarded ports", allowlist: true, forward: []int{34567, 41000}},
		{name: "allowlist without a port", allowlist: true, err: "needs the proxy's port"},
		{name: "a port out of range", allowlist: true, forward: []int{0}, err: "bad or repeated"},
		{name: "a port above 65535", allowlist: true, forward: []int{70000}, err: "bad or repeated"},
		{name: "a repeated port", allowlist: true, forward: []int{5000, 5000}, err: "bad or repeated"},
		{name: "ports without an allowlist", forward: []int{5000}, err: "without an allowlist"},
	}
	for _, goos := range []string{"linux", "darwin"} {
		for _, sockets := range []bool{false, true} {
			for _, tt := range tests {
				t.Run(goos+"/"+tt.name, func(t *testing.T) {
					req := agentRequest(func(r *AgentRequest) { r.Allowlist, r.Forward, r.LocalSockets = tt.allowlist, tt.forward, sockets })
					if goos == "darwin" {
						req = darwinAgentRequest(req.Allowlist, req.Forward, sockets)
					}
					p, _, err := BuildAgent(req)
					// The allowlist is refused on macOS and with local
					// sockets, before its ports are looked at.
					switch {
					case tt.allowlist && goos == "darwin":
						tt.err = "macOS cannot keep"
					case tt.allowlist && sockets:
						tt.err = "sandboxLocalSockets"
					}
					if tt.err != "" {
						if err == nil || !strings.Contains(err.Error(), tt.err) {
							t.Fatalf("err = %v, want %q", err, tt.err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					if p.LocalSockets != sockets {
						t.Errorf("LocalSockets = %v", p.LocalSockets)
					}
					if goos == "darwin" {
						if s, err := p.DarwinProfile(); err != nil || strings.Contains(s, "deny network") {
							t.Errorf("open policy's profile limits the network (%v):\n%s", err, s)
						}
					}
					if !tt.allowlist {
						if !p.Network || p.Loopback || len(p.Forward) != 0 {
							t.Errorf("open policy: %+v", p)
						}
						return
					}
					if p.Network || !p.Loopback || !slices.Equal(p.Forward, tt.forward) {
						t.Errorf("allowlist policy: network %v, loopback %v, forward %v", p.Network, p.Loopback, p.Forward)
					}
					if goos == "linux" {
						rules := p.LinuxRules(6, true)
						if !rules.PrivateNetwork || !slices.Equal(rules.Forward, tt.forward) || rules.HandledNet != 0 {
							t.Errorf("rules: %+v", rules)
						}
						if !rules.SocketFilter || !slices.Contains(rules.SocketFamilies, afInet) || slices.Contains(rules.SocketFamilies, afUnix) {
							t.Errorf("socket filter %v, families %v", rules.SocketFilter, rules.SocketFamilies)
						}
						if rules.Scoped&scopeAbstractUnix == 0 {
							t.Errorf("abstract sockets are not scoped: %+v", rules)
						}
					}
				})
			}
		}
	}
}

// darwinAgentRequest is a macOS request with the network options set.
func darwinAgentRequest(allowlist bool, forward []int, sockets bool) AgentRequest {
	m := machine{dirs: map[string][]string{
		"/Users/me": {"code"}, "/Users/me/code": {"app.worktrees"}, "/Users/me/code/app.worktrees": {"fix"}, "/private/tmp": {},
	}, links: map[string]string{"/tmp": "/private/tmp"}}
	return AgentRequest{
		GOOS: "darwin", Home: "/Users/me", ConfigDir: "/Users/me/Library/Application Support/flint",
		Worktrees: []AgentWorktree{{Path: "/Users/me/code/app.worktrees/fix"}}, TempDirs: []string{"/tmp"},
		Allowlist: allowlist, Forward: forward, LocalSockets: sockets,
		Resolve: m.resolve, ReadDir: func(string) ([]string, error) { return nil, nil },
	}
}

// AgentAllowlist fails closed: it is refused wherever the agent could reach
// the network other than through the proxy, and the loopback probe (which
// starts a process) is asked only when nothing else refuses.
func TestAgentAllowlist(t *testing.T) {
	linux := Support{Available: true, SocketFilter: true}
	tests := []struct {
		name         string
		goos         string
		s            Support
		localSockets bool
		loopback     bool
		loopbackWhy  string
		ok           bool
		reason       string
		probed       bool
	}{
		{name: "Linux with everything", goos: "linux", s: linux, loopback: true, ok: true, probed: true},
		{name: "macOS: (allow default) lets other programs connect", goos: "darwin", s: Support{Available: true, Loopback: true}, loopback: true, reason: AllowlistDarwinReason},
		{name: "macOS with local sockets", goos: "darwin", s: Support{Available: true}, localSockets: true, loopback: true, reason: AllowlistDarwinReason},
		{name: "no sandbox for the system", goos: "windows", s: linux, loopback: true, reason: "Flint has no sandbox for windows"},
		{name: "local sockets on", goos: "linux", s: linux, localSockets: true, loopback: true, reason: AllowlistLocalSocketsReason},
		{name: "no seccomp socket filter", goos: "linux", s: Support{Available: true}, loopback: true, reason: AllowlistSocketFilterReason},
		{name: "no sandbox", goos: "linux", s: Support{Reason: "this kernel has no Landlock"}, loopback: true, reason: "this kernel has no Landlock"},
		{name: "no namespace", goos: "linux", s: linux, loopbackWhy: "user namespaces are off", reason: "user namespaces are off", probed: true},
		{name: "a probe without a reason", goos: "linux", s: linux, reason: "not checked", probed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probed := false
			ok, why := AgentAllowlist(tt.goos, tt.s, tt.localSockets, func() (bool, string) {
				probed = true
				return tt.loopback, tt.loopbackWhy
			})
			if ok != tt.ok || why != tt.reason || probed != tt.probed {
				t.Errorf("= %v, %q (probed %v), want %v, %q (probed %v)", ok, why, probed, tt.ok, tt.reason, tt.probed)
			}
		})
	}
	if !strings.Contains(AllowlistLocalSocketsReason, "agentTasks.sandboxLocalSockets") {
		t.Error("the local sockets reason does not name the setting")
	}
}

func TestBuildAgentWorkspaceGranted(t *testing.T) {
	p, what, err := BuildAgent(agentRequest(func(r *AgentRequest) {
		r.Worktrees = []AgentWorktree{{Path: "/home/me/code/app", Workspace: true}}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p.Write, "/home/me/code/app") || what["/home/me/code/app"] != "worktree" {
		t.Errorf("Write = %q, what = %v", p.Write, what)
	}
}
