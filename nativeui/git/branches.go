package git

import (
	"strings"

	igit "flint/internal/git"
	"flint/nativeui/diff"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/terminals"
)

// The branches popup (components/git/BranchesPopup.tsx) as a picker: its
// actions, the worktrees (when there are several), the local and the
// remote branches, filtered by name as the popup filters them.

type branchList struct {
	branches  []igit.Branch
	worktrees []igit.Worktree
}

// hasBranchWidget: the branch button (and so the popup) only exists for a
// repository with a known status (appCommands.ts hasBranchWidget).
func (a *Area) hasBranchWidget() bool { return a.isRepo && a.status != nil }

// ShowBranches opens the branches picker (git.branches, the branch button).
func (a *Area) ShowBranches() {
	root := a.root
	if root == "" {
		return
	}
	a.loadBranches(root, func(l branchList) {
		a.branches = l
		a.s.OpenPicker(a.branchesPicker(root))
	})
}

func (a *Area) loadBranches(root string, done func(branchList)) {
	shell.Go(a.s, func() (branchList, error) {
		b, err := a.b.Branches(root)
		if err != nil {
			return branchList{}, err
		}
		w, err := a.b.Worktrees(root)
		return branchList{b, w}, err
	}, func(l branchList, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		if a.root == root {
			done(l)
		}
	})
}

func (a *Area) branchesPicker(root string) shell.Picker {
	return shell.Picker{
		Placeholder: "Search branches and worktrees",
		Empty:       "No matching branches",
		Query: func(q string, reply func([]shell.PickItem)) {
			reply(a.branchItems(root, a.branches, q))
		},
	}
}

// branchItems are the picker's rows for the filter q.
func (a *Area) branchItems(root string, l branchList, q string) []shell.PickItem {
	q = strings.ToLower(q)
	matches := func(s string) bool { return strings.Contains(strings.ToLower(s), q) }
	ahead := ""
	if a.status != nil && a.status.Ahead > 0 {
		ahead = itoa(a.status.Ahead) + " commit(s)"
	}
	items := []shell.PickItem{
		{Label: "New Branch…", Run: a.NewBranch},
		{Label: "New Worktree…", Detail: "separate folder + terminal for an agent", Run: a.NewWorktree},
		{Label: "Fetch", Run: func() { a.Remote("fetch") }},
		{Label: "Update Repository (pull)", Run: a.UpdateProject},
		{Label: "Push", Detail: ahead, Run: func() { a.Remote("push") }},
	}
	sep := true
	if len(l.worktrees) > 1 {
		for _, w := range l.worktrees {
			if !matches(w.Path) && !matches(w.Branch) {
				continue
			}
			label := w.Branch
			if label == "" {
				label = "detached " + short(w.Head)
			}
			if w.Current {
				label = "● " + label
			}
			path := w.Path
			actions := []shell.PickAction{
				{Icon: "external", Tooltip: "Open in new window", Run: func() { a.run(func() error { return a.b.OpenWindow(path) }, "") }},
				{Icon: "terminal", Tooltip: "Open terminal here", Run: func() { a.s.Bus.Publish(terminals.NewRequest{Cwd: path}) }},
			}
			if !w.Main && !w.Current {
				w := w
				actions = append(actions, shell.PickAction{Icon: "close", Tooltip: "Remove worktree", KeepOpen: true,
					Run: func() { a.removeWorktree(root, w) }})
			} else {
				actions = append(actions, shell.PickAction{}) // × of the rows below
			}
			items = append(items, shell.PickItem{Label: label, Detail: "worktree · " + path, Separated: sep, Selected: w.Current, Actions: actions,
				Run: func() { a.s.Bus.Publish(files.OpenFolderRequest{Path: path}) }})
			sep = false
		}
	}
	sep = true
	for _, b := range l.branches {
		if b.Remote || !matches(b.Name) {
			continue
		}
		label, hint := b.Name, b.Track
		if hint == "" {
			hint = b.Upstream
		}
		if b.Worktree != "" && b.Worktree != root {
			hint = "in worktree " + baseName(b.Worktree)
		}
		if b.Current {
			label = "● " + label
		}
		it := shell.PickItem{Label: label, Detail: hint, Separated: sep, Selected: b.Current && len(l.worktrees) < 2}
		if !b.Current {
			b := b
			it.Run = func() { a.checkout(root, b) }
			if b.Worktree == "" {
				it.Actions = []shell.PickAction{{Icon: "close", Tooltip: "Delete branch", KeepOpen: true,
					Run: func() { a.deleteBranch(root, b) }}}
			}
		}
		items = append(items, it)
		sep = false
	}
	sep = true
	for _, b := range l.branches {
		if !b.Remote || !matches(b.Name) {
			continue
		}
		b := b
		items = append(items, shell.PickItem{Label: b.Name, Detail: "remote", Separated: sep, Run: func() { a.checkout(root, b) }})
		sep = false
	}
	return items
}

