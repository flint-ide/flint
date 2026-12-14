package git

import (
	"image"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	igit "flint/internal/git"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The Commit panel (components/sidebar/CommitPanel.tsx and StashSection.tsx):
// a header with the repository (a switcher with several folders) and the
// remote actions, the branch line, the operation banner, the changes in
// groups with tick boxes, the stashes, and the commit box. The "Stash
// Changes" and "New worktree" forms, modal dialogs in the web UI, open at
// the top of this panel.

type (
	C = layout.Context
	D = layout.Dimensions
)

type rowKind uint8

const (
	rowRepo rowKind = iota
	rowRepoClean
	rowGroup
	rowFile
	rowNote
	rowStashes
	rowStash
	rowStashFile
)

// row is one line of the changes list.
type row struct {
	kind  rowKind
	key   string
	depth int
	sec   section
	g     group
	f     igit.FileChange
	stash igit.Stash
	text  string
}

// section is a repository the panel lists (CommitPanel.tsx Section).
type section struct {
	folder, root string
	status       igit.Status
}

// rowState is a row's widget state, kept by key between frames.
type rowState struct {
	click   gesture.Click
	hover   gesture.Hover
	hovered bool
	check   controls.Checkbox
	acts    [3]gesture.Click
}

type panel struct {
	a   *Area
	kit *controls.Kit

	list      widget.List
	rows      map[string]*rowState
	collapsed map[string]bool

	refresh, fetch, pull, push, stashBtn controls.IconButton
	repoSel                              controls.Select
	msg                                  controls.TextArea
	amend                                controls.Checkbox
	commit, commitPush                   controls.Button
	focusMsg                             bool

	stash *stashForm
	wt    *worktreeForm
}

func newPanel(a *Area) *panel {
	p := &panel{a: a, kit: controls.NewKit(a.s.Theme, a.s.UIShaper), rows: map[string]*rowState{}, collapsed: map[string]bool{}}
	p.list.Axis = layout.Vertical
	return p
}

// Focus puts the focus in the message box (git.commit).
func (p *panel) Focus() { p.focusMsg = true }

func (p *panel) state(key string) *rowState {
	st := p.rows[key]
	if st == nil {
		st = &rowState{}
		p.rows[key] = st
	}
	return st
}

// sections are the repositories listed: every one of the workspace with
// several, else the shown one.
func (p *panel) sections() []section {
	a := p.a
	if len(a.repos) > 1 {
		out := make([]section, len(a.repos))
		for i, r := range a.repos {
			st := r.status
			if r.root == a.root && a.status != nil {
				st = *a.status
			}
			out[i] = section{r.folder, r.root, st}
		}
		return out
	}
	if a.root != "" && a.status != nil {
		f := a.folder
		if f == "" {
			f = a.root
		}
		return []section{{f, a.root, *a.status}}
	}
	return nil
}

func (p *panel) labelOf(folder string) string {
	labels := shell.RootLabels(p.a.roots)
	for i, r := range p.a.roots {
		if r == folder && i < len(labels) {
			return labels[i]
		}
	}
	return baseName(folder)
}

// buildRows lists the rows to draw.
func (p *panel) buildRows() []row {
	a := p.a
	secs := p.sections()
	multi := len(a.repos) > 1
	var rows []row
	any := false
	for _, s := range secs {
		if len(s.status.Files) > 0 {
			any = true
		}
	}
	if !any && !multi {
		rows = append(rows, row{kind: rowNote, key: "note", text: "No changes."})
	}
	for _, s := range secs {
		depth := 0
		if multi {
			key := "repo:" + s.root
			rows = append(rows, row{kind: rowRepo, key: key, sec: s})
			if p.collapsed[key] {
				continue
			}
			if len(s.status.Files) == 0 {
				rows = append(rows, row{kind: rowRepoClean, key: key + ":clean", text: "No changes"})
				continue
			}
			depth = 1
		}
		for _, g := range groupsOf(&s.status) {
			key := s.root + ":" + g.key
			rows = append(rows, row{kind: rowGroup, key: key, depth: depth, sec: s, g: g})
			if p.collapsed[key] {
				continue
			}
			for _, f := range g.files {
				rows = append(rows, row{kind: rowFile, key: key + ":" + f.Path, depth: depth + 1, sec: s, g: g, f: f})
			}
		}
	}
	if a.isRepo && len(a.stashes) > 0 {
		rows = append(rows, row{kind: rowStashes, key: "stashes"})
		if !p.collapsed["stashes"] {
			for _, st := range a.stashes {
				rows = append(rows, row{kind: rowStash, key: "stash:" + st.Hash, depth: 1, stash: st})
				for _, f := range a.stashFiles[st.Hash] {
					rows = append(rows, row{kind: rowStashFile, key: "stash:" + st.Hash + ":" + f.Path, depth: 2, stash: st, f: f})
				}
			}
		}
	}
	return rows
}

func (p *panel) Layout(gtx C) D {
	a := p.a
	shell.FillMax(gtx, a.s.Color("--bg-sidebar"))
	multi := len(a.repos) > 1
	if !multi && (a.root == "" || !a.isRepo) {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(p.header),
			layout.Rigid(func(gtx C) D {
				return layout.UniformInset(10).Layout(gtx, func(gtx C) D { return p.text(gtx, "Not a git repository.", 13, "--fg-muted") })
			}))
	}
	rows := p.buildRows()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(p.header),
		layout.Rigid(p.branchLine),
		layout.Rigid(p.banner),
		layout.Rigid(func(gtx C) D {
			if p.stash != nil {
				return p.stash.layout(gtx, p)
			}
			if p.wt != nil {
				return p.wt.layout(gtx, p)
			}
			return D{}
		}),
		layout.Flexed(1, func(gtx C) D {
			return material.List(a.s.Mat, &p.list).Layout(gtx, len(rows), func(gtx C, i int) D { return p.row(gtx, rows[i]) })
		}),
		layout.Rigid(p.commitBox),
	)
}

