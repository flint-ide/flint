package editor

// Vim mode (Settings ▸ Editor ▸ Vim mode): the web editor uses
// @replit/codemirror-vim 6.4.0 (@replit/codemirror-vim-core 0.1.0,
// lib/vim.ts). This is a port of the subset of its default keymap
// (vim.js defaultKeymap and defaultExCommandMap) listed below; what is not
// listed is not ported (see the package README's gaps).
//
// Modes: NORMAL, INSERT, VISUAL, VISUAL LINE, REPLACE (labels from
// lib/vimMode.ts, reported through Hooks.VimMode and VimModeLabel for the
// status bar, store/vimStatus.ts).
//
// Motions (with counts): h j k l, arrows, <Space> <BS> <CR> + - _, w W b B
// e E ge gE, 0 ^ $ | <Home> <End>, gg G, f F t T ; ,, %, { }, H M L, n N
// * # g* g#, <C-d> <C-u> <C-f> <C-b> <PageDown> <PageUp>.
// Operators: d c y > < g~ gu gU (doubled for lines: dd cc yy >> << g~~ guu
// gUU), with a motion, a count or a text object: iw aw iW aW, i( a( ib ab
// i) a), i{ a{ iB aB i} a}, i[ a[ i] a], i< a< i> a>, i" a" i' a' i` a`.
// Actions: x X D C Y s S r J p P u <C-r> i a I A o O R v V o (in visual)
// ~ . zz zt zb z. z<CR> z- <C-e> <C-y> <C-a> <C-x>; registers "a–"z ("A–"Z
// append), "0 (last yank), "1–"9 (deletes), "_ and the unnamed one.
// Insert mode: <Esc> <C-[> <C-c> leave, <C-u> deletes to the line's start,
// <C-w> the word before the cursor. / and ? search, n N repeat;
// matches are highlighted until :nohlsearch.
// Ex commands: :w :write, :q :quit, :wq, :x :xit (Flint's, lib/vim.ts:
// Hooks.VimCommand, allowed when VimFileCommands is set), :N (go to line),
// :[range]s/pat/rep/[gi], :[range]d, :[range]y, :noh, :u :undo, :red :redo.
// Ranges: N, N,M, ., $, %.
//
// Ctrl keys: Flint leaves a Vim editor the ⌃ keys lib/commands.ts
// vimOwnsKey names: ⌃ with a letter, [ or ] on macOS; ⌃R ⌃D ⌃U ⌃V ⌃A ⌃X
// ⌃[ elsewhere (where Ctrl is also Flint's shortcut key).

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"

	"flint/nativeui/editor/buffer"
)

type vimMode uint8

const (
	vimNormal vimMode = iota
	vimInsert
	vimVisual
	vimVisualLine
	vimReplace
)

type vimReg struct {
	text     string
	linewise bool
}

type vimState struct {
	on       bool
	mode     vimMode
	pending  []string
	regs     map[rune]vimReg
	findCh   string
	findFwd  bool
	findTill bool
	vAnchor  buffer.Pos // visual mode's anchor and head (the character under it)
	vHead    buffer.Pos
	cmdline  bool
	prompt   string
	input    string
	notice   string
	search   string
	searchFw bool
	hl       bool
	reported string
	// The last change, for '.': its keys and, if it entered insert mode,
	// what was typed there.
	lastChange []string
	lastInsert []string
	recording  bool
	curChange  []string
	insertLog  []string
	replaying  bool
	goalSet    float32
}

// VimFileCommands lets :w and :q reach Hooks.VimCommand: only an editor
// that is its tab's own document (a file or scratchpad) sets it
// (lib/vimFacet.ts).
func (e *Editor) SetVimFileCommands(on bool) { e.vimFiles = on }

// SetVimMode turns Vim mode on or off.
func (e *Editor) SetVimMode(on bool) {
	if e.vim.on == on {
		return
	}
	e.vim = vimState{on: on, regs: map[rune]vimReg{}, reported: e.vim.reported}
	e.filters = nil
	if on {
		e.vimClampNormal()
	}
	e.vimReport()
}

// VimModeLabel returns the mode for the status bar ("NORMAL", "INSERT",
// "VISUAL", "VISUAL LINE", "REPLACE"), "" when Vim mode is off.
func (e *Editor) VimModeLabel() string {
	if !e.vim.on {
		return ""
	}
	switch e.vim.mode {
	case vimInsert:
		return "INSERT"
	case vimVisual:
		return "VISUAL"
	case vimVisualLine:
		return "VISUAL LINE"
	case vimReplace:
		return "REPLACE"
	}
	return "NORMAL"
}

func (e *Editor) vimReport() {
	l := e.VimModeLabel()
	if l != e.vim.reported {
		e.vim.reported = l
		if e.Hooks.VimMode != nil {
			e.Hooks.VimMode(l)
		}
	}
}

func (e *Editor) vimFollow() {
	if !e.vim.on {
		return
	}
	if e.vim.mode == vimNormal && !e.vim.cmdline {
		// A click or an edit from outside may leave the cursor past the
		// line's last character, or a selection.
		c := e.doc.PrimaryCursor()
		if !c.Empty() && !e.ptr.dragging {
			e.vim.mode = vimVisual
			e.vim.vAnchor = c.Anchor
			e.vim.vHead = e.vimPrev(c.Head)
			if c.Head.Less(c.Anchor) {
				e.vim.vAnchor, e.vim.vHead = e.vimPrev(c.Anchor), c.Head
			}
		} else if !e.ptr.dragging {
			e.vimClampNormal()
		}
	}
	e.vimReport()
}

// vimBlockCaret reports whether the caret is a block (normal mode).
func (e *Editor) vimBlockCaret() bool {
	return e.vim.on && e.vim.mode == vimNormal && !e.vim.cmdline
}

func (e *Editor) vimKeyFilters() []event.Filter {
	letters := "RDUVAX"
	if isMac() {
		letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	}
	var fs []event.Filter
	for _, r := range letters {
		fs = append(fs, key.Filter{Focus: e, Name: key.Name(string(r)), Required: key.ModCtrl})
	}
	fs = append(fs, key.Filter{Focus: e, Name: "[", Required: key.ModCtrl})
	if isMac() {
		fs = append(fs, key.Filter{Focus: e, Name: "]", Required: key.ModCtrl})
	}
	return fs
}

// vimKeyName returns Vim's name for a key event, "" if Vim doesn't take it.
func vimKeyName(k key.Event) string {
	m := k.Modifiers
	if m == key.ModCtrl {
		switch k.Name {
		case "[":
			return "<Esc>"
		case "C":
			return "<Esc>"
		}
		if len(k.Name) == 1 && k.Name[0] >= 'A' && k.Name[0] <= 'Z' {
			return "<C-" + strings.ToLower(string(k.Name)) + ">"
		}
		return ""
	}
	if m != 0 && m != key.ModShift {
		return ""
	}
	switch k.Name {
	case key.NameEscape:
		return "<Esc>"
	case key.NameReturn, key.NameEnter:
		return "<CR>"
	case key.NameDeleteBackward:
		return "<BS>"
	case key.NameDeleteForward:
		return "<Del>"
	case key.NameLeftArrow:
		return "h"
	case key.NameRightArrow:
		return "l"
	case key.NameUpArrow:
		return "k"
	case key.NameDownArrow:
		return "j"
	case key.NameHome:
		return "0"
	case key.NameEnd:
		return "$"
	case key.NamePageUp:
		return "<C-b>"
	case key.NamePageDown:
		return "<C-f>"
	}
	return ""
}

// vimKey offers a key event to Vim.
func (e *Editor) vimKey(gtx layout.Context, k key.Event) bool {
	v := &e.vim
	if !v.on {
		return false
	}
	name := vimKeyName(k)
	if name == "" {
		return false
	}
	if v.cmdline {
		e.vimCmdlineKey(name)
		return true
	}
	v.notice = ""
	switch v.mode {
	case vimInsert, vimReplace:
		switch name {
		case "<Esc>":
			e.vimLeaveInsert()
			return true
		case "<C-u>", "<C-w>":
			e.vimLog(name)
			if name == "<C-u>" {
				h := e.doc.PrimaryCursor().Head
				e.deleteTo(func(p buffer.Pos) buffer.Pos {
					ind := len(e.lineText(p.Line)) - len(trimLeftSpace(e.lineText(p.Line)))
					if p.Col > ind {
						return buffer.Pos{Line: p.Line, Col: ind}
					}
					return buffer.Pos{Line: p.Line}
				})
				_ = h
			} else {
				e.deleteTo(e.doc.Buffer().PrevWord)
			}
			return true
		case "<CR>":
			e.vimLog("\n")
		case "<BS>":
			e.vimLog("<BS>")
		}
		return false // the editor's own handling
	}
	if name == "<Esc>" && v.mode == vimNormal && len(v.pending) == 0 {
		return false // "Let '<Esc>' be handled normally" (vim.js handleEsc)
	}
	e.vimFeed(name)
	return true
}

