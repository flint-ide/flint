// Package git is the git area of Flint's native window
// (docs/design/native-ui.md): the Commit side panel (changes, ticking what
// to commit, the commit box, stashes, several repositories), the title bar's
// branch button with the branches picker, "Update Repository", diff, history
// and merge tabs on nativeui/diff, blame and change marks in file editors,
// and the git commands. It ports the web UI's store/git.ts,
// store/gitHistory.ts, store/stash.ts, store/mergeEditor.ts,
// components/sidebar/{CommitPanel,StashSection}.tsx,
// components/git/{BranchesPopup,NewWorktreeForm,PullProjectPopup}.tsx,
// components/editor/{DiffView,HistoryView,MergeView,useBlame}.tsx, the
// tabs of store/editor.ts they open, lib/{blame,blameGutter,gitGutter,
// pullTargets}.ts, the git items of TitleBar.tsx and StatusBar.tsx and the
// git commands of commands/{appCommands,featureCommands}.ts. GitHub, pull
// requests, CI and the agents' parts (commit message, review, resolving
// with an agent) are not here.
package git

import (
	"slices"
	"strconv"
	"strings"
	"time"

	igit "flint/internal/git"
	"flint/internal/textdiff"
	"flint/internal/workspace"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// RepoInfo is what GitAPI.Info says of a folder (main.RepoInfo, mirrored).
type RepoInfo struct {
	IsRepo bool
	Root   string
}

// Backend is what the area calls: GitAPI's methods (api_git.go,
// api_merge.go), DiffAPI.Marks and WorkspaceAPI.ReadFile, with their
// signatures. FileHistory returns main.FileHistory's two fields. Every call
// is made off the UI goroutine.
type Backend interface {
	Info(dir string) (RepoInfo, error)
	Status(dir string) (igit.Status, error)
	FileAt(dir, rev, path string) (igit.Revision, error)
	HeadFile(path string) (igit.Revision, error)
	Commit(dir, message string, paths []string, amend bool) (string, error)
	LastCommitMessage(dir string) (string, error)
	Rollback(dir string, paths []string) error
	Branches(dir string) ([]igit.Branch, error)
	Checkout(dir, name string, remote bool) error
	CreateBranch(dir, name, startPoint string, checkout bool) error
	DeleteBranch(dir, name string, force bool) error
	RemoveWorktree(dir, path string, force bool) error
	Fetch(dir string) error
	Pull(dir string) error
	Push(dir string) error
	Worktrees(dir string) ([]igit.Worktree, error)
	DefaultWorktreePath(dir, branch string) (string, error)
	AddWorktree(dir, path, branch string, newBranch bool, base string) error
	OpenWindow(path string) error
	Blame(path, contents string) (igit.Blame, error)
	FileHistory(path string, limit int) (root string, commits []igit.FileCommit, err error)
	Stashes(dir string) ([]igit.Stash, error)
	StashPush(dir, message string, includeUntracked bool) error
	StashApply(dir, hash string) error
	StashPop(dir, hash string) error
	StashDrop(dir, hash string) error
	StashFiles(dir, hash string) ([]igit.FileChange, error)
	Conflict(path string) (igit.ConflictFile, error)
	SaveMergeResult(path, content, expected string, overwrite bool) error
	MarkResolved(path, content, expected string, allowMarkers, overwrite bool) error
	// ReadFile is WorkspaceAPI.ReadFile (a diff's working-tree side).
	ReadFile(path string) (workspace.FileContent, error)
	// Marks is DiffAPI.Marks: the change marks of current against base.
	Marks(base, current string) []textdiff.LineMark
}

// Changed is git:changed: HEAD, the index or refs of the repository at
// Root changed (a commit, a checkout, an agent's git in a terminal).
type Changed struct{ Root string }

// PanelID is the Commit panel's id (panels/index.ts).
const PanelID = "git"

// The tab kinds (store/editor.ts).
const (
	DiffKind    = "diff"
	HistoryKind = "history"
	MergeKind   = "merge"
)

// Area is the git area. All its fields are used on the UI goroutine.
type Area struct {
	s *shell.Shell
	b Backend

	roots  []string // the workspace's folders
	folder string   // the workspace folder whose repository is shown
	root   string   // its work tree ("" when it is not a repository)
	isRepo bool
	status *igit.Status

	sel        selection
	message    string
	messageSet bool // message was set by the area: the panel shows it
	amend      bool
	busy       string // "fetch", "pull", "push", "commit" or ""

	counts    map[string]int // changed files per folder (several folders)
	branches  branchList     // the branches picker's lists, as last loaded
	repos     []repoView     // every repository of the workspace (several folders)
	reposGen  int
	infoCache map[string]string

	refreshing bool
	again      bool
	waiters    []func()
	debounce   *time.Timer

	stashes    []igit.Stash
	stashFiles map[string][]igit.FileChange
	stashBusy  bool

	blame   map[string]bool // files whose editor shows the blame column
	editors map[string]*fileEditor

	panel *panel
}

// Install registers the area: the Commit panel, the tab kinds, the title
// and status bar items, the commands and the bus subscriptions.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, sel: newSelection(), counts: map[string]int{}, infoCache: map[string]string{},
		stashFiles: map[string][]igit.FileChange{}, blame: map[string]bool{}, editors: map[string]*fileEditor{}}
	a.panel = newPanel(a)
	must(s.AddPanel(shell.SidePanel{ID: PanelID, Title: "Commit", Icon: "branch", Order: 30, Content: a.panel,
		ShortcutCommand: "git.commit", Command: &shell.PanelCommand{Keywords: "git changes"}}))
	must(s.RegisterTabKind(shell.TabKind{ID: DiffKind, Icon: "diff"}))
	must(s.RegisterTabKind(shell.TabKind{ID: HistoryKind, Icon: "history"}))
	must(s.RegisterTabKind(shell.TabKind{ID: MergeKind, Icon: "diff", AskBeforeQuit: true}))

	s.AddTitleItem(shell.BarItem{ID: "git.branch", Side: shell.Left, Order: 20, Icon: "branch", Caret: true,
		Color: func() string { return "--fg-muted" },
		Text: func() string {
			if !a.isRepo || a.status == nil {
				return ""
			}
			return branchName(*a.status)
		},
		Extra: func() string {
			if !a.isRepo || a.status == nil {
				return ""
			}
			return branchExtra(*a.status, a.busy)
		},
		Tooltip: func() string { return "Branches & worktrees" },
		OnClick: a.ShowBranches})
	activeFile := func() string { return a.activeFilePath() }
	s.AddStatusItem(shell.BarItem{ID: "git.blame", Side: shell.Right, Order: 20,
		Text: func() string {
			if !a.isRepo || activeFile() == "" {
				return ""
			}
			return "Blame"
		},
		Color: func() string {
			if a.blame[activeFile()] {
				return "--accent"
			}
			return ""
		},
		Tooltip: func() string {
			if a.blame[activeFile()] {
				return "Close annotations"
			}
			return "Annotate with Git Blame"
		},
		OnClick: func() { a.ToggleBlame(activeFile()) }})
	s.AddStatusItem(shell.BarItem{ID: "git.history", Side: shell.Right, Order: 21,
		Text: func() string {
			if !a.isRepo || activeFile() == "" {
				return ""
			}
			return "History"
		},
		Tooltip: func() string { return "Show History of this file" },
		OnClick: func() { a.ShowHistory(activeFile()) }})

	a.registerCommands()

	shell.Subscribe(s.Bus, func(e shell.WorkspaceChanged) {
		if !slices.Equal(e.Workspace.Roots, a.roots) {
			a.infoCache = map[string]string{}
		}
		a.roots = slices.Clone(e.Workspace.Roots)
		a.followActive()
		a.refreshRepos()
	})
	shell.Subscribe(s.Bus, func(Changed) {
		// HEAD itself is compared by the status refresh: index-only writes
		// (an agent's git add) must not re-baseline every editor.
		a.treesMoved(func(tree string) bool { return tree != a.root })
		a.loadStashes()
		a.scheduleRefresh(100 * time.Millisecond)
	})
	shell.Subscribe(s.Bus, func(e files.Changed) { a.filesChanged(e.Paths) })
	shell.Subscribe(s.Bus, func(shell.ActiveTabChanged) { a.followActive() })
	// The window regained the focus (store/git.ts: window focus).
	shell.Subscribe(s.Bus, func(e shell.WindowFocus) {
		if e.Focused {
			a.scheduleRefresh(0)
		}
	})
	shell.Subscribe(s.Bus, a.editorOpened)
	shell.Subscribe(s.Bus, a.editorEdited)
	shell.Subscribe(s.Bus, a.editorClosed)
	s.Bus.Publish(files.TreeMenu{Order: 30, Items: a.treeMenu})
	a.publishSession()
	return a
}

