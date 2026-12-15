package diff

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/internal/git"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/hand"
)

// MergeView is the merge editor (MergeView.tsx): the conflicted file as git
// left it, editable, each conflict tinted (current --git-added, incoming
// --git-modified, base and markers --bg-raised) with an action bar on its
// opening marker: Accept Current, Accept Incoming, Accept Both, Both
// Incoming First. The result is written only on Save (Mod+S) or Mark as
// Resolved, both refusing to overwrite a file changed on disk unless the
// user confirms.
//
// The app-wide commands of store/mergeEditor.ts (next/previous conflict,
// accept at the cursor, save, mark resolved, with their Mod+Alt+… keys)
// call GoConflict, ResolveAtCursor, Save and MarkResolved.
type MergeView struct {
	// OnOpenDiff, if set, adds the "Δ Current" and "Δ Incoming" buttons:
	// what each side changed since the base, as a diff of stages :1 and
	// :2 or :3.
	OnOpenDiff func(Request)
	// OnResolved runs after Mark as Resolved staged the file (the web UI
	// refreshes the git status and closes the tab).
	OnResolved func()
	// OnDirty reports when the result becomes different from (or again the
	// same as) the file on disk.
	OnDirty func(dirty bool)

	cfg  Config
	src  MergeSource
	root string
	path string

	load  task[git.ConflictFile]
	data  *git.ConflictFile
	err   error
	ed    *editor.Editor
	saved string

	conflicts []Conflict
	dirty     bool
	write     task[writeResult]
	busy      bool
	notice    string
	noticeErr bool
	ask       *confirmation
	bars      []actionBar
	area      image.Point

	prev, next, save, resolve, dCur, dInc, yes, no widget.Clickable
	ui                                             ui
}

type actionBar struct{ b [4]widget.Clickable }

var actionLabels = [4]string{"Accept Current", "Accept Incoming", "Accept Both", "Both, Incoming First"}

type confirmation struct {
	msg, action string
	run         func()
}

type writeOp struct {
	resolve      bool
	text, expect string
	allowMarkers bool
	overwrite    bool
}

type writeResult struct {
	op  writeOp
	err error
}

// NewMergeView returns a merge editor for the conflicted file path
// (absolute) of the work tree at root, and starts loading it.
func NewMergeView(cfg Config, src MergeSource, root, path string) *MergeView {
	cfg = cfg.withDefaults()
	v := &MergeView{cfg: cfg, src: src, root: root, path: path, ui: ui{sh: cfg.Shaper, th: cfg.Theme}}
	v.ed = editor.New(editor.Config{Theme: cfg.Theme, Face: cfg.Face, Shaper: cfg.Shaper, Highlighter: highlighterFor(path)})
	v.load.start(cfg.invalidate(), func() (git.ConflictFile, error) { return src.Conflict(path) })
	return v
}

// Editor returns the result's editor.
func (v *MergeView) Editor() *editor.Editor { return v.ed }

// Conflicts returns the conflict blocks left in the result.
func (v *MergeView) Conflicts() []Conflict { return v.conflicts }

// Dirty reports whether the result differs from the file as last loaded or
// written.
func (v *MergeView) Dirty() bool { return v.dirty }

// Notice returns the last message for the user (the web UI's toasts) and
// whether it is an error.
func (v *MergeView) Notice() (string, bool) { return v.notice, v.noticeErr }

// Editable reports whether the file loaded and can be merged here (it
// exists in the work tree and is text).
func (v *MergeView) Editable() bool {
	return v.data != nil && v.data.Working.Exists && !v.data.Working.Binary
}

func (v *MergeView) rel() string { return Request{RepoRoot: v.root, Path: v.path}.Rel() }

// text returns the result with the file's own line endings.
func (v *MergeView) text() string {
	var sb strings.Builder
	_, _ = v.ed.Doc().Buffer().WriteTo(&sb)
	return sb.String()
}

func (v *MergeView) say(msg string, isErr bool) { v.notice, v.noticeErr = msg, isErr }

func (v *MergeView) cursorLine() int { return v.ed.Doc().PrimaryCursor().Head.Line }

// Position returns the number of conflicts and the index of the one the
// cursor is in (-1 outside them).
func (v *MergeView) Position() (total, index int) {
	return len(v.conflicts), ConflictAt(v.conflicts, v.cursorLine())
}

