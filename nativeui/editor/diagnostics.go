package editor

// Diagnostics: @codemirror/lint as lib/lsp.ts feeds it (setDiagnostics,
// lintGutter, lintKeymap). A diagnostic underlines its range with a wavy
// line, marks its line in the gutter (error ●, warning ▲, info ■, the most
// severe one per line) and shows its message, source and actions in a
// tooltip when the pointer rests on the range or the marker. F8 selects
// the next diagnostic (nextDiagnostic); Mod-Shift-m is the host's problems
// panel (Hooks.ProblemsPanel).
//
// Colours: CodeMirror's lint theme has fixed colours (#f11, orange, #999,
// #66d) that Flint doesn't override; here they are the theme's --danger,
// --warn and --info, since native widgets take every colour from the
// theme. As in lib/lsp.ts, LSP severities 3 (information) and 4 (hint)
// both show as info.

import (
	"slices"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/op"

	"flint/nativeui/editor/buffer"
)

// Severity is an LSP diagnostic severity.
type Severity uint8

const (
	SeverityError   Severity = 1
	SeverityWarning Severity = 2
	SeverityInfo    Severity = 3
	SeverityHint    Severity = 4
)

// DiagnosticAction is a button in a diagnostic's tooltip ("Quick fix…",
// the agent's actions in lib/lspAgent.ts).
type DiagnosticAction struct {
	Name string
	Run  func()
	// RunWith, when set, is called instead of Run with the modifiers held
	// on the click (⌥-click sends a "Fix with agent" right away).
	RunWith func(key.Modifiers)
}

// run calls RunWith, else Run.
func (a DiagnosticAction) run(mods key.Modifiers) {
	switch {
	case a.RunWith != nil:
		a.RunWith(mods)
	case a.Run != nil:
		a.Run()
	}
}

// Diagnostic is a problem in a range of the document.
type Diagnostic struct {
	From, To buffer.Pos
	Severity Severity
	Message  string
	Source   string
	Actions  []DiagnosticAction
	// Data is the host's own value, kept with the diagnostic as edits move
	// it (an extension decoration's identity); the editor ignores it.
	Data any

	layer string // the SetDiagnosticsFor owner ("" for SetDiagnostics)
}

type diagState struct {
	on bool // SetDiagnostics was called: the gutter column shows
	ds []Diagnostic
}

func (d *diagState) edited(changes []buffer.Change) {
	for _, c := range changes {
		for i := range d.ds {
			d.ds[i].From.Line = mapLine(d.ds[i].From.Line, c)
			d.ds[i].To.Line = mapLine(d.ds[i].To.Line, c)
		}
	}
}

func (s Severity) class() Severity {
	switch s {
	case SeverityError, SeverityWarning:
		return s
	}
	return SeverityInfo
}

func (e *Editor) severityColor(s Severity) color4 {
	switch s.class() {
	case SeverityError:
		return e.th.Color("--danger")
	case SeverityWarning:
		return e.th.Color("--warn")
	}
	return e.th.Color("--info")
}

// SetDiagnostics replaces the diagnostics (lib/lsp.ts applyDiagnostics).
// An empty range is widened to one character, as lib/lsp.ts does. Those
// set with SetDiagnosticsFor stay.
func (e *Editor) SetDiagnostics(ds []Diagnostic) { e.SetDiagnosticsFor("", ds) }

// SetDiagnosticsFor replaces the diagnostics of owner (an area's own name,
// such as an extension's decoration set) and keeps everyone else's: they
// are drawn, hovered and stepped through together. Diagnostics returns only
// SetDiagnostics's, DiagnosticsFor an owner's.
func (e *Editor) SetDiagnosticsFor(owner string, ds []Diagnostic) {
	buf := e.doc.Buffer()
	out := make([]Diagnostic, 0, len(e.diags.ds)+len(ds))
	for _, d := range e.diags.ds {
		if d.layer != owner {
			out = append(out, d)
		}
	}
	for _, d := range ds {
		d.layer = owner
		d.From, d.To = buf.Clamp(d.From), buf.Clamp(d.To)
		if d.To.Less(d.From) {
			d.To = d.From
		}
		if d.To == d.From {
			d.To = buf.NextGrapheme(d.From)
		}
		if d.Severity == 0 {
			d.Severity = SeverityError
		}
		out = append(out, d)
	}
	slices.SortStableFunc(out, func(a, b Diagnostic) int {
		if a.From.Less(b.From) {
			return -1
		}
		if b.From.Less(a.From) {
			return 1
		}
		return 0
	})
	e.diags.ds = out
	if owner == "" || len(ds) > 0 {
		e.diags.on = true
	}
}