func must[T any](_ T, err error) {
	if err != nil {
		panic("git: " + err.Error())
	}
}

// ---- which repository is shown ----

// activeContextPath is the path the active tab is about (store/activeRoot.ts
// activeContextPath): its Path.
func (a *Area) activeContextPath() string {
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok {
		return t.Path
	}
	return ""
}

// followedRoot is the folder the panel follows (store/activeRoot.ts
// followedRoot): the active tab's folder; a tab without one keeps current
// while it is still in the workspace.
func followedRoot(roots []string, context, current string) string {
	if context == "" && current != "" && slices.Contains(roots, current) {
		return current
	}
	if context != "" {
		if r := shell.RootOf(roots, context); r != "" {
			return r
		}
	}
	if len(roots) > 0 {
		return roots[0]
	}
	return ""
}

// followActive shows the repository of the active tab's folder (store/git.ts
// followActiveFolder).
func (a *Area) followActive() {
	if t := followedRoot(a.roots, a.activeContextPath(), a.folder); t != a.folder {
		a.Load(t)
	}
}

// Load shows the repository of a workspace folder (store/git.ts load).
func (a *Area) Load(folder string) {
	a.folder = folder
	if folder == "" {
		a.setRoot("", false)
		return
	}
	shell.Go(a.s, func() (RepoInfo, error) { return a.b.Info(folder) }, func(info RepoInfo, err error) {
		if a.folder != folder {
			return // switched again meanwhile
		}
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		root := ""
		if info.IsRepo {
			root = info.Root
		}
		a.setRoot(root, info.IsRepo)
		if info.IsRepo {
			a.refresh(nil)
		}
	})
}