// GoConflict moves the cursor to the next (dir 1) or previous (-1)
// conflict, wrapping around.
func (v *MergeView) GoConflict(dir int) {
	if !v.Editable() {
		return
	}
	i := NextConflict(v.conflicts, v.cursorLine(), dir)
	if i < 0 {
		v.say("No conflicts left in this file", false)
		return
	}
	v.moveTo(v.conflicts[i].Open)
}

func (v *MergeView) moveTo(line int) {
	p := buffer.Pos{Line: line}
	v.ed.Doc().SetCursors([]buffer.Cursor{buffer.Caret(p)}, 0)
	if lh := v.ed.LineHeight(); lh > 0 && v.area.Y > 0 {
		v.ed.ScrollTo(float32(line)*lh - float32(v.area.Y)/2)
	} else {
		v.ed.RevealCursor()
	}
	v.ed.Focus()
}

// Resolve replaces conflict i by the lines how keeps, as one undoable edit,
// and puts the cursor where it was.
func (v *MergeView) Resolve(i int, how Resolution) {
	if !v.Editable() || i < 0 || i >= len(v.conflicts) {
		return
	}
	buf := v.ed.Doc().Buffer()
	c := v.conflicts[i]
	e := c.ReplaceEdit(buf, c.Text(buf).Resolved(how))
	if _, err := v.ed.Doc().Apply([]buffer.Edit{e}, buffer.EditOther); err != nil {
		v.say(err.Error(), true)
		return
	}
	v.ed.Refresh()
	v.afterEdit()
	v.moveTo(e.From.Line)
	v.ed.Doc().SetCursors([]buffer.Cursor{buffer.Caret(buf.Clamp(e.From))}, 0)
}

// ResolveAtCursor resolves the conflict at the cursor, else the next one.
func (v *MergeView) ResolveAtCursor(how Resolution) {
	if !v.Editable() {
		return
	}
	i := TargetConflict(v.conflicts, v.cursorLine())
	if i < 0 {
		v.say("No conflicts left in this file", false)
		return
	}
	v.Resolve(i, how)
}

// afterEdit re-reads the conflicts and the dirty state.
func (v *MergeView) afterEdit() {
	v.conflicts = FindConflicts(v.ed.Doc().Buffer())
	if d := v.text() != v.saved; d != v.dirty {
		v.dirty = d
		if v.OnDirty != nil {
			v.OnDirty(d)
		}
	}
}

// Save writes the result without staging it.
func (v *MergeView) Save() {
	if !v.Editable() || v.busy {
		return
	}
	v.startWrite(writeOp{text: v.text(), expect: v.saved})
}

// MarkResolved writes the result and stages it, asking first when conflict
// markers are left.
func (v *MergeView) MarkResolved() {
	if !v.Editable() || v.busy {
		return
	}
	op := writeOp{resolve: true, text: v.text(), expect: v.saved}
	if left := len(v.conflicts); left > 0 {
		s, has := "s", "have"
		if left == 1 {
			s, has = "", "has"
		}
		v.ask = &confirmation{
			msg:    itoa(left) + " conflict" + s + " in " + v.rel() + " still " + has + " markers. Save and stage the file with the markers anyway?",
			action: "Stage Anyway",
			run:    func() { op.allowMarkers = true; v.startWrite(op) },
		}
		return
	}
	v.startWrite(op)
}

func (v *MergeView) startWrite(op writeOp) {
	v.busy = true
	src, path := v.src, v.path
	v.write.start(v.cfg.invalidate(), func() (writeResult, error) {
		var err error
		if op.resolve {
			err = src.MarkResolved(path, op.text, op.expect, op.allowMarkers, op.overwrite)
		} else {
			err = src.SaveMergeResult(path, op.text, op.expect, op.overwrite)
		}
		return writeResult{op, err}, nil
	})
}

