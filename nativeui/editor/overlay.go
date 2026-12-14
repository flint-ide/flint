package editor

// Tooltips drawn over the text: the hover tooltip (diagnostics and the
// language server's hover text), signature help and the completion list.
// CodeMirror's .cm-tooltip: --bg-raised, a 1px --border, --fg. They are
// drawn with the editor's monospace face at its size (the web UI uses
// 12px monospace for hover and signature text).

import (
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"flint/nativeui/editor/buffer"
)

type color4 = color.NRGBA

// popSeg is a run of text in one colour; underline draws a line below it.
type popSeg struct {
	text      string
	c         color4
	underline bool
}

// popLine is one row of a tooltip. bar, if set, is drawn as a 5 px bar on
// the left (a diagnostic's severity); bg fills the row (selection).
type popLine struct {
	segs   []popSeg
	bar    color4
	bg     color4
	action int // index+1 of a diagnostic action button on this row
	sep    bool
}

// popupArea is a drawn tooltip's rectangle and what pointer events on it
// mean.
type popupArea struct {
	r    image.Rectangle
	kind int // popHover, popCompletion
	rows []image.Rectangle
	acts []func(key.Modifiers)
}

const (
	popHover = iota
	popCompletion
	popSignature
)

// Hover timing: @codemirror/view hoverTooltip's default (lint) and
// lib/lsp.ts's hoverTime for the language server.
const (
	lintHoverTime = 300 * time.Millisecond
	lspHoverTime  = 350 * time.Millisecond
)

type hoverState struct {
	tag      bool
	pending  bool
	pos      buffer.Pos
	gutter   int // the lint marker's line under the pointer, -1 if none
	since    time.Time
	at       f32.Point
	diags    []Diagnostic
	blame    string
	shown    bool
	asked    bool
	askedPos buffer.Pos
	text     string
	textPos  buffer.Pos
	over     bool // the pointer is over the tooltip
}

// HoverRenderer, when set, draws the language server's hover text (which
// is Markdown) in place of the plain text the editor draws; it gets the
// tooltip's maximum size as gtx.Constraints.Max and returns its size.
// nativeui/markdown is meant to plug in here.
type HoverRenderer func(gtx layout.Context, markdown string) layout.Dimensions

// stripFences removes Markdown code fences (lib/lsp.ts stripFences).
func stripFences(md string) string {
	var b strings.Builder
	for i := 0; i < len(md); {
		if strings.HasPrefix(md[i:], "```") {
			j := i + 3
			for j < len(md) && md[j] >= 'a' && md[j] <= 'z' {
				j++
			}
			if j < len(md) && md[j] == '\n' {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(md[i])
		i++
	}
	return strings.TrimSpace(b.String())
}

// pointerMoved tracks the pointer for hover tooltips and the blame column.
func (e *Editor) pointerMoved(gtx layout.Context, pe pointer.Event) {
	h := &e.hov
	e.gut.hoverLine = -1
	if pe.Position.X < e.gutterW {
		l := e.posAt(pe.Position).Line
		c := &e.cols
		switch {
		case c.blameW > 0 && pe.Position.X < c.blameX+c.blameW:
			if b, ok := e.BlameAt(l); ok {
				e.gut.hoverLine = l
				e.startHover(gtx, pe, buffer.Pos{Line: l}, -1, b.Tooltip)
				return
			}
		case c.marksW > 0 && pe.Position.X >= c.marksX && pe.Position.X < c.marksX+c.marksW:
			if m, ok := e.GutterMarkAt(l); ok && m.Tooltip != "" {
				e.startHover(gtx, pe, buffer.Pos{Line: l}, -1, m.Tooltip)
				return
			}
		case c.lintW > 0 && pe.Position.X >= c.lintX && len(e.diagnosticsOnLine(l)) > 0:
			e.startHover(gtx, pe, buffer.Pos{Line: l}, l, "")
			return
		}
		e.closeHover()
		return
	}
	p := e.posAt(pe.Position)
	// Only over the text itself, not past a line's end.
	sl := e.ls.line(e.lineText(p.Line))
	if pe.Position.X-e.textX() > sl.width+e.ls.cellW/2 || e.folds.hiddenLine(p.Line) {
		if !h.over {
			e.closeHover()
		}
		return
	}
	if h.shown && h.gutter < 0 && h.blame == "" && p == h.pos {
		return
	}
	if h.shown && !h.over {
		// Moving inside the hovered diagnostic keeps it.
		inside := false
		for _, d := range h.diags {
			inside = inside || (!p.Less(d.From) && !d.To.Less(p))
		}
		if !inside {
			e.closeHover()
		}
	}
	if !h.shown {
		e.startHover(gtx, pe, p, -1, "")
	}
}

func (e *Editor) startHover(gtx layout.Context, pe pointer.Event, p buffer.Pos, gutter int, blame string) {
	h := &e.hov
	if h.pending && h.pos == p && h.gutter == gutter {
		return
	}
	if h.shown && h.pos == p && h.gutter == gutter {
		return
	}
	e.closeHover()
	h.pending, h.pos, h.gutter, h.blame = true, p, gutter, blame
	h.since, h.at = gtx.Now, pe.Position
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(lintHoverTime)})
}

