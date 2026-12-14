package git

import (
	"strings"
	"testing"

	"flint/nativeui/files"
	"flint/nativeui/shell"
)

func TestTreeMenuEntries(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	labels := func(items []shell.MenuItem) string {
		var out []string
		for _, it := range items {
			out = append(out, it.Label)
		}
		return strings.Join(out, "|")
	}
	h.Do(func() {
		if got := labels(a.treeMenu([]files.TreeTarget{{Path: "/r/a.go"}})); got != "Show History|Show Diff|Rollback…" {
			t.Errorf("changed file %q", got)
		}
		if got := labels(a.treeMenu([]files.TreeTarget{{Path: "/r/c.go"}})); got != "Show History" {
			t.Errorf("clean file %q", got)
		}
		if got := labels(a.treeMenu([]files.TreeTarget{{Path: "/r", IsDir: true}})); got != "Rollback 3 Changed Files…" {
			t.Errorf("folder %q", got)
		}
		if got := labels(a.treeMenu([]files.TreeTarget{{Path: "/r/src", IsDir: true}})); got != "Rollback…" {
			t.Errorf("sub folder %q", got)
		}
		// A renamed file's diff is against its old path.
		for _, it := range a.treeMenu([]files.TreeTarget{{Path: "/r/b.go"}}) {
			if it.Label == "Show Diff" {
				it.Run()
			}
		}
	})
	h.Eventually(t, func() bool { _, ok := s.Tab(diffTabID("/r/b.go")); return ok })
	h.Do(func() {
		for _, it := range a.treeMenu([]files.TreeTarget{{Path: "/r/src", IsDir: true}}) {
			it.Run()
		}
	})
	answer(t, s, "Delete src/new.go?", 0)
	h.Eventually(t, func() bool { return f.called("Rollback /r [src/new.go]") })
	h.Do(func() {
		for _, it := range a.treeMenu([]files.TreeTarget{{Path: "/r/c.go"}}) {
			it.Run()
		}
	})
	h.Eventually(t, func() bool { return f.called("FileHistory /r/c.go") })
}
