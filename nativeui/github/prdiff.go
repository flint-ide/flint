package github

import (
	"errors"
	"image"
	"strconv"
	"strings"
	"sync"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/internal/git"
	gh "flint/internal/github"
	"flint/internal/workspace"
	"flint/nativeui/diff"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// diffTab is one file of a pull request side by side, merge base against
// head (PullRequestDiffView.tsx), drawn by nativeui/diff. The web UI puts
// the review threads under their lines and a "+" in the gutter of the lines
// GitHub takes comments on; nativeui/diff has no line widgets or gutter
// clicks, so here the threads are listed under the diff by line, and a new
// comment names its side and line.
type diffTab struct {
	a      *Area
	root   string
	number int
	path   string

	view    *diff.DiffView
	src     *memSource
	fd      *gh.FileDiff
	headOID string // the head the sides were read at
	loading bool
	err     string
	seq     int

	refresh      iconButton
	openGH       button
	list         widget.List
	detachedOpen *bool
	detachedHead clickRow

	side    controls.Select
	line    controls.Input
	comment button
	draft   *draftLine
	comp    composer
	bar     reviewBar
}

// draftLine is where the new-comment box is open.
type draftLine struct {
	side string
	line int
}

func newDiffTab(a *Area, root string, number int, path string) *diffTab {
	src := &memSource{}
	t := &diffTab{a: a, root: root, number: number, path: path, src: src}
	t.view = diff.NewDiffView(diff.Config{Theme: a.s.Theme, Face: a.s.MonoFace, Shaper: a.s.MonoShaper, Invalidate: a.s.Invalidate}, src)
	t.view.HideToolbar = true
	t.list.Axis = layout.Vertical
	t.side.Value = SideRight
	return t
}

func (t *diffTab) rootDir() string   { return t.root }
func (t *diffTab) pr() (string, int) { return t.root, t.number }
func (t *diffTab) Dispose() {
	t.a.dropDetails(t.root, t.number, DiffTabID(t.root, t.number, t.path))
}

// SetActive loads the pull request if no other tab did.
func (t *diffTab) SetActive(on bool) {
	if d, _, loading := t.a.Details(t.root, t.number); on && d == nil && !loading {
		t.a.LoadDetails(t.root, t.number, false, nil)
	}
}

// load reads both sides; they change only with the head commit (a new
// push), not with new comments.
func (t *diffTab) load(head string) {
	t.headOID, t.loading = head, true
	t.seq++
	seq := t.seq
	a := t.a
	shell.Go(a.s, func() (gh.FileDiff, error) { return a.b.FileDiff(t.root, t.number, t.path) }, func(fd gh.FileDiff, err error) {
		if seq != t.seq {
			return
		}
		t.loading = false
		if err != nil {
			t.err = err.Error()
			return
		}
		t.err, t.fd = "", &fd
		t.src.set(diff.Normalize(fd.Base), diff.Normalize(fd.Head))
		if !fd.Binary && !fd.TooLarge {
			t.view.Open(diff.Request{RepoRoot: t.root, Path: t.root + "/" + t.path, BaseRev: revBase, Rev: revHead})
		}
	})
}

func (t *diffTab) Layout(gtx C) D {
	a := t.a
	fill(gtx, a.s.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})
	d, detErr, detLoading := a.Details(t.root, t.number)
	if d != nil && d.HeadOID != t.headOID && !t.loading {
		t.load(d.HeadOID)
	}
	kids := []layout.FlexChild{rigid(func(gtx C) D { return t.toolbar(gtx, d, detLoading) })}
	msg := t.err
	if msg == "" {
		msg = detErr
	}
	note := ""
	if t.fd != nil && t.fd.Binary {
		note = diff.BinaryNote
	} else if t.fd != nil && t.fd.TooLarge {
		note = "File too large to show here."
	}
	switch {
	case msg != "":
		kids = append(kids, rigid(func(gtx C) D { return a.githubError(gtx, msg) }))
	case note != "":
		kids = append(kids, rigid(func(gtx C) D { return a.placeholder(gtx, note, "") }))
	case t.fd == nil:
		kids = append(kids, rigid(func(gtx C) D { return a.placeholder(gtx, "Loading…", "--fg") }))
	}
	if d == nil {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	}
	threads := fileThreads(d, t.path)
	showDiff := msg == "" && note == "" && t.fd != nil
	if showDiff {
		kids = append(kids, layout.Flexed(0.62, func(gtx C) D { return t.view.Layout(gtx) }))
	}
	kids = append(kids, layout.Flexed(0.38, func(gtx C) D { return t.comments(gtx, d, threads, showDiff) }))
	kids = append(kids, rigid(func(gtx C) D { return a.layoutReviewBar(gtx, &t.bar, t.root, d) }))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

func fileThreads(d *gh.Details, path string) []gh.Thread {
	var out []gh.Thread
	for _, th := range d.Threads {
		if th.Path == path {
			out = append(out, th)
		}
	}
	return out
}

func (t *diffTab) toolbar(gtx C, d *gh.Details, loading bool) D {
	a := t.a
	base, head := "base", "head"
	if d != nil {
		base = d.BaseRef + " (merge base)"
		head = d.HeadRef + " @ " + ShortOID(d.HeadOID)
	}
	name := t.path
	if t.fd != nil && t.fd.PreviousPath != "" {
		name = t.fd.PreviousPath + " → " + t.path
	}
	dd := layout.Inset{Left: 10, Right: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = gtx.Dp(36)
		kids := []layout.FlexChild{
			rigid(func(gtx C) D { return a.muted(gtx, base) }),
			layout.Flexed(1, func(gtx C) D { return a.text(gtx, name, txt{size: 12}) }),
			rigid(func(gtx C) D { return a.muted(gtx, head) }),
		}
		if loading {
			kids = append(kids, rigid(func(gtx C) D { return a.muted(gtx, "refreshing…") }))
		}
		kids = append(kids, rigid(func(gtx C) D {
			dd, ok := t.refresh.layout(gtx, a, "refresh", "Refresh comments", false)
			if ok {
				a.LoadDetails(t.root, t.number, true, nil)
			}
			return dd
		}))
		if d != nil {
			kids = append(kids, rigid(func(gtx C) D {
				dd, ok := t.openGH.layoutEnd(gtx, a, "Open on GitHub", "external", controls.Ghost)
				if ok {
					a.OpenInBrowser(d.URL + "/files")
				}
				return dd
			}))
		}
		return hrow(gtx, 8, kids...)
	})
	fill(gtx, a.s.Color("--border"), image.Rect(0, dd.Size.Y-max(gtx.Dp(1), 1), gtx.Constraints.Max.X, dd.Size.Y))
	return dd
}