func (a *Area) setRoot(root string, isRepo bool) {
	changed := root != a.root || isRepo != a.isRepo
	a.root, a.isRepo, a.status = root, isRepo, nil
	if changed {
		a.amend = false
		a.treesMoved(func(string) bool { return true })
		a.loadStashes()
	}
	a.s.Invalidate()
}

// Root is the shown work tree ("" for none); Status its status (nil before
// it loaded).
func (a *Area) Root() string { return a.root }

// Status returns the shown repository's status, nil when none.
func (a *Area) Status() *igit.Status { return a.status }

// ---- status refresh ----

// refresh reads the shown repository's status: one call at a time with one
// trailing re-run, so bursts of agent edits cost at most two `git status`
// (store/git.ts refreshStatus). done, if set, runs once it finished.
func (a *Area) refresh(done func()) {
	if done != nil {
		a.waiters = append(a.waiters, done)
	}
	if a.refreshing {
		a.again = true
		return
	}
	root := a.root
	if root == "" {
		a.finishRefresh()
		return
	}
	a.refreshing, a.again = true, false
	shell.Go(a.s, func() (igit.Status, error) { return a.b.Status(root) }, func(st igit.Status, err error) {
		a.refreshing = false
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
			a.again = false
		case a.root != root:
		case !sameStatus(a.status, st):
			headMoved := a.status != nil && a.status.Head != st.Head
			a.status = &st
			if headMoved {
				a.treesMoved(func(tree string) bool { return tree == a.root })
			}
			a.s.Invalidate()
		}
		if a.again {
			a.again = false
			a.refresh(nil)
			return
		}
		a.finishRefresh()
	})
}

func (a *Area) finishRefresh() {
	w := a.waiters
	a.waiters = nil
	for _, f := range w {
		f()
	}
}

// Refresh reads the status again (git.refresh).
func (a *Area) Refresh() { a.refresh(nil) }

// RefreshAll is the panel's ↻: the status and every other repository.
func (a *Area) RefreshAll() {
	a.refresh(nil)
	a.refreshRepos()
}