// vimEdit offers typed text to Vim: in normal and visual mode it is
// commands, in replace mode it overwrites. It reports whether Vim took it.
func (e *Editor) vimEdit(ke key.EditEvent) bool {
	v := &e.vim
	if !v.on || e.ime.compose.Start >= 0 {
		e.ghostBeforeTyping(ke.Text)
		return false
	}
	if v.mode == vimInsert {
		e.ghostBeforeTyping(ke.Text)
		e.vimLog(ke.Text)
		return false
	}
	// The platform inserted the text into its copy of the document: resend
	// the selection and snippet, and ignore its echo of the selection.
	r := normR(ke.Range)
	n := r.Start + utf8.RuneCountInString(ke.Text)
	e.ime.expectSel, e.ime.expectValid = key.Range{Start: n, End: n}, true
	e.ime.plat = key.Range{Start: n, End: n}
	e.ime.sentValid = false
	e.ime.version++
	if v.cmdline {
		v.input += ke.Text
		return true
	}
	v.notice = ""
	if v.mode == vimReplace {
		e.vimLog(ke.Text)
		e.vimOverwrite(ke.Text)
		return true
	}
	for _, r := range ke.Text {
		e.vimFeed(string(r))
	}
	return true
}

func (e *Editor) vimLog(s string) {
	if e.vim.recording && !e.vim.replaying {
		e.vim.insertLog = append(e.vim.insertLog, s)
	}
}

func (e *Editor) vimOverwrite(s string) {
	var edits []buffer.Edit
	for _, c := range e.doc.Cursors() {
		p := c.Head
		to := p
		line := e.lineText(p.Line)
		for range []rune(s) {
			if to.Col < len(line) {
				to.Col = buffer.NextGraphemeIn(line, to.Col)
			}
		}
		edits = append(edits, buffer.Edit{From: p, To: to, Text: s})
	}
	e.apply(edits, buffer.EditInsert)
}

func (e *Editor) vimLeaveInsert() {
	v := &e.vim
	v.mode = vimNormal
	if v.recording {
		v.recording = false
		if !v.replaying {
			v.lastChange = v.curChange
			v.lastInsert = v.insertLog
		}
	}
	// The cursor steps back onto the last inserted character.
	cs := append([]buffer.Cursor(nil), e.doc.Cursors()...)
	for i, c := range cs {
		p := c.Head
		if p.Col > 0 {
			p.Col = buffer.PrevGraphemeIn(e.lineText(p.Line), p.Col)
		}
		cs[i] = buffer.Caret(p)
	}
	e.doc.SetCursors(cs, e.doc.Primary())
	e.doc.Seal()
	e.vimReport()
}

func (e *Editor) vimEnterInsert(p buffer.Pos) {
	e.doc.SetCursors([]buffer.Cursor{buffer.Caret(p)}, 0)
	e.doc.Seal()
	e.vim.mode = vimInsert
	e.vim.insertLog = nil
	e.reveal = true
	e.vimReport()
}

// vimClampNormal keeps normal mode's cursor on a character.
func (e *Editor) vimClampNormal() {
	cs := append([]buffer.Cursor(nil), e.doc.Cursors()...)
	changed := false
	for i, c := range cs {
		p := c.Head
		if n := len(e.lineText(p.Line)); n > 0 && p.Col >= n {
			p.Col = buffer.PrevGraphemeIn(e.lineText(p.Line), n)
		}
		if p != c.Head || !c.Empty() {
			cs[i] = buffer.Cursor{Anchor: p, Head: p, Goal: c.Goal}
			changed = true
		}
	}
	if changed {
		e.doc.SetCursors(cs, e.doc.Primary())
	}
}

// Characters and classes.

func (e *Editor) vimChar(p buffer.Pos) rune {
	s := e.lineText(p.Line)
	if p.Col >= len(s) {
		return '\n'
	}
	r, _ := utf8.DecodeRuneInString(s[p.Col:])
	return r
}

func (e *Editor) vimNext(p buffer.Pos) buffer.Pos {
	s := e.lineText(p.Line)
	if p.Col < len(s) {
		return buffer.Pos{Line: p.Line, Col: buffer.NextGraphemeIn(s, p.Col)}
	}
	if p.Line+1 < e.doc.Buffer().LineCount() {
		return buffer.Pos{Line: p.Line + 1}
	}
	return p
}

func (e *Editor) vimPrev(p buffer.Pos) buffer.Pos {
	if p.Col > 0 {
		return buffer.Pos{Line: p.Line, Col: buffer.PrevGraphemeIn(e.lineText(p.Line), p.Col)}
	}
	if p.Line > 0 {
		return buffer.Pos{Line: p.Line - 1, Col: len(e.lineText(p.Line - 1))}
	}
	return p
}

func vimClass(r rune, big bool) int {
	switch {
	case r == '\n' || unicode.IsSpace(r):
		return 0
	case big:
		return 1
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return 1
	}
	return 2
}

func (e *Editor) atEnd(p buffer.Pos) bool { return p == e.doc.Buffer().End() }

func (e *Editor) emptyLine(p buffer.Pos) bool { return p.Col == 0 && e.lineText(p.Line) == "" }

// Word motions.

func (e *Editor) vimWordFwd(p buffer.Pos, big bool) buffer.Pos {
	c := vimClass(e.vimChar(p), big)
	if c != 0 {
		for !e.atEnd(p) && e.vimChar(p) != '\n' && vimClass(e.vimChar(p), big) == c {
			p = e.vimNext(p)
		}
	}
	for !e.atEnd(p) && vimClass(e.vimChar(p), big) == 0 {
		p = e.vimNext(p)
		if e.emptyLine(p) {
			break
		}
	}
	return p
}

func (e *Editor) vimWordEnd(p buffer.Pos, big bool) buffer.Pos {
	p = e.vimNext(p)
	for !e.atEnd(p) && vimClass(e.vimChar(p), big) == 0 {
		p = e.vimNext(p)
	}
	c := vimClass(e.vimChar(p), big)
	for {
		n := e.vimNext(p)
		if n == p || n.Line != p.Line || vimClass(e.vimChar(n), big) != c {
			return p
		}
		p = n
	}
}

func (e *Editor) vimWordBack(p buffer.Pos, big bool) buffer.Pos {
	q := e.vimPrev(p)
	for q != (buffer.Pos{}) && vimClass(e.vimChar(q), big) == 0 && !e.emptyLine(q) {
		q = e.vimPrev(q)
	}
	c := vimClass(e.vimChar(q), big)
	for q.Col > 0 {
		pr := e.vimPrev(q)
		if vimClass(e.vimChar(pr), big) != c {
			break
		}
		q = pr
	}
	return q
}

func (e *Editor) vimWordEndBack(p buffer.Pos, big bool) buffer.Pos {
	c := vimClass(e.vimChar(p), big)
	q := p
	for q != (buffer.Pos{}) && c != 0 && vimClass(e.vimChar(q), big) == c {
		q = e.vimPrev(q)
	}
	for q != (buffer.Pos{}) && vimClass(e.vimChar(q), big) == 0 && !e.emptyLine(q) {
		q = e.vimPrev(q)
	}
	return q
}

func (e *Editor) firstNonBlank(l int) buffer.Pos {
	s := e.lineText(l)
	return buffer.Pos{Line: l, Col: len(s) - len(trimLeftSpace(s))}
}

// motion is a parsed motion's result.
type motion struct {
	to        buffer.Pos
	linewise  bool
	inclusive bool
	from      buffer.Pos // for text objects, the start
	object    bool
}