// ---- header ----

func (p *panel) header(gtx C) D {
	a := p.a
	k := p.kit
	busy := a.busy != "" || !a.isRepo
	if p.refresh.Clicked() {
		a.RefreshAll()
	}
	if p.fetch.Clicked() {
		a.Remote("fetch")
	}
	if p.pull.Clicked() {
		a.UpdateProject()
	}
	if p.push.Clicked() {
		a.Remote("push")
	}
	if p.stashBtn.Clicked() {
		a.OpenStashForm()
	}
	if p.repoSel.Changed() && p.repoSel.Value != a.folder {
		a.Load(p.repoSel.Value)
	}
	button := func(b *controls.IconButton, icon, tip string, disabled bool) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			if b.Hovered() {
				a.s.Tooltip(tip)
			}
			return b.Layout(gtx, k, controls.IconButtonProps{Icon: icon, Variant: controls.Ghost, Size: controls.SM, Disabled: disabled})
		})
	}
	return layout.Inset{Left: 10, Right: 4, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				if len(a.roots) > 1 && a.folder != "" {
					return p.repoSwitcher(gtx)
				}
				return k.Text(gtx, "COMMIT", controls.TextStyle{Size: 11, Weight: font.SemiBold, Color: k.C("--fg-muted")})
			}),
			button(&p.refresh, "refresh", "Refresh", false),
			button(&p.fetch, "cloud", "Fetch", busy),
			button(&p.pull, "download", "Update repository (pull)", busy),
			button(&p.push, "upload", "Push ("+a.s.FormatKeys("Mod+Shift+K")+")", busy),
			button(&p.stashBtn, "save", "Stash changes…", busy),
		)
	})
}

// repoSwitcher picks the folder whose repository the panel shows
// (CommitPanel.tsx RepoSwitcher).
func (p *panel) repoSwitcher(gtx C) D {
	a := p.a
	labels := shell.RootLabels(a.roots)
	opts := make([]controls.Option, len(a.roots))
	for i, r := range a.roots {
		hint := "not a repository"
		if n, ok := a.counts[r]; ok {
			hint = itoa(n) + " change"
			if n != 1 {
				hint += "s"
			}
		}
		opts[i] = controls.Option{Value: r, Label: labels[i], Hint: hint}
	}
	p.repoSel.Value = a.folder
	return p.repoSel.Layout(gtx, p.kit, controls.SelectProps{Options: opts, Size: controls.SM})
}

func (p *panel) branchLine(gtx C) D {
	a := p.a
	if !a.isRepo || a.status == nil {
		return D{}
	}
	s := branchLine(*a.status)
	if len(a.repos) > 1 && a.folder != "" {
		s = p.labelOf(a.folder) + " · " + s
	}
	if a.busy != "" {
		s += " · " + a.busy + "…"
	}
	return layout.Inset{Left: 10, Right: 10, Bottom: 4}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return p.kit.Icon(gtx, "branch", 12, p.kit.C("--fg-muted")) }),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Flexed(1, func(gtx C) D { return p.text(gtx, s, 12, "--fg-muted") }))
	})
}

