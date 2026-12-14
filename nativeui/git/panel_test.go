package git

import (
	"slices"
	"testing"

	igit "flint/internal/git"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

func TestPanelRowsAndClicks(t *testing.T) {
	f := newFake()
	st := f.status["/r"]
	st.Operation = "rebase"
	st.Files = append(st.Files, igit.FileChange{Path: "c.go", Kind: igit.Conflicted, Conflicts: 1})
	f.setStatus("/r", st)
	f.stashes = []igit.Stash{{Hash: "s1", Message: "On main: wip"}}
	a, s, h := start(t, f)
	h.Eventually(t, func() bool { return len(a.stashes) == 1 })
	var opened []string
	shell.Subscribe(s.Bus, func(e files.OpenFileRequest) { opened = append(opened, e.Path) })
	h.Do(func() {
		rows := a.panel.buildRows()
		var keys []string
		for _, r := range rows {
			keys = append(keys, r.key)
		}
		want := []string{"/r:conflicts", "/r:conflicts:c.go", "/r:changes", "/r:changes:a.go", "/r:changes:b.go",
			"/r:untracked", "/r:untracked:src/new.go", "stashes", "stash:s1"}
		if !slices.Equal(keys, want) {
			t.Errorf("rows %q", keys)
		}
		frame(a.panel)
		for _, r := range rows {
			switch r.key {
			case "/r:changes:b.go":
				a.panel.rowClicked(r, 1)
			case "/r:conflicts:c.go":
				a.panel.rowClicked(r, 1)
			case "/r:changes:a.go":
				a.panel.rowClicked(r, 2)
			case "/r:changes":
				a.panel.rowClicked(r, 1)
			}
		}
		if _, ok := s.Tab("diff:/r/b.go"); !ok {
			t.Error("no diff of b.go")
		}
		if _, ok := s.Tab("merge:/r/c.go"); !ok {
			t.Error("no merge editor of c.go")
		}
		if !a.panel.collapsed["/r:changes"] {
			t.Error("group not collapsed")
		}
		if n := len(a.panel.buildRows()); n != 7 {
			t.Errorf("%d rows after collapsing", n)
		}
		// The forms draw.
		a.panel.openStash()
		frame(a.panel)
		a.panel.openWorktree("/r", []igit.Branch{{Name: "main", Current: true}}, "main")
		frame(a.panel)
		a.panel.focusMsg = true
		frame(a.panel)
	})
	h.Eventually(t, func() bool { return slices.Contains(opened, "/r/a.go") })
}

func TestPanelWithSeveralRepositoriesAndNone(t *testing.T) {
	f := newFake()
	f.setStatus("/w2", igit.Status{Branch: "dev", Head: "h2"})
	a, s, h := start(t, f)
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/r", "/w2"}}) })
	h.Eventually(t, func() bool { return len(a.repos) == 2 })
	h.Do(func() {
		rows := a.panel.buildRows()
		if rows[0].kind != rowRepo || rows[len(rows)-1].kind != rowRepoClean {
			t.Errorf("rows %+v", rows)
		}
		frame(a.panel)
		// A click on another repository makes it the shown one.
		a.panel.rowClicked(rows[len(rows)-2], 1)
	})
	h.Eventually(t, func() bool { return a.Root() == "/w2" && a.Status() != nil })
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/plain"}}) })
	h.Eventually(t, func() bool { return !a.isRepo && a.folder == "/plain" })
	h.Do(func() { frame(a.panel) })
}
