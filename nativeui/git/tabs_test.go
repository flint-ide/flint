package git

import (
	"slices"
	"strings"
	"testing"

	igit "flint/internal/git"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/terminals"
)

func TestDiffHistoryAndMergeTabs(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	h.Do(func() {
		a.OpenDiff("/r", "/r/b.go", "/r/old.go")
		tab, ok := s.Tab("diff:/r/b.go")
		if !ok || tab.Title != "Δ b.go" || tab.Kind != DiffKind || s.ActiveTab() != tab.ID {
			t.Fatalf("diff tab %+v", tab)
		}
		a.OpenDiff("/r", "/r/b.go", "") // again: the same tab
		if n := len(s.TabsOfKind(DiffKind)); n != 1 {
			t.Errorf("%d diff tabs", n)
		}
		a.openCommitDiff("/r", "abcdef1234", "a.go", "a.go", "")
		if tab, ok := s.Tab("diff:abcdef1234^..abcdef1234:/r/a.go"); !ok || tab.Title != "Δ a.go @ abcdef1" {
			t.Errorf("commit diff tab %+v", tab)
		}
		a.ShowHistory("/r/a.go")
		if tab, ok := s.Tab("history:/r/a.go"); !ok || tab.Title != "History: a.go" {
			t.Errorf("history tab %+v", tab)
		}
		a.OpenMerge("/r", "/r/c.go")
		if tab, ok := s.Tab("merge:/r/c.go"); !ok || tab.Title != "Merge c.go" || a.activeMerge() == nil {
			t.Errorf("merge tab %+v", tab)
		}
		if cmd, _ := s.Commands.Get("merge.nextConflict"); !cmd.When() {
			t.Error("merge commands not available in a merge tab")
		}
	})
	h.Eventually(t, func() bool { return f.called("FileHistory /r/a.go") && f.called("FileAt HEAD /r/old.go") })
	// The working-tree diff reloads when its file changes.
	before := len(f.Calls())
	s.Bus.Publish(files.Changed{Paths: []string{"/r/b.go"}})
	h.Eventually(t, func() bool { return slices.Contains(f.Calls()[before:], "FileAt HEAD /r/old.go") })
	h.Do(func() {
		s.ActivateTab("diff:/r/b.go")
		if cmd, _ := s.Commands.Get("merge.save"); cmd.When() {
			t.Error("merge commands outside a merge tab")
		}
	})
}

func TestResolveConflictsCommand(t *testing.T) {
	f := newFake()
	st := f.status["/r"]
	st.Operation = "merge"
	st.Files = append(st.Files, igit.FileChange{Path: "c.go", Kind: igit.Conflicted, Conflicts: 2})
	f.setStatus("/r", st)
	a, s, h := start(t, f)
	openEditor(t, a, s, h, "/r/c.go", "x\n")
	h.Do(func() {
		cmd, _ := s.Commands.Get("git.resolveConflicts")
		if !cmd.When() {
			t.Fatal("not offered for a conflicted file")
		}
		cmd.Run()
		if _, ok := s.Tab("merge:/r/c.go"); !ok {
			t.Errorf("tabs %q", s.Tabs())
		}
	})
	h.Eventually(t, func() bool { m := a.activeMerge(); frame(m); return m.v.Editable() })
	h.Do(func() {
		m := a.activeMerge()
		if len(m.v.Conflicts()) != 1 {
			t.Errorf("conflicts %+v", m.v.Conflicts())
		}
		s.Commands.Run("merge.acceptIncoming")
		if !m.v.Dirty() {
			t.Error("not dirty after resolving")
		}
		s.SaveActive()
	})
	// Saved, and the view has taken the result (it ignores Mark as Resolved
	// while a write is still being handed back).
	h.Eventually(t, func() bool {
		m := a.activeMerge()
		frame(m)
		return f.called("SaveMergeResult /r/c.go") && !m.v.Dirty()
	})
	h.Do(func() { s.Commands.Run("merge.markResolved") })
	h.Eventually(t, func() bool {
		if m := a.activeMerge(); m != nil {
			frame(m)
		}
		return f.called("MarkResolved /r/c.go")
	})
	h.Eventually(t, func() bool {
		if m := a.activeMerge(); m != nil {
			frame(m)
		}
		_, open := s.Tab("merge:/r/c.go")
		return !open
	})
	h.Eventually(t, toasted(s, "c.go marked as resolved"))
}