// banner says an operation is in progress (.git-banner).
func (p *panel) banner(gtx C) D {
	a := p.a
	if a.status == nil || a.status.Operation == "" || a.root == "" {
		return D{}
	}
	n := 0
	for _, f := range a.status.Files {
		if f.Kind == igit.Conflicted {
			n++
		}
	}
	s := capitalize(a.status.Operation) + " in progress"
	if n > 0 {
		s += " · " + itoa(n) + " conflict(s)"
	}
	return layout.Inset{Left: 10, Right: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		m := shell.Record(gtx, func(gtx C) D {
			return layout.Inset{Left: 10, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D { return p.text(gtx, s, 12, "--fg") })
		})
		sz := image.Pt(gtx.Constraints.Max.X, m.Dims.Size.Y)
		shell.FillRRect(gtx, a.s.Color("--accent-dim"), image.Rectangle{Max: sz}, gtx.Dp(6))
		m.Call.Add(gtx.Ops)
		return D{Size: sz}
	})
}

// ---- rows ----

const rowHeight = 24

func (p *panel) row(gtx C, r row) D {
	a := p.a
	st := p.state(r.key)
	h := gtx.Dp(rowHeight)
	w := gtx.Constraints.Max.X
	size := image.Pt(w, h)

	// Clicks on the row itself (the controls drawn on top take their own).
	for {
		e, ok := st.click.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindClick {
			p.rowClicked(r, e.NumClicks)
		}
	}
	if st.hovered {
		shell.Fill(gtx, a.s.Color("--bg-hover"), image.Rectangle{Max: size})
	}
	if r.kind == rowRepo && r.sec.root == a.root {
		shell.Fill(gtx, a.s.Color("--bg-raised"), image.Rectangle{Max: size})
		shell.Fill(gtx, a.s.Color("--accent"), image.Rect(0, 0, gtx.Dp(2), h))
	}
	func() {
		defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
		st.click.Add(gtx.Ops)
	}()

	g := gtx
	g.Constraints = layout.Exact(size)
	indent := unit.Dp(8 + 12*r.depth)
	layout.Inset{Left: indent, Right: 6}.Layout(g, func(gtx C) D {
		gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
		return p.rowContent(gtx, r, st)
	})

	// The hover tracker lets events through to the controls under it.
	func() {
		defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		st.hovered = st.hover.Update(gtx.Source)
		st.hover.Add(gtx.Ops)
	}()
	if st.hovered {
		if tip := p.rowTip(r); tip != "" {
			a.s.Tooltip(tip)
		}
	}
	return D{Size: size}
}

func (p *panel) rowTip(r row) string {
	switch r.kind {
	case rowFile, rowStashFile:
		if r.f.OrigPath != "" {
			return r.f.OrigPath + " → " + r.f.Path
		}
		return r.f.Path
	case rowStash:
		return stashTip(r.stash)
	case rowRepo:
		if r.sec.root == p.a.root {
			return r.sec.root + " (the toolbar and branch line act on this repository)"
		}
		return r.sec.root + "\nClick to make the toolbar act on this repository"
	}
	return ""
}

// rowClicked: a click (n = 2 for a double click) on a row.
func (p *panel) rowClicked(r row, n int) {
	a := p.a
	switch r.kind {
	case rowRepo:
		if r.sec.root != a.root {
			a.Load(r.sec.folder)
		} else {
			p.collapsed[r.key] = !p.collapsed[r.key]
		}
	case rowGroup, rowStashes:
		p.collapsed[r.key] = !p.collapsed[r.key]
	case rowFile:
		abs := joinRoot(r.sec.root, r.f.Path)
		switch {
		case n >= 2:
			a.openFile(abs)
		case r.f.Kind == igit.Conflicted:
			a.OpenMerge(r.sec.root, abs)
		default:
			base := abs
			if r.f.OrigPath != "" {
				base = joinRoot(r.sec.root, r.f.OrigPath)
			}
			a.OpenDiff(r.sec.root, abs, base)
		}
	case rowStash:
		a.ToggleStashFiles(r.stash.Hash)
	case rowStashFile:
		a.OpenStashFileDiff(r.stash.Hash, r.f)
	}
}

