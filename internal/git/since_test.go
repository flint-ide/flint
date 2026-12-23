package git

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangedSince(t *testing.T) {
	type tree struct {
		t   *testing.T
		dir string
	}
	write := func(w tree, name, content string) {
		w.t.Helper()
		if err := os.WriteFile(filepath.Join(w.dir, name), []byte(content), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
	remove := func(w tree, name string) { _ = os.Remove(filepath.Join(w.dir, name)) }
	commit := func(w tree) { mustGit(w.t, w.dir, "add", "-A"); mustGit(w.t, w.dir, "commit", "-q", "-m", "x") }
	for _, tc := range []struct {
		name          string
		before, after func(tree)
		want          string // "path +a -d", "?" when not counted
	}{
		{"nothing", func(tree) {}, func(tree) {}, ""},
		{"an edit", func(tree) {}, func(w tree) { write(w, "a.txt", "1\n2\nx\n") }, "a.txt +1 -1"},
		{"a new file and a deleted one", func(tree) {}, func(w tree) { write(w, "n.txt", "1\n"); remove(w, "b.txt") }, "b.txt +0 -1, n.txt +1 -0"},
		{"only committed what was there", func(w tree) { write(w, "a.txt", "x\n") }, func(w tree) { commit(w) }, ""},
		{"edited on top of an uncommitted edit, and committed", func(w tree) { write(w, "a.txt", "1\n2\nx\n") },
			func(w tree) { write(w, "a.txt", "1\n2\nx\ny\n"); commit(w) }, "a.txt +1 -0"},
		{"an uncommitted edit undone", func(w tree) { write(w, "a.txt", "1\n") }, func(w tree) { write(w, "a.txt", "1\n2\n3\n") }, "a.txt +2 -0"},
		{"a new file gone again", func(w tree) { write(w, "n.txt", "1\n") }, func(w tree) { remove(w, "n.txt") }, "n.txt +0 -1"},
		{"a deleted file back", func(w tree) { remove(w, "b.txt") }, func(w tree) { write(w, "b.txt", "b\n") }, "b.txt +1 -0"},
		{"a binary file", func(tree) {}, func(w tree) { write(w, "a.txt", "\x00\x01") }, "a.txt ?"},
		{"history rewritten", func(tree) {}, func(w tree) { mustGit(w.t, w.dir, "commit", "-q", "--amend", "-m", "y") }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := tree{t, t.TempDir()}
			initRepo(t, w.dir)
			write(w, "a.txt", "1\n2\n3\n")
			write(w, "b.txt", "b\n")
			commit(w)
			r := openRepo(t, w.dir)
			tc.before(w)
			s, err := r.WorkState(t.Context(), true)
			if err != nil {
				t.Fatal(err)
			}
			tc.after(w)
			files, err := r.ChangedSince(t.Context(), s)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range files {
				if f.Counted {
					got = append(got, fmt.Sprintf("%s +%d -%d", f.Path, f.Added, f.Deleted))
				} else {
					got = append(got, f.Path+" ?")
				}
			}
			if strings.Join(got, ", ") != tc.want {
				t.Errorf("got %q, want %q", strings.Join(got, ", "), tc.want)
			}
		})
	}
}

func TestWorkStateSame(t *testing.T) {
	dir := t.TempDir()
	initRepo(t, dir)
	file := filepath.Join(dir, "a.txt")
	put := func(s string) {
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("1")
	mustGit(t, dir, "add", "-A")
	mustGit(t, dir, "commit", "-q", "-m", "x")
	r := openRepo(t, dir)
	state := func() WorkState {
		s, err := r.WorkState(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	clean := state()
	put("2")
	edited := state()
	if !clean.Same(clean) || !edited.Same(state()) || clean.Same(edited) {
		t.Error("the content decides")
	}
	mustGit(t, dir, "commit", "-q", "-am", "y")
	if edited.Same(state()) {
		t.Error("a commit is a change")
	}
}
