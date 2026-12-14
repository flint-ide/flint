package git

import (
	"errors"

	igit "flint/internal/git"
	"flint/nativeui/diff"
	"flint/nativeui/shell"
)

// The diff, history and merge tabs (store/editor.ts openDiff,
// openRevisionDiff, openHistory, openMerge; components/editor/{DiffView,
// HistoryView,MergeView}.tsx), drawn by nativeui/diff over this area's
// Backend.

// revisionDiff is a diff between two revisions of a file, or a revision and
// the working tree (store/editor.ts RevisionDiff).
type revisionDiff struct {
	repoRoot, path, basePath, baseRev, rev, baseLabel, label string
}

func (a *Area) diffConfig() diff.Config {
	return diff.Config{Theme: a.s.Theme, Face: a.s.MonoFace, Shaper: a.s.MonoShaper, Invalidate: a.s.Invalidate}
}

// OpenDiff opens the working-tree diff of a file against HEAD; basePath
// differs for a rename (store/editor.ts openDiff).
func (a *Area) OpenDiff(root, path, basePath string) {
	id := diffTabID(path)
	if _, ok := a.s.Tab(id); ok {
		a.s.ActivateTab(id)
		return
	}
	if basePath == "" {
		basePath = path
	}
	a.openDiffTab(id, "Δ "+baseName(path), diff.Request{RepoRoot: root, Path: path, BasePath: basePath}, false)
}

// OpenRevisionDiff opens a diff between two revisions (store/editor.ts
// openRevisionDiff).
func (a *Area) OpenRevisionDiff(d revisionDiff) {
	a.openRequest(diff.Request{RepoRoot: d.repoRoot, Path: d.path, BasePath: d.basePath, BaseRev: d.baseRev, Rev: d.rev,
		BaseLabel: d.baseLabel, Label: d.label})
}

// openRequest opens a diff tab for a request of the diff package (history,
// merge editor, blame).
func (a *Area) openRequest(r diff.Request) {
	baseRev := r.BaseRev
	if baseRev == "" {
		baseRev = "HEAD"
	}
	id := revisionDiffTabID(baseRev, r.Rev, r.Path)
	if _, ok := a.s.Tab(id); ok {
		a.s.ActivateTab(id)
		return
	}
	var at string
	if r.Rev != "" {
		l := r.Label
		if l == "" {
			l = short(r.Rev)
		}
		at = " @ " + l
	} else {
		l := r.BaseLabel
		if l == "" {
			l = short(baseRev)
		}
		at = " vs " + l
	}
	a.openDiffTab(id, "Δ "+baseName(r.Path)+at, r, false)
}

// openDiffTab opens a diff tab; in the background when asked (a session
// restore).
func (a *Area) openDiffTab(id, title string, r diff.Request, background bool) {
	v := diff.NewDiffView(a.diffConfig(), a.b)
	v.OnOpenFile = a.openFile
	v.Open(r)
	tab := shell.Tab{ID: id, Kind: DiffKind, Title: title, Tip: r.Path, Path: r.Path, Content: &diffTab{v: v, r: r}}
	if background {
		a.s.AddTab(tab)
	} else {
		a.s.OpenTab(tab)
	}
}

// diffTab is a diff (read-only).
type diffTab struct {
	v     *diff.DiffView
	r     diff.Request // what it shows (saved with the session)
	focus bool
}

func (t *diffTab) Layout(gtx shell.C) shell.D {
	if t.focus {
		t.focus = false
		t.v.Focus(gtx)
	}
	return t.v.Layout(gtx)
}

func (t *diffTab) Focus() { t.focus = true }

// ShowHistory opens a file's history (store/gitHistory.ts showFileHistory).
func (a *Area) ShowHistory(path string) {
	if path == "" {
		a.s.Toast("Open a file to see its history", shell.ToastInfo)
		return
	}
	a.openHistory(path, false)
}

// openHistory opens a file's history tab; in the background when asked (a
// session restore).
func (a *Area) openHistory(path string, background bool) {
	id := historyTabID(path)
	if _, ok := a.s.Tab(id); ok {
		if !background {
			a.s.ActivateTab(id)
		}
		return
	}
	v := diff.NewHistoryView(a.diffConfig(), a.b, path)
	v.OnOpenDiff = a.openRequest
	h := &historyTab{v: v}
	tab := shell.Tab{ID: id, Kind: HistoryKind, Title: "History: " + baseName(path), Tip: path, Path: path, Content: h}
	if background {
		a.s.AddTab(tab)
	} else {
		a.s.OpenTab(tab)
	}
	// The work tree whose HEAD the history follows (store/git.ts useHeadVersion).
	shell.Go(a.s, func() (RepoInfo, error) { return a.b.Info(dirname(path)) }, func(i RepoInfo, err error) {
		h.treeKnown = true
		if err == nil && i.IsRepo {
			h.tree = i.Root
		}
	})
}

