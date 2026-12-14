package extensions

// Drawing the extensions' decorations in the file editors
// (lib/editorDecorations.ts) with the editor's own features:
//
//	diagnostic  an editor diagnostic of the set (underline, lint marker,
//	            hover with the message, the set's title and the quick fixes)
//	gutter      a mark in the editor's marks column, one per line and set
//	            (the most severe), with the messages as its tooltip; a
//	            click lists the quick fixes of the line
//	inline      an editor line note: dim text after the line, the message
//	            as its tooltip, a click runs the decoration's command
//	highlight   an editor highlight: a background over the range, or over
//	            whole lines for one without columns
//
// A set's decorations are placed when they arrive and then move with the
// edits, as the web editor maps them; a quick fix asks for edits with the
// decoration's place now and applies them as one undo step, only if the
// document is still the version they were asked for.

import (
	"fmt"
	"maps"
	"slices"
	"unicode/utf16"
	"unicode/utf8"

	"gioui.org/io/key"

	"flint/internal/extensions/host"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/lsp"
	"flint/nativeui/shell"
)

// maxEdits is decorationModel.ts MAX_EDITS.
const maxEdits = 1000

// layerOf is the editor diagnostics and marks owner of a set.
func layerOf(set string) string { return "ext:" + set }

// drawnSet is a set as drawn in one editor.
type drawnSet struct {
	src    DecorationSet
	title  string
	gutter [][]*host.Decoration // per marked line, in line order (= the editor's marks)
}

// drawnDoc is what an editor shows of the sets.
type drawnDoc struct {
	ed     *editor.Editor
	sets   map[string]*drawnSet
	hidden bool
}

func (a *Area) drawnDoc(path string) *drawnDoc {
	doc := a.docs.open[path]
	if doc == nil {
		delete(a.drawn, path)
		return nil
	}
	dd := a.drawn[path]
	if dd == nil || dd.ed != doc.ed {
		dd = &drawnDoc{ed: doc.ed, sets: map[string]*drawnSet{}}
		a.drawn[path] = dd
	}
	return dd
}

// sameSet: a set already drawn (EditorDecorations comes again when the
// document's version moves on, with the sets as they were published).
func sameSet(x, y DecorationSet) bool {
	return x.Version == y.Version && len(x.Decorations) == len(y.Decorations) &&
		(len(x.Decorations) == 0 || &x.Decorations[0] == &y.Decorations[0])
}

// drawDecorations is EditorDecorations: it draws what changed.
func (a *Area) drawDecorations(e EditorDecorations) {
	dd := a.drawnDoc(e.Path)
	if dd == nil {
		return
	}
	keep := map[string]bool{}
	for _, set := range e.Sets {
		keep[set.Set] = true
		if old := dd.sets[set.Set]; old != nil && sameSet(old.src, set) {
			continue
		}
		if set.Version != 0 && set.Version != e.Version {
			continue // made for a text that is gone (publishIsCurrent)
		}
		ds := &drawnSet{src: set, title: a.setTitle(set.Extension, set.Set)}
		dd.sets[set.Set] = ds
		if !dd.hidden {
			a.placeSet(e.Path, dd, ds)
		}
	}
	for id := range dd.sets {
		if !keep[id] {
			delete(dd.sets, id)
			clearSet(dd.ed, id)
		}
	}
	a.s.Invalidate()
}

func (a *Area) setTitle(ext, set string) string {
	if i, ok := a.info(ext); ok {
		for _, s := range i.DecorationSets {
			if s.ID == set && s.Title != "" {
				return s.Title
			}
		}
	}
	return set
}

var severityRank = map[string]int{"error": 3, "warning": 2, "info": 1, "ok": 0}

func editorSeverity(s string) editor.Severity {
	switch s {
	case "error":
		return editor.SeverityError
	case "warning":
		return editor.SeverityWarning
	case "ok":
		return editor.SeverityHint // drawn as info: the editor has no "ok"
	}
	return editor.SeverityInfo
}

func severityColor(s string) string {
	switch s {
	case "error":
		return "--danger"
	case "warning":
		return "--warn"
	case "ok":
		return "--ok"
	}
	return "--info"
}

// gutterShapes are GUTTER_ICONS; unknown names show a dot.
var gutterShapes = map[string]editor.MarkShape{"dot": editor.MarkDot, "check": editor.MarkPassed,
	"cross": editor.MarkFailed, "alert": editor.MarkAlert, "info": editor.MarkInfo, "arrow": editor.MarkArrow}

// clearSet removes a set's decorations from an editor.
func clearSet(ed *editor.Editor, set string) {
	ed.SetDiagnosticsFor(layerOf(set), nil)
	ed.SetGutterMarks(layerOf(set), nil)
	ed.SetHighlights(layerOf(set), nil)
	ed.SetLineNotes(layerOf(set), nil)
}