func (e *Editor) pointerLeft() {
	if !e.hov.over {
		e.closeHover()
	}
	e.gut.hoverLine = -1
}

// closeHover hides the hover tooltip and forgets a pending one.
func (e *Editor) closeHover() {
	h := &e.hov
	h.pending, h.shown, h.asked, h.text, h.diags, h.blame, h.over = false, false, false, "", nil, "", false
	h.gutter = -1
}

// hoverTick shows a pending tooltip once the pointer rested long enough.
func (e *Editor) hoverTick(gtx layout.Context) {
	h := &e.hov
	if !h.pending {
		return
	}
	el := gtx.Now.Sub(h.since)
	if el >= lintHoverTime && !h.shown {
		switch {
		case h.blame != "":
			h.shown = true
		case h.gutter >= 0:
			h.diags = e.diagnosticsOnLine(h.gutter)
			h.shown = len(h.diags) > 0
		default:
			h.diags = e.DiagnosticsAt(h.pos)
			h.shown = len(h.diags) > 0
		}
	}
	if el >= lspHoverTime && h.gutter < 0 && h.blame == "" {
		if !h.asked && e.Hooks.Hover != nil {
			h.asked, h.askedPos = true, h.pos
			e.Hooks.Hover(h.pos)
		}
		h.pending = false
		h.shown = h.shown || h.text != ""
		return
	}
	if el >= lintHoverTime && (h.gutter >= 0 || h.blame != "") {
		h.pending = false
		return
	}
	next := lintHoverTime
	if el >= lintHoverTime {
		next = lspHoverTime
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(next - el)})
}

// ShowHover answers Hooks.Hover: text (Markdown) for the position asked
// about. It is dropped if the pointer moved on meanwhile; "" shows nothing.
func (e *Editor) ShowHover(p buffer.Pos, text string) {
	h := &e.hov
	if !h.asked || h.askedPos != p || text == "" {
		return
	}
	h.text, h.textPos, h.shown = text, p, true
}

// HoverShown reports whether a hover tooltip is shown, and its text (the
// diagnostics' messages, then the hover text).
func (e *Editor) HoverShown() (string, bool) {
	h := &e.hov
	if !h.shown {
		return "", false
	}
	var parts []string
	for _, d := range h.diags {
		parts = append(parts, d.Message)
	}
	if h.blame != "" {
		parts = append(parts, h.blame)
	}
	if h.text != "" {
		parts = append(parts, stripFences(h.text))
	}
	return strings.Join(parts, "\n"), true
}

// PosRect returns the caret rectangle of p in the editor's coordinates
// (for placing a host's menu, as coordsAtPos does in lib/lsp.ts).
func (e *Editor) PosRect(p buffer.Pos) image.Rectangle {
	if e.ls == nil {
		return image.Rectangle{}
	}
	p = e.doc.Buffer().Clamp(p)
	x := e.textX() + e.ls.line(e.lineText(p.Line)).x(p.Col)
	y := e.lineTop(p.Line)
	return rectF(x, y, x+1, y+e.lineH)
}