func (p *panel) rowContent(gtx C, r row, st *rowState) D {
	a := p.a
	k := p.kit
	switch r.kind {
	case rowNote, rowRepoClean:
		return center(gtx, func(gtx C) D { return p.text(gtx, r.text, 12, "--fg-muted") })
	case rowRepo:
		files := r.sec.status.Files
		var tickable []igit.FileChange
		for _, f := range files {
			if f.Kind != igit.Conflicted {
				tickable = append(tickable, f)
			}
		}
		badge := ""
		if len(files) > 0 {
			badge = itoa(len(files))
		}
		return p.line(gtx,
			p.twisty(!p.collapsed[r.key]),
			p.groupCheck(st, r.sec.root, tickable),
			p.label(p.labelOf(r.sec.folder), 13, "--fg", true),
			p.hint(branchLine(r.sec.status)),
			p.count(badge),
		)
	case rowGroup:
		var check layout.FlexChild
		if r.g.key != "conflicts" {
			check = p.groupCheck(st, r.sec.root, r.g.files)
		} else {
			check = layout.Rigid(func(gtx C) D { return D{} })
		}
		included := 0
		for _, f := range r.g.files {
			if a.sel.included(r.sec.root, f) {
				included++
			}
		}
		var acts layout.FlexChild = layout.Rigid(func(gtx C) D { return D{} })
		if r.g.key != "conflicts" && included > 0 {
			untracked := r.g.key == "untracked"
			plural := "s"
			if included == 1 {
				plural = ""
			}
			tip := "Rollback the " + itoa(included) + " ticked file" + plural + "…"
			if untracked {
				tip = "Delete the " + itoa(included) + " ticked unversioned file" + plural + "…"
			}
			sec, files := r.sec, r.g.files
			acts = p.action(st, 0, "undo", tip, a.busy != "", func() {
				var ticked []igit.FileChange
				for _, f := range files {
					if f.Kind != igit.Conflicted && a.sel.included(sec.root, f) {
						ticked = append(ticked, f)
					}
				}
				a.ConfirmRollback(sec.root, ticked)
			})
		}
		return p.line(gtx,
			p.twisty(!p.collapsed[r.key]),
			check,
			p.label(strings.ToUpper(r.g.title), 11, "--fg-muted", true),
			p.count(itoa(len(r.g.files))),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			acts,
		)
	case rowFile:
		f := r.f
		var check layout.FlexChild = layout.Rigid(func(gtx C) D { return D{} })
		if f.Kind != igit.Conflicted {
			st.check.Checked = a.sel.included(r.sec.root, f)
			sec := r.sec
			check = layout.Rigid(func(gtx C) D {
				d := layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D { return st.check.Layout(gtx, k, controls.CheckboxProps{}) })
				if st.check.Changed() {
					a.sel.toggle(sec.root, f)
				}
				return d
			})
		}
		children := []layout.FlexChild{
			check,
			p.kindBadge(kindLetter(f.Kind), kindColor(f.Kind)),
			p.label(baseName(f.Path), 13, kindColor(f.Kind), false),
			p.hint(dirOf(f.Path)),
		}
		if f.Conflicts > 0 {
			children = append(children, p.conflictCount(f.Conflicts))
		}
		children = append(children, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }))
		if st.hovered {
			abs := joinRoot(r.sec.root, f.Path)
			root := r.sec.root
			if f.Kind == igit.Conflicted {
				children = append(children, p.action(st, 0, "edit", "Resolve in the merge editor", false, func() { a.OpenMerge(root, abs) }))
			}
			children = append(children, p.action(st, 1, "external", "Open file", false, func() { a.openFile(abs) }))
			if f.Kind != igit.Conflicted {
				children = append(children, p.action(st, 2, "undo", "Rollback", false, func() { a.ConfirmRollback(root, []igit.FileChange{f}) }))
			}
		}
		return p.line(gtx, children...)
	case rowStashes:
		return p.line(gtx,
			p.twisty(!p.collapsed[r.key]),
			p.label("STASHES", 11, "--fg-muted", true),
			p.count(itoa(len(a.stashes))),
		)
	case rowStash:
		s := r.stash
		_, open := a.stashFiles[s.Hash]
		children := []layout.FlexChild{
			p.twisty(open),
			p.label(stashLabel(s.Message), 13, "--fg", false),
			p.hint(formatDateTime(s.Time)),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
		}
		if st.hovered {
			hash := s.Hash
			children = append(children,
				p.action(st, 0, "check", "Apply and keep the stash", a.stashBusy, func() { a.ApplyStash(hash) }),
				p.action(st, 1, "upload", "Apply and drop the stash (Pop)", a.stashBusy, func() { a.PopStash(hash) }),
				p.action(st, 2, "close", "Drop", a.stashBusy, func() { a.DropStash(hash) }))
		}
		return p.line(gtx, children...)
	case rowStashFile:
		f := r.f
		return p.line(gtx,
			p.kindBadge(stashKindLetter(f.Kind), kindColor(f.Kind)),
			p.label(baseName(f.Path), 13, kindColor(f.Kind), false),
			p.hint(dirOf(f.Path)),
		)
	}
	return D{}
}

