package git

import (
	"encoding/json"

	"flint/nativeui/diff"
	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// The diff and history tabs' part of the session (store/session.ts
// captureTab and apply, kinds "diff" and "history"): tabs of files in the
// workspace, reopened as they were. Merge tabs are not saved (they are
// reopened from the Commit panel).

func (a *Area) publishSession() {
	a.s.Bus.Publish(session.Kind{Saved: "diff", Tab: DiffKind, Save: saveDiff, Restore: a.restoreDiff})
	a.s.Bus.Publish(session.Kind{Saved: "history", Tab: HistoryKind, Save: saveHistory, Restore: a.restoreHistory})
}

func saveDiff(t *shell.Tab, f session.Folders) func() any {
	d, ok := t.Content.(*diffTab)
	if !ok || !f.Inside(d.r.Path) {
		return nil
	}
	r := d.r
	v := session.DiffTab{Kind: "diff", Path: r.Path, BasePath: r.BasePath, RepoRoot: r.RepoRoot, Title: t.Title,
		BaseRev: r.BaseRev, Rev: r.Rev, BaseLabel: r.BaseLabel, Label: r.Label}
	return func() any { return v }
}

func (a *Area) restoreDiff(raw json.RawMessage, _ any, _ session.Folders) string {
	var t session.DiffTab
	if !session.Decode(raw, &t) || t.Path == "" {
		return ""
	}
	id := diffTabID(t.Path)
	if t.BaseRev != "" || t.Rev != "" {
		id = revisionDiffTabID(t.BaseRev, t.Rev, t.Path)
	}
	if _, ok := a.s.Tab(id); ok {
		return id
	}
	a.openDiffTab(id, t.Title, diff.Request{RepoRoot: t.RepoRoot, Path: t.Path, BasePath: t.BasePath, BaseRev: t.BaseRev,
		Rev: t.Rev, BaseLabel: t.BaseLabel, Label: t.Label}, true)
	return id
}

func saveHistory(t *shell.Tab, f session.Folders) func() any {
	if !f.Inside(t.Path) {
		return nil
	}
	v := session.HistoryTab{Kind: "history", Path: t.Path}
	return func() any { return v }
}

func (a *Area) restoreHistory(raw json.RawMessage, _ any, _ session.Folders) string {
	var t session.HistoryTab
	if !session.Decode(raw, &t) || t.Path == "" {
		return ""
	}
	a.openHistory(t.Path, true)
	return historyTabID(t.Path)
}
