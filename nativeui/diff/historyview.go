package diff

import (
	"flint/nativeui/wheel"

	"image"
	"path/filepath"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/internal/git"
)

// HistoryView is a file's history (HistoryView.tsx): the commits touching
// it (following renames) on top, the selected commit's change below in a
// DiffView. Up/Down select, Enter (or a double click) opens the change in
// its own tab through OnOpenDiff.
type HistoryView struct {
	// OnOpenDiff opens a diff in a tab of its own ("Open in tab", Enter,
	// double click, "Compare with current"); nil hides those actions.
	OnOpenDiff func(Request)

	cfg  Config
	src  HistorySource
	path string

	load    task[historyResult]
	root    string
	commits []git.FileCommit
	err     error
	loaded  bool

	selected int
	shown    int // selection the diff shows; -1 none
	scroll   int // first visible row
	// scrollAcc is the part of a row the wheel scrolled and the list
	// didn't yet.
	scrollAcc float32
	reveal    bool
	focused   bool
	rows      []widget.Clickable
	list      image.Rectangle

	diff         *DiffView
	openTab, cmp widget.Clickable
	ui           ui
}

type historyResult struct {
	root    string
	commits []git.FileCommit
}

// NewHistoryView returns the history view of path (absolute) and starts
// loading it.
func NewHistoryView(cfg Config, src HistorySource, path string) *HistoryView {
	cfg = cfg.withDefaults()
	v := &HistoryView{cfg: cfg, src: src, path: path, shown: -1, ui: ui{sh: cfg.Shaper, th: cfg.Theme}}
	v.diff = NewDiffView(cfg, src)
	v.diff.HideToolbar = false
	v.Reload()
	return v
}

// Reload reads the history again (HistoryView.tsx refetches when HEAD moves).
func (v *HistoryView) Reload() {
	src, path := v.src, v.path
	v.load.start(v.cfg.invalidate(), func() (historyResult, error) {
		root, cs, err := src.FileHistory(path, HistoryLimit)
		return historyResult{root, cs}, err
	})
}

// Commits returns the commits listed.
func (v *HistoryView) Commits() []git.FileCommit { return v.commits }

// Selected returns the selected row.
func (v *HistoryView) Selected() int { return v.selected }

// Diff returns the view showing the selected commit's change.
func (v *HistoryView) Diff() *DiffView { return v.diff }

// Select selects row i (clamped) and shows its change.
func (v *HistoryView) Select(i int) {
	if len(v.commits) == 0 {
		return
	}
	v.selected = min(max(i, 0), len(v.commits)-1)
	v.reveal = true
	if v.selected != v.shown {
		v.shown = v.selected
		v.diff.Open(CommitRequest(v.root, v.commits[v.selected]))
	}
}

// OpenSelected opens the selected commit's change in its own tab.
func (v *HistoryView) OpenSelected() {
	if v.OnOpenDiff != nil && v.selected < len(v.commits) {
		v.OnOpenDiff(CommitRequest(v.root, v.commits[v.selected]))
	}
}

// CompareSelected compares the file at the selected commit with the
// working tree, in its own tab.
func (v *HistoryView) CompareSelected() {
	if v.OnOpenDiff != nil && v.selected < len(v.commits) {
		c := v.commits[v.selected]
		v.OnOpenDiff(CompareWithCurrentRequest(v.root, c.Commit.Hash, c.Path, v.path))
	}
}

func (v *HistoryView) takeLoad() {
	r, err, ok := v.load.take()
	if !ok {
		return
	}
	v.loaded, v.err = true, err
	if err != nil {
		return
	}
	v.root, v.commits = r.root, r.commits
	v.rows = make([]widget.Clickable, len(v.commits))
	v.shown = -1
	v.Select(min(v.selected, len(v.commits)-1))
}

