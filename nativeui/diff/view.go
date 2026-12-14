package diff

import (
	"image"
	"image/color"
	"math"
	"strconv"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/editor"
	"flint/nativeui/theme"
)

// DiffView shows the diff of two versions of a file (DiffView.tsx): HEAD
// (or Request.BaseRev) against the working tree (or Request.Rev). Changed
// lines are tinted with --diff-del-bg / --diff-ins-bg and their changed
// words more strongly, the shorter side of a hunk is padded so unchanged
// lines stay level, long unchanged stretches are folded (click to expand),
// both sides scroll together, and F7 / Shift+F7 (or the toolbar arrows) go
// to the next / previous change.
type DiffView struct {
	// Mode is the layout; the toolbar button toggles it.
	Mode Mode
	// OnOpenFile, if set, adds an "Open file" button that calls it with
	// Request.Path.
	OnOpenFile func(path string)
	// HideToolbar leaves out the toolbar.
	HideToolbar bool

	cfg Config
	src DiffSource
	req Request
	has bool

	load   task[Sides]
	model  *Model
	note   string
	err    error
	hl     [2]*staticLines
	shown  Request // the request model is for
	loaded bool

	mono    *mono
	monoKey [2]float32
	pal     []color.NRGBA
	palFrom *theme.Theme
	ui      ui

	scrollY, scrollX float32
	widest           float32
	anchor           int // row of the change last navigated to; -1 none
	pending          int // row to bring into view at the next frame; -1 none
	body             image.Rectangle
	focused          bool
	hover            int // row under the pointer; -1 none

	prev, next, mode, open widget.Clickable
}

// NewDiffView returns an empty diff view; Open sets what it compares.
func NewDiffView(cfg Config, src DiffSource) *DiffView {
	cfg = cfg.withDefaults()
	return &DiffView{cfg: cfg, src: src, anchor: -1, pending: -1, hover: -1, ui: ui{sh: cfg.Shaper, th: cfg.Theme}}
}

// SetTheme replaces the theme.
func (v *DiffView) SetTheme(th *theme.Theme) {
	if th != nil {
		v.cfg.Theme, v.ui.th = th, th
	}
}

// Open loads the diff r asks for, on a background goroutine.
func (v *DiffView) Open(r Request) {
	v.req, v.has = r, true
	v.Reload()
}

// Request returns what the view compares.
func (v *DiffView) Request() Request { return v.req }

// Reload reads both sides again (after a save, a commit or a checkout;
// DiffView.tsx refetches on file changes and HEAD moves). The scroll
// position and expanded folds are kept when the request is the same.
func (v *DiffView) Reload() {
	if !v.has {
		return
	}
	src, r := v.src, v.req
	v.load.start(v.cfg.invalidate(), func() (Sides, error) { return Load(src, r) })
}

// Model returns the diff shown, or nil before it loaded (or for a note).
func (v *DiffView) Model() *Model { return v.model }

// Loading reports whether a load is under way.
func (v *DiffView) Loading() bool { return v.load.running() }

// Focus asks for the keyboard focus.
func (v *DiffView) Focus(gtx layout.Context) { gtx.Execute(key.FocusCmd{Tag: v}) }

// NextChange goes to the next (dir 1) or previous (-1) hunk, wrapping
// around, and returns its index (-1 without changes).
func (v *DiffView) NextChange(dir int) int {
	if v.model == nil {
		return -1
	}
	starts := v.model.HunkStarts(v.Mode)
	from := v.anchor
	if from < 0 || !v.rowVisible(from) {
		from = v.topRow()
		if dir < 0 {
			from++
		} else {
			from--
		}
	}
	h := NextHunk(starts, from, dir)
	if h >= 0 {
		v.anchor = starts[h]
		v.pending = starts[h]
	}
	return h
}