func (v *MergeView) takeWrite() {
	r, _, ok := v.write.take()
	if !ok {
		return
	}
	v.busy = false
	switch {
	case r.err == nil:
		v.saved = r.op.text
		v.afterEdit()
		if r.op.resolve {
			v.say(v.rel()+" marked as resolved", false)
			if v.OnResolved != nil {
				v.OnResolved()
			}
		}
	case ChangedOnDisk(r.err) && !r.op.overwrite:
		op := r.op
		v.ask = &confirmation{
			msg:    v.rel() + " changed on disk since the merge editor loaded it (an agent or another editor?). Overwrite it with the merge editor's version? Cancel keeps the file on disk; reopen the merge editor to load it.",
			action: "Overwrite",
			run:    func() { op.overwrite = true; v.startWrite(op) },
		}
	default:
		v.say(r.err.Error(), true)
	}
}

// FileChanged tells the view that the file on disk now holds content (an
// agent or a terminal changed it): without unsaved edits the result follows
// it, otherwise the edits are kept and the user is told (MergeView.tsx).
func (v *MergeView) FileChanged(content string) {
	if !v.Editable() || content == v.saved {
		return
	}
	if v.dirty {
		v.say(v.rel()+" changed on disk — you have unsaved edits in the merge editor", true)
		return
	}
	v.saved = content
	doc := v.ed.Doc()
	old := doc.Buffer().Text()
	from, to, ins, ok := MinimalChange(old, strings.ReplaceAll(content, "\r\n", "\n"))
	if ok {
		cs, prim := append([]buffer.Cursor(nil), doc.Cursors()...), doc.Primary()
		if _, err := doc.Apply([]buffer.Edit{{From: PosAt(old, from), To: PosAt(old, to), Text: ins}}, buffer.EditOther); err == nil {
			for i := range cs {
				cs[i] = buffer.Cursor{Anchor: doc.Buffer().Clamp(cs[i].Anchor), Head: doc.Buffer().Clamp(cs[i].Head), Goal: -1}
			}
			doc.SetCursors(cs, prim)
			v.ed.Refresh()
		}
	}
	v.afterEdit()
}

func (v *MergeView) takeLoad() {
	c, err, ok := v.load.take()
	if !ok {
		return
	}
	v.err = err
	if err != nil {
		return
	}
	v.data = &c
	if v.Editable() {
		v.saved = c.Working.Content
		v.ed.SetText(c.Working.Content)
		v.ed.Focus()
		v.afterEdit()
	}
}

// Layout handles this frame's events and draws the view.
func (v *MergeView) Layout(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Max
	th := v.cfg.Theme
	v.takeLoad()
	v.takeWrite()
	v.handle(gtx)
	fill(gtx.Ops, image.Rectangle{Max: size}, th.Color("--bg-editor"))
	if v.err != nil {
		v.ui.placeholder(gtx, v.err.Error(), th.Color("--danger"))
		return layout.Dimensions{Size: size}
	}
	if v.data == nil {
		v.ui.placeholder(gtx, "Loading…", th.Color("--fg-muted"))
		return layout.Dimensions{Size: size}
	}
	y := 0
	band := func(h int, w func(gtx layout.Context)) {
		st := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(size.X, h))
		w(g)
		st.Pop()
		y += h
	}
	band(gtx.Dp(32), v.toolbar)
	band(gtx.Dp(22), v.legend)
	if v.Editable() && (!v.data.Current.Exists || !v.data.Incoming.Exists) {
		band(gtx.Dp(22), func(gtx layout.Context) {
			side := "current (" + v.data.Sides.Current.Label + ")"
			if v.data.Current.Exists {
				side = "incoming (" + v.data.Sides.Incoming.Label + ")"
			}
			v.line(gtx, "Deleted in "+side+": Mark as Resolved keeps the file as shown here; to delete it instead, run git rm in a terminal.", th.Color("--fg"))
		})
	}
	if v.ask != nil {
		band(gtx.Dp(34), v.confirmBar)
	}
	if !v.Editable() {
		st := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
		v.ui.placeholder(gtx, notEditable(v.data), th.Color("--fg-muted"))
		st.Pop()
		return layout.Dimensions{Size: size}
	}
	v.area = image.Pt(size.X, max(0, size.Y-y))
	st := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
	g := gtx
	g.Constraints = layout.Exact(v.area)
	v.ed.Layout(g)
	if v.ed.Changed() {
		v.afterEdit()
	}
	v.overlay(g)
	st.Pop()
	return layout.Dimensions{Size: size}
}