// groupCheck is the tick box of a group or repository: all, some
// (indeterminate) or none of its files ticked.
func (p *panel) groupCheck(st *rowState, root string, files []igit.FileChange) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		if len(files) == 0 {
			return D{}
		}
		a := p.a
		included := 0
		for _, f := range files {
			if a.sel.included(root, f) {
				included++
			}
		}
		st.check.Checked = included == len(files)
		d := layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
			return st.check.Layout(gtx, p.kit, controls.CheckboxProps{Indeterminate: included > 0 && included < len(files)})
		})
		if st.check.Changed() {
			a.sel.setGroup(root, files, included != len(files))
		}
		return d
	})
}

func (p *panel) line(gtx C, children ...layout.FlexChild) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func (p *panel) text(gtx C, s string, size unit.Sp, colorVar string) D {
	return p.kit.Text(gtx, s, controls.TextStyle{Size: size, Color: p.a.s.Color(colorVar)})
}

func (p *panel) label(s string, size unit.Sp, colorVar string, bold bool) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		w := font.Normal
		if bold {
			w = font.SemiBold
		}
		return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
			return p.kit.Text(gtx, s, controls.TextStyle{Size: size, Weight: w, Color: p.a.s.Color(colorVar)})
		})
	})
}

func (p *panel) hint(s string) layout.FlexChild {
	return layout.Flexed(1, func(gtx C) D {
		if s == "" {
			return D{}
		}
		return p.text(gtx, s, 12, "--fg-faint")
	})
}

func (p *panel) count(s string) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		if s == "" {
			return D{}
		}
		return layout.Inset{Left: 2, Right: 4}.Layout(gtx, func(gtx C) D { return p.text(gtx, s, 11, "--fg-faint") })
	})
}

func (p *panel) kindBadge(letter, colorVar string) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Dp(14)
		gtx.Constraints.Max.X = gtx.Constraints.Min.X
		d := p.kit.Text(gtx, letter, controls.TextStyle{Size: 11, Weight: font.Bold, Mono: true, Color: p.a.s.Color(colorVar)})
		return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D { return D{Size: image.Pt(gtx.Dp(14), d.Size.Y)} })
	})
}

// conflictCount is the number of conflicts left in a file (.conflict-count).
func (p *panel) conflictCount(n int) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		m := shell.Record(gtx, func(gtx C) D {
			return layout.Inset{Left: 5, Right: 5}.Layout(gtx, func(gtx C) D { return p.text(gtx, itoa(n), 10, "--fg") })
		})
		c := p.a.s.Color("--git-deleted")
		c.A = 77
		shell.FillRRect(gtx, c, image.Rectangle{Max: m.Dims.Size}, gtx.Dp(8))
		m.Call.Add(gtx.Ops)
		return m.Dims
	})
}

// twisty is the open/closed triangle of a collapsible row.
func (p *panel) twisty(open bool) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		s := gtx.Dp(14)
		var path clip.Path
		path.Begin(gtx.Ops)
		f := float32(s)
		if open {
			path.MoveTo(f32.Pt(f*0.25, f*0.38))
			path.LineTo(f32.Pt(f*0.75, f*0.38))
			path.LineTo(f32.Pt(f*0.5, f*0.68))
		} else {
			path.MoveTo(f32.Pt(f*0.38, f*0.25))
			path.LineTo(f32.Pt(f*0.68, f*0.5))
			path.LineTo(f32.Pt(f*0.38, f*0.75))
		}
		path.Close()
		paint.FillShape(gtx.Ops, p.a.s.Color("--fg-muted"), clip.Outline{Path: path.End()}.Op())
		return D{Size: image.Pt(s+gtx.Dp(2), s)}
	})
}

