package editor

// Inline suggestions (ghost text): lib/inlineCompletion.ts and
// lib/ghostText.ts. After typing (one cursor, no selection, nothing but
// closing characters after the cursor on its line) the editor asks
// Hooks.InlineSuggest; the host debounces, asks the code model and answers
// with ShowSuggestion. The suggestion is drawn after the cursor in
// --fg-faint (italic in the web UI; there is no italic face here). Typing
// its next characters keeps the rest, Tab accepts it (Prec.highest), Esc
// dismisses it (store/editorAi.ts, before anything else Esc does), and any
// other edit or cursor move drops it.

import (
	"regexp"
	"strings"

	"gioui.org/io/key"
	"gioui.org/op"

	"flint/nativeui/editor/buffer"
)

type ghostState struct {
	shown  bool
	pos    buffer.Pos
	text   string
	typing bool   // an edit is the typing of the suggestion's next characters
	typed  string // what is being typed
}

func (g *ghostState) clear() { g.shown, g.text, g.typing = false, "", false }

// afterCursorOK is AFTER_CURSOR_OK in lib/ghostText.ts.
var afterCursorOK = regexp.MustCompile("^[\\s)\\]}\"'`;,:]*$")

// cleanSuggestion is lib/ghostText.ts cleanSuggestion: blank answers are
// dropped, and a one-line suggestion that ends with what already follows
// the cursor loses that ending.
func cleanSuggestion(text, restOfLine string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	rest := strings.TrimSpace(restOfLine)
	if rest != "" && !strings.Contains(text, "\n") && strings.HasSuffix(strings.TrimRight(text, " \t\r\n"), rest) {
		t := strings.TrimRight(text, " \t\r\n")
		cut := t[:len(t)-len(rest)]
		if strings.TrimSpace(cut) == "" {
			return ""
		}
		return cut
	}
	return text
}