// historyTab is a file's history.
type historyTab struct {
	v         *diff.HistoryView
	tree      string
	treeKnown bool
	focus     bool
}

func (t *historyTab) Layout(gtx shell.C) shell.D {
	if t.focus {
		t.focus = false
		t.v.Focus(gtx)
	}
	return t.v.Layout(gtx)
}

func (t *historyTab) Focus() { t.focus = true }

// openCommitDiff opens what a commit changed in a file (store/gitHistory.ts
// openCommitDiff); baseRev defaults to the first parent.
func (a *Area) openCommitDiff(root, hash, path, basePath, baseRev string) {
	if baseRev == "" {
		baseRev = hash + "^"
	}
	a.OpenRevisionDiff(revisionDiff{repoRoot: root, path: joinRoot(root, path), basePath: joinRoot(root, basePath),
		baseRev: baseRev, rev: hash, baseLabel: short(hash) + "^", label: short(hash)})
}

// openBlameCommit is what clicking a blame entry does: the commit's change,
// or the local diff when uncommitted (store/gitHistory.ts openBlameCommit).
func (a *Area) openBlameCommit(root, path string, c igit.BlameCommit) {
	if c.Uncommitted {
		a.OpenDiff(root, path, "")
		return
	}
	base := c.PrevPath
	if base == "" {
		base = c.Path
	}
	a.openCommitDiff(root, c.Hash, c.Path, base, c.Previous)
}

// OpenMerge opens the merge editor for a conflicted file (store/mergeEditor.ts
// openMergeEditor).
func (a *Area) OpenMerge(root, path string) {
	id := mergeTabID(path)
	if _, ok := a.s.Tab(id); ok {
		a.s.ActivateTab(id)
		return
	}
	v := diff.NewMergeView(a.diffConfig(), a.b, root, path)
	m := &mergeTab{a: a, v: v, id: id, title: "Merge " + baseName(path), path: path}
	v.OnOpenDiff = a.openRequest
	v.OnDirty = func(d bool) { a.s.SetTabDirty(id, d) }
	v.OnResolved = func() {
		a.s.Toast(diff.Request{RepoRoot: root, Path: path}.Rel()+" marked as resolved", shell.ToastInfo)
		a.refresh(nil)
		a.s.CloseTab(id)
	}
	a.s.OpenTab(shell.Tab{ID: id, Kind: MergeKind, Title: m.title, Tip: path, Path: path, Content: m})
}

// mergeTab is the merge editor of a conflicted file.
type mergeTab struct {
	a           *Area
	v           *diff.MergeView
	id, title   string
	path        string
	readPending bool
}

func (t *mergeTab) Layout(gtx shell.C) shell.D { return t.v.Layout(gtx) }

// Save writes the result without staging it (Mod+S, merge.save).
func (t *mergeTab) Save(done func(error)) {
	t.v.Save()
	if done != nil {
		done(nil) // the view reports its own errors
	}
}

func (t *mergeTab) Focus() { t.v.Editor().Focus() }

func (t *mergeTab) FocusScope() shell.Scope {
	if t.v.Editor().Focused() {
		return shell.ScopeEditor
	}
	return 0
}

// RequestClose asks before unsaved edits are lost (requestCloseTab).
func (t *mergeTab) RequestClose(close func()) {
	if !t.v.Dirty() {
		close()
		return
	}
	t.a.s.Confirm("Discard unsaved changes in "+t.title+"?", "Discard", func(ok bool) {
		if ok {
			close()
		}
	})
}

// activeMerge is the active tab's merge editor, nil when it isn't one.
func (a *Area) activeMerge() *mergeTab {
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok {
		if m, ok := t.Content.(*mergeTab); ok {
			return m
		}
	}
	return nil
}

// mergeFileChanged reads a merge editor's file again after it changed on
// disk (an agent or a terminal): the view follows it without unsaved edits.
func (a *Area) mergeFileChanged(m *mergeTab) {
	if m.readPending {
		return
	}
	m.readPending = true
	shell.Go(a.s, func() (string, error) {
		f, err := a.b.ReadFile(m.path)
		if err != nil || f.Binary || f.TooLarge {
			return "", errNotText
		}
		return f.Content, nil
	}, func(content string, err error) {
		m.readPending = false
		if err == nil {
			m.v.FileChanged(content)
		}
	})
}

var errNotText = errors.New("not a text file")