// deleteBranch asks, deletes a local branch (again with force when it
// isn't fully merged and the user agrees) and lists the branches again
// (BranchesPopup.tsx deleteBranch).
func (a *Area) deleteBranch(root string, b igit.Branch) {
	a.s.Confirm("Delete branch "+b.Name+"?", "Delete", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.DeleteBranch(root, b.Name, false) }, func(_ struct{}, err error) {
			if err == nil {
				a.reloadBranches(root)
				return
			}
			if !strings.Contains(err.Error(), "not fully merged") {
				a.s.Toast(err.Error(), shell.ToastError)
				return
			}
			a.s.Confirm(b.Name+" is not fully merged. Delete anyway?", "Force delete", func(ok bool) {
				if !ok {
					return
				}
				shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.DeleteBranch(root, b.Name, true) }, func(_ struct{}, err error) {
					if err != nil {
						a.s.Toast(err.Error(), shell.ToastError)
					}
					a.reloadBranches(root)
				})
			})
		})
	})
}

// removeWorktree asks, removes a linked worktree (forced when the user
// agrees after a failure) and lists again (BranchesPopup.tsx
// removeWorktree).
func (a *Area) removeWorktree(root string, w igit.Worktree) {
	a.s.Confirm("Remove worktree "+w.Path+"? Its folder is deleted (the branch stays).", "Remove", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.RemoveWorktree(root, w.Path, false) }, func(_ struct{}, err error) {
			if err == nil {
				a.reloadBranches(root)
				return
			}
			a.s.Confirm(err.Error()+"\n\nForce removal and discard its changes?", "Force remove", func(ok bool) {
				if !ok {
					return
				}
				shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.RemoveWorktree(root, w.Path, true) }, func(_ struct{}, err error) {
					if err != nil {
						a.s.Toast(err.Error(), shell.ToastError)
					}
					a.reloadBranches(root)
				})
			})
		})
	})
}

// reloadBranches lists the branches again into the open picker.
func (a *Area) reloadBranches(root string) {
	a.loadBranches(root, func(l branchList) {
		a.branches = l
		a.s.RefreshPicker()
	})
}

// checkout switches to a branch; one checked out in another worktree is
// opened there instead (a branch can be checked out in one worktree only).
func (a *Area) checkout(root string, b igit.Branch) {
	if b.Worktree != "" && b.Worktree != root {
		a.s.Bus.Publish(files.OpenFolderRequest{Path: b.Worktree})
		a.s.Toast("Switched to worktree "+b.Worktree, shell.ToastInfo)
		return
	}
	a.run(func() error { return a.b.Checkout(root, b.Name, b.Remote) }, "Checked out "+b.Name)
}

// run runs a branch command, says so, and refreshes the status
// (BranchesPopup.tsx run).
func (a *Area) run(op func() error, done string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, op() }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		} else if done != "" {
			a.s.Toast(done, shell.ToastInfo)
		}
		a.refresh(nil)
	})
}

