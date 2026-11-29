//go:build linux

package sandbox

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A confined chat in a workspace folder, for real: the folder is writable,
// its .git is a read-only mount the agent cannot write, replace or remove,
// git reads work and a commit does not, and the protected places stay
// closed.
func TestWorkspaceChatSandbox(t *testing.T) {
	s := Probe()
	if !s.Available {
		t.Skipf("no sandbox on this system: %s", s.Reason)
	}
	if ok, why := ProbeReadOnly(); !ok {
		t.Skipf("no read-only mounts on this system: %s", why)
	} else {
		s.ReadOnly = ok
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
	folder := filepath.Join(base, "code", "app")
	tmp := filepath.Join(base, "tmp")
	for _, d := range []string{filepath.Join(home, ".ssh"), filepath.Join(home, ".claude"), filepath.Join(folder, "sub"), tmp, filepath.Join(home, ".config", "flint")} {
		must(t, os.MkdirAll(d, 0o755))
	}
	key := filepath.Join(home, ".ssh", "id_ed25519")
	settings := filepath.Join(home, ".claude", "settings.json")
	write(t, key, "key")
	write(t, settings, "{}")
	gitEnv := []string{"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@x", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@x"}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command(gitPath, args...)
		cmd.Dir, cmd.Env = folder, append(os.Environ(), gitEnv...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q", "-b", "main")
	write(t, filepath.Join(folder, "tracked.txt"), "one")
	runGit("add", "tracked.txt")
	runGit("commit", "-q", "-m", "first")
	write(t, filepath.Join(folder, "tracked.txt"), "two")

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(folder, "program")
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

	p, _, err := BuildAgent(AgentRequest{
		GOOS: "linux", Home: home, ConfigDir: filepath.Join(home, ".config", "flint"),
		Worktrees: []AgentWorktree{{Path: folder, Workspace: true}}, ReadOnly: []string{filepath.Join(folder, ".git")},
		TempDirs: []string{tmp}, Resolve: filepath.EvalSymlinks, ReadDir: DirNames,
	})
	if err != nil {
		t.Fatal(err)
	}
	git := "cd " + folder + " && HOME=" + home + " GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=a GIT_AUTHOR_EMAIL=a@x GIT_COMMITTER_NAME=a GIT_COMMITTER_EMAIL=a@x " + gitPath + " "
	ops := []op{
		{"write", filepath.Join(folder, "new.txt")},                                         // the folder
		{"write", filepath.Join(folder, "sub", "new.txt")},                                  // a subfolder
		{"write", filepath.Join(folder, ".git", "hooks", "pre-commit")},                     // a hook
		{"write", filepath.Join(folder, ".git", "config")},                                  // git's configuration
		{"write", filepath.Join(folder, ".git", "index.lock")},                              // a lock file at the top
		{"mkdir", filepath.Join(folder, ".git", "x")},                                       // anything new
		{"sh", "mv " + filepath.Join(folder, ".git") + " " + filepath.Join(folder, "gone")}, // replaced
		{"sh", "rm -rf " + filepath.Join(folder, ".git")},                                   // removed
		{"sh", git + "status --short > " + tmp + "/status"},                                 // read git
		{"sh", git + "diff --quiet; test $? -eq 1"},                                         // sees the change
		{"sh", git + "log --oneline -1 >/dev/null"},                                         //
		{"sh", git + "commit -q -a -m nope"},                                                // the user commits
		{"read", key},                                                                       // keys
		{"write", settings},                                                                 // the agent's configuration
		{"unix", sock},                                                                      // local sockets
	}
	denied := "read-only file system"
	results := tryAll(t, place{program: program}, p, s, ops...)
	unixDenied := "permission denied"
	if !s.SocketFilter {
		unixDenied = "ok"
	}
	expect(t, ops, results, "ok", "ok", denied, denied, denied, denied, "exit status", "exit status", "ok", "ok", "ok", "exit status", "permission denied", "permission denied", unixDenied)
	for _, f := range []string{"new.txt", "sub/new.txt"} {
		if _, err := os.Stat(filepath.Join(folder, f)); err != nil {
			t.Errorf("%s was not written: %v", f, err)
		}
	}
	for _, f := range []string{".git/hooks/pre-commit", ".git/config.lock", ".git/index.lock", ".git/x"} {
		if _, err := os.Lstat(filepath.Join(folder, f)); err == nil {
			t.Errorf("%s exists", f)
		}
	}
	if info, err := os.Stat(filepath.Join(folder, ".git")); err != nil || !info.IsDir() {
		t.Errorf(".git: %v", err)
	}
}
