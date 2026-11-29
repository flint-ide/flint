//go:build linux

package sandbox

import (
	"net"
	"os"
	"os/exec"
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
	base, err := filepath.EvalSymlinks(sandboxTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	common := filepath.Join(base, "code", "app", ".git")
	worktree := filepath.Join(base, "code", "app.worktrees", "fix")
	gitDir := filepath.Join(common, "worktrees", "fix")
	config := filepath.Join(home, ".config", "flint")
	branch := filepath.Join(common, "refs", "heads", "agent")
	private := filepath.Join(gitDir, "flint-agent", "claude")
	for _, d := range []string{worktree, gitDir, filepath.Join(common, "objects"), branch, filepath.Join(common, "refs", "tags"), filepath.Join(common, "hooks"),
		filepath.Join(home, ".ssh"), filepath.Join(home, ".claude", "projects"), filepath.Join(home, ".claude", "shell-snapshots"), private, config, filepath.Join(base, "tmp")} {
		must(t, os.MkdirAll(d, 0o755))
	}
	key := filepath.Join(home, ".ssh", "id_ed25519")
	settings := filepath.Join(home, ".claude", "settings.json")
	login := filepath.Join(home, ".claude", ".credentials.json")
	write(t, key, "key")
	write(t, settings, "{}")
	write(t, login, "{}")
	write(t, filepath.Join(common, "refs", "heads", "main"), "0000")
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
			Worktrees: []AgentWorktree{{Path: worktree, GitWrite: []string{gitDir, filepath.Join(common, "objects"), branch}}},
			TempDirs:  []string{filepath.Join(base, "tmp")}, State: []string{login},
			LocalSockets: localSockets, Resolve: filepath.EvalSymlinks, ReadDir: DirNames,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	addr := listener(t)
	ops := []op{
		{"write", filepath.Join(worktree, "main.go")}, // its worktree
		{"write", filepath.Join(private, "projects")}, // its data, in its private folder
		{"write", login}, // its login, refreshed
		{"write", filepath.Join(common, "objects", "ab")},                    // git's objects
		{"write", filepath.Join(gitDir, "index")},                            // its own git folder
		{"write", filepath.Join(branch, "fix.lock")},                         // its branch
		{"read", settings},                                                   // its configuration: read
		{"write", settings},                                                  // not written
		{"write", filepath.Join(home, ".claude", "projects", "t")},           // the user's transcripts
		{"write", filepath.Join(home, ".claude", "shell-snapshots", "s.sh")}, // what unconfined chats source
		{"write", filepath.Join(common, "refs", "heads", "main")},            // other branches
		{"write", filepath.Join(common, "refs", "tags", "v1")},               // tags
		{"write", filepath.Join(common, "hooks", "pre-commit")},              // git's hooks
		{"write", filepath.Join(common, "config")},                           // git's configuration
		{"read", key},  // keys
		{"tcp", addr},  // the network
		{"unix", sock}, // no local sockets
		{"sh", "echo x > " + filepath.Join(worktree, "child.txt")},    // its commands, alike
		{"sh", "echo x > " + filepath.Join(home, ".claude", "x.txt")}, //
	}
	results := tryAll(t, place{program: program}, policy(false), s, ops...)
	unixDenied := "permission denied"
	if !s.SocketFilter {
		unixDenied = "ok"
	}
	denied := "permission denied"
	expect(t, ops, results, "ok", "ok", "ok", "ok", "ok", "ok", "ok", denied, denied, denied, denied, denied, denied, denied, denied, "ok", unixDenied, "ok", "exit status")

	on := []op{{"unix", sock}}
	expect(t, on, tryAll(t, place{program: program}, policy(true), s, on...), "ok")
}

// Git in a confined agent's worktree, for real: it commits on its branch
// with only its branch's folder of refs/heads, and cannot move another
// branch or tag.
func TestAgentSandboxGit(t *testing.T) {
	s := Probe()
	if !s.Available {
		t.Skipf("no sandbox on this system: %s", s.Reason)
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	base, err := filepath.EvalSymlinks(sandboxTempDir(t))
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	repo := filepath.Join(base, "code", "app")
	worktree := filepath.Join(base, "code", "app.worktrees", "fix")
	tmp := filepath.Join(base, "tmp")
	for _, d := range []string{home, repo, tmp} {
		must(t, os.MkdirAll(d, 0o755))
	}
	env := append(os.Environ(), "HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@x", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@x")
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(gitPath, args...)
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(repo, "init", "-q", "-b", "main")
	run(repo, "commit", "-q", "--allow-empty", "-m", "first")
	run(repo, "worktree", "add", "-q", "-b", "agent/fix", worktree)
	common := filepath.Join(repo, ".git")
	grants := []string{filepath.Join(common, "worktrees", "fix"), filepath.Join(common, "objects")}
	for _, top := range []string{"refs/heads/agent", "logs/refs/heads/agent"} {
		d := filepath.Join(common, top)
		must(t, os.MkdirAll(d, 0o755))
		grants = append(grants, d)
	}
	// The user's git configuration signs every commit with a program the
	// sandbox cannot reach; the agent's environment turns signing off
	// (GIT_CONFIG_COUNT, as Flint sets it for a task chat), so a commit on
	// its branch still works.
	write(t, filepath.Join(home, ".gitconfig"), "[commit]\n\tgpgsign = true\n[tag]\n\tgpgsign = true\n[gpg]\n\tprogram = /nonexistent/gpg\n")
	p, _, err := BuildAgent(AgentRequest{
		GOOS: "linux", Home: home, ConfigDir: filepath.Join(home, ".config", "flint"),
		Worktrees: []AgentWorktree{{Path: worktree, GitWrite: grants}},
		TempDirs:  []string{tmp}, Resolve: filepath.EvalSymlinks, ReadDir: DirNames,
	})
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(worktree, "program")
	copyFile(t, self, program)
	git := "cd " + worktree + " && GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=commit.gpgSign GIT_CONFIG_VALUE_0=false GIT_CONFIG_KEY_1=tag.gpgSign GIT_CONFIG_VALUE_1=false HOME=" + home + " GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=a GIT_AUTHOR_EMAIL=a@x GIT_COMMITTER_NAME=a GIT_COMMITTER_EMAIL=a@x " + gitPath + " "
	ops := []op{
		{"sh", "cd " + worktree + " && echo hi > a.txt && " + git + "add a.txt 2>>" + tmp + "/err && " + git + "commit -q -m change 2>>" + tmp + "/err"}, // its branch
		{"sh", git + "commit -q --amend -m changed 2>>" + tmp + "/err"},                                                                                  // amended
		{"sh", git + "branch -f main HEAD"}, // another branch
		{"sh", git + "tag v1"},              // a tag
	}
	results := tryAll(t, place{program: program}, p, s, ops...)
	if b, _ := os.ReadFile(filepath.Join(tmp, "err")); len(b) > 0 {
		t.Logf("git said:\n%s", b)
	}
	expect(t, ops, results, "ok", "ok", "exit status", "exit status")
	// The same commit with the user's signing configuration and no override
	// fails: the override is what keeps a task able to finish.
	unsigned := []op{{"sh", "cd " + worktree + " && HOME=" + home + " GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=a GIT_AUTHOR_EMAIL=a@x GIT_COMMITTER_NAME=a GIT_COMMITTER_EMAIL=a@x " + gitPath + " commit -q --allow-empty -m signed"}}
	expect(t, unsigned, tryAll(t, place{program: program}, p, s, unsigned...), "exit status")
}