// Diagnostics returns the diagnostics SetDiagnostics set, moved by the
// edits since.
func (e *Editor) Diagnostics() []Diagnostic { return e.DiagnosticsFor("") }

// DiagnosticsFor returns owner's diagnostics, moved by the edits since
// they were set.
func (e *Editor) DiagnosticsFor(owner string) []Diagnostic {
	var out []Diagnostic
	for _, d := range e.diags.ds {
		if d.layer == owner {
			out = append(out, d)
		}
	}
	return out
}

// DiagnosticsAt returns the diagnostics whose range contains p (ends
// included, as CodeMirror's lint tooltip finds them).
func (e *Editor) DiagnosticsAt(p buffer.Pos) []Diagnostic {
	var out []Diagnostic
	for _, d := range e.diags.ds {
		if !p.Less(d.From) && !d.To.Less(p) {
			out = append(out, d)
		}
	}
	return out
}

// diagnosticsOnLine returns the diagnostics that start on line l (the
// gutter marker's tooltip).
func (e *Editor) diagnosticsOnLine(l int) []Diagnostic {
	var out []Diagnostic
	for _, d := range e.diags.ds {
		if d.From.Line == l {
			out = append(out, d)
		}
	}
	return out
}

// NextDiagnostic selects the next diagnostic after the cursor, wrapping
// around (F8, nextDiagnostic); it reports whether there was one.
func (e *Editor) NextDiagnostic() bool {
	if len(e.diags.ds) == 0 {
		return false
	}
	_, to := e.doc.PrimaryCursor().Range()
	next := e.diags.ds[0]
	for _, d := range e.diags.ds {
		if to.Less(d.From) {
			next = d
			break
		}
	}
	e.selectRange(Range{next.From, next.To})
	return true
}

// drawSquiggles draws the wavy underlines (".cm-lintRange-*": a 6×3 px
// zigzag repeated along the range's bottom).
func (e *Editor) drawSquiggles(ops *op.Ops, first, last int) {
	if len(e.diags.ds) == 0 {
		return
	}
	tx := e.textX()
	w := max(1, 0.8*e.pxPerDp)
	for _, d := range e.diags.ds {
		if d.To.Line < first || d.From.Line > last {
			continue
		}
		c := e.severityColor(d.Severity)
		for l := max(d.From.Line, first); l <= min(d.To.Line, last); l++ {
			if e.folds.hiddenLine(l) {
				continue
			}
			sl := e.ls.line(e.lineText(l))
			a, b := float32(0), sl.width
			if l == d.From.Line {
				a = sl.x(d.From.Col)
			}
			if l == d.To.Line {
				b = sl.x(d.To.Col)
			}
			if b <= a {
				b = a + e.ls.cellW
			}
			y := e.lineTop(l) + e.lineH - 3*e.pxPerDp
			step := 3 * e.pxPerDp
			var pts []f32.Point
			up := false
			for x := tx + a; ; x += step {
				yy := y + 2.5*e.pxPerDp
				if up {
					yy = y + 1*e.pxPerDp
				}
				pts = append(pts, f32.Pt(min(x, tx+b), yy))
				if x >= tx+b {
					break
				}
				up = !up
			}
			if len(pts) > 1 {
				strokePath(ops, pts, w, c)
			}
		}
	}
}

// drawLintMarks draws the gutter column's markers: the most severe
// diagnostic per line (circle error, triangle warning, square info).
func (e *Editor) drawLintMarks(ops *op.Ops, first, last int) {
	worst := map[int]Severity{}
	for _, d := range e.diags.ds {
		l := d.From.Line
		if l < first || l > last {
			continue
		}
		s := d.Severity.class()
		if w, ok := worst[l]; !ok || s < w {
			worst[l] = s
		}
	}
	c := &e.cols
	r := 0.38 * e.px
	for l, s := range worst {
		if e.folds.hiddenLine(l) {
			continue
		}
		cx, cy := c.lintX+c.lintW/2, e.lineTop(l)+e.lineH/2
		col := e.severityColor(s)
		switch s {
		case SeverityError:
			fillEllipse(ops, cx-r, cy-r, cx+r, cy+r, col)
		case SeverityWarning:
			fillPath(ops, []f32.Point{{X: cx, Y: cy - r}, {X: cx + r, Y: cy + r*0.85}, {X: cx - r, Y: cy + r*0.85}}, col)
		default:
			fillRect(ops, rectF(cx-r*0.8, cy-r*0.8, cx+r*0.8, cy+r*0.8), col)
		}
	}
}