// vimMotion parses a motion at keys[0:]; n is the keys used, 0 when more
// keys are needed, -1 when keys are no motion.
func (e *Editor) vimMotion(keys []string, count int, hasCount bool, op string) (motion, int) {
	v := &e.vim
	buf := e.doc.Buffer()
	p := e.doc.PrimaryCursor().Head
	if v.mode == vimVisual || v.mode == vimVisualLine {
		p = v.vHead
	}
	if len(keys) == 0 {
		return motion{}, 0
	}
	k := keys[0]
	rep := func(fn func(buffer.Pos) buffer.Pos) buffer.Pos {
		for i := 0; i < count; i++ {
			p = fn(p)
		}
		return p
	}
	line := func(l int) buffer.Pos {
		l = min(max(l, 0), buf.LineCount()-1)
		return buffer.Pos{Line: l, Col: e.vimGoalCol(l)}
	}
	switch k {
	case "h", "<BS>":
		return motion{to: rep(func(p buffer.Pos) buffer.Pos {
			if p.Col == 0 {
				return p
			}
			return e.vimPrev(p)
		})}, 1
	case "l", " ":
		return motion{to: rep(func(p buffer.Pos) buffer.Pos {
			n := e.vimNext(p)
			if n.Line != p.Line {
				return p
			}
			if op == "" && v.mode == vimNormal && e.vimNext(n).Line != n.Line {
				return p // normal mode stays on the last character
			}
			return n
		})}, 1
	case "j", "<C-n>":
		return motion{to: line(p.Line + count), linewise: true}, 1
	case "k", "<C-p>":
		return motion{to: line(p.Line - count), linewise: true}, 1
	case "+", "<CR>":
		return motion{to: e.firstNonBlank(min(p.Line+count, buf.LineCount()-1)), linewise: true}, 1
	case "-":
		return motion{to: e.firstNonBlank(max(p.Line-count, 0)), linewise: true}, 1
	case "_":
		return motion{to: e.firstNonBlank(min(p.Line+count-1, buf.LineCount()-1)), linewise: true}, 1
	case "w", "W":
		big := k == "W"
		if op == "c" && vimClass(e.vimChar(p), big) != 0 {
			// "cw" is "ce" on a word (Vim's special case).
			t := rep(func(p buffer.Pos) buffer.Pos { return e.vimWordEnd(e.vimPrev(e.vimNext(p)), big) })
			if vimClass(e.vimChar(e.doc.PrimaryCursor().Head), big) != 0 && count == 1 {
				t = p
				for {
					n := e.vimNext(t)
					if n.Line != t.Line || vimClass(e.vimChar(n), big) != vimClass(e.vimChar(p), big) {
						break
					}
					t = n
				}
			}
			return motion{to: t, inclusive: true}, 1
		}
		start := p
		t := rep(func(p buffer.Pos) buffer.Pos { return e.vimWordFwd(p, big) })
		if op != "" && t.Line > start.Line {
			// The last word moved over ends the operated text (not the
			// next line's first word).
			for t != start && vimClass(e.vimChar(e.vimPrev(t)), true) == 0 {
				t = e.vimPrev(t)
			}
		}
		return motion{to: t}, 1
	case "e", "E":
		return motion{to: rep(func(p buffer.Pos) buffer.Pos { return e.vimWordEnd(p, k == "E") }), inclusive: true}, 1
	case "b", "B":
		return motion{to: rep(func(p buffer.Pos) buffer.Pos { return e.vimWordBack(p, k == "B") })}, 1
	case "0":
		return motion{to: buffer.Pos{Line: p.Line}}, 1
	case "^":
		return motion{to: e.firstNonBlank(p.Line)}, 1
	case "$":
		l := min(p.Line+count-1, buf.LineCount()-1)
		t := buffer.Pos{Line: l, Col: len(e.lineText(l))}
		if op == "" && t.Col > 0 && v.mode == vimNormal {
			t = e.vimPrev(t)
		}
		if op != "" && t.Col > 0 {
			t = e.vimPrev(t)
		}
		return motion{to: t, inclusive: true}, 1
	case "|":
		s := e.lineText(p.Line)
		col := 0
		for i := 1; i < count && col < len(s); i++ {
			col = buffer.NextGraphemeIn(s, col)
		}
		return motion{to: buffer.Pos{Line: p.Line, Col: col}}, 1
	case "G":
		l := buf.LineCount() - 1
		if hasCount {
			l = count - 1
		}
		return motion{to: e.firstNonBlank(min(max(l, 0), buf.LineCount()-1)), linewise: true}, 1
	case "%":
		e.match.valid = false
		for q := p; q.Line == p.Line && q.Col < len(e.lineText(p.Line)); q = e.vimNext(q) {
			if isBracket(e.lineText(q.Line)[q.Col]) {
				if m, ok := e.matchBracket(q, maxBracketScan*100); ok {
					return motion{to: m, inclusive: true}, 1
				}
				break
			}
		}
		return motion{to: p}, 1
	case "{", "}":
		l := p.Line
		for i := 0; i < count; i++ {
			d := 1
			if k == "{" {
				d = -1
			}
			l += d
			for l > 0 && l < buf.LineCount()-1 && strings.TrimSpace(e.lineText(l)) != "" {
				l += d
			}
			l = min(max(l, 0), buf.LineCount()-1)
		}
		t := buffer.Pos{Line: l}
		if k == "}" && l == buf.LineCount()-1 && strings.TrimSpace(e.lineText(l)) != "" {
			t.Col = len(e.lineText(l))
		}
		return motion{to: t}, 1
	case "H", "M", "L":
		top := e.folds.lineOfRow(int(e.scrollY/max(e.lineH, 1)) + 0)
		rows := max(1, int(float32(e.size.Y)/max(e.lineH, 1))-1)
		bottom := min(buf.LineCount()-1, e.folds.lineOfRow(e.folds.row(top)+rows))
		var l int
		switch k {
		case "H":
			l = min(top+count-1, bottom)
		case "L":
			l = max(bottom-count+1, top)
		default:
			l = (top + bottom) / 2
		}
		return motion{to: e.firstNonBlank(l), linewise: true}, 1
	case "<C-d>", "<C-u>", "<C-f>", "<C-b>":
		rows := max(1, int(float32(e.size.Y)/max(e.lineH, 1)))
		n := rows / 2
		if k == "<C-f>" || k == "<C-b>" {
			n = max(1, rows-2)
		}
		if k == "<C-u>" || k == "<C-b>" {
			n = -n
		}
		e.ScrollBy(float32(n) * e.lineH)
		return motion{to: e.firstNonBlank(min(max(p.Line+n, 0), buf.LineCount()-1)), linewise: true}, 1
	case "n", "N":
		fw := v.searchFw == (k == "n")
		t, ok := e.vimSearchFrom(p, v.search, fw, count)
		if !ok {
			return motion{to: p}, 1
		}
		return motion{to: t}, 1
	case "*", "#":
		return e.vimStarSearch(p, k == "*", true, count), 1
	case ";", ",":
		if v.findCh == "" {
			return motion{to: p}, 1
		}
		fwd := v.findFwd == (k == ";")
		t, ok := e.vimFindChar(p, v.findCh, fwd, v.findTill, count, true)
		if !ok {
			return motion{to: p}, 1
		}
		return motion{to: t, inclusive: fwd}, 1
	case "f", "F", "t", "T":
		if len(keys) < 2 {
			return motion{}, 0
		}
		v.findCh, v.findFwd, v.findTill = keys[1], k == "f" || k == "t", k == "t" || k == "T"
		t, ok := e.vimFindChar(p, keys[1], v.findFwd, v.findTill, count, false)
		if !ok {
			return motion{to: p}, 2
		}
		return motion{to: t, inclusive: v.findFwd}, 2
	case "g":
		if len(keys) < 2 {
			return motion{}, 0
		}
		switch keys[1] {
		case "g":
			l := 0
			if hasCount {
				l = count - 1
			}
			return motion{to: e.firstNonBlank(min(max(l, 0), buf.LineCount()-1)), linewise: true}, 2
		case "e", "E":
			return motion{to: rep(func(p buffer.Pos) buffer.Pos { return e.vimWordEndBack(p, keys[1] == "E") }), inclusive: true}, 2
		case "j":
			return motion{to: line(p.Line + count), linewise: true}, 2
		case "k":
			return motion{to: line(p.Line - count), linewise: true}, 2
		case "*", "#":
			return e.vimStarSearch(p, keys[1] == "*", false, count), 2
		case "_":
			l := min(p.Line+count-1, buf.LineCount()-1)
			s := e.lineText(l)
			return motion{to: buffer.Pos{Line: l, Col: len(strings.TrimRight(s, " \t"))}, inclusive: true}, 2
		}
		return motion{}, -1
	case "i", "a":
		if op == "" && v.mode != vimVisual && v.mode != vimVisualLine {
			return motion{}, -1
		}
		if len(keys) < 2 {
			return motion{}, 0
		}
		f, t, ok := e.vimTextObject(p, keys[1], k == "i")
		if !ok {
			return motion{}, -1
		}
		return motion{from: f, to: t, object: true}, 2
	}
	return motion{}, -1
}

// vimGoalCol keeps the column for j and k.
func (e *Editor) vimGoalCol(l int) int {
	c := e.doc.PrimaryCursor()
	head := c.Head
	if e.vim.mode == vimVisual || e.vim.mode == vimVisualLine {
		head = e.vim.vHead
	}
	goal := c.Goal
	if goal < 0 && e.ls != nil {
		goal = e.ls.line(e.lineText(head.Line)).x(head.Col)
		e.vim.goalSet = goal
	} else if goal < 0 {
		return min(head.Col, len(e.lineText(l)))
	}
	if e.ls == nil {
		return min(head.Col, len(e.lineText(l)))
	}
	col := e.ls.line(e.lineText(l)).col(goal)
	if s := e.lineText(l); e.vim.mode == vimNormal && col >= len(s) && len(s) > 0 {
		col = buffer.PrevGraphemeIn(s, len(s))
	}
	return col
}

