//go:build headless

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"flint/internal/cli"
	"flint/internal/git"
	"flint/internal/remote"
)

// Stage (b) end to end (docs/design/remote-workspaces-files.md, "Tests"):
// the real daemon side with remotefs, a fake ssh that runs this test binary as
// the bridge, and the real DaemonLink and RemoteWorkspaceAPI. The daemon
// refuses every bridge it runs as root, so a root test process runs the same
// test in a child process as an unprivileged user.

const unprivilegedUID = 65534

// unprivileged reports true when the test must run in this process (it is
// not root). As root it runs the test again as an unprivileged user and
// reports false, after passing, failing or skipping with the child's result.
func unprivileged(t *testing.T) bool {
	t.Helper()
	if os.Getuid() != 0 {
		return true
	}
	if os.Getenv("FLINT_E2E_UNPRIVILEGED") != "" {
		t.Fatal("still root in the unprivileged child")
	}
	dir, err := os.MkdirTemp("/tmp", "fu")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for _, d := range []string{dir} {
		if err := os.Chown(d, unprivilegedUID, unprivilegedUID); err != nil {
			t.Skipf("cannot run as an unprivileged user: %v", err)
		}
		_ = os.Chmod(d, 0o755)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copyTo := filepath.Join(dir, "flint.test")
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyTo, data, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(copyTo, "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=5m")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "FLINT_E2E_UNPRIVILEGED=1", "HOME="+dir, "TMPDIR="+dir,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: unprivilegedUID, Gid: unprivilegedUID}}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "operation not permitted") && !strings.Contains(string(out), "--- FAIL") {
			t.Skipf("cannot run as an unprivileged user here: %s", out)
		}
		t.Fatalf("the unprivileged run failed: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "--- SKIP") {
		t.Skipf("skipped as an unprivileged user:\n%s", out)
	}
	return false
}

// filesRig is a daemon App serving folder (trusted or not) and the desktop
// connected to it.
type filesRig struct {
	*remoteRig
	folder string
	mu     sync.Mutex
	events []any
	done   chan RemoteSearchDone
}

func newFilesRig(t *testing.T, trusted bool) *filesRig {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.name", "T")
	run("config", "user.email", "t@example.com")
	run("config", "commit.gpgsign", "false")
	write := func(name, text string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\n// needle\n")
	write("docs/readme.md", "# hi\n")
	run("add", ".")
	run("commit", "-q", "-m", "first")

	daemon := &App{ctx: context.Background(), roots: []string{folder}}
	if trusted {
		daemon.state.TrustedFolders = []string{folder}
	}
	prev := git.Untrusted
	git.Untrusted = func(dir string) bool { return !daemon.isTrusted(dir) }
	t.Cleanup(func() { git.Untrusted = prev })
	reg, err := cli.NewRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}
	rig := newRemoteRig(t, daemon, reg, true, sshTree{})
	r := &filesRig{remoteRig: rig, folder: folder, done: make(chan RemoteSearchDone, 16)}
	hook := rig.desk.emitHook
	rig.desk.emitHook = func(name string, data ...any) {
		switch name {
		case eventRemoteSearch:
			r.mu.Lock()
			r.events = append(r.events, data[0])
			r.mu.Unlock()
		case eventRemoteSearchDone:
			r.done <- data[0].(RemoteSearchDone)
		}
		hook(name, data...)
	}
	return r
}