func TestStashes(t *testing.T) {
	f := newFake()
	f.stashes = []igit.Stash{{Hash: "s1hash1234", Index: 0, Message: "On main: wip"}}
	a, s, h := start(t, f)
	h.Eventually(t, func() bool { return len(a.Stashes()) == 1 })
	h.Do(func() { s.Commands.Run("git.stash") })
	h.Do(func() {
		if id, visible := s.ActivePanel(); id != PanelID || !visible || a.panel.stash == nil {
			t.Errorf("panel %q %v form %v", id, visible, a.panel.stash != nil)
		}
		a.StashChanges("  wip  ", true)
	})
	h.Eventually(t, toasted(s, "Changes stashed"))
	h.Eventually(t, func() bool { return a.panel.stash == nil })
	if !f.called(`StashPush "wip" true`) {
		t.Fatalf("calls %q", f.Calls())
	}
	h.Eventually(t, func() bool { return !a.stashBusy })
	h.Do(func() { a.ApplyStash("s1hash1234") })
	h.Eventually(t, toasted(s, "Stash applied"))
	h.Eventually(t, func() bool { return !a.stashBusy })
	h.Do(func() { a.PopStash("s1hash1234") })
	h.Eventually(t, toasted(s, "Stash popped"))
	h.Eventually(t, func() bool { return !a.stashBusy })
	h.Do(func() { a.DropStash("s1hash1234") })
	answer(t, s, "Drop stash “On main: wip”?", 0)
	h.Eventually(t, func() bool { return f.called("StashDrop s1hash1234") })

	h.Do(func() { a.ToggleStashFiles("s1hash1234") })
	h.Eventually(t, func() bool { return len(a.stashFiles["s1hash1234"]) == 2 })
	h.Do(func() {
		a.OpenStashFileDiff("s1hash1234", igit.FileChange{Path: "u.go", Kind: igit.Untracked})
		tab, ok := s.Tab("diff:s1hash1234^1..s1hash1234^3:/r/u.go")
		if !ok || tab.Title != "Δ u.go @ stash s1hash1" {
			t.Errorf("stash diff %+v %q", tab, s.Tabs())
		}
		a.ToggleStashFiles("s1hash1234")
		if _, shown := a.stashFiles["s1hash1234"]; shown {
			t.Error("files still shown")
		}
	})
}

func TestBranchesPickerCheckoutAndNewBranch(t *testing.T) {
	f := newFake()
	f.branches = []igit.Branch{
		{Name: "main", Current: true, Upstream: "origin/main"},
		{Name: "feature", Track: "[ahead 1]"},
		{Name: "agent", Worktree: "/r.worktrees/agent"},
		{Name: "origin/main", Remote: true},
	}
	f.worktrees = []igit.Worktree{{Path: "/r", Branch: "main", Main: true, Current: true}, {Path: "/r.worktrees/agent", Branch: "agent"}}
	a, s, h := start(t, f)
	var opened []string
	shell.Subscribe(s.Bus, func(e files.OpenFolderRequest) { opened = append(opened, e.Path) })
	h.Do(func() {
		if a.s.Commands.List() == nil {
			t.Fatal("no commands")
		}
	})
	h.Do(func() { s.Commands.Run("git.branches") })
	h.Eventually(t, s.PickerOpen)
	h.Do(func() {
		items := a.branchItems("/r", branchList{f.branches, f.worktrees}, "")
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label+"|"+it.Detail)
		}
		want := []string{"New Branch…|", "New Worktree…|separate folder + terminal for an agent", "Fetch|",
			"Update Repository (pull)|", "Push|", "● main|worktree · /r", "agent|worktree · /r.worktrees/agent",
			"● main|origin/main", "feature|[ahead 1]", "agent|in worktree agent", "origin/main|remote"}
		if strings.Join(labels, "\n") != strings.Join(want, "\n") {
			t.Errorf("items\n%s\nwant\n%s", strings.Join(labels, "\n"), strings.Join(want, "\n"))
		}
		if got := a.branchItems("/r", branchList{f.branches, f.worktrees}, "FEAT"); len(got) != 6 || got[5].Label != "feature" {
			t.Errorf("filtered %+v", got)
		}
		s.ClosePicker()
		items[8].Run()  // feature
		items[9].Run()  // agent: lives in another worktree
		items[10].Run() // origin/main
	})
	h.Eventually(t, func() bool { return f.called("Checkout feature false") && f.called("Checkout origin/main true") })
	h.Eventually(t, toasted(s, "Checked out feature"))
	h.Do(func() {
		if !slices.Contains(opened, "/r.worktrees/agent") {
			t.Errorf("opened %q", opened)
		}
		a.NewBranch()
		if !s.PromptOpen() {
			t.Fatal("no new-branch prompt")
		}
		if s.AnswerPrompt(true) {
			t.Error("an empty name was taken")
		}
		s.SetPromptValue(" topic ")
		s.AnswerPrompt(true)
	})
	h.Eventually(t, func() bool { return f.called("CreateBranch topic true") })
	h.Eventually(t, toasted(s, "Created topic"))
}