func (e *Editor) vimFindChar(p buffer.Pos, ch string, fwd, till bool, count int, repeat bool) (buffer.Pos, bool) {
	s := e.lineText(p.Line)
	col := p.Col
	for i := 0; i < count; i++ {
		if fwd {
			from := buffer.NextGraphemeIn(s, col)
			if till && repeat && i == 0 && from < len(s) && strings.HasPrefix(s[from:], ch) {
				from = buffer.NextGraphemeIn(s, from)
			}
			j := strings.Index(s[min(from, len(s)):], ch)
			if j < 0 {
				return p, false
			}
			col = from + j
		} else {
			to := col
			if till && repeat && i == 0 && to > 0 && strings.HasSuffix(s[:to], ch) {
				to = buffer.PrevGraphemeIn(s, to)
			}
			j := strings.LastIndex(s[:to], ch)
			if j < 0 {
				return p, false
			}
			col = j
		}
	}
	if till {
		if fwd {
			col = buffer.PrevGraphemeIn(s, col)
		} else {
			col = buffer.NextGraphemeIn(s, col)
		}
	}
	return buffer.Pos{Line: p.Line, Col: col}, true
}

// vimTextObject returns a text object's range (exclusive end).
func (e *Editor) vimTextObject(p buffer.Pos, obj string, inner bool) (buffer.Pos, buffer.Pos, bool) {
	s := e.lineText(p.Line)
	switch obj {
	case "w", "W":
		big := obj == "W"
		if p.Col >= len(s) {
			return p, p, false
		}
		c := vimClass(e.vimChar(p), big)
		a, b := p.Col, p.Col
		for a > 0 {
			r, n := utf8.DecodeLastRuneInString(s[:a])
			if vimClass(r, big) != c {
				break
			}
			a -= n
		}
		for b < len(s) {
			r, n := utf8.DecodeRuneInString(s[b:])
			if vimClass(r, big) != c {
				break
			}
			b += n
		}
		if !inner {
			// aw: with the white space after (or before, at the line's end).
			e0 := b
			for b < len(s) && (s[b] == ' ' || s[b] == '\t') {
				b++
			}
			if b == e0 {
				for a > 0 && (s[a-1] == ' ' || s[a-1] == '\t') {
					a--
				}
			}
		}
		return buffer.Pos{Line: p.Line, Col: a}, buffer.Pos{Line: p.Line, Col: b}, true
	case "\"", "'", "`":
		q := obj[0]
		var idx []int
		for i := 0; i < len(s); i++ {
			if s[i] == '\\' {
				i++
				continue
			}
			if s[i] == q {
				idx = append(idx, i)
			}
		}
		for k := 0; k+1 < len(idx); k += 2 {
			a, b := idx[k], idx[k+1]
			if p.Col >= a && p.Col <= b || p.Col < a {
				if inner {
					return buffer.Pos{Line: p.Line, Col: a + 1}, buffer.Pos{Line: p.Line, Col: b}, true
				}
				return buffer.Pos{Line: p.Line, Col: a}, buffer.Pos{Line: p.Line, Col: b + 1}, true
			}
		}
		return p, p, false
	}
	var open byte
	switch obj {
	case "(", ")", "b":
		open = '('
	case "{", "}", "B":
		open = '{'
	case "[", "]":
		open = '['
	case "<", ">":
		open = '<'
	default:
		return p, p, false
	}
	closeB := pairOf(open)
	if open == '<' {
		closeB = '>'
	}
	// The innermost pair around p: scan back for an unmatched opener.
	depth := 0
	start := p
	if p.Col < len(s) && s[p.Col] == open {
		start = p
	} else {
		q := p
		found := false
		if p.Col < len(s) && s[p.Col] == closeB {
			depth = 1
		}
		for budget := maxBracketScan * 10; budget > 0; budget-- {
			if q == (buffer.Pos{}) {
				break
			}
			q = e.vimPrev(q)
			l := e.lineText(q.Line)
			if q.Col >= len(l) {
				continue
			}
			switch l[q.Col] {
			case closeB:
				depth++
			case open:
				if depth == 0 {
					found = true
				} else {
					depth--
				}
			}
			if found {
				break
			}
		}
		if !found {
			return p, p, false
		}
		start = q
	}
	// Its closer.
	depth = 0
	q := start
	var end buffer.Pos
	found := false
	for budget := maxBracketScan * 10; budget > 0 && !e.atEnd(q); budget-- {
		q = e.vimNext(q)
		l := e.lineText(q.Line)
		if q.Col >= len(l) {
			continue
		}
		switch l[q.Col] {
		case open:
			depth++
		case closeB:
			if depth == 0 {
				end, found = q, true
			} else {
				depth--
			}
		}
		if found {
			break
		}
	}
	if !found {
		return p, p, false
	}
	if inner {
		a := e.vimNext(start)
		b := end
		// A block's inner text starting with a line break leaves the
		// brackets' lines alone.
		if a.Col >= len(e.lineText(start.Line)) && a.Line == start.Line && end.Line > start.Line {
			a = buffer.Pos{Line: start.Line + 1}
			if strings.TrimSpace(e.lineText(end.Line)[:end.Col]) == "" {
				b = buffer.Pos{Line: end.Line - 1, Col: len(e.lineText(end.Line - 1))}
				if b.Less(a) {
					b = a
				}
			}
		}
		return a, b, true
	}
	return start, e.vimNext(end), true
}

func (e *Editor) vimSearchRegexp(pat string) *regexp.Regexp {
	if pat == "" {
		return nil
	}
	// Vim's \< and \> word boundaries become \b.
	pat = strings.ReplaceAll(strings.ReplaceAll(pat, `\<`, `\b`), `\>`, `\b`)
	re, err := regexp.Compile("(?m)" + pat)
	if err != nil {
		e.vim.notice = "Invalid regex: " + pat
		return nil
	}
	return re
}

// vimSearchFrom finds the count-th match after (or before) p, wrapping.
func (e *Editor) vimSearchFrom(p buffer.Pos, pat string, fwd bool, count int) (buffer.Pos, bool) {
	re := e.vimSearchRegexp(pat)
	if re == nil {
		return p, false
	}
	w := e.allWindow()
	var ms []int
	for _, m := range re.FindAllStringIndex(w.text, -1) {
		if m[1] > m[0] {
			ms = append(ms, m[0])
		}
	}
	if len(ms) == 0 {
		e.vim.notice = "Pattern not found: " + pat
		return p, false
	}
	at := w.off(p)
	cur := -1
	for i := 0; i < count; i++ {
		found := false
		if fwd {
			for _, m := range ms {
				if m > at {
					at, found = m, true
					break
				}
			}
			if !found {
				at = ms[0]
			}
		} else {
			for k := len(ms) - 1; k >= 0; k-- {
				if ms[k] < at {
					at, found = ms[k], true
					break
				}
			}
			if !found {
				at = ms[len(ms)-1]
			}
		}
		cur = at
	}
	return w.pos(cur), true
}

func (e *Editor) vimStarSearch(p buffer.Pos, fwd, whole bool, count int) motion {
	f, t := e.doc.Buffer().WordAt(p)
	word := e.doc.Buffer().Slice(f, t)
	if strings.TrimSpace(word) == "" || vimClass([]rune(word)[0], false) != 1 {
		return motion{to: p}
	}
	pat := regexp.QuoteMeta(word)
	if whole {
		pat = `\b` + pat + `\b`
	}
	e.vim.search, e.vim.searchFw, e.vim.hl = pat, fwd, true
	// From the word's start, so that # finds the previous one.
	t2, ok := e.vimSearchFrom(f, pat, fwd, count)
	if !ok {
		return motion{to: p}
	}
	return motion{to: t2}
}

// vimFeed adds a key to the pending command and runs it when complete.
func (e *Editor) vimFeed(k string) {
	v := &e.vim
	v.pending = append(v.pending, k)
	switch e.vimRun(v.pending) {
	case vimIncomplete:
		return
	}
	v.pending = v.pending[:0]
	if v.mode == vimNormal {
		e.vimClampNormal()
	}
	e.vimReport()
}

const (
	vimDone = iota
	vimIncomplete
	vimInvalid
)