// placeSet puts a set's decorations in the editor (placeMarks, draw).
func (a *Area) placeSet(path string, dd *drawnDoc, ds *drawnSet) {
	ed := dd.ed
	buf := ed.Doc().Buffer()
	lines := buf.LineCount()
	clampLine := func(l int) int { return min(max(l, 1), lines) - 1 }
	var diags []editor.Diagnostic
	var hls []editor.Highlight
	var notes []editor.LineNote
	byLine := map[int][]*host.Decoration{}
	// rangeOf is decorationRange: the columns clamped to the lines, a
	// negative To is the last line's end.
	rangeOf := func(d *host.Decoration, first int) (buffer.Pos, buffer.Pos) {
		last := clampLine(max(d.EndLine, d.Line))
		from := ed.PosFromUTF16(first, max(d.From, 0))
		to := buffer.Pos{Line: last, Col: len(buf.Line(last))}
		if d.To >= 0 {
			to = ed.PosFromUTF16(last, d.To)
		}
		if to.Less(from) {
			to = from
		}
		return from, to
	}
	for i := range ds.src.Decorations {
		d := &ds.src.Decorations[i]
		first := clampLine(d.Line)
		switch d.Kind {
		case "inline":
			n := editor.LineNote{Line: first, Text: d.Text, Tooltip: d.Message, Data: d}
			if c := d.Command; c != nil {
				ext := ds.src.Extension
				n.Click = func(int) { a.run(ext, c.ID, c.Args) }
			}
			notes = append(notes, n)
		case "highlight":
			from, to := rangeOf(d, first)
			hls = append(hls, editor.Highlight{From: from, To: to, Lines: d.From == 0 && d.To < 0, Color: severityColor(d.Severity), Data: d})
		case "gutter":
			byLine[first] = append(byLine[first], d)
		case "diagnostic":
			byLine[first] = append(byLine[first], d) // the web UI marks its line too
			from, to := rangeOf(d, first)
			diags = append(diags, editor.Diagnostic{From: from, To: to, Severity: editorSeverity(d.Severity),
				Message: d.Message, Source: ds.title, Actions: a.diagActions(path, ds, d), Data: d})
		}
	}
	ed.SetDiagnosticsFor(layerOf(ds.src.Set), diags)
	ed.SetHighlights(layerOf(ds.src.Set), hls)
	ed.SetLineNotes(layerOf(ds.src.Set), notes)
	ls := make([]int, 0, len(byLine))
	for l := range byLine {
		ls = append(ls, l)
	}
	slices.Sort(ls)
	ds.gutter = ds.gutter[:0]
	marks := make([]editor.GutterMark, 0, len(ls))
	for _, l := range ls {
		group := byLine[l]
		ds.gutter = append(ds.gutter, group)
		marks = append(marks, a.gutterMark(path, ds, l, group))
	}
	ed.SetGutterMarks(layerOf(ds.src.Set), marks)
}

// gutterMark is LineMarker: the most severe decoration's glyph and colour,
// up to five messages, and a click that lists the line's quick fixes.
func (a *Area) gutterMark(path string, ds *drawnSet, line int, group []*host.Decoration) editor.GutterMark {
	top := group[0]
	var titles string
	n, actionable := 0, false
	for _, d := range group {
		if severityRank[d.Severity] > severityRank[top.Severity] {
			top = d
		}
		if d.Message != "" && n < 5 {
			if n > 0 {
				titles += "\n"
			}
			titles += d.Message
			n++
		}
		actionable = actionable || len(d.Actions) > 0
	}
	shape, ok := gutterShapes[top.Icon]
	if !ok || top.Kind != "gutter" {
		shape = editor.MarkDot
	}
	m := editor.GutterMark{Line: line, Shape: shape, Color: severityColor(top.Severity), Tooltip: titles}
	if actionable {
		if titles != "" {
			m.Tooltip += "\n"
		}
		m.Tooltip += "Click for quick fixes"
		m.Click = func(l int, _ key.Modifiers) { a.openFixes(path, a.fixesOnLine(path, l, nil)) }
	}
	return m
}

// quickFix is a quick fix the user can choose.
type quickFix struct {
	label string
	run   func()
}

func (a *Area) diagActions(path string, ds *drawnSet, d *host.Decoration) []editor.DiagnosticAction {
	var out []editor.DiagnosticAction
	for _, act := range d.Actions {
		out = append(out, editor.DiagnosticAction{Name: act.Label, Run: func() { a.runFix(path, ds, d, act) }})
	}
	return out
}