// scheduleRefresh refreshes after d, restarting the wait (store/git.ts
// scheduleRefresh).
func (a *Area) scheduleRefresh(d time.Duration) {
	if a.debounce != nil {
		a.debounce.Stop()
	}
	a.debounce = time.AfterFunc(d, func() {
		a.s.Post(func() {
			a.refresh(nil)
			a.refreshRepos()
		})
		a.s.Invalidate()
	})
}

// workTreeOf is the work tree of a workspace folder, "" when it is not a
// repository; only repositories are cached (store/git.ts workTreeOf). It
// runs off the UI goroutine with the cache read before.
func (a *Area) workTreeOf(folder string, cache map[string]string) string {
	if t, ok := cache[folder]; ok {
		return t
	}
	if i, err := a.b.Info(folder); err == nil && i.IsRepo {
		return i.Root
	}
	return ""
}

// refreshRepos reads the status of every repository of the workspace when
// it has several folders (store/git.ts refreshRepos).
func (a *Area) refreshRepos() {
	a.reposGen++
	gen := a.reposGen
	roots := slices.Clone(a.roots)
	if len(roots) < 2 {
		if len(a.counts) > 0 || len(a.repos) > 0 {
			a.counts, a.repos = map[string]int{}, nil
			a.s.Invalidate()
		}
		return
	}
	cache := make(map[string]string, len(a.infoCache))
	for k, v := range a.infoCache {
		cache[k] = v
	}
	type result struct {
		trees    []string
		statuses map[string]*igit.Status
	}
	shell.Go(a.s, func() (result, error) {
		r := result{trees: make([]string, len(roots)), statuses: map[string]*igit.Status{}}
		for i, f := range roots {
			r.trees[i] = a.workTreeOf(f, cache)
		}
		for _, t := range r.trees {
			if t == "" {
				continue
			}
			if _, done := r.statuses[t]; done {
				continue
			}
			if st, err := a.b.Status(t); err == nil {
				r.statuses[t] = &st
			} else {
				r.statuses[t] = nil
			}
		}
		return r, nil
	}, func(r result, _ error) {
		if gen != a.reposGen || !slices.Equal(roots, a.roots) {
			return // a newer refresh started, or the folders changed
		}
		counts := map[string]int{}
		var repos []repoView
		seen := map[string]bool{}
		for i, f := range roots {
			t := r.trees[i]
			if t != "" {
				a.infoCache[f] = t
			}
			st := r.statuses[t]
			if t == "" || st == nil {
				continue
			}
			counts[f] = len(st.Files)
			if seen[t] {
				continue // two folders of one repository: listed once
			}
			seen[t] = true
			repos = append(repos, repoView{folder: f, root: t, status: *st})
		}
		a.counts, a.repos = counts, repos
		a.s.Invalidate()
	})
}

// repoStatuses are the repositories with their freshest status: the shown
// one's comes from its own refresh (store/git.ts repoStatuses).
func (a *Area) repoStatuses() []repoStatus {
	if len(a.repos) > 1 {
		out := make([]repoStatus, len(a.repos))
		for i, r := range a.repos {
			st := r.status
			if r.root == a.root && a.status != nil {
				st = *a.status
			}
			out[i] = repoStatus{r.root, st}
		}
		return out
	}
	if a.root != "" && a.status != nil {
		return []repoStatus{{a.root, *a.status}}
	}
	return nil
}

// ---- committing ----

// SetMessage sets the commit message (the panel's box).
func (a *Area) SetMessage(m string) { a.message = m }

// Message is the commit message.
func (a *Area) Message() string { return a.message }

func (a *Area) showMessage(m string) {
	a.message, a.messageSet = m, true
	a.s.Invalidate()
}

// SetAmend switches amend; switching it on with an empty message loads the
// last commit's (store/git.ts setAmend, like IntelliJ).
func (a *Area) SetAmend(on bool) {
	a.amend = on
	root := a.root
	if !on || root == "" || strings.TrimSpace(a.message) != "" {
		return
	}
	shell.Go(a.s, func() (string, error) { return a.b.LastCommitMessage(root) }, func(m string, err error) {
		if err == nil && a.amend && strings.TrimSpace(a.message) == "" {
			a.showMessage(m) // no commits yet: nothing to amend into, the message stays empty
		}
	})
}