// vimRun parses and runs keys as one command.
func (e *Editor) vimRun(keys []string) int {
	v := &e.vim
	i := 0
	reg := '"'
	if i < len(keys) && keys[i] == "\"" {
		if len(keys) < 2 {
			return vimIncomplete
		}
		reg = []rune(keys[1])[0]
		i = 2
	}
	count, hasCount := 1, false
	readCount := func() (int, bool) {
		j := i
		for j < len(keys) && len(keys[j]) == 1 && keys[j][0] >= '0' && keys[j][0] <= '9' && !(j == i && keys[j] == "0") {
			j++
		}
		if j == i {
			return 1, false
		}
		n, _ := strconv.Atoi(strings.Join(keys[i:j], ""))
		i = j
		return max(n, 1), true
	}
	count, hasCount = readCount()
	if i >= len(keys) {
		return vimIncomplete
	}
	rest := keys[i:]
	k := rest[0]
	visual := v.mode == vimVisual || v.mode == vimVisualLine

	// Operators.
	op := ""
	opLen := 0
	switch k {
	case "d", "c", "y", ">", "<":
		op, opLen = k, 1
	case "g":
		if len(rest) < 2 {
			return vimIncomplete
		}
		switch rest[1] {
		case "~", "u", "U":
			op, opLen = "g"+rest[1], 2
		}
	}
	if visual {
		switch k {
		case "x", "<Del>":
			op, opLen = "d", 1
		case "s":
			op, opLen = "c", 1
		case "~":
			op, opLen = "g~", 1
		case "u":
			op, opLen = "gu", 1
		case "U":
			op, opLen = "gU", 1
		case "D", "X":
			v.mode = vimVisualLine
			op, opLen = "d", 1
		case "Y":
			v.mode = vimVisualLine
			op, opLen = "y", 1
		case "C", "S", "R":
			v.mode = vimVisualLine
			op, opLen = "c", 1
		}
	}
	if op != "" {
		if visual {
			e.vimStartChange(keys)
			f, t, lw := e.vimVisualRange()
			e.vimExitVisual()
			e.vimOperate(op, f, t, lw, reg, 1)
			return vimDone
		}
		i += opLen
		c2, has2 := readCount()
		if has2 {
			count *= c2
			hasCount = true
		}
		if i >= len(keys) {
			return vimIncomplete
		}
		mk := keys[i:]
		// Doubled operator: whole lines (dd, cc, yy, >>, <<, g~~, guu, gUU).
		last := op[len(op)-1:]
		if mk[0] == last || (len(op) == 2 && mk[0] == "g" && len(mk) > 1 && mk[1] == last) || (len(op) == 2 && mk[0] == "g" && len(mk) == 1) {
			if mk[0] == "g" && len(mk) == 1 {
				return vimIncomplete
			}
			e.vimStartChange(keys)
			h := e.doc.PrimaryCursor().Head
			l2 := min(h.Line+count-1, e.doc.Buffer().LineCount()-1)
			e.vimOperate(op, buffer.Pos{Line: h.Line}, buffer.Pos{Line: l2}, true, reg, 1)
			return vimDone
		}
		m, n := e.vimMotion(mk, count, hasCount, op)
		if n == 0 {
			return vimIncomplete
		}
		if n < 0 {
			return vimInvalid
		}
		e.vimStartChange(keys)
		from := e.doc.PrimaryCursor().Head
		to := m.to
		if m.object {
			from, to = m.from, m.to
		} else {
			if to.Less(from) {
				from, to = to, from
			}
			if m.inclusive && !m.linewise {
				to = e.vimNext(to)
				if to.Line != from.Line && m.to.Line == from.Line && to.Col == 0 {
					to = buffer.Pos{Line: from.Line, Col: len(e.lineText(from.Line))}
				}
			}
		}
		e.vimOperate(op, from, to, m.linewise, reg, 1)
		return vimDone
	}

	// Motions.
	if m, n := e.vimMotion(rest, count, hasCount, ""); n != 0 {
		if n < 0 {
			goto actions
		}
		if m.object {
			v.vAnchor, v.vHead = m.from, e.vimPrev(m.to)
			e.vimSyncVisual()
			return vimDone
		}
		if visual {
			v.vHead = m.to
			e.vimSyncVisual()
		} else {
			goal := float32(-1)
			if m.linewise && (k == "j" || k == "k" || k == "<C-n>" || k == "<C-p>" || (k == "g" && len(rest) > 1 && (rest[1] == "j" || rest[1] == "k"))) {
				goal = e.vim.goalSet
				if c := e.doc.PrimaryCursor(); c.Goal >= 0 {
					goal = c.Goal
				}
			}
			e.doc.SetCursors([]buffer.Cursor{{Anchor: m.to, Head: m.to, Goal: goal}}, 0)
			e.doc.Seal()
		}
		e.unfoldAt(m.to.Line)
		e.reveal = true
		return vimDone
	} else if n == 0 {
		return vimIncomplete
	}
actions:
	return e.vimAction(keys, rest, reg, count, hasCount)
}

func (e *Editor) vimStartChange(keys []string) {
	v := &e.vim
	if v.replaying {
		return
	}
	v.curChange = append([]string(nil), keys...)
	v.recording = true
	v.insertLog = nil
	v.lastChange, v.lastInsert = v.curChange, nil
}

// vimEndChange finishes a change that didn't enter insert mode.
func (e *Editor) vimEndChange() {
	v := &e.vim
	if v.mode != vimInsert && v.mode != vimReplace {
		v.recording = false
	}
}

func (e *Editor) vimVisualRange() (from, to buffer.Pos, linewise bool) {
	v := &e.vim
	a, h := v.vAnchor, v.vHead
	if h.Less(a) {
		a, h = h, a
	}
	if v.mode == vimVisualLine {
		return buffer.Pos{Line: a.Line}, buffer.Pos{Line: h.Line}, true
	}
	return a, e.vimNext(h), false
}

func (e *Editor) vimSyncVisual() {
	v := &e.vim
	a, h := v.vAnchor, v.vHead
	var c buffer.Cursor
	if v.mode == vimVisualLine {
		lo, hi := a.Line, h.Line
		if hi < lo {
			lo, hi = hi, lo
		}
		end := buffer.Pos{Line: hi + 1}
		if hi+1 >= e.doc.Buffer().LineCount() {
			end = e.doc.Buffer().End()
		}
		c = buffer.Cursor{Anchor: buffer.Pos{Line: lo}, Head: end, Goal: -1}
		if h.Line < a.Line {
			c.Anchor, c.Head = end, buffer.Pos{Line: lo}
		}
	} else if h.Less(a) {
		c = buffer.Cursor{Anchor: e.vimNext(a), Head: h, Goal: -1}
		if e.vimNext(a).Line != a.Line {
			c.Anchor = buffer.Pos{Line: a.Line, Col: len(e.lineText(a.Line))}
		}
	} else {
		end := e.vimNext(h)
		if end.Line != h.Line {
			end = buffer.Pos{Line: h.Line, Col: len(e.lineText(h.Line))}
		}
		c = buffer.Cursor{Anchor: a, Head: end, Goal: -1}
	}
	e.doc.SetCursors([]buffer.Cursor{c}, 0)
	e.doc.Seal()
}

func (e *Editor) vimExitVisual() {
	v := &e.vim
	h := v.vHead
	v.mode = vimNormal
	e.doc.SetCursors([]buffer.Cursor{buffer.Caret(h)}, 0)
}

// vimStore puts text in a register as Vim does: the unnamed one always,
// "0 for yanks, "1 (shifting "1–"8) for deletes.
func (e *Editor) vimStore(reg rune, text string, linewise, yank bool) {
	v := &e.vim
	if reg == '_' {
		return
	}
	r := vimReg{text: text, linewise: linewise}
	if reg >= 'A' && reg <= 'Z' {
		lr := unicode.ToLower(reg)
		old := v.regs[lr]
		r = vimReg{text: old.text + text, linewise: old.linewise || linewise}
		reg = lr
	}
	if reg != '"' {
		v.regs[reg] = r
	}
	v.regs['"'] = r
	if yank && reg == '"' {
		v.regs['0'] = r
	}
	if !yank && reg == '"' {
		for d := '9'; d > '1'; d-- {
			v.regs[d] = v.regs[d-1]
		}
		v.regs['1'] = r
	}
}

// VimRegister returns a register's text (for tests and a host's :reg).
func (e *Editor) VimRegister(r rune) (string, bool) {
	reg, ok := e.vim.regs[r]
	return reg.text, ok
}

