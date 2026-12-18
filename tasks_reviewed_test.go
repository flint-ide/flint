package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (f *taskFixture) reviewed(id string) []string {
	f.t.Helper()
	c, err := f.api.Changes(id)
	if err != nil {
		f.t.Fatal(err)
	}
	return c.Reviewed
}

// A mark counts while the file's content is the one marked; a change clears
// it, and the stale mark is dropped from state.json. Committing the same
// content keeps it. A deleted file can be marked too.
func TestReviewedMarks(t *testing.T) {
	f, v := revertFixture(t)
	wt := v.Worktree
	writeT(t, filepath.Join(wt, "a.txt"), "changed\n")
	writeT(t, filepath.Join(wt, "new.txt"), "new\n")
	if err := os.Remove(filepath.Join(wt, "b.txt")); err != nil {
		t.Fatal(err)
	}
	if got := f.reviewed(v.ID); got == nil || len(got) != 0 {
		t.Fatalf("reviewed before any mark = %#v", got)
	}
	c, err := f.api.SetReviewed(v.ID, []string{"new.txt", "a.txt", "b.txt"}, true)
	if err != nil {
		t.Fatal(err)
	}
	// In the order of the list.
	var order []string
	for _, x := range c.Files {
		order = append(order, x.Path)
	}
	want := slices.DeleteFunc(slices.Clone(order), func(p string) bool { return p == "c.txt" })
	if !slices.Equal(c.Reviewed, want) {
		t.Fatalf("reviewed = %v, want %v", c.Reviewed, want)
	}
	if marks := f.savedTask(v.ID).Reviewed; len(marks) != 3 || marks["b.txt"] != "deleted" || !strings.HasPrefix(marks["a.txt"], "blob:") {
		t.Fatalf("saved marks = %v", marks)
	}

	// Committed as it was: still the reviewed content.
	gitT(t, wt, "add", "-A")
	gitT(t, wt, "commit", "-q", "-m", "work")
	if got := f.reviewed(v.ID); len(got) != 3 {
		t.Fatalf("after a commit of the same content: %v", got)
	}

	// Changed again: unreviewed, and the mark is gone for good (also once
	// the content comes back).
	writeT(t, filepath.Join(wt, "a.txt"), "changed again\n")
	if got := f.reviewed(v.ID); slices.Contains(got, "a.txt") || len(got) != 2 {
		t.Fatalf("after a change: %v", got)
	}
	if _, ok := f.savedTask(v.ID).Reviewed["a.txt"]; ok {
		t.Error("the stale mark was kept")
	}
	writeT(t, filepath.Join(wt, "a.txt"), "changed\n")
	if got := f.reviewed(v.ID); slices.Contains(got, "a.txt") {
		t.Error("a dropped mark came back")
	}

	// A deleted file that comes back is unreviewed; a file no longer
	// changed loses its mark.
	writeT(t, filepath.Join(wt, "b.txt"), "back\n")
	if got := f.reviewed(v.ID); slices.Contains(got, "b.txt") {
		t.Errorf("b.txt came back and is still reviewed: %v", got)
	}
	if _, err := f.api.RevertFile(v.ID, "new.txt"); err != nil {
		t.Fatal(err)
	}
	f.reviewed(v.ID)
	if marks := f.savedTask(v.ID).Reviewed; len(marks) != 0 {
		t.Errorf("marks left = %v", marks)
	}

	// Unmark.
	if _, err := f.api.SetReviewed(v.ID, []string{"a.txt"}, true); err != nil {
		t.Fatal(err)
	}
	if c, err := f.api.SetReviewed(v.ID, []string{"a.txt"}, false); err != nil || len(c.Reviewed) != 0 {
		t.Fatalf("unmark = %v, %v", c.Reviewed, err)
	}
	if f.savedTask(v.ID).Reviewed != nil {
		t.Error("an unmarked task keeps an empty map")
	}
}

// Only files of the change list are marked; paths are checked as Compare's.
func TestReviewedMarksRefused(t *testing.T) {
	f, v := revertFixture(t)
	writeT(t, filepath.Join(v.Worktree, "a.txt"), "changed\n")
	for _, p := range []string{"c.txt", "../a.txt", "/etc/passwd", "", ".git/HEAD", "nope.txt"} {
		if _, err := f.api.SetReviewed(v.ID, []string{p}, true); err == nil {
			t.Errorf("marking %q was not refused", p)
		}
	}
	if _, err := f.api.SetReviewed(v.ID, nil, true); err == nil {
		t.Error("marking nothing was not refused")
	}
	if marks := f.savedTask(v.ID).Reviewed; len(marks) != 0 {
		t.Errorf("marks = %v", marks)
	}
}

// Removing the task removes its marks with it.
func TestReviewedMarksGoWithTheTask(t *testing.T) {
	f, v := revertFixture(t)
	writeT(t, filepath.Join(v.Worktree, "a.txt"), "changed\n")
	if _, err := f.api.SetReviewed(v.ID, []string{"a.txt"}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.api.Remove(v.ID, RemoveOptions{DiscardChanges: true}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.app.statePath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "reviewed") {
		t.Errorf("state.json keeps marks of a removed task: %s", data)
	}
}