// canCommit: nothing running, a message, and something ticked (or amend).
func (a *Area) canCommit() bool {
	return a.busy == "" && strings.TrimSpace(a.message) != "" && (len(a.selected()) > 0 || a.amend)
}

// selected are the ticked files the next commit includes.
func (a *Area) selected() []igit.FileChange {
	var out []igit.FileChange
	for _, r := range a.repoStatuses() {
		if a.amend && r.root != a.root {
			continue // amend only rewrites the shown repository's last commit
		}
		out = append(out, tickedIn(a.sel, r.root, r.status)...)
	}
	return out
}

// Commit commits the ticked files of every repository, one commit each with
// the same message, then pushes them if push (store/git.ts commit).
func (a *Area) Commit(push bool) {
	if !a.canCommit() {
		return
	}
	targets := commitTargets(a.repoStatuses(), a.root, a.sel, a.amend)
	if len(targets) == 0 {
		return
	}
	message, amend, many := a.message, a.amend, len(targets) > 1
	a.busy = "commit"
	type result struct {
		done      []string
		committed []string
		err       error
	}
	shell.Go(a.s, func() (result, error) {
		var r result
		for _, t := range targets {
			paths := commitPaths(t.files)
			hash, err := a.b.Commit(t.root, message, paths, amend)
			if err != nil {
				r.err = err
				return r, nil
			}
			d := hash
			if many {
				d += " in " + baseName(t.root)
			}
			if len(paths) > 0 {
				d += " (" + itoa(len(t.files)) + " files)"
			}
			r.done = append(r.done, d)
			r.committed = append(r.committed, t.root)
		}
		return r, nil
	}, func(r result, _ error) {
		finish := func() {
			a.busy = ""
			a.refresh(nil)
			a.refreshRepos()
		}
		if r.err != nil {
			// Repositories committed before the failure keep their commits: say which.
			msg := r.err.Error()
			if len(r.done) > 0 {
				msg = "Committed " + strings.Join(r.done, ", ") + "; then: " + msg
			}
			a.s.Toast(msg, shell.ToastError)
			finish()
			return
		}
		a.sel.forget(r.committed)
		a.amend = false
		a.showMessage("")
		a.s.Toast("Committed "+strings.Join(r.done, ", "), shell.ToastInfo)
		if !push {
			finish()
			return
		}
		a.busy = "push"
		shell.Go(a.s, func() ([]string, error) {
			var failed []string
			for _, t := range targets {
				if err := a.b.Push(t.root); err != nil {
					p := ""
					if many {
						p = baseName(t.root) + ": "
					}
					failed = append(failed, p+err.Error())
				}
			}
			return failed, nil
		}, func(failed []string, _ error) {
			switch {
			case len(failed) > 0:
				a.s.Toast("Push failed — "+strings.Join(failed, "; "), shell.ToastError)
			case many:
				a.s.Toast("Pushed "+itoa(len(targets))+" repositories", shell.ToastInfo)
			default:
				a.s.Toast("Pushed", shell.ToastInfo)
			}
			finish()
		})
	})
}

// ConfirmRollback asks before discarding changes (new files are deleted),
// then rolls back (store/git.ts confirmRollback).
func (a *Area) ConfirmRollback(root string, files []igit.FileChange) {
	if len(files) == 0 || root == "" {
		return
	}
	msg, label := rollbackPrompt(files)
	a.s.Confirm(msg, label, func(ok bool) {
		if ok {
			a.rollback(root, files)
		}
	})
}

func (a *Area) rollback(root string, files []igit.FileChange) {
	paths := commitPaths(files)
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Rollback(root, paths) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
		a.refresh(nil)
		a.refreshRepos()
	})
}

// Remote fetches, pulls or pushes the shown repository (store/git.ts remote).
func (a *Area) Remote(op string) {
	root := a.root
	if root == "" || a.busy != "" {
		return
	}
	a.busy = op
	shell.Go(a.s, func() (struct{}, error) {
		switch op {
		case "fetch":
			return struct{}{}, a.b.Fetch(root)
		case "pull":
			return struct{}{}, a.b.Pull(root)
		}
		return struct{}{}, a.b.Push(root)
	}, func(_ struct{}, err error) {
		a.busy = ""
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		} else {
			a.s.Toast(map[string]string{"fetch": "Fetched", "pull": "Updated", "push": "Pushed"}[op], shell.ToastInfo)
		}
		a.refresh(nil)
	})
}