func (v *MergeView) handle(gtx layout.Context) {
	if v.yes.Clicked(gtx) && v.ask != nil {
		run := v.ask.run
		v.ask = nil
		run()
	}
	if v.no.Clicked(gtx) {
		v.ask = nil
	}
	if v.prev.Clicked(gtx) {
		v.GoConflict(-1)
	}
	if v.next.Clicked(gtx) {
		v.GoConflict(1)
	}
	if v.save.Clicked(gtx) {
		v.Save()
	}
	if v.resolve.Clicked(gtx) {
		v.MarkResolved()
	}
	if v.OnOpenDiff != nil && v.data != nil {
		if v.dCur.Clicked(gtx) {
			v.OnOpenDiff(v.stageRequest(":2", "Current", v.data.Sides.Current))
		}
		if v.dInc.Clicked(gtx) {
			v.OnOpenDiff(v.stageRequest(":3", "Incoming", v.data.Sides.Incoming))
		}
	}
	for i := range v.bars {
		for k := range v.bars[i].b {
			if v.bars[i].b[k].Clicked(gtx) {
				v.Resolve(i, Resolution(k))
			}
		}
	}
	// Mod+S saves (MergeView.tsx binds it in the editor's keymap).
	for {
		ev, ok := gtx.Event(key.Filter{Focus: v.ed, Name: "S", Required: key.ModShortcut})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			v.Save()
		}
	}
}

// stageRequest is the diff of a side against the base (MergeView.tsx compare).
func (v *MergeView) stageRequest(rev, name string, side git.ConflictSide) Request {
	return Request{RepoRoot: v.root, Path: v.path, BasePath: v.path, BaseRev: ":1", Rev: rev,
		BaseLabel: "Base", Label: name + " (" + side.Label + ")"}
}

// notEditable says why the file can't be merged here (MergeView.tsx).
func notEditable(c *git.ConflictFile) string {
	if !c.Working.Exists {
		state := func(r git.Revision) string {
			if r.Exists {
				return "changed"
			}
			return "deleted"
		}
		return "This conflict is about the file itself, not its lines: " + state(c.Current) + " in current (" + c.Sides.Current.Label +
			"), " + state(c.Incoming) + " in incoming (" + c.Sides.Incoming.Label + "). Keep it with git add, or remove it with git rm, in a terminal or with the agent."
	}
	return "Binary or very large file: pick a side in a terminal (git checkout --ours or --theirs, then git add) or with the agent."
}

func (v *MergeView) toolbar(gtx layout.Context) {
	th := v.cfg.Theme
	h := gtx.Constraints.Max.Y
	s := v.data.Sides
	text := func(str string, c color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions { return v.ui.label(gtx, str, c, unit.Sp(12), h) }
	}
	tag := func(str, varName string, alpha uint8) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions { return v.tag(gtx, str, th.Color(varName), alpha, h) }
	}
	btn := func(c *widget.Clickable, str string, on bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions { return v.ui.button(gtx, c, str, on, h) }
	}
	items := []layout.Widget{
		text(v.rel(), th.Color("--fg")),
		tag("Current: "+s.Current.Label, "--git-added", 41),
		tag("Incoming: "+s.Incoming.Label, "--git-modified", 46),
	}
	grow := len(items)
	if v.Editable() {
		total, index := v.Position()
		items = append(items, btn(&v.prev, "‹", total > 0), text(ConflictCount(total, index), th.Color("--fg-muted")), btn(&v.next, "›", total > 0))
	}
	canCompare := v.OnOpenDiff != nil && v.data.Base.Exists && !v.data.Base.Binary
	if canCompare && v.data.Current.Exists {
		items = append(items, btn(&v.dCur, "Δ Current", true))
	}
	if canCompare && v.data.Incoming.Exists {
		items = append(items, btn(&v.dInc, "Δ Incoming", true))
	}
	if v.Editable() {
		items = append(items, btn(&v.save, "Save", true), btn(&v.resolve, "Mark as Resolved", !v.busy))
	}
	v.ui.toolbar(gtx, h, grow, items...)
}

