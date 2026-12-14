package editor

// Bracket matching (@codemirror/language bracketMatching, on in
// lib/editorSetup.ts): with an empty cursor next to a bracket, the bracket
// and its match get --selection-match while the editor is focused
// (".cm-matchingBracket"); a bracket without a match is marked
// (".cm-nonmatchingBracket"). Shift-Mod-\ (defaultKeymap's
// cursorMatchingBracket) jumps to the match.
//
// CodeMirror matches brackets by syntax node; here the text is scanned,
// skipping string literals and // comments on each line, up to
// maxBracketScan bytes (CodeMirror's maxScanDistance).

import (
	"gioui.org/op"

	"flint/nativeui/editor/buffer"
)

const maxBracketScan = 10000

type bracketState struct {
	valid   bool
	version uint64
	cursor  buffer.Pos
	a, b    buffer.Pos // the bracket at the cursor and its match
	ok      bool       // a bracket was found at the cursor
	matched bool       // and it has a match
}

func isOpen(b byte) bool { return b == '(' || b == '[' || b == '{' }

func isBracket(b byte) bool {
	switch b {
	case '(', ')', '[', ']', '{', '}':
		return true
	}
	return false
}

func pairOf(b byte) byte {
	switch b {
	case '(':
		return ')'
	case ')':
		return '('
	case '[':
		return ']'
	case ']':
		return '['
	case '{':
		return '}'
	case '}':
		return '{'
	}
	return 0
}

// scanBrackets calls fn for every bracket of s at or after from that is not
// inside a string literal or after //, in order; fn returns false to stop.
func scanBrackets(s string, from int, fn func(i int, b byte) bool) {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch {
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			return
		case isBracket(c) && i >= from:
			if !fn(i, c) {
				return
			}
		}
	}
}

// bracketsOf returns the positions of the brackets on a line that count.
func bracketsOf(s string) []int {
	var out []int
	scanBrackets(s, 0, func(i int, _ byte) bool { out = append(out, i); return true })
	return out
}

// matchBracket returns the bracket matching the one at p, scanning at most
// budget bytes.
func (e *Editor) matchBracket(p buffer.Pos, budget int) (buffer.Pos, bool) {
	buf := e.doc.Buffer()
	s := buf.Line(p.Line)
	if p.Col >= len(s) || !isBracket(s[p.Col]) {
		return p, false
	}
	b := s[p.Col]
	want := pairOf(b)
	depth := 0
	if isOpen(b) {
		for l := p.Line; l < buf.LineCount() && budget > 0; l++ {
			line := buf.Line(l)
			from := 0
			if l == p.Line {
				from = p.Col + 1
			}
			budget -= len(line) + 1
			var found buffer.Pos
			done := false
			scanBrackets(line, from, func(i int, c byte) bool {
				if isOpen(c) {
					depth++
					return true
				}
				if depth > 0 {
					depth--
					return true
				}
				found, done = buffer.Pos{Line: l, Col: i}, true
				return false
			})
			if done {
				return found, s[p.Col] == pairOf(buf.Line(found.Line)[found.Col]) && buf.Line(found.Line)[found.Col] == want
			}
		}
		return p, false
	}
	for l := p.Line; l >= 0 && budget > 0; l-- {
		line := buf.Line(l)
		budget -= len(line) + 1
		bs := bracketsOf(line)
		for k := len(bs) - 1; k >= 0; k-- {
			i := bs[k]
			if l == p.Line && i >= p.Col {
				continue
			}
			c := line[i]
			if !isOpen(c) {
				depth++
				continue
			}
			if depth > 0 {
				depth--
				continue
			}
			return buffer.Pos{Line: l, Col: i}, c == want
		}
	}
	return p, false
}

// bracketAtCursor finds the bracket next to the primary cursor: before it
// first, then after it (bracketMatching with afterCursor).
func (e *Editor) bracketAtCursor() {
	c := e.doc.PrimaryCursor()
	v := e.doc.Buffer().Version()
	if e.match.valid && e.match.version == v && e.match.cursor == c.Head {
		return
	}
	e.match = bracketState{valid: true, version: v, cursor: c.Head}
	if !c.Empty() || len(e.doc.Cursors()) > 1 {
		return
	}
	s := e.lineText(c.Head.Line)
	try := func(col int) bool {
		if col < 0 || col >= len(s) || !isBracket(s[col]) {
			return false
		}
		// Brackets in strings and comments don't count.
		counts := false
		scanBrackets(s, col, func(i int, _ byte) bool { counts = i == col; return false })
		if !counts {
			return false
		}
		p := buffer.Pos{Line: c.Head.Line, Col: col}
		m, ok := e.matchBracket(p, maxBracketScan)
		e.match.ok, e.match.a, e.match.b, e.match.matched = true, p, m, ok
		return true
	}
	if !try(c.Head.Col - 1) {
		try(c.Head.Col)
	}
}

// MatchingBracket returns the bracket next to the cursor and its match.
func (e *Editor) MatchingBracket() (at, match buffer.Pos, ok bool) {
	e.bracketAtCursor()
	return e.match.a, e.match.b, e.match.ok && e.match.matched
}

// CursorMatchingBracket moves the cursor to the bracket matching the one
// next to it (cursorMatchingBracket); it reports whether there was one.
func (e *Editor) CursorMatchingBracket() bool {
	at, m, ok := e.MatchingBracket()
	if !ok {
		return false
	}
	// After the match when the bracket is after the cursor, before it
	// otherwise (moveBracket in @codemirror/commands).
	target := m
	if at == e.doc.PrimaryCursor().Head {
		target.Col++
	}
	e.doc.SetCursors([]buffer.Cursor{buffer.Caret(target)}, 0)
	e.doc.Seal()
	e.reveal = true
	return true
}

// drawBracketMatch draws the matching-bracket highlight.
func (e *Editor) drawBracketMatch(ops *op.Ops, first, last int) {
	if !e.focused {
		return
	}
	e.bracketAtCursor()
	if !e.match.ok {
		return
	}
	col := e.th.Color("--selection-match")
	if !e.match.matched {
		// .cm-nonmatchingBracket: CodeMirror's base theme uses #bb555544;
		// --danger at that alpha here.
		col = e.th.Color("--danger")
		col.A = 0x44
	}
	for _, p := range []buffer.Pos{e.match.a, e.match.b} {
		if p == e.match.b && !e.match.matched {
			continue
		}
		if p.Line < first || p.Line > last || e.folds.hiddenLine(p.Line) {
			continue
		}
		sl := e.ls.line(e.lineText(p.Line))
		y := e.lineTop(p.Line)
		x0, x1 := e.textX()+sl.x(p.Col), e.textX()+sl.x(p.Col+1)
		fillRect(ops, rectF(x0, y, x1, y+e.lineH), col)
	}
}
