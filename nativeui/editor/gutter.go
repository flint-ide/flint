package editor

// The gutter, left to right as CodeMirror orders the web editor's gutters
// (FileView.tsx: blameGutter is Prec.highest, then baseExtensions'
// lineNumbers and foldGutter, then breakpointGutter, gitGutter and the
// language server's lintGutter):
//
//	blame | line numbers | fold | breakpoints | git changes | marks | diagnostics
//
// Each column is fed by the host: SetBlame (components/editor/useBlame.ts),
// SetBreakpoints and SetPausedLine (lib/breakpointGutter.ts), SetGitMarks
// (lib/gitGutter.ts, which gets its marks from Go's Diff.Marks) and
// SetDiagnostics (diagnostics.go). Marks follow edits as CodeMirror maps
// them: a mark on a line that an edit removed moves to where the edit was.

import (
	"image"
	"math"
	"slices"
	"strconv"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"flint/nativeui/editor/buffer"
)

// BlameEntry is one line's annotation (lib/blame.ts blameLabel and
// blameTooltip compute these from a commit).
type BlameEntry struct {
	Label       string // "abc1234 Ann 2024-05-01", shown in the column
	Tooltip     string // shown on hover
	Uncommitted bool   // drawn in --fg-faint
}

// LineChange is a git change mark's kind (lib/gitGutter.ts LineChange).
type LineChange uint8

const (
	LineAdded LineChange = iota
	LineModified
	LineDeleted
)

// GitMark marks a line (0-based) as changed against the git baseline.
type GitMark struct {
	Line int
	Kind LineChange
}

type gutterState struct {
	blame       []BlameEntry // per line; nil: column hidden
	bpOn        bool
	breakpoints []int // sorted, 0-based
	paused      int   // the paused program's line, -1 for none
	git         []GitMark
	gitOn       bool
	hoverLine   int                     // the blame entry under the pointer, -1 for none
	marks       map[string][]GutterMark // by owner, sorted by line (marks.go)
}

type gutterCols struct {
	blameX, blameW float32
	numX, numW     float32
	foldX, foldW   float32
	bpX, bpW       float32
	gitX, gitW     float32
	marksX, marksW float32
	lintX, lintW   float32
}

// mapLine moves line l through an edit as CodeMirror maps a point at the
// line's start: lines before are kept, lines after shift, and lines inside
// the replaced range stay or collapse onto its last new line.
func mapLine(l int, c buffer.Change) int {
	switch {
	case l < c.Line:
		return l
	case l >= c.Line+c.Old:
		return l + c.New - c.Old
	}
	return min(l, c.Line+max(c.New, 1)-1)
}

func (g *gutterState) edited(changes []buffer.Change) (bpMoved bool) {
	before := len(g.breakpoints)
	for _, c := range changes {
		if g.blame != nil && c.Old != c.New {
			// New lines stay blank until the next blame (lib/blameGutter.ts).
			nb := make([]BlameEntry, len(g.blame)+c.New-c.Old)
			for l, b := range g.blame {
				if l > c.Line && l < c.Line+c.Old {
					continue
				}
				if n := mapLine(l, c); n >= 0 && n < len(nb) && nb[n] == (BlameEntry{}) {
					nb[n] = b
				}
			}
			g.blame = nb
		}
		for i, l := range g.breakpoints {
			if n := mapLine(l, c); n != l {
				g.breakpoints[i] = n
				bpMoved = true
			}
		}
		g.breakpoints = slices.Compact(g.breakpoints) // two dots collapsed onto one line
		for i := range g.git {
			g.git[i].Line = mapLine(g.git[i].Line, c)
		}
		if g.paused >= 0 {
			g.paused = mapLine(g.paused, c)
		}
		g.editedMarks(c)
	}
	return bpMoved || len(g.breakpoints) != before
}

// SetBlame shows the blame column with one entry per line (index = line);
// nil hides it.
func (e *Editor) SetBlame(lines []BlameEntry) {
	e.gut.blame = slices.Clone(lines)
	if lines != nil && e.gut.blame == nil {
		e.gut.blame = []BlameEntry{}
	}
}

// BlameShown reports whether the blame column is shown.
func (e *Editor) BlameShown() bool { return e.gut.blame != nil }

// BlameAt returns the blame entry of line l.
func (e *Editor) BlameAt(l int) (BlameEntry, bool) {
	if l < 0 || l >= len(e.gut.blame) || e.gut.blame[l].Label == "" {
		return BlameEntry{}, false
	}
	return e.gut.blame[l], true
}

// SetBreakpointColumn shows or hides the breakpoint column (the web editor
// adds it only for files that can have breakpoints, lib/debugFiles.ts).
func (e *Editor) SetBreakpointColumn(on bool) { e.gut.bpOn = on }