// tag draws a label with a 3 dp left border in c over c at alpha (the web
// UI's .merge-side and .cm-merge-tag).
func (v *MergeView) tag(gtx layout.Context, s string, c color.NRGBA, alpha uint8, h int) layout.Dimensions {
	pad, bw := gtx.Dp(6), gtx.Dp(3)
	th := gtx.Dp(18)
	rec := op.Record(gtx.Ops)
	g := gtx
	g.Constraints.Max.X = max(0, g.Constraints.Max.X-2*pad-bw)
	d := v.ui.label(g, s, v.cfg.Theme.Color("--fg"), unit.Sp(11), th)
	call := rec.Stop()
	w := d.Size.X + 2*pad + bw
	y0 := max(0, (h-th)/2)
	fill(gtx.Ops, image.Rect(0, y0, w, y0+th), tint(mix(c, alpha), v.cfg.Theme.Color("--bg-editor")))
	fill(gtx.Ops, image.Rect(0, y0, bw, y0+th), c)
	st := op.Offset(image.Pt(bw+pad, y0)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
	return layout.Dimensions{Size: image.Pt(w, h)}
}

func (v *MergeView) line(gtx layout.Context, s string, c color.NRGBA) {
	size := gtx.Constraints.Max
	fill(gtx.Ops, image.Rect(0, size.Y-max(1, gtx.Dp(1)), size.X, size.Y), v.cfg.Theme.Color("--border"))
	st := op.Offset(image.Pt(gtx.Dp(12), 0)).Push(gtx.Ops)
	g := gtx
	g.Constraints.Max.X = max(0, size.X-gtx.Dp(24))
	v.ui.label(g, s, c, unit.Sp(11), size.Y)
	st.Pop()
}

// legend says what current and incoming are, and the last notice.
func (v *MergeView) legend(gtx layout.Context) {
	th := v.cfg.Theme
	s := v.data.Sides
	msg := "Current = " + s.Current.Detail + "    Incoming = " + s.Incoming.Detail
	v.line(gtx, msg, th.Color("--fg-muted"))
	if v.notice != "" {
		c := th.Color("--fg")
		if v.noticeErr {
			c = th.Color("--danger")
		}
		rec := op.Record(gtx.Ops)
		g := gtx
		g.Constraints.Max.X = gtx.Constraints.Max.X / 2
		d := v.ui.label(g, v.notice, c, unit.Sp(11), gtx.Constraints.Max.Y)
		call := rec.Stop()
		x := gtx.Constraints.Max.X - d.Size.X - gtx.Dp(12)
		fill(gtx.Ops, image.Rect(x-gtx.Dp(6), 0, gtx.Constraints.Max.X, gtx.Constraints.Max.Y-1), th.Color("--bg-editor"))
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
	}
}

// confirmBar asks the pending question (the web UI's confirm dialog).
func (v *MergeView) confirmBar(gtx layout.Context) {
	th := v.cfg.Theme
	h := gtx.Constraints.Max.Y
	defer func() { fill(gtx.Ops, image.Rect(0, 0, gtx.Dp(3), h), th.Color("--warn")) }()
	v.ui.bar(gtx, th.Color("--bg-raised"), h, 1,
		func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-gtx.Dp(200))
			return v.ui.label(gtx, v.ask.msg, th.Color("--fg"), unit.Sp(12), h)
		},
		func(gtx layout.Context) layout.Dimensions { return v.ui.button(gtx, &v.yes, v.ask.action, true, h) },
		func(gtx layout.Context) layout.Dimensions { return v.ui.button(gtx, &v.no, "Cancel", true, h) },
	)
}