// wrapText breaks s into lines of at most cols cells, at spaces when it
// can (white-space: pre-wrap).
func wrapText(s string, cols, tab int) []string {
	var out []string
	for _, line := range strings.Split(expandTabs(s, tab), "\n") {
		for {
			r := []rune(line)
			if len(r) <= cols || cols <= 0 {
				out = append(out, line)
				break
			}
			cut := cols
			for i := cols; i > cols/2; i-- {
				if r[i] == ' ' {
					cut = i + 1
					break
				}
			}
			out = append(out, string(r[:cut]))
			line = string(r[cut:])
		}
	}
	return out
}

// drawPopup draws lines in a tooltip box at (x, y) (its top-left corner),
// or with its bottom at y if above; it returns the box and each row's
// rectangle.
func (e *Editor) drawPopup(ops *op.Ops, lines []popLine, x, y float32, above bool, padX, padY float32, minW float32) (image.Rectangle, []image.Rectangle) {
	rowH := e.lineH
	w := minW
	for _, l := range lines {
		lw := float32(0)
		for _, s := range l.segs {
			lw += e.ls.line(s.text).width
		}
		if l.bar.A > 0 {
			lw += 8 * e.pxPerDp
		}
		w = max(w, lw)
	}
	bw, bh := w+2*padX, float32(len(lines))*rowH+2*padY
	if above {
		y -= bh
	}
	// Keep it inside the view.
	x = max(0, min(x, float32(e.size.X)-bw))
	y = max(0, min(y, float32(e.size.Y)-bh))
	box := rectF(x, y, x+bw, y+bh)
	fillRect(ops, box, e.th.Color("--border"))
	fillRect(ops, box.Inset(max(1, int(e.pxPerDp))), e.th.Color("--bg-raised"))
	rows := make([]image.Rectangle, len(lines))
	for i, l := range lines {
		ry := y + padY + float32(i)*rowH
		rows[i] = rectF(x+1, ry, x+bw-1, ry+rowH)
		if l.bg.A > 0 {
			fillRect(ops, rows[i], l.bg)
		}
		if l.sep {
			fillRect(ops, rectF(x+padX, ry, x+bw-padX, ry+max(1, e.pxPerDp)), e.th.Color("--border"))
		}
		tx := x + padX
		if l.bar.A > 0 {
			fillRect(ops, rectF(x+1, ry, x+1+5*e.pxPerDp, ry+rowH), l.bar)
			tx += 8 * e.pxPerDp
		}
		for _, s := range l.segs {
			sl := e.ls.line(s.text)
			e.drawGlyphRuns(ops, sl, nil, tx, ry, s.c)
			if s.underline {
				base := ry + e.baseline() + e.descent*0.6
				fillRect(ops, rectF(tx, base, tx+sl.width, base+max(1, e.pxPerDp)), s.c)
			}
			tx += sl.width
		}
	}
	return box, rows
}

// drawOverlays draws the tooltips, the inline suggestion's extra lines and
// registers their pointer areas.
func (e *Editor) drawOverlays(gtx layout.Context) {
	e.popups = e.popups[:0]
	e.drawGhostLines(gtx.Ops)
	e.drawSignature(gtx)
	e.drawHover(gtx)
	e.drawCompletion(gtx)
	for _, a := range e.popups {
		st := clip.Rect(a.r).Push(gtx.Ops)
		event.Op(gtx.Ops, &e.popTag[a.kind])
		pointer.CursorDefault.Add(gtx.Ops)
		st.Pop()
	}
}