// SetBreakpoints sets the lines (0-based) that have a breakpoint.
func (e *Editor) SetBreakpoints(lines []int) {
	bp := slices.Clone(lines)
	slices.Sort(bp)
	e.gut.breakpoints = slices.Compact(bp)
}

// Breakpoints returns the breakpoint lines as edits have moved them; the
// host compares them with its own after an edit (lib/breakpointGutter.ts
// hooks.moved).
func (e *Editor) Breakpoints() []int { return slices.Clone(e.gut.breakpoints) }

// SetPausedLine marks the line the paused program is at (-1 for none):
// cm-debug-line in the web UI.
func (e *Editor) SetPausedLine(l int) { e.gut.paused = l }

// SetGitMarks sets the git change marks; nil hides the column's marks (no
// baseline).
func (e *Editor) SetGitMarks(marks []GitMark) {
	e.gut.git = slices.Clone(marks)
	e.gut.gitOn = true
}

// layoutGutter computes the columns' widths and the gutter's width.
func (e *Editor) layoutGutter() {
	cw := e.ls.cellW
	dp := e.pxPerDp
	round := func(f float32) float32 { return float32(math.Round(float64(f))) }
	x := float32(0)
	c := &e.cols
	c.blameX, c.blameW = x, 0
	if e.gut.blame != nil {
		// .cm-blame-entry: margin 0 10px 0 8px, width 22ch.
		c.blameW = round(22*cw + 18*dp)
	}
	x += c.blameW
	digits := len(strconv.Itoa(e.doc.Buffer().LineCount()))
	c.numX, c.numW = x, round(float32(max(digits, 2)+2)*cw)
	x += c.numW
	c.foldX, c.foldW = x, round(1.4*cw)
	x += c.foldW
	c.bpX, c.bpW = x, 0
	if e.gut.bpOn {
		c.bpW = round(14 * dp) // .cm-breakpoint-gutter .cm-gutterElement { width: 14px }
	}
	x += c.bpW
	c.gitX, c.gitW = x, round(4*dp) // .cm-git-gutter { width: 4px }
	x += c.gitW
	c.marksX, c.marksW = x, 0
	if e.gut.hasMarks() {
		c.marksW = round(16 * dp) // .cm-test-run { width: 12px } with padding 0 2px
	}
	x += c.marksW
	c.lintX, c.lintW = x, 0
	if e.diags.on {
		c.lintW = round(1.4 * e.px) // .cm-gutter-lint: a 1em marker, padding 0 .2em
	}
	x += c.lintW
	e.gutterW = x
}

// drawGutter draws every column for the visible lines.
func (e *Editor) drawGutter(ops *op.Ops, first, last int) {
	c := &e.cols
	e.drawLineNumbers(ops, first, last)
	muted, faint, acc := e.th.Color("--fg-muted"), e.th.Color("--fg-faint"), e.th.Color("--accent")
	for l := first; l <= last; l = e.folds.next(l) {
		y := e.lineTop(l)
		if c.blameW > 0 {
			if b, ok := e.BlameAt(l); ok {
				col := muted
				if b.Uncommitted {
					col = faint
				}
				if e.gut.hoverLine == l {
					col = acc
				}
				sl := e.ls.line(truncateCells(b.Label, 22))
				e.drawGlyphRuns(ops, sl, nil, c.blameX+float32(int(8*e.pxPerDp)), y, col)
			}
		}
		// Fold markers: "⌄" on a foldable line, "›" on a folded one
		// (foldGutter's openText and closedText), as chevrons.
		if _, folded := e.folds.at(l); folded {
			e.drawChevron(ops, c.foldX+c.foldW/2, y+e.lineH/2, false, muted)
		} else if e.foldableHint(l) {
			e.drawChevron(ops, c.foldX+c.foldW/2, y+e.lineH/2, true, faint)
		}
		if c.bpW > 0 {
			if _, ok := slices.BinarySearch(e.gut.breakpoints, l); ok {
				// .cm-breakpoint: a 9px dot in --breakpoint (not a theme
				// variable; --danger here).
				r := 4.5 * e.pxPerDp
				cx, cy := c.bpX+c.bpW/2, y+e.lineH/2
				fillEllipse(ops, cx-r, cy-r, cx+r, cy+r, e.th.Color("--danger"))
			}
		}
	}
	e.drawGitMarks(ops, first, last)
	if c.marksW > 0 {
		e.drawMarks(ops, first, last)
	}
	if c.lintW > 0 {
		e.drawLintMarks(ops, first, last)
	}
}