// CurrentChange returns the hunk last navigated to, or -1.
func (v *DiffView) CurrentChange() int {
	if v.model == nil {
		return -1
	}
	return HunkAt(v.model.Rows(v.Mode), v.anchor)
}

// SetMode switches the layout, keeping the top line in view.
func (v *DiffView) SetMode(m Mode) {
	if m == v.Mode || v.model == nil {
		v.Mode = m
		return
	}
	rows := v.model.Rows(v.Mode)
	top := v.topRow()
	side, line := SideB, 0
	if top < len(rows) {
		if r := rows[top]; r.B >= 0 {
			line = r.B
		} else {
			side, line = SideA, r.A
		}
	}
	h := v.CurrentChange()
	v.Mode = m
	v.anchor = -1
	if h >= 0 {
		v.anchor = v.model.HunkStarts(m)[h]
	}
	v.scrollY = float32(v.model.RowOfLine(m, side, line)) * v.lineH()
}

func (v *DiffView) lineH() float32 {
	if v.mono == nil {
		return 1
	}
	return v.mono.lineH
}

func (v *DiffView) topRow() int { return int(v.scrollY / v.lineH()) }

func (v *DiffView) rowVisible(r int) bool {
	y := float32(r)*v.lineH() - v.scrollY
	return y >= 0 && y < float32(v.body.Dy())
}

// ScrollY returns the vertical scroll offset in pixels.
func (v *DiffView) ScrollY() float32 { return v.scrollY }

func (v *DiffView) metrics(gtx layout.Context) {
	scale := max(gtx.Metric.PxPerDp, 0.01)
	px := v.cfg.monoSize() * scale
	if v.mono == nil || v.monoKey != [2]float32{px, scale} {
		v.mono = newMono(v.cfg.Shaper, v.cfg.Face.Font, px, editor.DefaultLineHeight)
		v.monoKey = [2]float32{px, scale}
	}
	if v.palFrom != v.cfg.Theme {
		v.pal, v.palFrom = palette(v.cfg.Theme), v.cfg.Theme
	}
}

func (v *DiffView) takeLoad() {
	s, err, ok := v.load.take()
	if !ok {
		return
	}
	v.loaded = true
	same := v.shown == v.req && v.model != nil
	v.err, v.note = err, s.Note
	if err != nil || s.Note != "" {
		v.model = nil
		return
	}
	old := v.model
	v.model = Compare(s.Base, s.Current, DefaultCollapse)
	hl := highlighterFor(v.req.Path)
	hlA := highlighterFor(v.req.BasePath)
	if v.req.BasePath == "" {
		hlA = highlighterFor(v.req.Path)
	}
	v.hl = [2]*staticLines{newStatic(v.model.A, hlA), newStatic(v.model.B, hl)}
	if same && len(old.Folds) == len(v.model.Folds) {
		for i := range old.Folds {
			if old.Expanded(i) {
				v.model.Expand(i)
			}
		}
	} else {
		v.scrollY, v.scrollX, v.anchor = 0, 0, -1
	}
	v.shown = v.req
}

// Layout handles this frame's events and draws the view, filling the
// constraints.
func (v *DiffView) Layout(gtx layout.Context) layout.Dimensions {
	size := gtx.Constraints.Max
	v.metrics(gtx)
	v.takeLoad()
	v.handleButtons(gtx)
	v.handleInput(gtx)

	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	fill(gtx.Ops, image.Rectangle{Max: size}, v.cfg.Theme.Color("--bg-editor"))
	top := 0
	if !v.HideToolbar {
		top = gtx.Dp(32)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(size.X, top))
		v.toolbar(g)
	}
	v.body = image.Rect(0, top, size.X, size.Y)
	st := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
	g := gtx
	g.Constraints = layout.Exact(v.body.Size())
	v.layoutBody(g)
	st.Pop()
	return layout.Dimensions{Size: size}
}

