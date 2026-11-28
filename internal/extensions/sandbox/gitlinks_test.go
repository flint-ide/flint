package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gitWorktree lays out a repository's git folder and one linked worktree as
// git does, and returns the worktree and the common git folder.
func gitWorktree(t *testing.T) (worktree, common string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	common = filepath.Join(base, "app", ".git")
	worktree = filepath.Join(base, "app.worktrees", "fix")
	gitDir := filepath.Join(common, "worktrees", "fix")
	for _, d := range []string{gitDir, worktree} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(worktree, ".git"):    "gitdir: " + gitDir + "\n",
		filepath.Join(gitDir, "gitdir"):    filepath.Join(worktree, ".git") + "\n",
		filepath.Join(gitDir, "commondir"): "../..\n",
		filepath.Join(common, "config"):    "[core]\n\tbare = false\n",
	}
	for name, text := range files {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return worktree, common
}

func TestGitLinks(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, worktree, common string)
		err    string
	}{
		{name: "as git made it"},
		{name: "a config.worktree the repository ignores",
			change: func(t *testing.T, w, c string) {
				write(t, filepath.Join(c, "worktrees", "fix", "config.worktree"), "[core]\nhooksPath=/x\n")
			}},
		{name: ".git replaced by a folder",
			change: func(t *testing.T, w, c string) {
				must(t, os.Remove(filepath.Join(w, ".git")))
				must(t, os.Mkdir(filepath.Join(w, ".git"), 0o755))
			}, err: "no longer a file"},
		{name: ".git a link",
			change: func(t *testing.T, w, c string) {
				must(t, os.Remove(filepath.Join(w, ".git")))
				must(t, os.Symlink(filepath.Join(c, "worktrees", "fix"), filepath.Join(w, ".git")))
			}, err: "no longer a file"},
		{name: ".git repointed at another repository",
			change: func(t *testing.T, w, c string) {
				evil := filepath.Join(filepath.Dir(w), "evil", "worktrees", "fix")
				must(t, os.MkdirAll(evil, 0o755))
				write(t, filepath.Join(w, ".git"), "gitdir: "+evil+"\n")
			}, err: "points outside"},
		{name: ".git with a relative path",
			change: func(t *testing.T, w, c string) { write(t, filepath.Join(w, ".git"), "gitdir: ../evil\n") }, err: "absolute"},
		{name: "commondir changed",
			change: func(t *testing.T, w, c string) {
				write(t, filepath.Join(c, "worktrees", "fix", "commondir"), "/tmp/evil\n")
			}, err: "commondir"},
		{name: "gitdir no longer points back",
			change: func(t *testing.T, w, c string) {
				write(t, filepath.Join(c, "worktrees", "fix", "gitdir"), "/tmp/other/.git\n")
			}, err: "point back"},
		{name: "config.worktree added while the repository reads one",
			change: func(t *testing.T, w, c string) {
				write(t, filepath.Join(c, "config"), "[core]\n\tbare = false\n[extensions]\n\tworktreeConfig = true\n")
				write(t, filepath.Join(c, "worktrees", "fix", "config.worktree"), "[core]\nhooksPath=/x\n")
			}, err: "config.worktree"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, c := gitWorktree(t)
			if tt.change != nil {
				tt.change(t, w, c)
			}
			err := GitLinks(w, c)
			if tt.err == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("err = %v, want %q", err, tt.err)
			}
		})
	}
}

func TestReadsWorktreeConfig(t *testing.T) {
	for text, want := range map[string]bool{
		"":                                     false,
		"[core]\n\tworktreeConfig = true\n":    false,
		"[extensions]\n\tworktreeConfig\n":     true,
		"[Extensions]\nWORKTREECONFIG = yes\n": true,
		"[extensions]\nworktreeConfig=false\n": false,
	} {
		name := filepath.Join(t.TempDir(), "config")
		write(t, name, text)
		if got := readsWorktreeConfig(name); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
	if readsWorktreeConfig(filepath.Join(t.TempDir(), "none")) {
		t.Error("a missing configuration reads config.worktree")
	}
}

func write(t *testing.T, name, text string) {
	t.Helper()
	must(t, os.WriteFile(name, []byte(text), 0o644))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