// overlay tints the conflicts over the editor and draws their action bars.
//
// TODO: nativeui/editor has no line-decoration API, so the tints are drawn
// over the text (translucent, as the web UI's colours are) instead of
// under it, and the action bar sits on the opening marker's line instead of
// in a block of its own above it.
func (v *MergeView) overlay(gtx layout.Context) {
	lh := v.ed.LineHeight()
	if lh <= 0 {
		return
	}
	th := v.cfg.Theme
	ops := gtx.Ops
	w := float32(gtx.Constraints.Max.X - gtx.Dp(10)) // the editor's scrollbar stays clear
	hgt := float32(gtx.Constraints.Max.Y)
	top := v.ed.ScrollY()
	bg := th.Color("--bg-editor")
	raised := tint(mix(th.Color("--bg-raised"), 170), bg)
	cur, inc := tint(mix(th.Color("--git-added"), 31), bg), tint(mix(th.Color("--git-modified"), 36), bg)
	band := func(from, to int, c color.NRGBA) {
		y0, y1 := float32(from)*lh-top, float32(to)*lh-top
		if y1 < 0 || y0 > hgt || to <= from {
			return
		}
		fill(ops, rectF(0, y0, w, y1), c)
	}
	for len(v.bars) < len(v.conflicts) {
		v.bars = append(v.bars, actionBar{})
	}
	s := v.data.Sides
	for i, c := range v.conflicts {
		end := c.Sep
		if c.Base >= 0 {
			end = c.Base
			band(c.Base, c.Base+1, raised)
			band(c.Base+1, c.Sep, raised)
		}
		band(c.Open, c.Open+1, raised)
		band(c.Open+1, end, cur)
		band(c.Sep, c.Sep+1, raised)
		band(c.Sep+1, c.Close, inc)
		band(c.Close, c.Close+1, raised)
		if c.Base >= 0 {
			v.tagAt(gtx, c.Base, "Base", th.Color("--fg-muted"), 0, w)
		}
		v.tagAt(gtx, c.Close, "Incoming · "+s.Incoming.Label, th.Color("--git-modified"), 46, w)
		v.actionBar(gtx, i, c, w)
	}
}

func (v *MergeView) lineTop(line int) (int, bool) {
	lh := v.ed.LineHeight()
	y := float32(line)*lh - v.ed.ScrollY()
	return int(y + 0.5), y+lh > 0 && y < float32(v.area.Y)
}

// tagAt draws a tag right-aligned on line.
func (v *MergeView) tagAt(gtx layout.Context, line int, s string, c color.NRGBA, alpha uint8, right float32) {
	y, ok := v.lineTop(line)
	if !ok {
		return
	}
	h := int(v.ed.LineHeight())
	rec := op.Record(gtx.Ops)
	d := v.tag(gtx, s, c, alpha, h)
	call := rec.Stop()
	st := op.Offset(image.Pt(int(right)-d.Size.X-gtx.Dp(8), y)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
}

// actionBar draws conflict i's tag, position and buttons right-aligned on
// its opening marker line.
func (v *MergeView) actionBar(gtx layout.Context, i int, c Conflict, right float32) {
	y, ok := v.lineTop(c.Open)
	if !ok {
		return
	}
	th := v.cfg.Theme
	h := int(v.ed.LineHeight())
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(int(right), h)}
	rec := op.Record(gtx.Ops)
	x := 0
	place := func(d layout.Dimensions, call op.CallOp) {
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		x += d.Size.X + gtx.Dp(4)
	}
	{
		r := op.Record(gtx.Ops)
		d := v.tag(g, "Current · "+v.data.Sides.Current.Label, th.Color("--git-added"), 41, h)
		place(d, r.Stop())
	}
	{
		r := op.Record(gtx.Ops)
		d := v.ui.label(g, ConflictCount(len(v.conflicts), i), th.Color("--fg-muted"), unit.Sp(11), h)
		place(d, r.Stop())
	}
	for k := range actionLabels {
		r := op.Record(gtx.Ops)
		d := v.linkButton(g, &v.bars[i].b[k], actionLabels[k], h)
		place(d, r.Stop())
	}
	call := rec.Stop()
	x0 := max(0, int(right)-x-gtx.Dp(8))
	fill(gtx.Ops, image.Rect(x0-gtx.Dp(6), y, int(right), y+h), th.Color("--bg-raised"))
	fill(gtx.Ops, image.Rect(x0-gtx.Dp(6), y, x0-gtx.Dp(5), y+h), th.Color("--border"))
	st := op.Offset(image.Pt(x0, y)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
}

// linkButton is the action bar's text button (--accent, the web UI's
// button.link).
func (v *MergeView) linkButton(gtx layout.Context, c *widget.Clickable, s string, h int) layout.Dimensions {
	return hand.Layout(gtx, c, func(gtx layout.Context) layout.Dimensions {
		col := v.cfg.Theme.Color("--accent")
		if c.Hovered() {
			col = v.cfg.Theme.Color("--fg")
		}
		pad := gtx.Dp(4)
		st := op.Offset(image.Pt(pad, 0)).Push(gtx.Ops)
		d := v.ui.label(gtx, s, col, unit.Sp(11), h)
		st.Pop()
		return layout.Dimensions{Size: image.Pt(d.Size.X+2*pad, h)}
	})
}