func (v *DiffView) handleButtons(gtx layout.Context) {
	if v.prev.Clicked(gtx) {
		v.NextChange(-1)
	}
	if v.next.Clicked(gtx) {
		v.NextChange(1)
	}
	if v.mode.Clicked(gtx) {
		v.SetMode(1 - v.Mode)
	}
	if v.open.Clicked(gtx) && v.OnOpenFile != nil {
		v.OnOpenFile(v.req.Path)
	}
}

func (v *DiffView) handleInput(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: v},
			key.Filter{Focus: v, Name: key.NameUpArrow},
			key.Filter{Focus: v, Name: key.NameDownArrow},
			key.Filter{Focus: v, Name: key.NameLeftArrow},
			key.Filter{Focus: v, Name: key.NameRightArrow},
			key.Filter{Focus: v, Name: key.NamePageUp},
			key.Filter{Focus: v, Name: key.NamePageDown},
			key.Filter{Focus: v, Name: key.NameHome, Optional: key.ModShortcut},
			key.Filter{Focus: v, Name: key.NameEnd, Optional: key.ModShortcut},
			key.Filter{Focus: v, Name: key.NameF7, Optional: key.ModShift},
			pointer.Filter{Target: v, Kinds: pointer.Press | pointer.Scroll | pointer.Move | pointer.Leave,
				ScrollX: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
				ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30}},
		)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.FocusEvent:
			v.focused = e.Focus
		case key.Event:
			if e.State == key.Press {
				v.key(e)
			}
		case pointer.Event:
			v.pointer(gtx, e)
		}
	}
}

func (v *DiffView) key(e key.Event) {
	lh := v.lineH()
	page := max(lh, float32(v.body.Dy())-2*lh)
	switch e.Name {
	case key.NameUpArrow:
		v.scrollY -= lh
	case key.NameDownArrow:
		v.scrollY += lh
	case key.NameLeftArrow:
		v.scrollX -= 6 * v.mono.cellW
	case key.NameRightArrow:
		v.scrollX += 6 * v.mono.cellW
	case key.NamePageUp:
		v.scrollY -= page
	case key.NamePageDown:
		v.scrollY += page
	case key.NameHome:
		v.scrollY = 0
	case key.NameEnd:
		v.scrollY = 1e12
	case key.NameF7:
		if e.Modifiers.Contain(key.ModShift) {
			v.NextChange(-1)
		} else {
			v.NextChange(1)
		}
	}
}

func (v *DiffView) pointer(gtx layout.Context, e pointer.Event) {
	row := -1
	if v.model != nil {
		if r := int((e.Position.Y + v.scrollY) / v.lineH()); r >= 0 && r < len(v.model.Rows(v.Mode)) {
			row = r
		}
	}
	switch e.Kind {
	case pointer.Scroll:
		dx, dy := e.Scroll.X, e.Scroll.Y
		if e.Modifiers.Contain(key.ModShift) && dx == 0 {
			dx, dy = dy, 0
		}
		// As the editor does: X11 reports a wheel notch as a small step.
		if dy != 0 && abs32(dy) < v.lineH() {
			dy = sign32(dy) * 3 * v.lineH()
		}
		if dx != 0 && v.mono != nil && abs32(dx) < v.mono.cellW {
			dx = sign32(dx) * 6 * v.mono.cellW
		}
		v.scrollY += dy
		v.scrollX += dx
	case pointer.Press:
		gtx.Execute(key.FocusCmd{Tag: v})
		if row >= 0 {
			if r := v.model.Rows(v.Mode)[row]; r.Kind == RowFold {
				v.model.Expand(r.Fold)
			}
		}
	case pointer.Move:
		v.hover = row
	case pointer.Leave:
		v.hover = -1
	}
}

func abs32(f float32) float32 { return float32(math.Abs(float64(f))) }

func sign32(f float32) float32 {
	if f < 0 {
		return -1
	}
	return 1
}