// NewBranch asks for a branch name and creates it from HEAD, switching to it
// (the popup's "new-branch" form: the picker's query is the name).
func (a *Area) NewBranch() {
	root := a.root
	if root == "" {
		return
	}
	from := "HEAD"
	if a.status != nil && a.status.Branch != "" {
		from = a.status.Branch
	}
	a.s.Prompt(shell.PromptOptions{Title: "New branch from " + from, Placeholder: "feature/name", OKLabel: "Create & checkout",
		Validate: func(v string) string {
			if strings.TrimSpace(v) == "" {
				return "A name is required"
			}
			return ""
		},
		Done: func(v string, ok bool) {
			if name := strings.TrimSpace(v); ok && name != "" {
				a.run(func() error { return a.b.CreateBranch(root, name, "", true) }, "Created "+name)
			}
		}})
}

// NewWorktree opens the "New worktree" form in the Commit panel.
func (a *Area) NewWorktree() {
	root := a.root
	if root == "" {
		return
	}
	a.loadBranches(root, func(l branchList) {
		a.s.ShowPanel(PanelID)
		a.panel.openWorktree(root, l.branches, a.currentBranch())
	})
}

func (a *Area) currentBranch() string {
	if a.status != nil {
		return a.status.Branch
	}
	return ""
}

// worktreeAfter is what the new-worktree form does once the worktree exists.
const (
	afterWindow = "window"
	afterSwitch = "switch"
)

// AddWorktree creates a worktree and then opens it in a new window or in
// this one (NewWorktreeForm.tsx submit); done gets the error to show in the
// form.
func (a *Area) AddWorktree(root, path, branch string, isNew bool, base, after string, done func(error)) {
	if !isNew {
		base = ""
	}
	shell.Go(a.s, func() (struct{}, error) {
		if err := a.b.AddWorktree(root, path, branch, isNew, base); err != nil {
			return struct{}{}, err
		}
		if after == afterWindow {
			return struct{}{}, a.b.OpenWindow(path)
		}
		return struct{}{}, nil
	}, func(_ struct{}, err error) {
		if err == nil {
			a.s.Toast("Worktree "+branch+" created", shell.ToastInfo)
			if after == afterSwitch {
				a.s.Bus.Publish(files.OpenFolderRequest{Path: path})
			}
			a.refresh(nil)
		}
		done(err)
	})
}

// ---- commands ----