// Layout handles this frame's events and draws the view.
func (v *HistoryView) Layout(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Max
	th := v.cfg.Theme
	v.takeLoad()
	v.handle(gtx)
	fill(gtx.Ops, image.Rectangle{Max: size}, th.Color("--bg-editor"))
	tb := gtx.Dp(32)
	{
		g := gtx
		g.Constraints = layout.Exact(image.Pt(size.X, tb))
		v.toolbar(g)
	}
	body := image.Pt(size.X, max(0, size.Y-tb))
	st := op.Offset(image.Pt(0, tb)).Push(gtx.Ops)
	defer st.Pop()
	switch {
	case v.err != nil:
		v.ui.placeholder(gtx, v.err.Error(), th.Color("--danger"))
		return layout.Dimensions{Size: size}
	case !v.loaded:
		v.ui.placeholder(gtx, "Loading…", th.Color("--fg-muted"))
		return layout.Dimensions{Size: size}
	case len(v.commits) == 0:
		v.ui.placeholder(gtx, "No commits touch this file yet.", th.Color("--fg-muted"))
		return layout.Dimensions{Size: size}
	}
	// The list takes 36% (at least 80 dp), as .history-list does.
	listH := max(gtx.Dp(80), body.Y*36/100)
	listH = min(listH, body.Y)
	v.list = image.Rect(0, tb, size.X, tb+listH)
	g := gtx
	g.Constraints = layout.Exact(image.Pt(size.X, listH))
	v.layoutList(g)
	fill(gtx.Ops, image.Rect(0, listH-1, size.X, listH), th.Color("--border"))
	ds := op.Offset(image.Pt(0, listH)).Push(gtx.Ops)
	g.Constraints = layout.Exact(image.Pt(size.X, body.Y-listH))
	v.diff.Layout(g)
	ds.Pop()
	return layout.Dimensions{Size: size}
}

func (v *HistoryView) handle(gtx layout.Context) {
	if v.openTab.Clicked(gtx) {
		v.OpenSelected()
	}
	if v.cmp.Clicked(gtx) {
		v.CompareSelected()
	}
	for i := range v.rows {
		for {
			c, ok := v.rows[i].Update(gtx)
			if !ok {
				break
			}
			v.Select(i)
			gtx.Execute(key.FocusCmd{Tag: v})
			if c.NumClicks >= 2 {
				v.OpenSelected()
			}
		}
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: v},
			key.Filter{Focus: v, Name: key.NameUpArrow},
			key.Filter{Focus: v, Name: key.NameDownArrow},
			key.Filter{Focus: v, Name: key.NameReturn},
			key.Filter{Focus: v, Name: key.NameEnter},
			pointer.Filter{Target: v, Kinds: pointer.Scroll | pointer.Press, ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30}},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.FocusEvent:
			v.focused = e.Focus
		case key.Event:
			if e.State != key.Press {
				continue
			}
			switch e.Name {
			case key.NameUpArrow:
				v.Select(v.selected - 1)
			case key.NameDownArrow:
				v.Select(v.selected + 1)
			case key.NameReturn, key.NameEnter:
				v.OpenSelected()
			}
		case pointer.Event:
			switch e.Kind {
			case pointer.Scroll:
				// Rows of 22 dp: an X11 notch 3 rows, any other step its
				// own distance, the remainder kept for the next one.
				rowH := float32(max(1, gtx.Dp(22)))
				v.scrollAcc += wheel.Step(e.Scroll.Y, rowH, 3) / rowH
				d := int(v.scrollAcc)
				v.scrollAcc -= float32(d)
				v.scroll += d
			case pointer.Press:
				gtx.Execute(key.FocusCmd{Tag: v})
			}
		}
	}
}

// Focus asks for the keyboard focus (the list's).
func (v *HistoryView) Focus(gtx layout.Context) { gtx.Execute(key.FocusCmd{Tag: v}) }

func (v *HistoryView) toolbar(gtx layout.Context) {
	th := v.cfg.Theme
	h := gtx.Constraints.Max.Y
	count := ""
	if v.loaded && v.err == nil {
		count = CommitCount(len(v.commits))
	}
	has := len(v.commits) > 0
	items := []layout.Widget{
		func(gtx layout.Context) layout.Dimensions {
			return v.ui.label(gtx, "History of "+filepath.Base(v.path), th.Color("--fg"), unit.Sp(12), h)
		},
		func(gtx layout.Context) layout.Dimensions {
			return v.ui.label(gtx, count, th.Color("--fg-muted"), unit.Sp(12), h)
		},
	}
	if v.OnOpenDiff != nil {
		items = append(items,
			func(gtx layout.Context) layout.Dimensions { return v.ui.button(gtx, &v.openTab, "Open in tab", has, h) },
			func(gtx layout.Context) layout.Dimensions {
				return v.ui.button(gtx, &v.cmp, "Compare with current", has, h)
			},
		)
	}
	v.ui.toolbar(gtx, h, 2, items...)
}