func (e *Editor) drawHover(gtx layout.Context) {
	h := &e.hov
	if !h.shown {
		return
	}
	cols := int(560 * e.pxPerDp / e.ls.cellW)
	var lines []popLine
	var acts []func(key.Modifiers)
	fg, faint := e.th.Color("--fg"), e.th.Color("--fg-faint")
	for _, d := range h.diags {
		bar := e.severityColor(d.Severity)
		for _, s := range wrapText(d.Message, cols, e.tabWidth) {
			lines = append(lines, popLine{segs: []popSeg{{text: s, c: fg}}, bar: bar})
		}
		if d.Source != "" {
			lines = append(lines, popLine{segs: []popSeg{{text: d.Source, c: faint}}, bar: bar})
		}
		for _, a := range d.Actions {
			acts = append(acts, a.run)
			lines = append(lines, popLine{segs: []popSeg{{text: "[" + a.Name + "]", c: e.th.Color("--accent")}}, bar: bar, action: len(acts)})
		}
	}
	if h.blame != "" {
		for _, s := range wrapText(h.blame, cols, e.tabWidth) {
			lines = append(lines, popLine{segs: []popSeg{{text: s, c: fg}}})
		}
	}
	anchor := e.PosRect(h.pos)
	x, y := float32(anchor.Min.X), float32(anchor.Max.Y)
	if h.gutter >= 0 || h.blame != "" {
		x, y = h.at.X+8*e.pxPerDp, float32(anchor.Max.Y)
	}
	maxRows := int(320 * e.pxPerDp / e.lineH)
	if h.text != "" && e.HoverRenderer != nil {
		e.drawRenderedHover(gtx, lines, x, y)
		return
	}
	if h.text != "" {
		if len(lines) > 0 {
			lines = append(lines, popLine{sep: true})
		}
		for _, s := range wrapText(stripFences(h.text), cols, e.tabWidth) {
			lines = append(lines, popLine{segs: []popSeg{{text: s, c: fg}}})
		}
	}
	if len(lines) == 0 {
		return
	}
	if len(lines) > maxRows {
		lines = append(lines[:maxRows-1], popLine{segs: []popSeg{{text: "…", c: faint}}})
	}
	box, rows := e.drawPopup(gtx.Ops, lines, x, y, false, 10*e.pxPerDp, 6*e.pxPerDp, 0)
	area := popupArea{r: box, kind: popHover}
	for i, l := range lines {
		if l.action > 0 {
			area.rows = append(area.rows, rows[i])
			area.acts = append(area.acts, acts[l.action-1])
		}
	}
	e.popups = append(e.popups, area)
}

// drawRenderedHover draws the diagnostics as usual and the hover text with
// HoverRenderer, in one box.
func (e *Editor) drawRenderedHover(gtx layout.Context, lines []popLine, x, y float32) {
	padX, padY := 10*e.pxPerDp, 6*e.pxPerDp
	maxW, maxH := int(560*e.pxPerDp), int(320*e.pxPerDp)
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(maxW, maxH)}
	dims := e.HoverRenderer(g, e.hov.text)
	call := m.Stop()
	top := float32(len(lines)) * e.lineH
	w := max(float32(dims.Size.X), 0)
	for _, l := range lines {
		lw := float32(0)
		for _, s := range l.segs {
			lw += e.ls.line(s.text).width
		}
		w = max(w, lw+8*e.pxPerDp)
	}
	bw, bh := w+2*padX, top+float32(dims.Size.Y)+2*padY
	x = max(0, min(x, float32(e.size.X)-bw))
	y = max(0, min(y, float32(e.size.Y)-bh))
	box := rectF(x, y, x+bw, y+bh)
	if len(lines) > 0 {
		e.drawPopup(gtx.Ops, lines, x, y, false, padX, padY, w)
	} else {
		fillRect(gtx.Ops, box, e.th.Color("--border"))
		fillRect(gtx.Ops, box.Inset(max(1, int(e.pxPerDp))), e.th.Color("--bg-raised"))
	}
	if len(lines) > 0 {
		fillRect(gtx.Ops, rectF(x, y+top+2*padY-1, x+bw, y+bh), e.th.Color("--border"))
		fillRect(gtx.Ops, rectF(x+1, y+top+2*padY, x+bw-1, y+bh-1), e.th.Color("--bg-raised"))
	}
	st := op.Offset(image.Pt(int(x+padX), int(y+padY+top))).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
	e.popups = append(e.popups, popupArea{r: box, kind: popHover})
}

