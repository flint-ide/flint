package git

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestChangedPaths(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "*.log\n")
	write("keep.txt", "a")
	write("gone.txt", "b")
	write("old.txt", "c")
	write("edit.txt", "d")
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-q", "-m", "base")
	mustGit(t, dir, "checkout", "-q", "-b", "task")
	write("docs/guide.md", "new")
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-q", "-m", "committed")
	mustGit(t, dir, "mv", "old.txt", "new.txt")
	mustGit(t, dir, "commit", "-q", "-m", "renamed")
	write("edit.txt", "edited")                   // uncommitted edit
	_ = os.Remove(filepath.Join(dir, "gone.txt")) // deleted
	write("untracked.go", "x")                    // untracked
	write("debug.log", "ignored")                 // ignored

	r := openRepo(t, dir)
	got, err := r.ChangedPaths(t.Context(), "refs/heads/main", 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"docs/guide.md", "edit.txt", "gone.txt", "new.txt", "old.txt", "untracked.go"}
	if !slices.Equal(got, want) {
		t.Errorf("ChangedPaths = %q, want %q", got, want)
	}

	cases := []struct {
		name string
		base string
		max  int
		err  bool
		many bool
	}{
		{"the bound", "refs/heads/main", 5, true, true},
		{"exactly the bound", "refs/heads/main", 6, false, false},
		{"unknown base", "refs/heads/nope", 100, true, false},
		{"an option", "--output=x", 100, true, false},
		{"empty", "", 100, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := r.ChangedPaths(t.Context(), c.base, c.max)
			if (err != nil) != c.err || c.many != errors.Is(err, ErrTooManyChanged) {
				t.Errorf("err = %v", err)
			}
		})
	}
}