func (v *HistoryView) layoutList(gtx layout.Context) {
	th := v.cfg.Theme
	size := gtx.Constraints.Max
	rowH := gtx.Dp(22)
	pad := gtx.Dp(2)
	visible := max(1, (size.Y-2*pad)/rowH)
	if v.reveal {
		v.scroll = min(v.scroll, v.selected)
		v.scroll = max(v.scroll, v.selected-visible+1)
		v.reveal = false
	}
	v.scroll = min(max(0, v.scroll), max(0, len(v.commits)-visible))
	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, v)
	area.Pop()
	gap := gtx.Dp(10)
	for i := v.scroll; i < len(v.commits) && i <= v.scroll+visible; i++ {
		c := v.commits[i]
		y := pad + (i-v.scroll)*rowH
		st := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(size.X, rowH))
		v.rows[i].Layout(g, func(gtx layout.Context) layout.Dimensions {
			switch {
			case i == v.selected:
				fill(gtx.Ops, image.Rect(0, 0, size.X, rowH), th.Color("--bg-active"))
				if v.focused {
					fill(gtx.Ops, image.Rect(0, 0, gtx.Dp(2), rowH), th.Color("--accent"))
				}
			case v.rows[i].Hovered():
				fill(gtx.Ops, image.Rect(0, 0, size.X, rowH), th.Color("--bg-hover"))
			}
			x := gtx.Dp(12)
			right := size.X - gtx.Dp(12)
			// Right-aligned columns: date (110 dp), author (140 dp).
			dateW, authW := gtx.Dp(110), gtx.Dp(140)
			col := func(x, w int, s string, c string, sp unit.Sp) int {
				st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
				g := gtx
				g.Constraints = layout.Constraints{Max: image.Pt(max(0, w), rowH)}
				d := v.ui.label(g, s, th.Color(c), sp, rowH)
				st.Pop()
				return d.Size.X
			}
			// The date is right-aligned in its column.
			{
				rec := op.Record(gtx.Ops)
				g := gtx
				g.Constraints = layout.Constraints{Max: image.Pt(dateW, rowH)}
				d := v.ui.label(g, FormatDateTime(c.Commit.Time), th.Color("--fg-muted"), unit.Sp(12), rowH)
				call := rec.Stop()
				st := op.Offset(image.Pt(right-d.Size.X, 0)).Push(gtx.Ops)
				call.Add(gtx.Ops)
				st.Pop()
			}
			right -= dateW + gap
			col(right-authW, authW, c.Commit.Author, "--fg-muted", unit.Sp(12))
			right -= authW + gap
			if k := KindLetter(c.Kind); k != "" {
				kc := "--git-modified"
				switch c.Kind {
				case git.Added:
					kc = "--git-added"
				case git.Deleted:
					kc = "--git-deleted"
				}
				w := gtx.Dp(14)
				col(right-w, w, k, kc, unit.Sp(11))
				right -= w + gap
			}
			// The hash in a fixed column (the web UI sets it in the code font).
			col(x, gtx.Dp(56), short(c.Commit.Hash), "--fg-faint", unit.Sp(11))
			x += gtx.Dp(56) + gap
			w := col(x, right-x, c.Commit.Subject, "--fg", unit.Sp(12))
			if c.Commit.Refs != "" && x+w+gap < right {
				col(x+w+gtx.Dp(6), right-x-w-gtx.Dp(6), c.Commit.Refs, "--accent", unit.Sp(11))
			}
			return layout.Dimensions{Size: image.Pt(size.X, rowH)}
		})
		st.Pop()
	}
}