// comments lists the file's threads: those not on the diff first
// (DetachedThreads), then by line, and the new-comment row.
func (t *diffTab) comments(gtx C, d *gh.Details, threads []gh.Thread, showDiff bool) D {
	a := t.a
	linesA, linesB := 0, 0
	if t.fd != nil {
		linesA, linesB = len(strings.Split(diff.Normalize(t.fd.Base), "\n")), len(strings.Split(diff.Normalize(t.fd.Head), "\n"))
	}
	anchors, detachedIDs := PlaceThreads(threads, linesA, linesB)
	if !showDiff { // no diff to place them on
		anchors, detachedIDs = nil, nil
		for _, th := range threads {
			detachedIDs = append(detachedIDs, th.ID)
		}
	}
	byID := map[string]gh.Thread{}
	for _, th := range threads {
		byID[th.ID] = th
	}
	var blocks []layout.Widget
	if showDiff {
		blocks = append(blocks, func(gtx C) D { return t.newCommentRow(gtx, d) })
		if t.draft != nil {
			dr := *t.draft
			blocks = append(blocks, func(gtx C) D {
				return a.layoutComposer(gtx, &t.comp, t.root, t.number, t.path, dr.side, dr.line, d.PendingReviewID != "", func() { t.draft = nil })
			})
		}
	}
	if len(detachedIDs) > 0 {
		if t.detachedOpen == nil {
			open := false
			for _, id := range detachedIDs {
				open = open || !byID[id].Resolved
			}
			t.detachedOpen = &open
		}
		n := len(detachedIDs)
		blocks = append(blocks, func(gtx C) D {
			dd, clicked, _ := t.detachedHead.layout(gtx, a, false, func(gtx C) D {
				return a.sectionTitle(gtx, t.detachedOpen, Plural(n, "comment thread")+" not on this diff")
			})
			if clicked {
				*t.detachedOpen = !*t.detachedOpen
			}
			return dd
		})
		if *t.detachedOpen {
			for _, id := range detachedIDs {
				th := byID[id]
				blocks = append(blocks, func(gtx C) D { return a.layoutThread(gtx, t.root, t.number, th, DetachedLabel(th)) })
			}
		}
	}
	for _, an := range anchors {
		label := SideName(an.Side) + " line " + strconv.Itoa(an.Line)
		blocks = append(blocks, func(gtx C) D {
			return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D { return a.text(gtx, label, txt{bold: true, size: 12}) })
		})
		for _, id := range an.ThreadIDs {
			th := byID[id]
			blocks = append(blocks, func(gtx C) D { return a.layoutThread(gtx, t.root, t.number, th, "") })
		}
	}
	if len(threads) == 0 && showDiff {
		blocks = append(blocks, func(gtx C) D { return a.muted(gtx, "No comments on this file.") })
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		rigid(func(gtx C) D { return a.separator(gtx) }),
		layout.Flexed(1, func(gtx C) D {
			return material.List(a.s.Mat, &t.list).Layout(gtx, len(blocks), func(gtx C, i int) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Left: 12, Right: 12, Top: 4, Bottom: 4}.Layout(gtx, blocks[i])
			})
		}))
}