// UpdateProject is "Update Repository": with several repositories it asks
// which one to pull, with one it pulls (store/git.ts updateProject).
func (a *Area) UpdateProject() {
	if a.busy != "" {
		return
	}
	targets := pullTargets(a.repos, a.roots, a.root)
	if len(targets) < 2 {
		a.Remote("pull")
		return
	}
	a.s.OpenPicker(shell.Picker{
		Placeholder: "Pull from the remote into",
		Query: func(_ string, reply func([]shell.PickItem)) {
			items := make([]shell.PickItem, 0, len(targets)+1)
			all := make([]string, len(targets))
			for i, t := range targets {
				all[i] = t.root
				root := t.root
				items = append(items, shell.PickItem{Label: t.label, Detail: pullHint(t), Run: func() { a.Pull([]string{root}) }})
			}
			items = append(items, shell.PickItem{Label: "All Repositories", Detail: itoa(len(targets)) + " repositories", Separated: true,
				Run: func() { a.Pull(all) }})
			reply(items)
		},
	})
}

// Pull pulls the repositories one after another and says what happened
// (store/git.ts pull).
func (a *Area) Pull(roots []string) {
	if len(roots) == 0 {
		return
	}
	if a.busy != "" {
		a.s.Toast("Wait for the "+a.busy+" to finish", shell.ToastError)
		return
	}
	a.busy = "pull"
	labels := map[string]string{}
	for _, t := range pullTargets(a.repos, a.roots, a.root) {
		labels[t.root] = t.label
	}
	type result struct {
		updated []string
		failed  []pullFailure
	}
	shell.Go(a.s, func() (result, error) {
		var r result
		for _, root := range roots {
			label := labels[root]
			if label == "" {
				label = baseName(root)
			}
			if err := a.b.Pull(root); err != nil {
				r.failed = append(r.failed, pullFailure{label, err.Error()})
			} else {
				r.updated = append(r.updated, label)
			}
		}
		return r, nil
	}, func(r result, _ error) {
		a.busy = ""
		a.refresh(nil)
		a.refreshRepos()
		msg, kind := pullSummary(r.updated, r.failed)
		a.s.Toast(msg, kind)
	})
}

// ---- stashes (store/stash.ts) ----

// loadStashes reloads the stash list (one `git stash list`).
func (a *Area) loadStashes() {
	root := a.root
	if root == "" {
		a.stashes, a.stashFiles = nil, map[string][]igit.FileChange{}
		return
	}
	shell.Go(a.s, func() ([]igit.Stash, error) { return a.b.Stashes(root) }, func(st []igit.Stash, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		if a.root != root {
			return
		}
		a.stashes = st
		for h := range a.stashFiles {
			if !slices.ContainsFunc(st, func(s igit.Stash) bool { return s.Hash == h }) {
				delete(a.stashFiles, h)
			}
		}
		a.s.Invalidate()
	})
}

// Stashes are the shown repository's stashes, newest first.
func (a *Area) Stashes() []igit.Stash { return a.stashes }

// runStash runs a stash command, then reloads the stashes and the status.
func (a *Area) runStash(op func(root string) error, done string, after func(ok bool)) {
	root := a.root
	if root == "" || a.stashBusy {
		return
	}
	a.stashBusy = true
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, op(root) }, func(_ struct{}, err error) {
		a.stashBusy = false
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		} else {
			a.s.Toast(done, shell.ToastInfo)
		}
		a.loadStashes()
		a.refresh(nil)
		if after != nil {
			after(err == nil)
		}
	})
}

// StashChanges stashes local changes, optionally with untracked files.
func (a *Area) StashChanges(message string, untracked bool) {
	message = strings.TrimSpace(message)
	a.runStash(func(root string) error { return a.b.StashPush(root, message, untracked) }, "Changes stashed", func(ok bool) {
		if ok {
			a.panel.closeStash()
		}
	})
}

// ApplyStash applies a stash and keeps it.
func (a *Area) ApplyStash(hash string) {
	a.runStash(func(root string) error { return a.b.StashApply(root, hash) }, "Stash applied", nil)
}