// fixesOnLine are the quick fixes of the decorations on line l (0-based);
// with at, only of those whose range holds it or that are about the whole
// line (marksOnLine).
func (a *Area) fixesOnLine(path string, l int, at *buffer.Pos) []quickFix {
	dd := a.drawn[path]
	if dd == nil || dd.hidden {
		return nil
	}
	var out []quickFix
	add := func(ds *drawnSet, d *host.Decoration) {
		for _, act := range d.Actions {
			out = append(out, quickFix{act.Label, func() { a.runFix(path, ds, d, act) }})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(dd.sets)) {
		ds := dd.sets[id]
		for _, x := range dd.ed.DiagnosticsFor(layerOf(id)) {
			d, _ := x.Data.(*host.Decoration)
			if d == nil || l < x.From.Line || l > x.To.Line {
				continue
			}
			lineLevel := d.From == 0 && d.To < 0
			if at == nil || lineLevel || (!at.Less(x.From) && !x.To.Less(*at)) {
				add(ds, d)
			}
		}
		for _, x := range dd.ed.HighlightsFor(layerOf(id)) {
			d, _ := x.Data.(*host.Decoration)
			if d == nil || l < x.From.Line || l > x.To.Line {
				continue
			}
			if at == nil || x.Lines || x.From == x.To || (!at.Less(x.From) && !x.To.Less(*at)) {
				add(ds, d)
			}
		}
		for _, n := range dd.ed.LineNotesFor(layerOf(id)) {
			if d, _ := n.Data.(*host.Decoration); d != nil && n.Line == l {
				add(ds, d) // about the whole line
			}
		}
		for i, m := range dd.ed.GutterMarks(layerOf(id)) {
			if m.Line != l || i >= len(ds.gutter) {
				continue
			}
			for _, d := range ds.gutter[i] {
				if d.Kind == "gutter" {
					add(ds, d)
				}
			}
		}
	}
	return out
}

// lspQuickFixes adds the quick fixes of the decorations at a place to the
// language server's quick-fix menu (extensionQuickFixes).
func (a *Area) lspQuickFixes(q lsp.QuickFixesAt) {
	at := q.At
	for _, f := range a.fixesOnLine(q.Path, at.Line, &at) {
		q.Add(shell.MenuItem{Label: f.label, Run: f.run})
	}
}

func (a *Area) openFixes(path string, fixes []quickFix) {
	if len(fixes) == 0 {
		return
	}
	items := make([]shell.MenuItem, len(fixes))
	for i, f := range fixes {
		items[i] = shell.MenuItem{Label: f.label, Run: f.run}
	}
	a.s.OpenMenu(items)
}

// placeOf is where decoration d is now, as a quick fix request names it
// (1-based lines, UTF-16 columns); false when an edit or a publish removed
// it.
func (a *Area) placeOf(dd *drawnDoc, ds *drawnSet, d *host.Decoration) (line, from, endLine, to int, ok bool) {
	ed := dd.ed
	for _, x := range ed.DiagnosticsFor(layerOf(ds.src.Set)) {
		if x.Data == d {
			l0, c0 := ed.UTF16Pos(x.From)
			l1, c1 := ed.UTF16Pos(x.To)
			return l0 + 1, c0, l1 + 1, c1, true
		}
	}
	for _, x := range ed.HighlightsFor(layerOf(ds.src.Set)) {
		if x.Data == d {
			l0, c0 := ed.UTF16Pos(x.From)
			l1, c1 := ed.UTF16Pos(x.To)
			return l0 + 1, c0, l1 + 1, c1, true
		}
	}
	for _, n := range ed.LineNotesFor(layerOf(ds.src.Set)) {
		if n.Data == d {
			return n.Line + 1, 0, n.Line + 1, 0, true
		}
	}
	for i, m := range ed.GutterMarks(layerOf(ds.src.Set)) {
		if i < len(ds.gutter) && slices.Contains(ds.gutter[i], d) {
			return m.Line + 1, 0, m.Line + 1, 0, true
		}
	}
	return 0, 0, 0, 0, false
}

// runFix runs a decoration's quick fix (runAction): its command, or the
// edits its extension answers with.
func (a *Area) runFix(path string, ds *drawnSet, d *host.Decoration, act host.DecorationAction) {
	ext := ds.src.Extension
	if act.Command != nil {
		a.docs.quickFix(QuickFixRequest{Extension: ext, Action: act})
		return
	}
	dd, doc := a.drawn[path], a.docs.open[path]
	if dd == nil || doc == nil || dd.sets[ds.src.Set] != ds {
		return
	}
	line, from, endLine, to, ok := a.placeOf(dd, ds, d)
	if !ok {
		return
	}
	version, ed := doc.version, dd.ed
	req := host.ActionRequest{Set: ds.src.Set, Path: path, Version: version, Decoration: d.ID,
		Line: line, From: from, EndLine: endLine, To: to}
	a.docs.quickFix(QuickFixRequest{Extension: ext, Action: act, Req: req, Done: func(edits []host.TextEdit, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		if len(edits) == 0 {
			return
		}
		now := a.docs.open[path]
		if now == nil || now.ed != ed {
			return // the editor closed meanwhile
		}
		if now.version != version {
			a.s.Toast(act.Label+": not applied, the file changed meanwhile. Try again.", shell.ToastError)
			return
		}
		changes, why := EditChanges(ed, edits)
		if why != "" {
			a.s.Toast(fmt.Sprintf("%s: not applied (%s: %s).", act.Label, a.name(ext), why), shell.ToastError)
			return
		}
		ed.ApplyEdits(changes) // the files area reports the edit (files.Edited)
		a.s.Invalidate()
	}})
}

// EditChanges is a quick fix's edits as editor edits, or why they can't be
// applied (decorationModel.ts editChanges): edits are never clamped, and
// edits outside the document or overlapping are refused.
func EditChanges(ed *editor.Editor, edits []host.TextEdit) ([]buffer.Edit, string) {
	if len(edits) > maxEdits {
		return nil, fmt.Sprintf("more than %d edits", maxEdits)
	}
	buf := ed.Doc().Buffer()
	out := make([]buffer.Edit, 0, len(edits))
	for _, e := range edits {
		endLine := e.EndLine
		if endLine == 0 {
			endLine = e.Line
		}
		if e.Line < 1 || endLine < e.Line || endLine > buf.LineCount() || e.From < 0 || e.To < 0 {
			return nil, "an edit is outside the document"
		}
		from, ok1 := utf16Col(buf.Line(e.Line-1), e.From)
		to, ok2 := utf16Col(buf.Line(endLine-1), e.To)
		f, t := buffer.Pos{Line: e.Line - 1, Col: from}, buffer.Pos{Line: endLine - 1, Col: to}
		if !ok1 || !ok2 || t.Less(f) {
			return nil, "an edit is outside the document"
		}
		out = append(out, buffer.Edit{From: f, To: t, Text: e.Text})
	}
	slices.SortStableFunc(out, func(x, y buffer.Edit) int {
		switch {
		case x.From.Less(y.From):
			return -1
		case y.From.Less(x.From):
			return 1
		case x.To.Less(y.To):
			return -1
		case y.To.Less(x.To):
			return 1
		}
		return 0
	})
	for i := 1; i < len(out); i++ {
		if out[i].From.Less(out[i-1].To) {
			return nil, "two edits overlap"
		}
	}
	return out, ""
}

// utf16Col is the byte column of UTF-16 column c of s; false past its end.
func utf16Col(s string, c int) (int, bool) {
	n := 0
	for i, r := range s {
		if n == c {
			return i, true
		}
		n += utf16.RuneLen(r)
		if n > c {
			return i + utf8.RuneLen(r), true // inside a surrogate pair: after it
		}
	}
	return len(s), n == c
}

// ---- commands ----

// activeFilePath is the active file tab's path.
func (a *Area) activeFilePath() string {
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok && t.Kind == files.TabKind {
		return t.Path
	}
	return ""
}

// ShowQuickFixes lists the quick fixes of the decorations at the active
// editor's cursor, else on its line (showExtensionQuickFixes).
func (a *Area) ShowQuickFixes() {
	p := a.activeFilePath()
	doc := a.docs.open[p]
	if doc == nil {
		return
	}
	head := doc.ed.Doc().PrimaryCursor().Head
	fixes := a.fixesOnLine(p, head.Line, &head)
	if len(fixes) == 0 {
		fixes = a.fixesOnLine(p, head.Line, nil)
	}
	if len(fixes) == 0 {
		a.s.Toast("No extension quick fixes on this line", shell.ToastInfo)
		return
	}
	a.openFixes(p, fixes)
}

// ToggleDecorations hides or shows the decorations in the active editor
// (toggleDecorationsHidden).
func (a *Area) ToggleDecorations() {
	p := a.activeFilePath()
	dd := a.drawnDoc(p)
	if dd == nil {
		return
	}
	dd.hidden = !dd.hidden
	for id, ds := range dd.sets {
		if dd.hidden {
			clearSet(dd.ed, id)
		} else if v := ds.src.Version; v == 0 || v == a.docs.open[p].version {
			a.placeSet(p, dd, ds)
		}
	}
	if dd.hidden {
		a.s.Toast("Extension decorations hidden in this editor", shell.ToastInfo)
	} else {
		a.s.Toast("Extension decorations shown", shell.ToastInfo)
	}
	a.s.Invalidate()
}

func (a *Area) hasActiveEditor() bool { return a.docs.open[a.activeFilePath()] != nil }