// newCommentRow picks the side and line of a new comment; only lines
// GitHub takes comments on (the diff's hunks) can be picked.
func (t *diffTab) newCommentRow(gtx C, d *gh.Details) D {
	a := t.a
	line, _ := strconv.Atoi(strings.TrimSpace(t.line.Text()))
	ranges := t.fd.Right
	if t.side.Value == SideLeft {
		ranges = t.fd.Left
	}
	ok := IsCommentable(ranges, line)
	open := func() {
		if ok {
			t.draft = &draftLine{side: t.side.Value, line: line}
		}
	}
	return hrow(gtx, 6,
		rigid(func(gtx C) D { return a.muted(gtx, "Comment on") }),
		rigid(func(gtx C) D {
			return t.side.Layout(gtx, a.kit, controls.SelectProps{Size: controls.SM, Search: controls.SearchOff,
				Options: []controls.Option{{Value: SideRight, Label: "head"}, {Value: SideLeft, Label: "base"}}})
		}),
		rigid(func(gtx C) D { return a.muted(gtx, "line") }),
		rigid(func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(80))
			dd := t.line.Layout(gtx, a.kit, controls.InputProps{Size: controls.SM, Mono: true, MaxLen: 7})
			if _, sub := t.line.Submitted(); sub {
				open()
			}
			return dd
		}),
		rigid(func(gtx C) D {
			dd, clicked := t.comment.layout(gtx, a, "Comment", controls.Plain, !ok)
			if t.comment.Hovered() && !ok {
				a.s.Tooltip("GitHub takes comments on the lines of the diff")
			}
			if clicked {
				open()
			}
			return dd
		}))
}

// The revisions memSource answers for.
const (
	revBase = "base"
	revHead = "head"
)

// memSource gives nativeui/diff the two sides GitHubAPI.FileDiff returned.
type memSource struct {
	mu         sync.Mutex
	base, head string
}

func (m *memSource) set(base, head string) {
	m.mu.Lock()
	m.base, m.head = base, head
	m.mu.Unlock()
}

func (m *memSource) FileAt(_, rev, _ string) (git.Revision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch rev {
	case revBase:
		return git.Revision{Exists: true, Content: m.base}, nil
	case revHead:
		return git.Revision{Exists: true, Content: m.head}, nil
	}
	return git.Revision{}, errors.New("unknown revision " + rev)
}

func (m *memSource) ReadFile(string) (workspace.FileContent, error) {
	return workspace.FileContent{}, errors.New("not read: a pull request's file comes from GitHub")
}