// vimOperate applies an operator to [from, to) (linewise: lines from.Line
// to to.Line).
func (e *Editor) vimOperate(op string, from, to buffer.Pos, linewise bool, reg rune, _ int) {
	buf := e.doc.Buffer()
	defer e.vimEndChange()
	if linewise {
		l1, l2 := min(from.Line, to.Line), max(from.Line, to.Line)
		text := buf.Slice(buffer.Pos{Line: l1}, buffer.Pos{Line: l2, Col: len(buf.Line(l2))}) + "\n"
		switch op {
		case "y":
			e.vimStore(reg, text, true, true)
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Line: l1, Col: min(e.doc.PrimaryCursor().Head.Col, len(buf.Line(l1)))})}, 0)
			if from.Line > to.Line || e.doc.PrimaryCursor().Head.Line != l1 {
				e.doc.SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Line: l1})}, 0)
			}
		case "d":
			e.vimStore(reg, text, true, false)
			f, t := buffer.Pos{Line: l1}, buffer.Pos{Line: l2 + 1}
			if l2+1 >= buf.LineCount() {
				t = buf.End()
				if l1 > 0 {
					f = buffer.Pos{Line: l1 - 1, Col: len(buf.Line(l1 - 1))}
				}
			}
			e.doc.Seal()
			e.apply([]buffer.Edit{{From: f, To: t}}, buffer.EditOther)
			e.doc.Seal()
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(e.firstNonBlank(min(l1, buf.LineCount()-1)))}, 0)
		case "c":
			e.vimStore(reg, text, true, false)
			ind := buf.Line(l1)[:len(buf.Line(l1))-len(trimLeftSpace(buf.Line(l1)))]
			e.doc.Seal()
			e.apply([]buffer.Edit{{From: buffer.Pos{Line: l1}, To: buffer.Pos{Line: l2, Col: len(buf.Line(l2))}, Text: ind}}, buffer.EditOther)
			e.vimEnterInsert(buffer.Pos{Line: l1, Col: len(ind)})
		case ">", "<":
			cs := []buffer.Cursor{{Anchor: buffer.Pos{Line: l1}, Head: buffer.Pos{Line: l2, Col: len(buf.Line(l2))}, Goal: -1}}
			if l1 == l2 && op == ">" {
				// Indent works on a single line only through a multi-line
				// selection; indent the line directly.
				if buf.Line(l1) != "" {
					s := buf.Line(l1)
					e.doc.Seal()
					e.apply([]buffer.Edit{{From: buffer.Pos{Line: l1}, To: buffer.Pos{Line: l1}, Text: e.indentUnit(s[:len(s)-len(trimLeftSpace(s))])}}, buffer.EditOther)
				}
			} else {
				e.doc.SetCursors(cs, 0)
				e.doc.Seal()
				e.Indent(op == "<")
			}
			e.doc.Seal()
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(e.firstNonBlank(l1))}, 0)
		case "g~", "gu", "gU":
			end := buffer.Pos{Line: l2, Col: len(buf.Line(l2))}
			e.vimCase(op, buffer.Pos{Line: l1}, end)
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Line: l1})}, 0)
		}
		return
	}
	if to.Less(from) {
		from, to = to, from
	}
	text := buf.Slice(from, to)
	switch op {
	case "y":
		e.vimStore(reg, text, false, true)
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(from)}, 0)
	case "d", "c":
		e.vimStore(reg, text, false, false)
		e.doc.Seal()
		e.apply([]buffer.Edit{{From: from, To: to}}, buffer.EditOther)
		if op == "c" {
			e.vimEnterInsert(from)
		} else {
			e.doc.Seal()
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(from)}, 0)
		}
	case ">", "<":
		e.vimOperate(op, from, to, true, reg, 1)
	case "g~", "gu", "gU":
		e.vimCase(op, from, to)
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(from)}, 0)
	}
}

func (e *Editor) vimCase(op string, from, to buffer.Pos) {
	text := e.doc.Buffer().Slice(from, to)
	var out string
	switch op {
	case "gu":
		out = strings.ToLower(text)
	case "gU":
		out = strings.ToUpper(text)
	default:
		var b strings.Builder
		for _, r := range text {
			if unicode.IsUpper(r) {
				b.WriteRune(unicode.ToLower(r))
			} else {
				b.WriteRune(unicode.ToUpper(r))
			}
		}
		out = b.String()
	}
	if out != text {
		e.doc.Seal()
		e.apply([]buffer.Edit{{From: from, To: to, Text: out}}, buffer.EditOther)
		e.doc.Seal()
	}
}

