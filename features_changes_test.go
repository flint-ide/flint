package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The host's read for a workflow's gate counts what Show changes counts and
// names the other live tasks that changed the same files, with their titles.
func TestFeatureHostTaskChangedFiles(t *testing.T) {
	f, a, b := compareFixture(t) // a and b: one group, both changed a.txt
	c := f.group("solo c", "fake")[0]
	commitT(t, c.Worktree, "a.txt", "C\nD\n", "c: a.txt")
	writeT(t, filepath.Join(c.Worktree, "new.txt"), "n\n")
	h := featureHost{f.app}

	got, err := h.TaskChangedFiles(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Files != 2 || got.Added == 0 || got.Truncated || got.Scoped || len(got.Outside) != 0 || got.OverlapNote != "" {
		t.Errorf("changes = %+v", got)
	}
	titles := map[string]string{}
	for _, o := range got.Overlaps {
		titles[o.Task] = o.Title
		if len(o.Files) != 1 || o.Files[0] != "a.txt" {
			t.Errorf("shared with %s: %v", o.Task, o.Files)
		}
	}
	if len(titles) != 2 || titles[a.ID] != a.Title || titles[b.ID] != b.Title {
		t.Errorf("overlaps = %+v", got.Overlaps)
	}

	// The files the user marked reviewed are counted, as the panel shows them.
	if _, err := f.api.SetReviewed(c.ID, []string{"new.txt"}, true); err != nil {
		t.Fatal(err)
	}
	if got, err := h.TaskChangedFiles(context.Background(), c.ID); err != nil || got.Reviewed != 1 || got.Files != 2 {
		t.Errorf("reviewed = %+v, %v", got, err)
	}

	// A task whose worktree is gone is an error, not "nothing changed".
	if err := os.RemoveAll(c.Worktree); err != nil {
		t.Fatal(err)
	}
	if _, err := h.TaskChangedFiles(context.Background(), c.ID); err == nil {
		t.Error("a gone worktree read as changes")
	}
	if _, err := h.TaskChangedFiles(context.Background(), "../nope"); err == nil {
		t.Error("an invalid id was read")
	}
}