// ShowSuggestion answers Hooks.InlineSuggest: text to show at p. It is
// dropped if the cursor moved or the text changed shape meanwhile.
func (e *Editor) ShowSuggestion(p buffer.Pos, text string) {
	cs := e.doc.Cursors()
	if len(cs) != 1 || !cs[0].Empty() || cs[0].Head != p {
		return
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	shown := cleanSuggestion(text, e.lineText(p.Line)[p.Col:])
	if shown == "" {
		return
	}
	e.ghost = ghostState{shown: true, pos: p, text: shown}
}

// Suggestion returns the shown suggestion.
func (e *Editor) Suggestion() (buffer.Pos, string, bool) {
	return e.ghost.pos, e.ghost.text, e.ghost.shown
}

// DismissSuggestion hides a shown suggestion; false when none is shown.
func (e *Editor) DismissSuggestion() bool {
	if !e.ghost.shown {
		return false
	}
	e.ghost.clear()
	return true
}

// AcceptSuggestion inserts the suggestion and puts the cursor after it.
func (e *Editor) AcceptSuggestion() bool {
	g := e.ghost
	if !g.shown {
		return false
	}
	e.ghost.clear()
	e.doc.Seal()
	e.doc.SetCursors([]buffer.Cursor{buffer.Caret(g.pos)}, 0)
	ok := e.apply([]buffer.Edit{{From: g.pos, To: g.pos, Text: g.text}}, buffer.EditOther)
	e.doc.Seal()
	return ok
}

// ghostBeforeTyping notes whether typed text continues the suggestion
// (advanceGhost); called before the text is inserted.
func (e *Editor) ghostBeforeTyping(s string) {
	g := &e.ghost
	cs := e.doc.Cursors()
	if g.shown && len(cs) == 1 && cs[0].Empty() && cs[0].Head == g.pos && s != "" && strings.HasPrefix(g.text, s) {
		g.typing, g.typed = true, s
	}
}

// typedSuggestion advances a suggestion being typed, or asks for one.
func (e *Editor) typedSuggestion(s string) {
	g := &e.ghost
	if g.typing {
		g.typing = false
		g.text = g.text[len(g.typed):]
		g.pos = e.doc.PrimaryCursor().Head
		if g.text == "" {
			g.clear()
		}
		return
	}
	if e.Hooks.InlineSuggest == nil || g.shown {
		return
	}
	cs := e.doc.Cursors()
	if len(cs) != 1 || !cs[0].Empty() {
		return
	}
	h := cs[0].Head
	if !afterCursorOK.MatchString(e.lineText(h.Line)[h.Col:]) {
		return
	}
	e.Hooks.InlineSuggest(h)
}

// ghostFollow drops the suggestion when the cursor moved away from it.
func (e *Editor) ghostFollow() {
	g := &e.ghost
	if !g.shown {
		return
	}
	cs := e.doc.Cursors()
	if len(cs) != 1 || !cs[0].Empty() || cs[0].Head != g.pos {
		g.clear()
	}
}

// ghostKey: Tab accepts (inlineCompletion's Prec.highest keymap), Escape
// dismisses (store/editorAi.ts escapeKey).
func (e *Editor) ghostKey(k key.Event) bool {
	if !e.ghost.shown || k.Modifiers != 0 {
		return false
	}
	switch k.Name {
	case key.NameTab:
		return e.AcceptSuggestion()
	case key.NameEscape:
		return e.DismissSuggestion()
	}
	return false
}

// drawLineExtras draws what goes after a line's text: a fold's placeholder,
// the notes of decorations and the inline suggestion's first line.
func (e *Editor) drawLineExtras(ops *op.Ops, l int, sl *shapedLine, y float32) {
	if r, ok := e.folds.at(l); ok {
		e.drawFoldPlaceholder(ops, r, sl, y)
	}
	e.drawLineNotes(ops, l, sl, y)
	g := &e.ghost
	if !g.shown || g.pos.Line != l {
		return
	}
	first, _, _ := strings.Cut(g.text, "\n")
	x := e.textX() + sl.x(g.pos.Col)
	gs := e.ls.line(expandTabs(first, e.tabWidth))
	rest := e.lineText(l)[g.pos.Col:]
	if rest != "" {
		// The suggestion is inline: the rest of the line moves right.
		bg := e.th.Color("--bg-editor")
		fillRect(ops, rectF(x, y, x+sl.width-sl.x(g.pos.Col)+1, y+e.lineH), bg)
		if c := e.doc.PrimaryCursor(); c.Empty() && c.Head.Line == l {
			fillRect(ops, rectF(x, y, x+sl.width-sl.x(g.pos.Col)+1, y+e.lineH), e.th.Color("--active-line"))
		}
		e.drawGlyphRuns(ops, e.ls.line(rest), nil, x+gs.width, y, e.th.Color("--fg"))
	}
	e.drawGlyphRuns(ops, gs, nil, x, y, e.th.Color("--fg-faint"))
}

// drawGhostLines draws a multi-line suggestion's further lines over the
// lines below the cursor (the web editor inserts them inline and pushes
// the following lines down; here they cover them, on --bg-editor).
func (e *Editor) drawGhostLines(ops *op.Ops) {
	g := &e.ghost
	if !g.shown || !strings.Contains(g.text, "\n") || e.folds.hiddenLine(g.pos.Line) {
		return
	}
	lines := strings.Split(g.text, "\n")[1:]
	y := e.lineTop(g.pos.Line) + e.lineH
	w := float32(0)
	for _, s := range lines {
		w = max(w, e.ls.line(expandTabs(s, e.tabWidth)).width)
	}
	fillRect(ops, rectF(e.gutterW, y, float32(e.size.X)-e.sbW, y+float32(len(lines))*e.lineH), e.th.Color("--bg-editor"))
	for i, s := range lines {
		e.drawGlyphRuns(ops, e.ls.line(expandTabs(s, e.tabWidth)), nil, e.textX(), y+float32(i)*e.lineH, e.th.Color("--fg-faint"))
	}
}