// vimAction runs the commands that are neither motions nor operators.
func (e *Editor) vimAction(keys, rest []string, reg rune, count int, hasCount bool) int {
	v := &e.vim
	buf := e.doc.Buffer()
	c := e.doc.PrimaryCursor()
	p := c.Head
	visual := v.mode == vimVisual || v.mode == vimVisualLine
	k := rest[0]
	lineEnd := func(l int) buffer.Pos { return buffer.Pos{Line: l, Col: len(buf.Line(l))} }
	switch k {
	case "<Esc>":
		if visual {
			e.vimExitVisual()
		}
		return vimDone
	case "v", "V":
		mode := vimVisual
		if k == "V" {
			mode = vimVisualLine
		}
		if visual && v.mode == mode {
			e.vimExitVisual()
			return vimDone
		}
		if !visual {
			v.vAnchor, v.vHead = p, p
		}
		v.mode = mode
		e.vimSyncVisual()
		return vimDone
	case "o", "O":
		if visual {
			v.vAnchor, v.vHead = v.vHead, v.vAnchor
			e.vimSyncVisual()
			return vimDone
		}
		e.vimStartChange(keys)
		ind := buf.Line(p.Line)[:len(buf.Line(p.Line))-len(trimLeftSpace(buf.Line(p.Line)))]
		e.doc.Seal()
		if k == "o" {
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(lineEnd(p.Line))}, 0)
			e.apply([]buffer.Edit{{From: lineEnd(p.Line), To: lineEnd(p.Line), Text: "\n" + ind}}, buffer.EditOther)
			e.vimEnterInsert(buffer.Pos{Line: p.Line + 1, Col: len(ind)})
		} else {
			e.apply([]buffer.Edit{{From: buffer.Pos{Line: p.Line}, To: buffer.Pos{Line: p.Line}, Text: ind + "\n"}}, buffer.EditOther)
			e.vimEnterInsert(buffer.Pos{Line: p.Line, Col: len(ind)})
		}
		return vimDone
	case "J":
		if visual {
			f, t, _ := e.vimVisualRange()
			e.vimExitVisual()
			count = max(2, t.Line-f.Line+1)
			p = buffer.Pos{Line: f.Line}
		}
		e.vimStartChange(keys)
		n := max(1, count-1)
		if !hasCount && !visual {
			n = 1
		}
		e.doc.Seal()
		for i := 0; i < n && p.Line+1 < buf.LineCount(); i++ {
			end := lineEnd(p.Line)
			next := buf.Line(p.Line + 1)
			trimmed := trimLeftSpace(next)
			sep := " "
			if strings.HasSuffix(buf.Line(p.Line), " ") || buf.Line(p.Line) == "" || trimmed == "" || strings.HasPrefix(trimmed, ")") {
				sep = ""
			}
			e.apply([]buffer.Edit{{From: end, To: buffer.Pos{Line: p.Line + 1, Col: len(next) - len(trimmed)}, Text: sep}}, buffer.EditOther)
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Line: p.Line, Col: end.Col})}, 0)
		}
		e.doc.Seal()
		e.vimEndChange()
		return vimDone
	case "p", "P":
		if !e.vimPaste(keys, reg, count, k == "p", visual) {
			return vimDone
		}
		return vimDone
	case "u", "<C-r>":
		if visual {
			return vimInvalid
		}
		for i := 0; i < count; i++ {
			if k == "u" {
				e.Undo()
			} else {
				e.Redo()
			}
		}
		// The cursor goes to the change's start (undo restores cursors).
		cs := e.doc.Cursors()
		if len(cs) > 0 {
			f, _ := cs[0].Range()
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(f)}, 0)
		}
		return vimDone
	case "x", "X", "<Del>", "s", "D", "C", "S", "Y":
		e.vimStartChange(keys)
		switch k {
		case "x", "<Del>", "s":
			if p.Col >= len(buf.Line(p.Line)) {
				if k == "s" {
					e.vimEnterInsert(p)
				}
				e.vimEndChange()
				return vimDone
			}
			t := p
			for i := 0; i < count && t.Col < len(buf.Line(p.Line)); i++ {
				t = buffer.Pos{Line: p.Line, Col: buffer.NextGraphemeIn(buf.Line(p.Line), t.Col)}
			}
			op := "d"
			if k == "s" {
				op = "c"
			}
			e.vimOperate(op, p, t, false, reg, 1)
		case "X":
			f := p
			for i := 0; i < count && f.Col > 0; i++ {
				f = e.vimPrev(f)
			}
			if f != p {
				e.vimOperate("d", f, p, false, reg, 1)
			}
		case "D", "C":
			l2 := min(p.Line+count-1, buf.LineCount()-1)
			op := "d"
			if k == "C" {
				op = "c"
			}
			e.vimOperate(op, p, lineEnd(l2), false, reg, 1)
		case "S":
			l2 := min(p.Line+count-1, buf.LineCount()-1)
			e.vimOperate("c", buffer.Pos{Line: p.Line}, buffer.Pos{Line: l2}, true, reg, 1)
		case "Y":
			l2 := min(p.Line+count-1, buf.LineCount()-1)
			e.vimOperate("y", buffer.Pos{Line: p.Line}, buffer.Pos{Line: l2}, true, reg, 1)
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(p)}, 0)
		}
		return vimDone
	case "r":
		if len(rest) < 2 {
			return vimIncomplete
		}
		ch := rest[1]
		if ch == "<CR>" {
			ch = "\n"
		}
		if len([]rune(ch)) != 1 && ch != "\n" {
			return vimInvalid
		}
		if visual {
			f, t, lw := e.vimVisualRange()
			if lw {
				t = lineEnd(t.Line)
			}
			e.vimExitVisual()
			text := buf.Slice(f, t)
			var b strings.Builder
			for _, r := range text {
				if r == '\n' {
					b.WriteRune(r)
				} else {
					b.WriteString(ch)
				}
			}
			e.doc.Seal()
			e.apply([]buffer.Edit{{From: f, To: t, Text: b.String()}}, buffer.EditOther)
			e.doc.Seal()
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(f)}, 0)
			return vimDone
		}
		s := buf.Line(p.Line)
		t := p
		for i := 0; i < count; i++ {
			if t.Col >= len(s) {
				return vimDone // not enough characters: nothing happens
			}
			t.Col = buffer.NextGraphemeIn(s, t.Col)
		}
		e.vimStartChange(keys)
		e.doc.Seal()
		e.apply([]buffer.Edit{{From: p, To: t, Text: strings.Repeat(ch, count)}}, buffer.EditOther)
		e.doc.Seal()
		end := t
		end.Col = p.Col + len(ch)*count - len(ch)
		if ch == "\n" {
			end = buffer.Pos{Line: p.Line + 1}
		}
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(buf.Clamp(end))}, 0)
		e.vimEndChange()
		return vimDone
	case "~":
		s := buf.Line(p.Line)
		t := p
		for i := 0; i < count && t.Col < len(s); i++ {
			t.Col = buffer.NextGraphemeIn(s, t.Col)
		}
		if t == p {
			return vimDone
		}
		e.vimStartChange(keys)
		e.vimCase("g~", p, t)
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(t)}, 0)
		e.vimEndChange()
		return vimDone
	case "i", "a", "I", "A":
		if visual {
			return vimInvalid
		}
		e.vimStartChange(keys)
		switch k {
		case "a":
			if p.Col < len(buf.Line(p.Line)) {
				p.Col = buffer.NextGraphemeIn(buf.Line(p.Line), p.Col)
			}
		case "I":
			p = e.firstNonBlank(p.Line)
		case "A":
			p = lineEnd(p.Line)
		}
		e.vimEnterInsert(p)
		return vimDone
	case "R":
		e.vimStartChange(keys)
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(p)}, 0)
		e.doc.Seal()
		v.mode = vimReplace
		v.insertLog = nil
		e.vimReport()
		return vimDone
	case ".":
		e.vimRepeat(count, hasCount)
		return vimDone
	case "z":
		if len(rest) < 2 {
			return vimIncomplete
		}
		y := float32(e.folds.row(p.Line)) * e.lineH
		switch rest[1] {
		case "z", ".":
			e.ScrollTo(y - float32(e.size.Y)/2 + e.lineH/2)
		case "t", "<CR>":
			e.ScrollTo(y)
		case "b", "-":
			e.ScrollTo(y - float32(e.size.Y) + e.lineH)
		case "c":
			e.Fold(p.Line)
		case "o":
			e.Unfold(p.Line)
		case "M":
			e.FoldAll()
		case "R":
			e.UnfoldAll()
		case "a":
			if !e.Unfold(p.Line) {
				e.Fold(p.Line)
			}
		default:
			return vimInvalid
		}
		if rest[1] == "." || rest[1] == "<CR>" || rest[1] == "-" {
			e.doc.SetCursors([]buffer.Cursor{buffer.Caret(e.firstNonBlank(p.Line))}, 0)
		}
		return vimDone
	case "<C-e>", "<C-y>":
		d := float32(count) * e.lineH
		if k == "<C-y>" {
			d = -d
		}
		e.ScrollBy(d)
		return vimDone
	case "<C-a>", "<C-x>":
		e.vimStartChange(keys)
		d := count
		if k == "<C-x>" {
			d = -d
		}
		e.vimIncrement(p, d)
		e.vimEndChange()
		return vimDone
	case ":", "/", "?":
		v.cmdline, v.prompt, v.input = true, k, ""
		if k == ":" && visual {
			v.input = "'<,'>"
		}
		return vimDone
	}
	return vimInvalid
}

func (e *Editor) vimPaste(keys []string, reg rune, count int, after, visual bool) bool {
	v := &e.vim
	buf := e.doc.Buffer()
	r, ok := v.regs[reg]
	if !ok || r.text == "" {
		return false
	}
	e.vimStartChange(keys)
	defer e.vimEndChange()
	text := strings.Repeat(r.text, count)
	p := e.doc.PrimaryCursor().Head
	e.doc.Seal()
	if visual {
		f, t, lw := e.vimVisualRange()
		if lw {
			t = buffer.Pos{Line: t.Line, Col: len(buf.Line(t.Line))}
		}
		old := buf.Slice(f, t)
		e.vimExitVisual()
		if r.linewise && !lw {
			text = "\n" + text
		} else if !r.linewise && lw {
			// replacing whole lines with characters keeps a line
		} else if r.linewise && lw {
			text = strings.TrimSuffix(text, "\n")
		}
		e.apply([]buffer.Edit{{From: f, To: t, Text: text}}, buffer.EditOther)
		e.vimStore('"', old, lw, false)
		e.doc.Seal()
		return true
	}
	if r.linewise {
		var at buffer.Pos
		var ins string
		if after {
			at = buffer.Pos{Line: p.Line, Col: len(buf.Line(p.Line))}
			ins = "\n" + strings.TrimSuffix(text, "\n")
		} else {
			at = buffer.Pos{Line: p.Line}
			ins = text
		}
		e.apply([]buffer.Edit{{From: at, To: at, Text: ins}}, buffer.EditOther)
		l := p.Line
		if after {
			l++
		}
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(e.firstNonBlank(l))}, 0)
		e.doc.Seal()
		return true
	}
	at := p
	if after && p.Col < len(buf.Line(p.Line)) {
		at.Col = buffer.NextGraphemeIn(buf.Line(p.Line), p.Col)
	}
	e.apply([]buffer.Edit{{From: at, To: at, Text: text}}, buffer.EditOther)
	end := e.doc.PrimaryCursor().Head
	e.doc.SetCursors([]buffer.Cursor{buffer.Caret(e.vimPrev(end))}, 0)
	e.doc.Seal()
	return true
}

// vimIncrement adds d to the number at or after p on its line (<C-a>).
func (e *Editor) vimIncrement(p buffer.Pos, d int) {
	s := e.lineText(p.Line)
	re := regexp.MustCompile(`-?\d+`)
	for _, m := range re.FindAllStringIndex(s, -1) {
		if m[1] <= p.Col {
			continue
		}
		n, err := strconv.Atoi(s[m[0]:m[1]])
		if err != nil {
			return
		}
		out := strconv.Itoa(n + d)
		e.doc.Seal()
		e.apply([]buffer.Edit{{From: buffer.Pos{Line: p.Line, Col: m[0]}, To: buffer.Pos{Line: p.Line, Col: m[1]}, Text: out}}, buffer.EditOther)
		e.doc.Seal()
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Line: p.Line, Col: m[0] + len(out) - 1})}, 0)
		return
	}
}

// vimRepeat is '.': the last change's keys again, then what was typed in
// insert mode.
func (e *Editor) vimRepeat(count int, hasCount bool) {
	v := &e.vim
	if len(v.lastChange) == 0 || v.replaying {
		return
	}
	keys := append([]string(nil), v.lastChange...)
	if hasCount {
		// A count given to '.' replaces the original one.
		i := 0
		if len(keys) > 1 && keys[0] == "\"" {
			i = 2
		}
		j := i
		for j < len(keys) && len(keys[j]) == 1 && keys[j][0] >= '0' && keys[j][0] <= '9' && !(j == i && keys[j] == "0") {
			j++
		}
		keys = append(append(append([]string(nil), keys[:i]...), strings.Split(strconv.Itoa(count), "")...), keys[j:]...)
	}
	ins := v.lastInsert
	v.replaying = true
	defer func() { v.replaying = false }()
	v.pending = v.pending[:0]
	e.vimRun(keys)
	if v.mode == vimInsert || v.mode == vimReplace {
		for _, s := range ins {
			switch s {
			case "\n":
				e.Newline()
			case "<BS>":
				e.deleteTo(e.doc.Buffer().PrevGrapheme)
			case "<C-w>":
				e.deleteTo(e.doc.Buffer().PrevWord)
			default:
				if v.mode == vimReplace {
					e.vimOverwrite(s)
				} else {
					e.Insert(s)
				}
			}
		}
		e.vimLeaveInsert()
	}
}

