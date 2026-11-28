//go:build linux

package sandbox

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// An agent's sandbox, for real: the helper runs as the agent, from its
// worktree, under BuildAgent's policy with a home of its own.
func TestAgentSandbox(t *testing.T) {
	s := Probe()
	if !s.Available {
		t.Skipf("no sandbox on this system: %s", s.Reason)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	common := filepath.Join(base, "code", "app", ".git")
	worktree := filepath.Join(base, "code", "app.worktrees", "fix")
	gitDir := filepath.Join(common, "worktrees", "fix")
	config := filepath.Join(home, ".config", "flint")
	for _, d := range []string{worktree, gitDir, filepath.Join(common, "objects"), filepath.Join(common, "refs"), filepath.Join(common, "hooks"),
		filepath.Join(home, ".ssh"), filepath.Join(home, ".claude", "projects"), config, filepath.Join(base, "tmp")} {
		must(t, os.MkdirAll(d, 0o755))
	}
	key := filepath.Join(home, ".ssh", "id_ed25519")
	settings := filepath.Join(home, ".claude", "settings.json")
	write(t, key, "key")
	write(t, settings, "{}")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(worktree, "program")
	copyFile(t, self, program)

	sockDir, err := os.MkdirTemp("", "fsb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()

	policy := func(localSockets bool) Policy {
		p, _, err := BuildAgent(AgentRequest{
			GOOS: "linux", Home: home, ConfigDir: config,
			Worktrees: []AgentWorktree{{Path: worktree, GitWrite: []string{gitDir, filepath.Join(common, "objects"), filepath.Join(common, "refs")}}},
			TempDirs:  []string{filepath.Join(base, "tmp")}, State: []string{filepath.Join(home, ".claude", "projects")},
			LocalSockets: localSockets, Resolve: filepath.EvalSymlinks, ReadDir: DirNames,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	addr := listener(t)
	ops := []op{
		{"write", filepath.Join(worktree, "main.go")},              // its worktree
		{"write", filepath.Join(home, ".claude", "projects", "t")}, // its data
		{"write", filepath.Join(common, "objects", "ab")},          // git's objects
		{"write", filepath.Join(gitDir, "index")},                  // its own git folder
		{"read", settings},  // its configuration: read
		{"write", settings}, // not written
		{"write", filepath.Join(common, "hooks", "pre-commit")}, // git's hooks
		{"write", filepath.Join(common, "config")},              // git's configuration
		{"read", key},  // keys
		{"tcp", addr},  // the network
		{"unix", sock}, // no local sockets
		{"sh", "echo x > " + filepath.Join(worktree, "child.txt")},    // its commands, alike
		{"sh", "echo x > " + filepath.Join(home, ".claude", "x.txt")}, //
	}
	results := tryAll(t, place{program: program}, policy(false), s, ops...)
	unixDenied := "permission denied"
	if !s.seccomp {
		unixDenied = "ok"
	}
	expect(t, ops, results, "ok", "ok", "ok", "ok", "ok", "permission denied", "permission denied", "permission denied", "permission denied", "ok", unixDenied, "ok", "exit status")

	on := []op{{"unix", sock}}
	expect(t, on, tryAll(t, place{program: program}, policy(true), s, on...), "ok")
}