// action is a small icon button of a row; it runs run when clicked.
func (p *panel) action(st *rowState, i int, icon, tip string, disabled bool, run func()) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		c := &st.acts[i]
		for {
			e, ok := c.Update(gtx.Source)
			if !ok {
				break
			}
			if e.Kind == gesture.KindClick && !disabled {
				run()
			}
		}
		s := gtx.Dp(20)
		box := image.Rectangle{Max: image.Pt(s, s)}
		if c.Hovered() && !disabled {
			shell.FillRRect(gtx, p.a.s.Color("--bg-active"), box, gtx.Dp(4))
			p.a.s.Tooltip(tip)
		}
		col := p.a.s.Color("--fg-muted")
		if disabled {
			col.A /= 3
		}
		o := op.Offset(image.Pt((s-gtx.Dp(14))/2, (s-gtx.Dp(14))/2)).Push(gtx.Ops)
		p.kit.Icon(gtx, icon, 14, col)
		o.Pop()
		func() {
			defer clip.Rect(box).Push(gtx.Ops).Pop()
			c.Add(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
		}()
		return D{Size: box.Max}
	})
}

func center(gtx C, w layout.Widget) D {
	return layout.W.Layout(gtx, w)
}

// ---- commit box ----

func (p *panel) commitBox(gtx C) D {
	a := p.a
	k := p.kit
	if a.messageSet {
		a.messageSet = false
		p.msg.SetText(a.message)
	}
	if p.focusMsg {
		p.focusMsg = false
		p.msg.Focus(gtx)
	}
	if p.msg.Changed() {
		a.message = p.msg.Text()
	}
	if _, ok := p.msg.Submitted(); ok {
		a.message = p.msg.Text()
		a.Commit(false)
	}
	// Alt with Mod+Enter commits and pushes.
	if p.msg.Focused(gtx) {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameReturn, Required: key.ModShortcut | key.ModAlt},
				key.Filter{Name: key.NameEnter, Required: key.ModShortcut | key.ModAlt})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				a.message = p.msg.Text()
				a.Commit(true)
			}
		}
	}
	p.amend.Checked = a.amend
	if p.commit.Clicked() {
		a.Commit(false)
	}
	if p.commitPush.Clicked() {
		a.Commit(true)
	}
	can := a.canCommit()
	n := len(a.selected())
	count := itoa(n) + " selected"
	if len(a.repos) > 1 {
		if a.amend {
			count += " (amend: this repo only)"
		} else if repos := p.reposTicked(); repos > 1 {
			count += " in " + itoa(repos) + " repos"
		}
	}
	commitLabel := "Commit"
	if a.busy == "commit" {
		commitLabel = "Committing…"
	}
	d := layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return p.msg.Layout(gtx, k, controls.TextAreaProps{Size: controls.SM, Placeholder: "Commit message", SubmitOnMod: true})
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := p.amend.Layout(gtx, k, controls.CheckboxProps{Label: "Amend"})
						if p.amend.Changed() {
							a.SetAmend(p.amend.Checked)
						}
						return d
					}),
					layout.Flexed(1, func(gtx C) D {
						return layout.E.Layout(gtx, func(gtx C) D { return p.text(gtx, count, 12, "--fg-muted") })
					}))
			}),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
					layout.Rigid(func(gtx C) D {
						if p.commit.Hovered() {
							a.s.Tooltip(a.s.FormatKeys("Mod+Enter"))
						}
						return p.commit.Layout(gtx, k, controls.ButtonProps{Label: commitLabel, Variant: controls.Primary, Size: controls.SM, Disabled: !can})
					}),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(func(gtx C) D {
						if p.commitPush.Hovered() {
							a.s.Tooltip(a.s.FormatKeys("Alt+Mod+Enter"))
						}
						return p.commitPush.Layout(gtx, k, controls.ButtonProps{Label: "Commit and Push", Variant: controls.Plain, Size: controls.SM, Disabled: !can})
					}),
				)
			}),
		)
	})
	shell.Fill(gtx, a.s.Color("--border"), image.Rect(0, 0, d.Size.X, max(gtx.Dp(1), 1)))
	return d
}

// reposTicked is the number of repositories with ticked files.
func (p *panel) reposTicked() int {
	n := 0
	for _, r := range p.a.repoStatuses() {
		if len(tickedIn(p.a.sel, r.root, r.status)) > 0 {
			n++
		}
	}
	return n
}