// Command line (":", "/", "?").

func (e *Editor) vimCmdlineKey(name string) {
	v := &e.vim
	switch name {
	case "<Esc>":
		v.cmdline = false
		if v.mode == vimVisual || v.mode == vimVisualLine {
			e.vimExitVisual()
		}
	case "<BS>":
		if v.input == "" {
			v.cmdline = false
			return
		}
		_, n := utf8.DecodeLastRuneInString(v.input)
		v.input = v.input[:len(v.input)-n]
	case "<CR>":
		v.cmdline = false
		in := v.input
		switch v.prompt {
		case ":":
			e.VimEx(in)
		default:
			if in != "" {
				v.search = in
			}
			v.searchFw, v.hl = v.prompt == "/", true
			p := e.doc.PrimaryCursor().Head
			if t, ok := e.vimSearchFrom(p, v.search, v.searchFw, 1); ok {
				if v.mode == vimVisual || v.mode == vimVisualLine {
					v.vHead = t
					e.vimSyncVisual()
				} else {
					e.doc.SetCursors([]buffer.Cursor{buffer.Caret(t)}, 0)
				}
				e.unfoldAt(t.Line)
				e.reveal = true
			}
		}
		if v.mode == vimNormal {
			e.vimClampNormal()
		}
		e.vimReport()
	}
}

// VimEx runs an ex command line (without the ':').
func (e *Editor) VimEx(line string) {
	v := &e.vim
	buf := e.doc.Buffer()
	cur := e.doc.PrimaryCursor().Head.Line
	visual := v.mode == vimVisual || v.mode == vimVisualLine
	vf, vt, _ := e.vimVisualRange()
	if visual {
		e.vimExitVisual()
	}
	s := strings.TrimSpace(line)
	// Range.
	l1, l2, hasRange := cur, cur, false
	parseAddr := func() (int, bool) {
		switch {
		case strings.HasPrefix(s, "."):
			s = s[1:]
			return cur, true
		case strings.HasPrefix(s, "$"):
			s = s[1:]
			return buf.LineCount() - 1, true
		case strings.HasPrefix(s, "'<"):
			s = s[2:]
			return vf.Line, true
		case strings.HasPrefix(s, "'>"):
			s = s[2:]
			return vt.Line, true
		}
		j := 0
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j == 0 {
			return 0, false
		}
		n, _ := strconv.Atoi(s[:j])
		s = s[j:]
		return n - 1, true
	}
	if strings.HasPrefix(s, "%") {
		l1, l2, hasRange = 0, buf.LineCount()-1, true
		s = s[1:]
	} else if a, ok := parseAddr(); ok {
		l1, l2, hasRange = a, a, true
		if strings.HasPrefix(s, ",") {
			s = s[1:]
			if b, ok := parseAddr(); ok {
				l2 = b
			}
		}
	}
	l1 = min(max(l1, 0), buf.LineCount()-1)
	l2 = min(max(l2, 0), buf.LineCount()-1)
	if l2 < l1 {
		l1, l2 = l2, l1
	}
	name := s
	args := ""
	if i := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) }); i >= 0 {
		name, args = s[:i], s[i:]
	}
	bang := strings.HasPrefix(args, "!")
	_ = bang
	is := func(full, short string) bool {
		return name != "" && strings.HasPrefix(full, name) && len(name) >= len(short)
	}
	switch {
	case name == "" && hasRange:
		e.doc.SetCursors([]buffer.Cursor{buffer.Caret(e.firstNonBlank(l2))}, 0)
		e.unfoldAt(l2)
		e.reveal = true
	case name == "wq" || is("xit", "x") || is("write", "w") || is("quit", "q"):
		cmd := "write"
		switch {
		case name == "wq":
			cmd = "wq"
		case is("xit", "x"):
			cmd = "xit"
		case is("quit", "q"):
			cmd = "quit"
		}
		if !e.vimFiles || e.Hooks.VimCommand == nil {
			v.notice = "Only file and scratchpad editors can be saved or closed with :w and :q"
			return
		}
		e.Hooks.VimCommand(cmd)
	case is("substitute", "s"):
		e.vimSubstitute(args, l1, l2)
	case is("nohlsearch", "noh"):
		v.hl = false
	case is("undo", "u"):
		e.Undo()
	case is("redo", "red"):
		e.Redo()
	case is("delete", "d"), is("yank", "y"):
		reg := '"'
		if a := strings.TrimSpace(args); a != "" {
			reg = []rune(a)[0]
		}
		op := "d"
		if is("yank", "y") {
			op = "y"
		}
		e.vimOperate(op, buffer.Pos{Line: l1}, buffer.Pos{Line: l2}, true, reg, 1)
	default:
		v.notice = "Not an editor command \":" + line + "\""
	}
}

// vimSubstitute is :s/pattern/replacement/flags over lines l1..l2.
func (e *Editor) vimSubstitute(args string, l1, l2 int) {
	v := &e.vim
	if args == "" {
		v.notice = "No previous substitute regular expression"
		return
	}
	sep := args[0]
	parts := splitUnescaped(args[1:], sep)
	pat := parts[0]
	rep := ""
	if len(parts) > 1 {
		rep = parts[1]
	}
	flags := ""
	if len(parts) > 2 {
		flags = parts[2]
	}
	if pat == "" {
		pat = v.search
	}
	if strings.Contains(flags, "i") {
		pat = "(?i)" + pat
	}
	re := e.vimSearchRegexp(pat)
	if re == nil {
		return
	}
	v.search, v.hl = pat, true
	global := strings.Contains(flags, "g")
	buf := e.doc.Buffer()
	var edits []buffer.Edit
	lastLine := -1
	for l := l1; l <= l2; l++ {
		s := buf.Line(l)
		ms := re.FindAllStringSubmatchIndex(s, -1)
		for _, m := range ms {
			if m[1] == m[0] && len(s) > 0 {
				continue
			}
			edits = append(edits, buffer.Edit{From: buffer.Pos{Line: l, Col: m[0]}, To: buffer.Pos{Line: l, Col: m[1]}, Text: vimReplacement(rep, s, m)})
			lastLine = l
			if !global {
				break
			}
		}
	}
	if len(edits) == 0 {
		v.notice = "Pattern not found: " + pat
		return
	}
	e.doc.Seal()
	e.apply(edits, buffer.EditOther)
	e.doc.Seal()
	e.doc.SetCursors([]buffer.Cursor{buffer.Caret(e.firstNonBlank(lastLine))}, 0)
}

func splitUnescaped(s string, sep byte) []string {
	var out []string
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == sep {
			b.WriteByte(sep)
			i++
			continue
		}
		if s[i] == sep {
			out = append(out, b.String())
			b.Reset()
			continue
		}
		b.WriteByte(s[i])
	}
	return append(out, b.String())
}

// vimReplacement expands & and \1–\9 (and \n, \t) in a :s replacement.
func vimReplacement(rep, s string, m []int) string {
	var b strings.Builder
	for i := 0; i < len(rep); i++ {
		c := rep[i]
		switch {
		case c == '&':
			b.WriteString(s[m[0]:m[1]])
		case c == '\\' && i+1 < len(rep):
			i++
			d := rep[i]
			switch {
			case d >= '0' && d <= '9':
				n := int(d - '0')
				if 2*n+1 < len(m) && m[2*n] >= 0 {
					b.WriteString(s[m[2*n]:m[2*n+1]])
				}
			case d == 'n' || d == 'r':
				b.WriteByte('\n')
			case d == 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(d)
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// vimSearchMatches returns the highlighted search's matches on lines
// first..last (hlsearch).
func (e *Editor) vimSearchMatches(first, last int) []Range {
	v := &e.vim
	if !v.on || !v.hl || v.search == "" {
		return nil
	}
	re, err := regexp.Compile("(?m)" + strings.ReplaceAll(strings.ReplaceAll(v.search, `\<`, `\b`), `\>`, `\b`))
	if err != nil {
		return nil
	}
	w := e.window(first, last)
	var out []Range
	for _, m := range re.FindAllStringIndex(w.text, 1000) {
		if m[1] > m[0] {
			out = append(out, Range{w.pos(m[0]), w.pos(m[1])})
		}
	}
	return out
}