func (r *filesRig) text(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.folder, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRemoteFilesEditSaveRoundTrip(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	r := newFilesRig(t, true)
	api := r.api
	info, err := api.Open("box")
	if err != nil || !info.Files || info.Folders[0].Path != r.folder {
		t.Fatalf("Open = %+v, %v", info, err)
	}

	ls, err := api.ListDir("box", r.folder, "")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, e := range ls.Entries {
		names[e.Name] = e.Kind
	}
	if names["main.go"] != "file" || names["docs"] != "dir" || len(names) != 2 {
		t.Errorf("entries = %v (.git must not be listed)", names)
	}
	if sub, err := api.ListDir("box", r.folder, "docs"); err != nil || len(sub.Entries) != 1 || sub.Entries[0].Name != "readme.md" {
		t.Errorf("docs = %+v, %v", sub, err)
	}

	f, err := api.ReadFile("box", r.folder, "main.go")
	if err != nil || f.Content != "package main\n// needle\n" || f.Version == "" || f.Binary || f.ReadOnly {
		t.Fatalf("ReadFile = %+v, %v", f, err)
	}
	saved, err := api.WriteFile("box", r.folder, "main.go", "package main\n// edited\n", f.Version)
	if err != nil || saved.Version == f.Version {
		t.Fatalf("WriteFile = %+v, %v", saved, err)
	}
	if got := r.text(t, "main.go"); got != "package main\n// edited\n" {
		t.Errorf("on disk: %q", got)
	}

	// The file changes behind the desktop's back: a save with the old
	// version is refused and the other writer's text stays.
	if err := os.WriteFile(filepath.Join(r.folder, "main.go"), []byte("other writer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = api.WriteFile("box", r.folder, "main.go", "mine\n", saved.Version)
	if err == nil || !strings.HasPrefix(err.Error(), remoteChangedPrefix+"sha256:") {
		t.Fatalf("stale WriteFile = %v", err)
	}
	if got := r.text(t, "main.go"); got != "other writer\n" {
		t.Errorf("the other writer's text was lost: %q", got)
	}
	// Overwrite: save again against the version the machine reported.
	current := strings.TrimPrefix(err.Error(), remoteChangedPrefix)
	if _, err := api.WriteFile("box", r.folder, "main.go", "mine\n", current); err != nil {
		t.Fatalf("overwrite = %v", err)
	}
	if got := r.text(t, "main.go"); got != "mine\n" {
		t.Errorf("on disk: %q", got)
	}

	// The scoping holds end to end.
	outside := filepath.Join(filepath.Dir(r.folder), "outside-"+filepath.Base(r.folder))
	if err := os.WriteFile(outside, []byte("SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(outside)
	if err := os.Symlink(outside, filepath.Join(r.folder, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := api.ReadFile("box", r.folder, "link"); err == nil || !strings.HasPrefix(err.Error(), remoteRefusedPrefix) {
		t.Errorf("a link out of the folder: %v", err)
	}
	for _, p := range []string{"../x", "/etc/passwd", `C:\x`, ".git/config"} {
		if _, err := api.ReadFile("box", r.folder, p); err == nil {
			t.Errorf("ReadFile(%q) accepted", p)
		}
	}
	if _, err := api.ReadFile("box", "/etc", "passwd"); err == nil {
		t.Error("a folder that is not the daemon's was accepted")
	}
	if _, err := api.ListDir("box", r.folder, "link"); err == nil {
		t.Error("a link out of the folder was listed")
	}
}

func TestRemoteFilesSearch(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	r := newFilesRig(t, true)
	if _, err := r.api.Open("box"); err != nil {
		t.Fatal(err)
	}
	if err := r.api.StartSearch("box", r.folder, "s1", RemoteSearchOptions{Query: "needle"}); err != nil {
		t.Fatal(err)
	}
	select {
	case d := <-r.done:
		if d.ID != "s1" || d.Error != "" || d.Summary.Matches != 1 {
			t.Fatalf("done = %+v", d)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the search did not end")
	}
	r.mu.Lock()
	events := len(r.events)
	var first RemoteSearchBatch
	if events > 0 {
		first = r.events[0].(RemoteSearchBatch)
	}
	r.mu.Unlock()
	if events != 1 || first.ID != "s1" || len(first.Matches) != 1 || first.Matches[0].Path != "main.go" || first.Matches[0].Line != 2 {
		t.Errorf("events = %d %+v", events, first)
	}
	// A second search ends the first (which may have ended already).
	_ = r.api.StartSearch("box", r.folder, "s2", RemoteSearchOptions{Query: "needle"})
	_ = r.api.StartSearch("box", r.folder, "s3", RemoteSearchOptions{Query: "hi"})
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case d := <-r.done:
			seen[d.ID] = true
			if d.ID == "s3" && (d.Error != "" || d.Summary.Matches != 1) {
				t.Errorf("s3 = %+v", d)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("searches ended: %v", seen)
		}
	}
	if err := r.api.StartSearch("box", r.folder, "s4", RemoteSearchOptions{Query: "x", Include: strings.Repeat("a,", 40)}); err == nil {
		t.Error("too many globs accepted")
	}
	if err := r.api.CancelSearch("box"); err != nil {
		t.Error(err)
	}
}

func TestRemoteFilesGit(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	r := newFilesRig(t, true)
	if _, err := r.api.Open("box"); err != nil {
		t.Fatal(err)
	}
	f, _ := r.api.ReadFile("box", r.folder, "main.go")
	if _, err := r.api.WriteFile("box", r.folder, "main.go", "package main\n// changed\n", f.Version); err != nil {
		t.Fatal(err)
	}
	st, err := r.api.GitStatus("box", r.folder)
	if err != nil || st.Branch != "main" || len(st.Files) != 1 || st.Files[0].Path != "main.go" || st.Files[0].Kind != "modified" {
		t.Fatalf("GitStatus = %+v, %v", st, err)
	}
	head, err := r.api.GitShow("box", r.folder, "main.go")
	if err != nil || head.Content != "package main\n// needle\n" || !head.Exists {
		t.Fatalf("GitShow = %+v, %v", head, err)
	}
	hash, err := r.api.GitCommit("box", r.folder, "edit from the desktop", []string{"main.go"})
	if err != nil || hash == "" {
		t.Fatalf("GitCommit = %q, %v", hash, err)
	}
	cmd := exec.Command("git", "log", "-1", "--format=%s")
	cmd.Dir = r.folder
	if out, _ := cmd.Output(); strings.TrimSpace(string(out)) != "edit from the desktop" {
		t.Errorf("git log = %q", out)
	}
	if st, err := r.api.GitStatus("box", r.folder); err != nil || len(st.Files) != 0 {
		t.Errorf("status after the commit = %+v, %v", st, err)
	}
}

func TestRemoteFilesRestrictedFolder(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	r := newFilesRig(t, false)
	info, err := r.api.Open("box")
	if err != nil || info.Folders[0].Trusted {
		t.Fatalf("Open = %+v, %v", info, err)
	}
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hook := filepath.Join(r.folder, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	head := func() string {
		cmd := exec.Command("git", "rev-parse", "HEAD")
		cmd.Dir = r.folder
		out, _ := cmd.Output()
		return string(out)
	}
	before := head()
	// Reading, saving, status and show work in Restricted Mode.
	f, err := r.api.ReadFile("box", r.folder, "main.go")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.api.WriteFile("box", r.folder, "main.go", "package main\n// edited\n", f.Version); err != nil {
		t.Fatalf("save in Restricted Mode: %v", err)
	}
	if st, err := r.api.GitStatus("box", r.folder); err != nil || len(st.Files) != 1 {
		t.Errorf("status = %+v, %v", st, err)
	}
	if _, err := r.api.GitShow("box", r.folder, "main.go"); err != nil {
		t.Errorf("show: %v", err)
	}
	// A commit runs hooks, so it is refused, and nothing runs.
	_, err = r.api.GitCommit("box", r.folder, "no", []string{"main.go"})
	if err == nil || !strings.HasPrefix(err.Error(), remoteRefusedPrefix) || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Fatalf("GitCommit = %v", err)
	}
	if head() != before {
		t.Error("a commit was made in a folder in Restricted Mode")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the repository's hook ran")
	}
}

func TestRemoteFilesOlderDaemon(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	remoteServesFiles = false
	t.Cleanup(func() { remoteServesFiles = true })
	r := newFilesRig(t, true)
	info, err := r.api.Open("box")
	if err != nil || info.Files || info.Status.State != remote.StateConnected {
		t.Fatalf("Open = %+v, %v", info, err)
	}
	for name, err := range map[string]error{
		"ListDir":     func() error { _, err := r.api.ListDir("box", r.folder, ""); return err }(),
		"ReadFile":    func() error { _, err := r.api.ReadFile("box", r.folder, "main.go"); return err }(),
		"StartSearch": r.api.StartSearch("box", r.folder, "s1", RemoteSearchOptions{Query: "x"}),
		"GitStatus":   func() error { _, err := r.api.GitStatus("box", r.folder); return err }(),
	} {
		if err == nil || !strings.HasPrefix(err.Error(), remoteTooOldPrefix) || !strings.Contains(err.Error(), "too old") {
			t.Errorf("%s = %v", name, err)
		}
	}
	// Runs, tasks and chats still work on the connection.
	if _, err := r.api.Info("box"); err != nil {
		t.Error(err)
	}
}