func (e *Editor) drawGitMarks(ops *op.Ops, first, last int) {
	c := &e.cols
	for _, m := range e.gut.git {
		if m.Line < first || m.Line > last || e.folds.hiddenLine(m.Line) {
			continue
		}
		y := e.lineTop(m.Line)
		switch m.Kind {
		case LineAdded:
			fillRect(ops, rectF(c.gitX, y, c.gitX+c.gitW, y+e.lineH), e.th.Color("--git-added"))
		case LineModified:
			fillRect(ops, rectF(c.gitX, y, c.gitX+c.gitW, y+e.lineH), e.th.Color("--git-modified"))
		case LineDeleted:
			// linear-gradient(to bottom, var(--git-deleted) 0 3px, transparent 3px)
			fillRect(ops, rectF(c.gitX, y, c.gitX+c.gitW, y+3*e.pxPerDp), e.th.Color("--git-deleted"))
		}
	}
}

// drawPausedLine is .cm-debug-line: --debug-line with a 2px --debug bar on
// the left. Neither is a theme variable; --info is used, the background at
// the light palette's 0.24 alpha.
func (e *Editor) drawPausedLine(ops *op.Ops, y, right float32) {
	bg := e.th.Color("--info")
	bg.A = uint8(int(bg.A) * 61 / 255)
	fillRect(ops, rectF(e.gutterW, y, right, y+e.lineH), bg)
	fillRect(ops, rectF(e.gutterW, y, e.gutterW+2*e.pxPerDp, y+e.lineH), e.th.Color("--info"))
}

// gutterPress handles a press in the gutter; it reports whether it took it.
func (e *Editor) gutterPress(gtx layout.Context, pe pointer.Event) bool {
	x := pe.Position.X
	if x >= e.gutterW || pe.Position.Y > float32(e.size.Y) {
		return false
	}
	p := e.posAt(pe.Position)
	l := p.Line
	c := &e.cols
	if c.marksW > 0 && x >= c.marksX && x < c.marksX+c.marksW &&
		e.markPress(l, pe.Modifiers, pe.Buttons.Contain(pointer.ButtonSecondary), pe.Position) {
		return true
	}
	if pe.Buttons.Contain(pointer.ButtonSecondary) {
		if e.Hooks.GutterMenu != nil {
			e.Hooks.GutterMenu(l, pe.Position)
			return true
		}
		return false
	}
	if !pe.Buttons.Contain(pointer.ButtonPrimary) && pe.Buttons != 0 {
		return false
	}
	switch {
	case c.blameW > 0 && x < c.blameX+c.blameW:
		if _, ok := e.BlameAt(l); ok && e.Hooks.BlameClick != nil {
			e.Hooks.BlameClick(l)
		}
		return true
	case x >= c.foldX && x < c.foldX+c.foldW:
		if _, folded := e.folds.at(l); folded {
			e.Unfold(l)
			return true
		}
		if e.foldableHint(l) && e.Fold(l) {
			return true
		}
		return false
	case c.bpW > 0 && x >= c.bpX && x < c.bpX+c.bpW:
		if e.Hooks.ToggleBreakpoint != nil {
			e.Hooks.ToggleBreakpoint(l)
		}
		return true
	}
	return false
}

// truncateCells cuts s to n characters with "…" (text-overflow: ellipsis).
func truncateCells(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func fillEllipse(ops *op.Ops, x0, y0, x1, y1 float32, c color4) {
	st := clip.Ellipse{Min: image.Pt(int(x0+0.5), int(y0+0.5)), Max: image.Pt(int(x1+0.5), int(y1+0.5))}.Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
}

// fillPath fills a closed polygon.
func fillPath(ops *op.Ops, pts []f32.Point, c color4) {
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(pts[0])
	for _, q := range pts[1:] {
		p.LineTo(q)
	}
	p.Close()
	st := clip.Outline{Path: p.End()}.Op().Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
}

// strokePath strokes an open polyline.
func strokePath(ops *op.Ops, pts []f32.Point, w float32, c color4) {
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(pts[0])
	for _, q := range pts[1:] {
		p.LineTo(q)
	}
	st := clip.Stroke{Path: p.End(), Width: w}.Op().Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
}

// drawChevron draws a fold marker centred at (cx, cy): pointing down when
// open, right when folded.
func (e *Editor) drawChevron(ops *op.Ops, cx, cy float32, down bool, c color4) {
	s := e.ls.cellW * 0.35
	w := max(1, e.pxPerDp*1.2)
	if down {
		strokePath(ops, []f32.Point{{X: cx - s, Y: cy - s/2}, {X: cx, Y: cy + s/2}, {X: cx + s, Y: cy - s/2}}, w, c)
	} else {
		strokePath(ops, []f32.Point{{X: cx - s/2, Y: cy - s}, {X: cx + s/2, Y: cy}, {X: cx - s/2, Y: cy + s}}, w, c)
	}
}