func (a *Area) registerCommands() {
	isRepo := func() bool { return a.isRepo }
	inMerge := func() bool { return a.activeMerge() != nil }
	fileOpen := func() bool { return a.isRepo && a.activeFilePath() != "" }
	resolve := func(how diff.Resolution) func() {
		return func() {
			if m := a.activeMerge(); m != nil {
				m.v.ResolveAtCursor(how)
			}
		}
	}
	a.s.Commands.RegisterAll(
		shell.Command{ID: "git.commit", Title: "Commit…", Category: "Git", Run: a.FocusCommit},
		shell.Command{ID: "git.push", Title: "Push", Category: "Git", Run: func() { a.Remote("push") }},
		shell.Command{ID: "git.pull", Title: "Update Repository (Pull)", Category: "Git", When: isRepo, Run: a.UpdateProject},
		shell.Command{ID: "git.fetch", Title: "Fetch", Category: "Git", When: isRepo, Run: func() { a.Remote("fetch") }},
		shell.Command{ID: "git.refresh", Title: "Refresh Status", Category: "Git", Keywords: "reload changes", When: isRepo, Run: a.Refresh},
		shell.Command{ID: "git.branches", Title: "Branches & Worktrees…", Category: "Git", Keywords: "checkout switch", When: a.hasBranchWidget, Run: a.ShowBranches},
		shell.Command{ID: "git.newBranch", Title: "New Branch…", Category: "Git", When: a.hasBranchWidget, Run: a.NewBranch},
		shell.Command{ID: "git.newWorktree", Title: "New Worktree…", Category: "Git", Keywords: "agent folder", When: a.hasBranchWidget, Run: a.NewWorktree},
		shell.Command{ID: "git.blame", Title: "Annotate with Git Blame", Category: "Git", Keywords: "blame annotate author",
			When: func() bool { return fileOpen() && !a.blame[a.activeFilePath()] }, Run: func() { a.ToggleBlame(a.activeFilePath()) }},
		shell.Command{ID: "git.closeBlame", Title: "Close Annotations", Category: "Git", Keywords: "blame",
			When: func() bool { p := a.activeFilePath(); return p != "" && a.blame[p] }, Run: func() { a.ToggleBlame(a.activeFilePath()) }},
		shell.Command{ID: "git.fileHistory", Title: "Show File History", Category: "Git", Keywords: "log commits", When: fileOpen,
			Run: func() { a.ShowHistory(a.activeFilePath()) }},
		shell.Command{ID: "git.stash", Title: "Stash Changes…", Category: "Git", Keywords: "shelve", When: isRepo, Run: a.OpenStashForm},
		shell.Command{ID: "git.resolveConflicts", Title: "Resolve Conflicts in Merge Editor", Category: "Git", Keywords: "merge conflict rebase",
			When: func() bool { return a.activeConflicted() != "" }, Run: func() {
				if p := a.activeConflicted(); p != "" {
					a.OpenMerge(a.root, p)
				}
			}},
		shell.Command{ID: "merge.nextConflict", Title: "Next Conflict", Category: "Merge", When: inMerge, Run: func() { a.activeMerge().v.GoConflict(1) }},
		shell.Command{ID: "merge.previousConflict", Title: "Previous Conflict", Category: "Merge", When: inMerge, Run: func() { a.activeMerge().v.GoConflict(-1) }},
		shell.Command{ID: "merge.acceptCurrent", Title: "Accept Current Change", Category: "Merge", Keywords: "ours", When: inMerge, Run: resolve(diff.AcceptCurrent)},
		shell.Command{ID: "merge.acceptIncoming", Title: "Accept Incoming Change", Category: "Merge", Keywords: "theirs", When: inMerge, Run: resolve(diff.AcceptIncoming)},
		shell.Command{ID: "merge.acceptBoth", Title: "Accept Both Changes (Current First)", Category: "Merge", When: inMerge, Run: resolve(diff.AcceptBoth)},
		shell.Command{ID: "merge.acceptBothIncomingFirst", Title: "Accept Both Changes (Incoming First)", Category: "Merge", When: inMerge, Run: resolve(diff.AcceptBothIncomingFirst)},
		shell.Command{ID: "merge.save", Title: "Save Merge Result", Category: "Merge", When: inMerge, Run: func() { a.activeMerge().v.Save() }},
		shell.Command{ID: "merge.markResolved", Title: "Mark as Resolved", Category: "Merge", Keywords: "stage add", When: inMerge, Run: func() { a.activeMerge().v.MarkResolved() }},
	)
}

// FocusCommit shows the Commit panel with the focus in the message box
// (git.commit, ⌘K).
func (a *Area) FocusCommit() { a.s.FocusPanel(PanelID) }

// activeConflicted is the conflicted file the active file tab shows, as
// the Commit panel lists it (store/mergeEditor.ts activeConflictedFile).
func (a *Area) activeConflicted() string {
	p := a.activeFilePath()
	if p == "" || a.root == "" || a.status == nil || !strings.HasPrefix(p, a.root+"/") {
		return ""
	}
	rel := p[len(a.root)+1:]
	for _, f := range a.status.Files {
		if f.Kind == igit.Conflicted && f.Path == rel {
			return p
		}
	}
	return ""
}