// PopStash applies a stash and drops it.
func (a *Area) PopStash(hash string) {
	a.runStash(func(root string) error { return a.b.StashPop(root, hash) }, "Stash popped", nil)
}

// DropStash deletes a stash after asking.
func (a *Area) DropStash(hash string) {
	what := short(hash)
	for _, s := range a.stashes {
		if s.Hash == hash {
			what = "“" + s.Message + "”"
		}
	}
	a.s.Confirm("Drop stash "+what+"? Its changes will be lost.", "Drop", func(ok bool) {
		if ok {
			a.runStash(func(root string) error { return a.b.StashDrop(root, hash) }, "Stash dropped", nil)
		}
	})
}

// ToggleStashFiles loads (or hides) the files a stash changed.
func (a *Area) ToggleStashFiles(hash string) {
	root := a.root
	if root == "" {
		return
	}
	if _, shown := a.stashFiles[hash]; shown {
		delete(a.stashFiles, hash)
		return
	}
	shell.Go(a.s, func() ([]igit.FileChange, error) { return a.b.StashFiles(root, hash) }, func(f []igit.FileChange, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		if f == nil {
			f = []igit.FileChange{}
		}
		a.stashFiles[hash] = f
	})
}

// OpenStashFileDiff shows what a stash changed in one file: its base
// commit against the stashed version (untracked files are in the third
// parent).
func (a *Area) OpenStashFileDiff(hash string, f igit.FileChange) {
	root := a.root
	if root == "" {
		return
	}
	rev := hash
	if f.Kind == igit.Untracked {
		rev = hash + "^3"
	}
	base := f.OrigPath
	if base == "" {
		base = f.Path
	}
	a.OpenRevisionDiff(revisionDiff{repoRoot: root, path: joinRoot(root, f.Path), basePath: joinRoot(root, base),
		baseRev: hash + "^1", rev: rev, baseLabel: "Base", label: "stash " + short(hash)})
}

// OpenStashForm opens "Stash Changes" in the Commit panel (openStashDialog).
func (a *Area) OpenStashForm() {
	a.s.ShowPanel(PanelID)
	a.panel.openStash()
}

// ---- files changing on disk ----

// filesChanged follows fs:changed: working-tree diffs, merge editors and
// annotated files reload, and the status is read again shortly.
func (a *Area) filesChanged(paths []string) {
	for _, p := range paths {
		for _, t := range a.s.TabsOfKind(DiffKind) {
			if d, ok := t.Content.(*diffTab); ok && d.v.Request().Working() && d.v.Request().Path == p {
				d.v.Reload()
			}
		}
		if t, ok := a.s.Tab(mergeTabID(p)); ok {
			if m, ok := t.Content.(*mergeTab); ok {
				a.mergeFileChanged(m)
			}
		}
		if fe := a.editors[p]; fe != nil && a.blame[p] {
			a.runBlame(fe)
		}
	}
	a.scheduleRefresh(250 * time.Millisecond)
}

// treesMoved reloads what shows a HEAD of a work tree for which moved is
// true: editors' baselines and blame, diffs against HEAD and histories
// (the web UI's headVersion and refsVersion effects).
func (a *Area) treesMoved(moved func(tree string) bool) {
	for _, fe := range a.editors {
		if fe.treeKnown && moved(fe.tree) {
			a.loadBaseline(fe)
			if a.blame[fe.path] {
				a.runBlame(fe)
			}
		}
	}
	for _, t := range a.s.TabsOfKind(DiffKind) {
		if d, ok := t.Content.(*diffTab); ok && d.v.Request().BaseRev == "" && moved(d.v.Request().RepoRoot) {
			d.v.Reload()
		}
	}
	for _, t := range a.s.TabsOfKind(HistoryKind) {
		if h, ok := t.Content.(*historyTab); ok && h.treeKnown && moved(h.tree) {
			h.v.Reload()
		}
	}
}

// ---- helpers ----

// activeFilePath is the active file tab's path, "" when the active tab
// isn't a file (store/gitHistory.ts activeFilePath).
func (a *Area) activeFilePath() string {
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok && t.Kind == files.TabKind {
		return t.Path
	}
	return ""
}

func (a *Area) openFile(path string) { a.s.Bus.Publish(files.OpenFileRequest{Path: path}) }

func itoa(n int) string { return strconv.Itoa(n) }