func (v *DiffView) toolbar(gtx layout.Context) {
	th := v.cfg.Theme
	h := gtx.Constraints.Max.Y
	base, cur := v.req.Labels()
	muted, fg := th.Color("--fg-muted"), th.Color("--fg")
	text := func(s string, c color.NRGBA) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions { return v.ui.label(gtx, s, c, unit.Sp(12), h) }
	}
	total := 0
	if v.model != nil {
		total = len(v.model.Hunks)
	}
	items := []layout.Widget{text(base, muted), text(v.req.Rel(), fg), text(cur, muted)}
	grow := len(items)
	items = append(items,
		func(gtx layout.Context) layout.Dimensions {
			return v.ui.button(gtx, &v.prev, "↑ Prev", total > 0, h)
		},
		text(changeCount(total, v.CurrentChange()), muted),
		func(gtx layout.Context) layout.Dimensions {
			return v.ui.button(gtx, &v.next, "↓ Next", total > 0, h)
		},
		func(gtx layout.Context) layout.Dimensions {
			label := "Unified"
			if v.Mode == Unified {
				label = "Side by side"
			}
			return v.ui.button(gtx, &v.mode, label, v.model != nil, h)
		},
	)
	if v.OnOpenFile != nil {
		items = append(items, func(gtx layout.Context) layout.Dimensions {
			return v.ui.button(gtx, &v.open, "Open file", true, h)
		})
	}
	v.ui.toolbar(gtx, h, grow, items...)
}

// changeCount is the toolbar's change position.
func changeCount(total, index int) string {
	switch {
	case total == 0:
		return "No changes"
	case index >= 0:
		return "Change " + strconv.Itoa(index+1) + " of " + strconv.Itoa(total)
	case total == 1:
		return "1 change"
	default:
		return strconv.Itoa(total) + " changes"
	}
}

// colours is the palette of one frame.
type colours struct {
	del, ins, delText, insText, raised, border, faint, muted, fg color.NRGBA
}

func (v *DiffView) colours() colours {
	th := v.cfg.Theme
	bg := th.Color("--bg-editor")
	delBg, insBg := th.Color("--diff-del-bg"), th.Color("--diff-ins-bg")
	del, ins := over(bg, delBg), over(bg, insBg)
	return colours{
		del: del, ins: ins,
		// The web UI's --diff-del-text / --diff-ins-text aren't theme
		// variables; three times the line tint's alpha matches their
		// default alphas within 0.05.
		delText: over(del, withAlpha(delBg, 3)), insText: over(ins, withAlpha(insBg, 3)),
		raised: th.Color("--bg-raised"), border: th.Color("--border"),
		faint: th.Color("--fg-faint"), muted: th.Color("--fg-muted"), fg: th.Color("--fg"),
	}
}

