package remote

import (
	"errors"
	"strconv"

	"gioui.org/layout"

	"flint/internal/git"
	"flint/internal/workspace"
	"flint/nativeui/diff"
	"flint/nativeui/shell"
)

// Read-only diffs of two texts from a machine or a buffer (RemoteDiffView.tsx,
// diff.ts), on nativeui/diff's DiffView. The texts are held with the tab only.

// DiffData is what a remote diff shows (RemoteDiffData).
type DiffData struct {
	Path             string
	Base, Current    string
	BaseLabel, Label string
	// Note: the sides were too large or binary to compare.
	Note string
}

// memSource gives the DiffView the two texts.
type memSource struct{ base, current string }

func (m memSource) FileAt(_, rev, _ string) (git.Revision, error) {
	if rev == "base" {
		return git.Revision{Exists: true, Content: m.base}, nil
	}
	return git.Revision{Exists: true, Content: m.current}, nil
}

func (memSource) ReadFile(string) (workspace.FileContent, error) {
	return workspace.FileContent{}, errors.New("not a local file")
}

// OpenDiff opens a read-only diff tab titled "Δ <title>" (openRemoteDiff).
func (a *Area) OpenDiff(title string, d DiffData) {
	a.diffSeq++
	id := DiffKind + ":diff-" + strconv.Itoa(a.diffSeq)
	t := &diffTab{a: a, u: newUI(a.s), d: d}
	if d.Note == "" {
		t.v = diff.NewDiffView(diff.Config{Theme: a.s.Theme, Face: a.s.MonoFace, Shaper: a.s.MonoShaper, Invalidate: a.s.Invalidate},
			memSource{d.Base, d.Current})
		t.v.Open(diff.Request{Path: d.Path, BaseRev: "base", Rev: "current", BaseLabel: d.BaseLabel, Label: d.Label})
	}
	a.s.OpenTab(shell.Tab{ID: id, Kind: DiffKind, Title: "Δ " + title, Tip: d.Path, Content: t})
}

type diffTab struct {
	a *Area
	u *ui
	d DiffData
	v *diff.DiffView
}

func (t *diffTab) Layout(gtx C) D {
	if t.v == nil {
		u := t.u
		return u.page(gtx, compact([]layout.Widget{
			row(-1, u.text(t.d.BaseLabel, "--fg-muted"), u.text(t.d.Path, ""), u.text(t.d.Label, "--fg-muted")),
			u.text(t.d.Note, "--fg-muted"),
		}))
	}
	return t.v.Layout(gtx)
}