// handleOverlayPointer handles presses on the tooltips: completion rows
// accept, diagnostic action buttons run; the pointer over the hover tooltip
// keeps it open.
func (e *Editor) handleOverlayPointer(gtx layout.Context) {
	for kind := range e.popTag {
		var areas []popupArea
		for _, p := range e.popups {
			if p.kind == kind {
				areas = append(areas, p)
			}
		}
		tag := &e.popTag[kind]
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: tag, Kinds: pointer.Press | pointer.Enter | pointer.Leave | pointer.Scroll,
				ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30}})
			if !ok {
				break
			}
			pe, ok := ev.(pointer.Event)
			if !ok {
				continue
			}
			pt := image.Pt(int(pe.Position.X), int(pe.Position.Y))
			switch pe.Kind {
			case pointer.Enter:
				if kind == popHover {
					e.hov.over = true
				}
			case pointer.Leave:
				if kind == popHover {
					e.hov.over = false
					e.closeHover()
				}
			case pointer.Scroll:
				if kind == popCompletion {
					e.moveCompletion(int(sign32(pe.Scroll.Y)), false)
				}
			case pointer.Press:
				var a popupArea
				for _, ar := range areas {
					if pt.In(ar.r) {
						a = ar
					}
				}
				for j, r := range a.rows {
					if !pt.In(r) {
						continue
					}
					switch kind {
					case popCompletion:
						e.comp.selected = e.comp.first + j
						e.AcceptCompletion()
					case popHover:
						if j < len(a.acts) && a.acts[j] != nil {
							run := a.acts[j]
							e.closeHover()
							run(pe.Modifiers)
						}
					}
					break
				}
				gtx.Execute(key.FocusCmd{Tag: e})
			}
		}
	}
}

// definitionClick handles Ctrl+click (Cmd+click on macOS): go to
// definition (lib/lsp.ts mousedown with modKey).
func (e *Editor) definitionClick(pe pointer.Event) bool {
	if e.Hooks.Definition == nil || !pe.Modifiers.Contain(key.ModShortcut) || pe.Modifiers.Contain(key.ModAlt) {
		return false
	}
	if pe.Buttons != 0 && !pe.Buttons.Contain(pointer.ButtonPrimary) {
		return false
	}
	e.Hooks.Definition(e.posAt(pe.Position))
	return true
}

// lspKey handles lib/lsp.ts's keymap and lintKeymap. A binding whose hook
// is nil is off, and the key falls through.
func (e *Editor) lspKey(k key.Event) bool {
	m := k.Modifiers
	mod := key.ModShortcut
	h := &e.Hooks
	head := e.doc.PrimaryCursor().Head
	run := func(fn func(buffer.Pos)) bool {
		if fn == nil {
			return false
		}
		fn(head)
		return true
	}
	call := func(fn func()) bool {
		if fn == nil {
			return false
		}
		fn()
		return true
	}
	switch {
	case (k.Name == key.NameF6 && m == key.ModShift) || (k.Name == key.NameF2 && m == 0):
		return run(h.Rename)
	case (k.Name == key.NameReturn && m == key.ModAlt) || (k.Name == "." && m == mod):
		if h.CodeActions == nil {
			return false
		}
		f, t := e.doc.PrimaryCursor().Range()
		r := e.PosRect(t)
		h.CodeActions(f, t, f32.Pt(float32(r.Min.X), float32(r.Max.Y)+2*e.pxPerDp))
		return true
	case (k.Name == "L" && m == mod|key.ModAlt) || (k.Name == "F" && m == key.ModShift|key.ModAlt):
		return call(h.Format)
	case k.Name == "O" && m == key.ModShift|key.ModAlt:
		return call(h.OrganizeImports)
	case k.Name == "B" && m == mod|key.ModAlt:
		return run(h.Implementation)
	case k.Name == "B" && m == mod|key.ModShift:
		return run(h.TypeDefinition)
	case k.Name == key.NameF12 && m == mod:
		return call(h.Outline)
	case k.Name == key.NameSpace && m == mod|key.ModShift:
		if h.Signature == nil {
			return false
		}
		e.sig.askedAt, e.sig.asked = head, true
		h.Signature(head, true)
		return true
	case k.Name == "M" && m == mod|key.ModShift:
		return call(h.ProblemsPanel)
	case k.Name == key.NameF8 && m == 0:
		return e.NextDiagnostic()
	case k.Name == "L" && m == mod|key.ModAlt|key.ModShift:
		return call(h.FixProblemsWithAgent)
	case (k.Name == "B" && m == mod) || (k.Name == key.NameF12 && m == 0):
		return run(h.Definition)
	case (k.Name == key.NameF7 && m == key.ModAlt) || (k.Name == key.NameF12 && m == key.ModShift):
		return run(h.FindUsages)
	}
	return false
}