func (v *DiffView) layoutBody(gtx layout.Context) {
	th := v.cfg.Theme
	size := gtx.Constraints.Max
	ops := gtx.Ops
	defer clip.Rect(image.Rectangle{Max: size}).Push(ops).Pop()
	event.Op(ops, v)

	switch {
	case v.err != nil:
		v.ui.placeholder(gtx, v.err.Error(), th.Color("--danger"))
		return
	case v.note != "":
		v.ui.placeholder(gtx, v.note, th.Color("--fg-muted"))
		return
	case v.model == nil:
		if v.has {
			v.ui.placeholder(gtx, "Loading…", th.Color("--fg-muted"))
		}
		return
	}

	m := v.model
	rows := m.Rows(v.Mode)
	lh := v.mono.lineH
	if v.pending >= 0 {
		v.scrollY = float32(v.pending)*lh - float32(size.Y)/3
		v.pending = -1
	}
	v.scrollY = min(max(0, v.scrollY), max(0, float32(len(rows))*lh-float32(size.Y)+lh))
	first := max(0, int(v.scrollY/lh))
	last := min(len(rows)-1, first+int(float32(size.Y)/lh)+1)

	maxA, maxB := -1, -1
	for _, r := range rows[first : last+1] {
		maxA, maxB = max(maxA, r.A), max(maxB, r.B)
		if r.Kind == RowFold {
			maxA = max(maxA, r.A+m.Folds[r.Fold].Lines)
		}
	}
	v.hl[SideA].hl.Update(min(maxA, len(m.A)-1))
	v.hl[SideB].hl.Update(min(maxB, len(m.B)-1))

	c := v.colours()
	sbW := float32(gtx.Dp(10))
	scale := gtx.Metric.PxPerDp
	digits := len(strconv.Itoa(max(len(m.A), len(m.B), 10)))
	cell := v.mono.cellW
	pad := float32(math.Round(float64(8 * scale)))
	width := float32(size.X) - sbW
	v.widest = 0

	if v.Mode == SideBySide {
		half := float32(math.Floor(float64(width / 2)))
		gutter := float32(math.Round(float64(float32(digits+2) * cell)))
		for s, x0 := range [2]float32{0, half + 1} {
			side := Side(s)
			x1 := x0 + half - 1
			if side == SideB {
				x1 = width
			}
			for i := first; i <= last; i++ {
				v.drawRow(ops, rows[i], i, side, x0, x1, gutter, pad, c, scale)
			}
		}
		fill(ops, rectF(half, 0, half+1, float32(size.Y)), c.border)
	} else {
		gutter := float32(math.Round(float64(float32(2*digits+5) * cell)))
		for i := first; i <= last; i++ {
			v.drawUnified(ops, rows[i], i, width, gutter, digits, pad, c, scale)
		}
	}
	v.scrollX = min(max(0, v.scrollX), max(0, v.widest-width/3))
	v.drawOverview(ops, rows, size, sbW)
}

// drawRow draws one side of a side-by-side row between x0 and x1.
func (v *DiffView) drawRow(ops *op.Ops, r Row, i int, side Side, x0, x1, gutter, pad float32, c colours, scale float32) {
	m := v.model
	lh := v.mono.lineH
	y := float32(i)*lh - v.scrollY
	if r.Kind == RowFold {
		v.drawFold(ops, r, i, x0, x1, y, gutter+pad)
		return
	}
	line := r.A
	bg, word := c.del, c.delText
	if side == SideB {
		line, bg, word = r.B, c.ins, c.insText
	}
	if line < 0 {
		hatch(ops, rectF(x0, y, x1, y+lh), c.raised, scale)
		return
	}
	tx := x0 + gutter + pad - v.scrollX
	if r.Kind == RowChanged {
		fill(ops, rectF(x0, y, x1, y+lh), bg)
	}
	lines := m.A
	if side == SideB {
		lines = m.B
	}
	sl := v.mono.line(lines[line])
	v.widest = max(v.widest, sl.width)
	st := clip.Rect(rectF(x0+gutter, y, x1, y+lh)).Push(ops)
	for _, w := range m.Inline(side, line) {
		fill(ops, rectF(tx+sl.x(w.From), y, tx+sl.x(w.To), y+lh), word)
	}
	v.mono.draw(ops, sl, v.hl[side].hl.Spans(line), v.pal, color.NRGBA{}, tx, y)
	st.Pop()
	v.number(ops, line, x0+gutter-v.mono.cellW, y, c.faint)
}

// number draws a 1-based line number right-aligned at x.
func (v *DiffView) number(ops *op.Ops, line int, x, y float32, col color.NRGBA) {
	sl := v.mono.line(strconv.Itoa(line + 1))
	v.mono.draw(ops, sl, nil, nil, col, float32(math.Round(float64(x-sl.width))), y)
}