func TestBranchesPickerRowActions(t *testing.T) {
	f := newFake()
	f.branches = []igit.Branch{{Name: "main", Current: true}, {Name: "unmerged"}}
	f.worktrees = []igit.Worktree{{Path: "/r", Branch: "main", Main: true, Current: true}, {Path: "/r.wt/x", Branch: "x"}}
	_, s, h := start(t, f)
	var terms []string
	shell.Subscribe(s.Bus, func(e terminals.NewRequest) { terms = append(terms, e.Cwd) })
	h.Do(func() { s.Commands.Run("git.branches") })
	h.Eventually(t, func() bool { return s.PickerOpen() && len(s.PickerItems()) > 0 })
	row := func(label string) int {
		for i, it := range s.PickerItems() {
			if it.Label == label {
				return i
			}
		}
		t.Fatalf("no row %q", label)
		return -1
	}
	h.Do(func() {
		if got := s.PickerItems()[s.PickerSelected()].Label; got != "● main" {
			t.Errorf("preselected %q", got)
		}
		wt := s.PickerItems()[row("x")]
		if len(wt.Actions) != 3 {
			t.Fatalf("worktree actions %+v", wt.Actions)
		}
		s.PickAction(row("unmerged"), 0)
	})
	h.Eventually(t, func() bool { return s.Dialogs.Current() != nil })
	s.Dialogs.Answer(s.Dialogs.Current(), 0)
	h.Eventually(t, func() bool {
		d := s.Dialogs.Current()
		return d != nil && strings.Contains(d.Title, "not fully merged")
	})
	s.Dialogs.Answer(s.Dialogs.Current(), 0)
	h.Eventually(t, func() bool { return f.called("DeleteBranch unmerged true") })
	h.Eventually(t, s.PickerOpen)
	h.Do(func() { s.PickAction(row("x"), 1) })
	h.Eventually(t, func() bool { return len(terms) == 1 && terms[0] == "/r.wt/x" })
}

func TestNewWorktree(t *testing.T) {
	f := newFake()
	f.branches = []igit.Branch{{Name: "main", Current: true}}
	a, s, h := start(t, f)
	h.Do(func() { s.Commands.Run("git.newWorktree") })
	h.Eventually(t, func() bool { return a.panel.wt != nil })
	h.Do(func() {
		wt := a.panel.wt
		if wt.base.Value != "main" || wt.then.Value != afterWindow || wt.mode.Value != "new" {
			t.Errorf("form %+v", wt)
		}
		wt.branch.SetText("agent/x")
		wt.suggest(a)
	})
	h.Eventually(t, func() bool { return a.panel.wt.path.Text() == "/r.worktrees/agent/x" })
	done := make(chan error, 1)
	h.Do(func() {
		a.AddWorktree("/r", "/r.worktrees/agent/x", "agent/x", true, "main", afterWindow, func(err error) { done <- err })
	})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !f.called("AddWorktree /r.worktrees/agent/x agent/x true main") || !f.called("OpenWindow /r.worktrees/agent/x") {
		t.Fatalf("calls %q", f.Calls())
	}
	h.Eventually(t, toasted(s, "Worktree agent/x created"))
}

func TestTitleAndStatusBarItems(t *testing.T) {
	f := newFake()
	a, s, h := start(t, f)
	h.Do(func() {
		if got := branchWidget(*a.status, a.busy); got != "main" {
			t.Errorf("branch %q", got)
		}
		if a.activeFilePath() != "" {
			t.Error("a file is active")
		}
	})
	openEditor(t, a, s, h, "/r/a.go", "one\n")
	h.Do(func() {
		if a.activeFilePath() != "/r/a.go" {
			t.Errorf("active file %q", a.activeFilePath())
		}
		s.Commands.Run("git.fileHistory")
		if _, ok := s.Tab("history:/r/a.go"); !ok {
			t.Error("no history tab")
		}
	})
}
