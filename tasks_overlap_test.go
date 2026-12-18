package main

import (
	"os"
	"strings"
	"testing"

	"flint/internal/agenttask"
)

func overlapText(t *testing.T, got []agenttask.TaskOverlaps) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, o := range got {
		var parts []string
		for _, w := range o.With {
			parts = append(parts, w.Task+":"+strings.Join(w.Files, ","))
		}
		m[o.Task] = strings.Join(parts, " ")
	}
	return m
}

func TestOverlaps(t *testing.T) {
	f, a, b := compareFixture(t) // a and b: one group, both changed a.txt
	c := f.group("solo c", "fake")[0]
	d := f.group("solo d", "other")[0]
	commitT(t, c.Worktree, "keep.txt", "c\n", "c: keep")
	writeT(t, c.Worktree+"/a.txt", "C\n")
	writeT(t, d.Worktree+"/keep.txt", "d\n")

	got, err := f.api.Overlaps(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	m := overlapText(t, got)
	// The pair inside the group is not reported; c shares a.txt with both
	// of them and keep.txt with d.
	if m[a.ID] != c.ID+":a.txt" || m[b.ID] != c.ID+":a.txt" {
		t.Errorf("group members = %q, %q", m[a.ID], m[b.ID])
	}
	if !strings.Contains(m[c.ID], d.ID+":keep.txt") || !strings.Contains(m[c.ID], a.ID+":a.txt") || m[d.ID] != c.ID+":keep.txt" {
		t.Errorf("solo tasks = %q, %q", m[c.ID], m[d.ID])
	}

	// A task whose worktree is gone, and a merged one, drop out.
	if err := os.RemoveAll(d.Worktree); err != nil {
		t.Fatal(err)
	}
	if res, err := f.api.Merge(a.ID); err != nil || !res.Merged {
		t.Fatalf("merge = %+v, %v", res, err)
	}
	got, err = f.api.Overlaps(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	m = overlapText(t, got)
	if m[b.ID] != c.ID+":a.txt" || m[c.ID] != b.ID+":a.txt" || len(m) != 2 {
		t.Errorf("after merge = %v", m)
	}

	// Not a repository: an empty list, not null.
	none, err := f.api.Overlaps(t.TempDir())
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("outside a repository = %#v, %v", none, err)
	}
}