func (v *DiffView) drawFold(ops *op.Ops, r Row, i int, x0, x1, y, tx float32) {
	lh := v.mono.lineH
	th := v.cfg.Theme
	fill(ops, rectF(x0, y, x1, y+lh), th.Color("--bg-raised"))
	col := th.Color("--fg-muted")
	if v.hover == i {
		col = th.Color("--fg")
	}
	// The web UI writes "⦚ N unchanged lines" in the UI font; Go Mono has
	// no ⦚, so ↕, and the code font (one row high).
	label := "↕ " + strconv.Itoa(v.model.Folds[r.Fold].Lines) + " unchanged lines"
	st := clip.Rect(rectF(x0, y, x1, y+lh)).Push(ops)
	v.mono.draw(ops, v.mono.line(label), nil, nil, col, x0+tx, y)
	st.Pop()
}

func (v *DiffView) drawUnified(ops *op.Ops, r Row, i int, width, gutter float32, digits int, pad float32, c colours, scale float32) {
	m := v.model
	lh := v.mono.lineH
	y := float32(i)*lh - v.scrollY
	if r.Kind == RowFold {
		v.drawFold(ops, r, i, 0, width, y, gutter+pad)
		return
	}
	side, line := SideB, r.B
	bg, word := c.ins, c.insText
	if r.B < 0 {
		side, line, bg, word = SideA, r.A, c.del, c.delText
	}
	if r.Kind == RowChanged {
		fill(ops, rectF(0, y, width, y+lh), bg)
	}
	cell := v.mono.cellW
	if r.A >= 0 {
		v.number(ops, r.A, float32(digits+1)*cell, y, c.faint)
	}
	if r.B >= 0 {
		v.number(ops, r.B, float32(2*digits+2)*cell, y, c.faint)
	}
	if r.Kind == RowChanged {
		sign, col := "+", v.cfg.Theme.Color("--git-added")
		if side == SideA {
			sign, col = "−", v.cfg.Theme.Color("--git-deleted")
		}
		v.mono.draw(ops, v.mono.line(sign), nil, nil, col, float32(2*digits+3)*cell, y)
	}
	lines := m.A
	if side == SideB {
		lines = m.B
	}
	sl := v.mono.line(lines[line])
	v.widest = max(v.widest, sl.width)
	tx := gutter + pad - v.scrollX
	st := clip.Rect(rectF(gutter, y, width, y+lh)).Push(ops)
	for _, w := range m.Inline(side, line) {
		fill(ops, rectF(tx+sl.x(w.From), y, tx+sl.x(w.To), y+lh), word)
	}
	v.mono.draw(ops, sl, v.hl[side].hl.Spans(line), v.pal, color.NRGBA{}, tx, y)
	st.Pop()
}

// drawOverview draws the scrollbar strip: a mark per change in its
// --git-* colour and the visible part as a thumb.
func (v *DiffView) drawOverview(ops *op.Ops, rows []Row, size image.Point, sbW float32) {
	th := v.cfg.Theme
	n := float32(max(1, len(rows)))
	h := float32(size.Y)
	x0, x1 := float32(size.X)-sbW, float32(size.X)
	starts := v.model.HunkStarts(v.Mode)
	for i, hk := range v.model.Hunks {
		col := th.Color("--git-modified")
		switch {
		case hk.FromA == hk.ToA:
			col = th.Color("--git-added")
		case hk.FromB == hk.ToB:
			col = th.Color("--git-deleted")
		}
		end := starts[i] + max(hk.ToA-hk.FromA, hk.ToB-hk.FromB)
		if v.Mode == Unified {
			end = starts[i] + hk.ToA - hk.FromA + hk.ToB - hk.FromB
		}
		y0 := float32(starts[i]) / n * h
		y1 := max(y0+2, float32(end)/n*h)
		fill(ops, rectF(x0+2, y0, x1-2, y1), col)
	}
	total := n * v.mono.lineH
	if total > h {
		t0 := v.scrollY / total * h
		t1 := (v.scrollY + h) / total * h
		fill(ops, rectF(x0, t0, x1, t1), tint(mix(th.Color("--fg-faint"), 110), th.Color("--bg-editor")))
	}
}
