package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// revertFixture is a task whose base has a.txt, b.txt and c.txt.
func revertFixture(t *testing.T) (*taskFixture, TaskView) {
	t.Helper()
	f := newTaskFixture(t)
	commitT(t, f.repo, "b.txt", "bee\n", "b")
	commitT(t, f.repo, "c.txt", "sea\n", "c")
	return f, f.create("Edit files")
}

func readT(t *testing.T, path string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

// changedPaths are the paths the task's Changes lists.
func (f *taskFixture) changedPaths(id string) []string {
	f.t.Helper()
	c, err := f.api.Changes(id)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, x := range c.Files {
		out = append(out, x.Path)
	}
	return out
}

// Uncommitted changes go back to the base with nothing committed: a
// modified file, a new (untracked) file, a deleted file, a staged new file.
func TestRevertFileUncommitted(t *testing.T) {
	f, v := revertFixture(t)
	wt := v.Worktree
	head := gitT(t, wt, "rev-parse", "HEAD")
	writeT(t, filepath.Join(wt, "a.txt"), "changed\n")
	writeT(t, filepath.Join(wt, "new.txt"), "new\n")
	writeT(t, filepath.Join(wt, "staged.txt"), "staged\n")
	gitT(t, wt, "add", "staged.txt")
	if err := os.Remove(filepath.Join(wt, "b.txt")); err != nil {
		t.Fatal(err)
	}
	writeT(t, filepath.Join(wt, "c.txt"), "kept\n") // not reverted: stays changed

	for _, p := range []string{"a.txt", "new.txt", "staged.txt", "b.txt"} {
		res, err := f.api.RevertFile(v.ID, p)
		if err != nil {
			t.Fatalf("revert %s: %v", p, err)
		}
		if res.Commit != "" || !slices.Equal(res.Paths, []string{p}) {
			t.Errorf("revert %s = %+v", p, res)
		}
	}
	if s, _ := readT(t, filepath.Join(wt, "a.txt")); s != "one\n" {
		t.Errorf("a.txt = %q", s)
	}
	if s, _ := readT(t, filepath.Join(wt, "b.txt")); s != "bee\n" {
		t.Errorf("b.txt = %q", s)
	}
	for _, p := range []string{"new.txt", "staged.txt"} {
		if _, ok := readT(t, filepath.Join(wt, p)); ok {
			t.Errorf("%s was not deleted", p)
		}
	}
	if got := f.changedPaths(v.ID); !slices.Equal(got, []string{"c.txt"}) {
		t.Errorf("changes after revert = %v", got)
	}
	if gitT(t, wt, "rev-parse", "HEAD") != head {
		t.Error("an uncommitted revert made a commit")
	}
	if st := gitT(t, wt, "status", "--porcelain"); st != "M c.txt" {
		t.Errorf("status = %q", st)
	}
}

// A committed change is undone by a commit of those paths only: the branch
// then merges without it. Other staged changes stay staged, uncommitted.
func TestRevertFileCommitted(t *testing.T) {
	f, v := revertFixture(t)
	wt := v.Worktree
	writeT(t, filepath.Join(wt, "a.txt"), "committed\n")
	writeT(t, filepath.Join(wt, "added.txt"), "added\n")
	gitT(t, wt, "rm", "-q", "b.txt")
	gitT(t, wt, "add", "-A")
	gitT(t, wt, "commit", "-q", "-m", "agent work")
	writeT(t, filepath.Join(wt, "a.txt"), "committed and edited\n") // an uncommitted edit on top is lost too
	writeT(t, filepath.Join(wt, "c.txt"), "staged\n")
	gitT(t, wt, "add", "c.txt")

	for _, p := range []string{"a.txt", "added.txt", "b.txt"} {
		res, err := f.api.RevertFile(v.ID, p)
		if err != nil {
			t.Fatalf("revert %s: %v", p, err)
		}
		if res.Commit == "" {
			t.Errorf("revert %s made no commit", p)
		}
		if msg := gitT(t, wt, "log", "-1", "--format=%s"); msg != "Undo the task's change to "+p {
			t.Errorf("commit message = %q", msg)
		}
		if files := gitT(t, wt, "show", "--name-only", "--format=", "HEAD"); files != p {
			t.Errorf("the commit for %s has %q", p, files)
		}
	}
	if s, _ := readT(t, filepath.Join(wt, "a.txt")); s != "one\n" {
		t.Errorf("a.txt = %q", s)
	}
	if s, _ := readT(t, filepath.Join(wt, "b.txt")); s != "bee\n" {
		t.Errorf("b.txt = %q", s)
	}
	if _, ok := readT(t, filepath.Join(wt, "added.txt")); ok {
		t.Error("added.txt is still there")
	}
	if st := gitT(t, wt, "status", "--porcelain"); st != "M  c.txt" {
		t.Errorf("status = %q (c.txt must stay staged)", st)
	}
	// The branch, compared with its base, has nothing of the three files.
	if diff := gitT(t, wt, "diff", "--name-only", "main", "HEAD"); diff != "" {
		t.Errorf("the branch still differs from main in %q", diff)
	}
}

// A rename goes back on both paths, committed or not.
func TestRevertFileRenamed(t *testing.T) {
	for _, committed := range []bool{false, true} {
		f, v := revertFixture(t)
		wt := v.Worktree
		gitT(t, wt, "mv", "b.txt", "moved.txt")
		if committed {
			gitT(t, wt, "commit", "-q", "-m", "rename")
		}
		if got := f.changedPaths(v.ID); !slices.Equal(got, []string{"moved.txt"}) {
			t.Fatalf("changes = %v", got)
		}
		res, err := f.api.RevertFile(v.ID, "moved.txt")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(res.Paths, []string{"moved.txt", "b.txt"}) || (res.Commit != "") != committed {
			t.Errorf("committed %v: %+v", committed, res)
		}
		if s, _ := readT(t, filepath.Join(wt, "b.txt")); s != "bee\n" {
			t.Errorf("committed %v: b.txt = %q", committed, s)
		}
		if _, ok := readT(t, filepath.Join(wt, "moved.txt")); ok {
			t.Errorf("committed %v: moved.txt is still there", committed)
		}
		if st := gitT(t, wt, "status", "--porcelain"); st != "" {
			t.Errorf("committed %v: status = %q", committed, st)
		}
	}
}

// Only a file of the task's change list is reverted: not an unchanged one,
// not one outside the worktree, not git's own files.
func TestRevertFileRefuses(t *testing.T) {
	f, v := revertFixture(t)
	wt := v.Worktree
	writeT(t, filepath.Join(wt, "a.txt"), "changed\n")
	outside := filepath.Join(filepath.Dir(f.repo), "victim.txt")
	writeT(t, outside, "keep\n")
	for _, p := range []string{"c.txt", "../victim.txt", "../proj/a.txt", outside, "", ".git/HEAD", "a.txt/../a.txt\x00", "nope.txt"} {
		if _, err := f.api.RevertFile(v.ID, p); err == nil {
			t.Errorf("revert %q was not refused", p)
		}
	}
	if _, err := f.api.RevertFile("0123456789abcdef", "a.txt"); err == nil {
		t.Error("an unknown task was not refused")
	}
	if s, _ := readT(t, outside); s != "keep\n" {
		t.Errorf("the file outside = %q", s)
	}
	if s, _ := readT(t, filepath.Join(wt, "c.txt")); s != "sea\n" {
		t.Errorf("c.txt = %q", s)
	}
	if s, _ := readT(t, filepath.Join(wt, "a.txt")); s != "changed\n" {
		t.Errorf("a.txt = %q", s)
	}
}

// A new file under a folder the agent swapped for a link out of the
// worktree: git lists the link, not the file behind it, so the file
// outside is never named, never deleted.
func TestRevertFileNeverFollowsALink(t *testing.T) {
	f, v := revertFixture(t)
	wt := v.Worktree
	outside := t.TempDir()
	writeT(t, filepath.Join(outside, "secret.txt"), "keep\n")
	if err := os.Symlink(outside, filepath.Join(wt, "linked")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.api.RevertFile(v.ID, "linked/secret.txt"); err == nil {
		t.Error("a file behind a link was reverted")
	}
	// The link itself is the task's new file: reverting it deletes the link only.
	if _, err := f.api.RevertFile(v.ID, "linked"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(wt, "linked")); !os.IsNotExist(err) {
		t.Errorf("the link is still there: %v", err)
	}
	if s, _ := readT(t, filepath.Join(outside, "secret.txt")); s != "keep\n" {
		t.Errorf("the file behind the link = %q", s)
	}
}

// Not while the task's agent is mid-turn: it would go on from files that
// changed under it.
func TestRevertFileRefusedWhileTheAgentWorks(t *testing.T) {
	f, v := revertFixture(t)
	writeT(t, filepath.Join(v.Worktree, "a.txt"), "changed\n")
	f.work(v, "s1")
	if _, err := f.api.RevertFile(v.ID, "a.txt"); err == nil || !strings.Contains(err.Error(), "is working") {
		t.Fatalf("revert while working: %v", err)
	}
	if s, _ := readT(t, filepath.Join(v.Worktree, "a.txt")); s != "changed\n" {
		t.Errorf("a.txt = %q", s)
	}
	f.settle("s1")
	if _, err := f.api.RevertFile(v.ID, "a.txt"); err != nil {
		t.Fatalf("revert after the turn: %v", err)
	}
}
