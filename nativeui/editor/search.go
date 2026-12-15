package editor

// Find and replace: @codemirror/search 6.7.3 as lib/editorSetup.ts wires it
// (searchKeymap, highlightSelectionMatches with its defaults). The panel
// is CodeMirror's SearchPanel, at the bottom of the editor (top: false):
//
//	[Find      ] next previous all  ☐ match case  ☐ regexp  ☐ by word   ×
//	[Replace   ] replace  replace all
//
// Keys (searchKeymap): Mod-f open (seeded from a selection of at most 100
// characters), F3 / Mod-g next, Shift-F3 / Shift-Mod-g previous, Escape
// close, Mod-Shift-l select all occurrences of the selection, Mod-Alt-g go
// to line, Mod-d select next occurrence. In the panel: Enter next,
// Shift-Enter previous, Enter in the replace field replaces.
//
// Queries follow SearchQuery: unless regexp, \n \r \t \\ in the search and
// replace text are unescaped; a regexp replacement expands $& $$ and $1…;
// "by word" accepts a match whose ends are not inside words. Regexps are
// Go's RE2 syntax (with (?m), as CodeMirror's "gm" flags), not JavaScript's:
// lookaround and backreferences are not available. Empty matches are
// skipped.

import (
	"image"
	"image/color"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/editor/buffer"
	"flint/nativeui/hand"
)

// SearchQuery is the find panel's query (CodeMirror's SearchQuery spec).
type SearchQuery struct {
	Search        string
	Replace       string
	CaseSensitive bool
	Regexp        bool
	WholeWord     bool
}

// Range is a span of the document.
type Range struct {
	From, To buffer.Pos
}

type searchState struct {
	open  bool
	goTo  bool // the go-to-line prompt (gotoLine) is open
	q     SearchQuery
	re    *regexp.Regexp
	built SearchQuery
	dirty bool

	find, repl, line             widget.Editor
	next, prev, all, rep, repAll widget.Clickable
	caseB, reB, wordB, close     widget.Clickable
	gotoB, gotoClose             widget.Clickable
	focusFind, focusGoto         bool
	lastFocus                    bool // the panel had focus last frame
}

func unquote(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case 'r':
				b.WriteByte('\r')
				i++
				continue
			case 't':
				b.WriteByte('\t')
				i++
				continue
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// compile returns the query as a Go regexp, nil if it is not valid (empty,
// or a regexp that doesn't compile).
func (q SearchQuery) compile() *regexp.Regexp {
	if q.Search == "" {
		return nil
	}
	pat := q.Search
	if !q.Regexp {
		pat = regexp.QuoteMeta(unquote(q.Search))
	}
	flags := "(?m)"
	if !q.CaseSensitive {
		flags = "(?mi)"
	}
	re, err := regexp.Compile(flags + pat)
	if err != nil {
		return nil
	}
	return re
}

// Valid reports whether the query can search (SearchQuery.valid).
func (q SearchQuery) Valid() bool { return q.compile() != nil }

func (s *searchState) regexp() *regexp.Regexp {
	if s.built != s.q || (s.re == nil && s.q.Search != "") {
		s.re, s.built = s.q.compile(), s.q
	}
	return s.re
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// wordOK is CodeMirror's word test: neither end of the match is inside a
// word (the character outside or the one inside is not a word character).
func wordOK(text string, a, b int) bool {
	if a == b {
		return true
	}
	before, _ := utf8.DecodeLastRuneInString(text[:a])
	first, _ := utf8.DecodeRuneInString(text[a:])
	last, _ := utf8.DecodeLastRuneInString(text[:b])
	after, _ := utf8.DecodeRuneInString(text[b:])
	okA := a == 0 || !isWordRune(before) || !isWordRune(first)
	okB := b == len(text) || !isWordRune(after) || !isWordRune(last)
	return okA && okB
}

// textWindow is a run of lines joined by "\n", for matching.
type textWindow struct {
	text   string
	first  int
	starts []int // byte offset of each line
}

func (e *Editor) window(first, last int) textWindow {
	buf := e.doc.Buffer()
	w := textWindow{first: first}
	var b strings.Builder
	for l := first; l <= last && l < buf.LineCount(); l++ {
		if l > first {
			b.WriteByte('\n')
		}
		w.starts = append(w.starts, b.Len())
		b.WriteString(buf.Line(l))
	}
	w.text = b.String()
	return w
}

func (w *textWindow) pos(off int) buffer.Pos {
	lo, hi := 0, len(w.starts)-1
	for lo < hi {
		m := (lo + hi + 1) / 2
		if w.starts[m] <= off {
			lo = m
		} else {
			hi = m - 1
		}
	}
	return buffer.Pos{Line: w.first + lo, Col: off - w.starts[lo]}
}

func (w *textWindow) off(p buffer.Pos) int {
	i := p.Line - w.first
	if i < 0 {
		return 0
	}
	if i >= len(w.starts) {
		return len(w.text)
	}
	return w.starts[i] + p.Col
}

// matchesIn returns the query's matches in window w (with their submatch
// offsets), at most limit (-1 for all).
func (e *Editor) matchesIn(w *textWindow, re *regexp.Regexp, whole bool, limit int) [][]int {
	var out [][]int
	for _, m := range re.FindAllStringSubmatchIndex(w.text, -1) {
		if m[0] == m[1] {
			continue
		}
		if whole && !wordOK(w.text, m[0], m[1]) {
			continue
		}
		out = append(out, m)
		if limit >= 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func (e *Editor) allWindow() textWindow {
	return e.window(0, e.doc.Buffer().LineCount()-1)
}

// SearchMatches returns every match of the current query.
func (e *Editor) SearchMatches() []Range {
	re := e.search.regexp()
	if re == nil {
		return nil
	}
	w := e.allWindow()
	var out []Range
	for _, m := range e.matchesIn(&w, re, e.search.q.WholeWord, -1) {
		out = append(out, Range{w.pos(m[0]), w.pos(m[1])})
	}
	return out
}

// OpenSearch opens the find panel and focuses its field (openSearchPanel):
// a selection of at most 100 characters becomes the query.
func (e *Editor) OpenSearch() {
	c := e.doc.PrimaryCursor()
	if !c.Empty() {
		f, t := c.Range()
		if sel := e.doc.Buffer().Slice(f, t); utf8.RuneCountInString(sel) <= 100 {
			e.search.q.Search = strings.ReplaceAll(sel, "\n", `\n`)
		}
	}
	e.search.open = true
	e.search.goTo = false
	e.search.find.SetText(e.search.q.Search)
	e.search.repl.SetText(e.search.q.Replace)
	e.search.focusFind = true
}

// CloseSearch closes the find panel and gives the focus back to the text.
func (e *Editor) CloseSearch() {
	if e.search.open && e.search.lastFocus {
		e.wantFocus = true
	}
	e.search.open = false
}

// SearchOpen reports whether the find panel is open.
func (e *Editor) SearchOpen() bool { return e.search.open }

// SetSearchQuery sets the query (and the panel's fields).
func (e *Editor) SetSearchQuery(q SearchQuery) {
	e.search.q = q
	e.search.find.SetText(q.Search)
	e.search.repl.SetText(q.Replace)
}

// Query returns the current search query.
func (e *Editor) Query() SearchQuery { return e.search.q }

func (e *Editor) selectRange(r Range) {
	e.doc.SetCursors([]buffer.Cursor{{Anchor: r.From, Head: r.To, Goal: -1}}, 0)
	e.doc.Seal()
	e.unfoldAt(r.From.Line)
	e.reveal = true
}

// FindNext selects the first match after the selection, wrapping around
// (findNext); without a valid query it opens the panel.
func (e *Editor) FindNext() bool {
	re := e.search.regexp()
	if re == nil {
		e.OpenSearch()
		return false
	}
	_, to := e.doc.PrimaryCursor().Range()
	w := e.allWindow()
	ms := e.matchesIn(&w, re, e.search.q.WholeWord, -1)
	at := w.off(to)
	for _, m := range ms {
		if m[0] >= at {
			e.selectRange(Range{w.pos(m[0]), w.pos(m[1])})
			return true
		}
	}
	if len(ms) > 0 {
		e.selectRange(Range{w.pos(ms[0][0]), w.pos(ms[0][1])})
		return true
	}
	return false
}

// FindPrevious selects the last match before the selection, wrapping
// around (findPrevious).
func (e *Editor) FindPrevious() bool {
	re := e.search.regexp()
	if re == nil {
		e.OpenSearch()
		return false
	}
	from, _ := e.doc.PrimaryCursor().Range()
	w := e.allWindow()
	ms := e.matchesIn(&w, re, e.search.q.WholeWord, -1)
	at := w.off(from)
	for i := len(ms) - 1; i >= 0; i-- {
		if ms[i][1] <= at {
			e.selectRange(Range{w.pos(ms[i][0]), w.pos(ms[i][1])})
			return true
		}
	}
	if n := len(ms); n > 0 {
		e.selectRange(Range{w.pos(ms[n-1][0]), w.pos(ms[n-1][1])})
		return true
	}
	return false
}

// SelectAllMatches selects every match, up to 1000 (selectMatches, the
// panel's "all").
func (e *Editor) SelectAllMatches() bool {
	re := e.search.regexp()
	if re == nil {
		return false
	}
	w := e.allWindow()
	ms := e.matchesIn(&w, re, e.search.q.WholeWord, 1001)
	if len(ms) == 0 || len(ms) > 1000 {
		return false
	}
	cs := make([]buffer.Cursor, len(ms))
	for i, m := range ms {
		cs[i] = buffer.Cursor{Anchor: w.pos(m[0]), Head: w.pos(m[1]), Goal: -1}
	}
	e.doc.SetCursors(cs, 0)
	e.doc.Seal()
	return true
}

// replacement expands the replace text for match m (getReplacement).
func (e *Editor) replacement(text string, m []int) string {
	r := unquote(e.search.q.Replace)
	if !e.search.q.Regexp {
		return r
	}
	var b strings.Builder
	for i := 0; i < len(r); i++ {
		if r[i] != '$' || i+1 >= len(r) {
			b.WriteByte(r[i])
			continue
		}
		switch c := r[i+1]; {
		case c == '&':
			b.WriteString(text[m[0]:m[1]])
			i++
		case c == '$':
			b.WriteByte('$')
			i++
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(r) && r[j] >= '0' && r[j] <= '9' {
				j++
			}
			digits := r[i+1 : j]
			done := false
			for l := len(digits); l > 0; l-- {
				n, _ := strconv.Atoi(digits[:l])
				if n > 0 && n < len(m)/2 {
					if m[2*n] >= 0 {
						b.WriteString(text[m[2*n]:m[2*n+1]])
					}
					b.WriteString(digits[l:])
					done = true
					break
				}
			}
			if !done {
				b.WriteString("$" + digits)
			}
			i = j - 1
		default:
			b.WriteByte('$')
		}
	}
	return b.String()
}

// ReplaceNext replaces the selected match and selects the next one
// (replaceNext): if the selection is not a match, it only selects the next.
func (e *Editor) ReplaceNext() bool {
	re := e.search.regexp()
	if re == nil {
		e.OpenSearch()
		return false
	}
	if e.ReadOnly {
		return false
	}
	from, to := e.doc.PrimaryCursor().Range()
	w := e.allWindow()
	ms := e.matchesIn(&w, re, e.search.q.WholeWord, -1)
	if len(ms) == 0 {
		return false
	}
	a, b := w.off(from), w.off(to)
	var cur []int
	for _, m := range ms {
		if m[0] == a && m[1] == b {
			cur = m
			break
		}
	}
	if cur == nil {
		return e.FindNext()
	}
	rep := e.replacement(w.text, cur)
	if !e.apply([]buffer.Edit{{From: from, To: to, Text: rep}}, buffer.EditOther) {
		return false
	}
	e.doc.Seal()
	// The next match after the replacement.
	end := e.doc.PrimaryCursor().Head
	w = e.allWindow()
	ms = e.matchesIn(&w, re, e.search.q.WholeWord, -1)
	at := w.off(end)
	for _, m := range ms {
		if m[0] >= at {
			e.selectRange(Range{w.pos(m[0]), w.pos(m[1])})
			return true
		}
	}
	if len(ms) > 0 {
		e.selectRange(Range{w.pos(ms[0][0]), w.pos(ms[0][1])})
	}
	return true
}

// ReplaceAll replaces every match as one undoable edit (replaceAll); it
// returns the number replaced.
func (e *Editor) ReplaceAll() int {
	re := e.search.regexp()
	if re == nil {
		e.OpenSearch()
		return 0
	}
	if e.ReadOnly {
		return 0
	}
	w := e.allWindow()
	ms := e.matchesIn(&w, re, e.search.q.WholeWord, -1)
	if len(ms) == 0 {
		return 0
	}
	edits := make([]buffer.Edit, len(ms))
	for i, m := range ms {
		edits[i] = buffer.Edit{From: w.pos(m[0]), To: w.pos(m[1]), Text: e.replacement(w.text, m)}
	}
	if !e.apply(edits, buffer.EditOther) {
		return 0
	}
	e.doc.Seal()
	return len(ms)
}

// SelectNextOccurrence is Mod-d (selectNextOccurrence): an empty cursor
// selects its word; otherwise the next occurrence of the selected text is
// added as a selection.
func (e *Editor) SelectNextOccurrence() bool {
	cs := e.doc.Cursors()
	buf := e.doc.Buffer()
	for _, c := range cs {
		if c.Empty() {
			// selectWord: every empty cursor selects its word.
			nc := make([]buffer.Cursor, len(cs))
			for i, c := range cs {
				f, t := c.Range()
				if c.Empty() {
					f, t = buf.WordAt(c.Head)
				}
				nc[i] = buffer.Cursor{Anchor: f, Head: t, Goal: -1}
			}
			e.doc.SetCursors(nc, e.doc.Primary())
			e.doc.Seal()
			return true
		}
	}
	f0, t0 := cs[0].Range()
	text := buf.Slice(f0, t0)
	for _, c := range cs[1:] {
		f, t := c.Range()
		if buf.Slice(f, t) != text {
			return false
		}
	}
	// findNextOccurrence: after the main selection, wrapping, skipping
	// ranges already selected.
	w := e.allWindow()
	_, mainTo := e.doc.PrimaryCursor().Range()
	at := w.off(mainTo)
	taken := func(a int) bool {
		for _, c := range cs {
			f, _ := c.Range()
			if w.off(f) == a {
				return true
			}
		}
		return false
	}
	find := func(from, to int) int {
		for i := from; i <= to; {
			j := strings.Index(w.text[i:], text)
			if j < 0 || i+j > to {
				return -1
			}
			if !taken(i + j) {
				return i + j
			}
			i += j + 1
		}
		return -1
	}
	a := find(at, len(w.text))
	if a < 0 {
		a = find(0, at)
	}
	if a < 0 {
		return false
	}
	nc := append(append([]buffer.Cursor(nil), cs...), buffer.Cursor{Anchor: w.pos(a), Head: w.pos(a + len(text)), Goal: -1})
	e.doc.SetCursors(nc, e.doc.Primary())
	e.doc.Seal()
	e.reveal = true
	return true
}

// SelectSelectionMatches is Mod-Shift-l (selectSelectionMatches): every
// occurrence of the selected text becomes a selection (at most 1000).
func (e *Editor) SelectSelectionMatches() bool {
	cs := e.doc.Cursors()
	if len(cs) > 1 || cs[0].Empty() {
		return false
	}
	f, t := cs[0].Range()
	text := e.doc.Buffer().Slice(f, t)
	w := e.allWindow()
	var nc []buffer.Cursor
	main := 0
	for i := 0; i <= len(w.text); {
		j := strings.Index(w.text[i:], text)
		if j < 0 {
			break
		}
		if len(nc) > 1000 {
			return false
		}
		if w.pos(i+j) == f {
			main = len(nc)
		}
		nc = append(nc, buffer.Cursor{Anchor: w.pos(i + j), Head: w.pos(i + j + len(text)), Goal: -1})
		i += j + len(text)
	}
	e.doc.SetCursors(nc, main)
	e.doc.Seal()
	return true
}

// GotoLine moves the cursor as CodeMirror's go-to-line prompt reads its
// input: "line", "line:col", "+n"/"-n" (relative) or "n%".
func (e *Editor) GotoLine(spec string) bool {
	m := regexp.MustCompile(`^([+-])?(\d+)?(:\d+)?(%)?$`).FindStringSubmatch(strings.TrimSpace(spec))
	if m == nil {
		return false
	}
	buf := e.doc.Buffer()
	cur := e.doc.PrimaryCursor().Head
	line := cur.Line + 1
	if m[2] != "" {
		n, _ := strconv.Atoi(m[2])
		switch {
		case m[4] != "":
			pc := float64(n) / 100
			if m[1] != "" {
				pc = pc*float64(map[string]int{"+": 1, "-": -1}[m[1]]) + float64(line)/float64(buf.LineCount())
			}
			line = int(float64(buf.LineCount())*pc + 0.5)
		case m[1] == "+":
			line += n
		case m[1] == "-":
			line -= n
		default:
			line = n
		}
	}
	line = min(max(line, 1), buf.LineCount())
	col := 0
	if m[3] != "" {
		c, _ := strconv.Atoi(m[3][1:])
		col = c - 1
	}
	s := buf.Line(line - 1)
	col = min(max(col, 0), len(s))
	e.doc.SetCursors([]buffer.Cursor{buffer.Caret(buf.Clamp(buffer.Pos{Line: line - 1, Col: col}))}, 0)
	e.doc.Seal()
	e.unfoldAt(line - 1)
	e.reveal = true
	return true
}

// OpenGotoLine opens the go-to-line prompt (Mod-Alt-g, gotoLine).
func (e *Editor) OpenGotoLine() {
	e.search.goTo = true
	e.search.line.SetText("")
	e.search.focusGoto = true
}

// searchKey handles searchKeymap in the editor.
func (e *Editor) searchKey(gtx layout.Context, k key.Event) bool {
	m := k.Modifiers
	shift := m.Contain(key.ModShift)
	switch {
	case k.Name == "F" && m == key.ModShortcut:
		e.OpenSearch()
	case k.Name == key.NameF3 && (m == 0 || m == key.ModShift), k.Name == "G" && (m == key.ModShortcut || m == key.ModShortcut|key.ModShift):
		if shift {
			e.FindPrevious()
		} else {
			e.FindNext()
		}
	case k.Name == "L" && m == key.ModShortcut|key.ModShift:
		e.SelectSelectionMatches()
	case k.Name == "G" && m == key.ModShortcut|key.ModAlt:
		e.OpenGotoLine()
	case k.Name == "D" && m == key.ModShortcut:
		e.SelectNextOccurrence()
	default:
		return false
	}
	return true
}

// drawMatches draws search matches (--search-match with a 1px --accent-dim
// outline; the selected one --accent-dim) while the panel is open, the
// selection's other occurrences (--selection-match), and bracket matches.
func (e *Editor) drawMatches(ops *op.Ops, first, last int) {
	tx := e.textX()
	box := func(r Range, fill color.NRGBA, outline color.NRGBA) {
		for l := max(r.From.Line, first); l <= min(r.To.Line, last); l++ {
			if e.folds.hiddenLine(l) {
				continue
			}
			sl := e.ls.line(e.lineText(l))
			y := e.lineTop(l)
			a, b := float32(0), sl.width
			if l == r.From.Line {
				a = sl.x(r.From.Col)
			}
			if l == r.To.Line {
				b = sl.x(r.To.Col)
			}
			rc := rectF(tx+a, y, tx+b, y+e.lineH)
			if outline.A > 0 {
				o := rc.Inset(-1)
				fillRect(ops, image.Rect(o.Min.X, o.Min.Y, o.Max.X, rc.Min.Y), outline)
				fillRect(ops, image.Rect(o.Min.X, rc.Max.Y, o.Max.X, o.Max.Y), outline)
				fillRect(ops, image.Rect(o.Min.X, rc.Min.Y, rc.Min.X, rc.Max.Y), outline)
				fillRect(ops, image.Rect(rc.Max.X, rc.Min.Y, o.Max.X, rc.Max.Y), outline)
			}
			fillRect(ops, rc, fill)
		}
	}
	prim := e.doc.PrimaryCursor()
	pf, pt := prim.Range()
	if e.search.open {
		if re := e.search.regexp(); re != nil {
			// The visible lines, and as many more as the query has line breaks.
			extra := strings.Count(e.search.q.Search, `\n`) + strings.Count(e.search.q.Search, "\n")
			w := e.window(first, last+extra)
			for _, m := range e.matchesIn(&w, re, e.search.q.WholeWord, 1000) {
				r := Range{w.pos(m[0]), w.pos(m[1])}
				if r.From == pf && r.To == pt {
					box(r, e.th.Color("--accent-dim"), color.NRGBA{})
				} else {
					box(r, e.th.Color("--search-match"), e.th.Color("--accent-dim"))
				}
			}
		}
	}
	// Vim's search (hlsearch) uses the same .cm-searchMatch style.
	for _, r := range e.vimSearchMatches(first, last) {
		box(r, e.th.Color("--search-match"), e.th.Color("--accent-dim"))
	}
	// highlightSelectionMatches: one non-empty selection of 1 to 200
	// characters on one line; nothing if more than 100 matches show.
	if len(e.doc.Cursors()) == 1 && !prim.Empty() && pf.Line == pt.Line && pt.Col-pf.Col <= 200 {
		text := e.lineText(pf.Line)[pf.Col:pt.Col]
		var rs []Range
		for l := first; l <= last; l = e.folds.next(l) {
			s := e.lineText(l)
			for i := 0; i <= len(s); {
				j := strings.Index(s[i:], text)
				if j < 0 {
					break
				}
				a := i + j
				r := Range{buffer.Pos{Line: l, Col: a}, buffer.Pos{Line: l, Col: a + len(text)}}
				if !(r.From.Less(pt) && pf.Less(r.To)) {
					rs = append(rs, r)
				}
				i = a + len(text)
			}
			if len(rs) > 100 {
				rs = nil
				break
			}
		}
		for _, r := range rs {
			box(r, e.th.Color("--selection-match"), color.NRGBA{})
		}
	}
	e.drawBracketMatch(ops, first, last)
}

// The panel.

func (e *Editor) panelHeight() int {
	h := 0
	if e.search.open {
		rows := 2
		if e.ReadOnly {
			rows = 1
		}
		h += rows*e.panelRow() + int(8*e.pxPerDp)
	}
	if e.search.goTo {
		h += e.panelRow() + int(8*e.pxPerDp)
	}
	if e.vim.on && (e.vim.cmdline || e.vim.notice != "") {
		h += e.panelRow() + int(4*e.pxPerDp)
	}
	return h
}

func (e *Editor) panelRow() int { return int(e.lineH*1.25 + 0.5) }

// handlePanel handles the panel's keys (before its fields see them) and
// clicks.
func (e *Editor) handlePanel(gtx layout.Context) {
	s := &e.search
	if s.open {
		for _, fld := range []*widget.Editor{&s.find, &s.repl} {
			for {
				ev, ok := gtx.Event(
					key.Filter{Focus: fld, Name: key.NameReturn, Optional: key.ModShift},
					key.Filter{Focus: fld, Name: key.NameEnter, Optional: key.ModShift},
					key.Filter{Focus: fld, Name: key.NameEscape},
					key.Filter{Focus: fld, Name: key.NameF3, Optional: key.ModShift},
					key.Filter{Focus: fld, Name: "G", Required: key.ModShortcut, Optional: key.ModShift},
					key.Filter{Focus: fld, Name: "F", Required: key.ModShortcut},
				)
				if !ok {
					break
				}
				k, ok := ev.(key.Event)
				if !ok || k.State != key.Press {
					continue
				}
				e.commitQuery()
				shift := k.Modifiers.Contain(key.ModShift)
				switch k.Name {
				case key.NameReturn, key.NameEnter:
					if fld == &s.repl {
						e.ReplaceNext()
					} else if shift {
						e.FindPrevious()
					} else {
						e.FindNext()
					}
				case key.NameEscape:
					e.CloseSearch()
					e.wantFocus = true
				case key.NameF3, "G":
					if shift {
						e.FindPrevious()
					} else {
						e.FindNext()
					}
				case "F":
					s.focusFind = true
				}
			}
			for {
				ev, ok := fld.Update(gtx)
				if !ok {
					break
				}
				if _, ok := ev.(widget.ChangeEvent); ok {
					e.commitQuery()
				}
			}
		}
		if s.next.Clicked(gtx) {
			e.FindNext()
		}
		if s.prev.Clicked(gtx) {
			e.FindPrevious()
		}
		if s.all.Clicked(gtx) {
			e.SelectAllMatches()
		}
		if s.rep.Clicked(gtx) {
			e.ReplaceNext()
		}
		if s.repAll.Clicked(gtx) {
			e.ReplaceAll()
		}
		if s.caseB.Clicked(gtx) {
			s.q.CaseSensitive = !s.q.CaseSensitive
		}
		if s.reB.Clicked(gtx) {
			s.q.Regexp = !s.q.Regexp
		}
		if s.wordB.Clicked(gtx) {
			s.q.WholeWord = !s.q.WholeWord
		}
		if s.close.Clicked(gtx) {
			e.CloseSearch()
			e.wantFocus = true
		}
	}
	if s.goTo {
		for {
			ev, ok := gtx.Event(
				key.Filter{Focus: &s.line, Name: key.NameReturn},
				key.Filter{Focus: &s.line, Name: key.NameEnter},
				key.Filter{Focus: &s.line, Name: key.NameEscape},
			)
			if !ok {
				break
			}
			if k, ok := ev.(key.Event); ok && k.State == key.Press {
				if k.Name != key.NameEscape {
					e.GotoLine(s.line.Text())
				}
				s.goTo = false
				e.wantFocus = true
			}
		}
		if s.gotoB.Clicked(gtx) {
			e.GotoLine(s.line.Text())
			s.goTo = false
			e.wantFocus = true
		}
		if s.gotoClose.Clicked(gtx) {
			s.goTo = false
			e.wantFocus = true
		}
	}
	s.lastFocus = gtx.Focused(&s.find) || gtx.Focused(&s.repl)
}

func (e *Editor) commitQuery() {
	q := e.search.q
	q.Search = e.search.find.Text()
	q.Replace = e.search.repl.Text()
	e.search.q = q
}

func (e *Editor) material(gtx layout.Context, c color.NRGBA) op.CallOp {
	m := op.Record(gtx.Ops)
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	return m.Stop()
}

// layoutPanel draws the panels below the text.
func (e *Editor) layoutPanel(gtx layout.Context) {
	y := e.size.Y
	if y >= e.full.Y {
		return
	}
	ops := gtx.Ops
	fillRect(ops, image.Rect(0, y, e.full.X, e.full.Y), e.th.Color("--bg-raised"))
	fillRect(ops, image.Rect(0, y, e.full.X, y+max(1, int(e.pxPerDp))), e.th.Color("--border"))
	pad := int(4 * e.pxPerDp)
	row := e.panelRow()
	s := &e.search
	if s.open {
		y += pad
		x := pad
		x += e.field(gtx, &s.find, x, y, "Find", &s.focusFind) + pad
		x += e.button(gtx, &s.next, x, y, "next") + pad
		x += e.button(gtx, &s.prev, x, y, "previous") + pad
		x += e.button(gtx, &s.all, x, y, "all") + pad
		x += e.checkbox(gtx, &s.caseB, x, y, "match case", s.q.CaseSensitive) + pad
		x += e.checkbox(gtx, &s.reB, x, y, "regexp", s.q.Regexp) + pad
		e.checkbox(gtx, &s.wordB, x, y, "by word", s.q.WholeWord)
		e.button(gtx, &s.close, e.full.X-pad-e.textWidth("×")-2*pad, y, "×")
		if !e.ReadOnly {
			y += row
			x = pad
			var none bool
			x += e.field(gtx, &s.repl, x, y, "Replace", &none) + pad
			x += e.button(gtx, &s.rep, x, y, "replace") + pad
			e.button(gtx, &s.repAll, x, y, "replace all")
		}
		y += row + pad
	}
	if s.goTo {
		y += pad
		x := pad
		x += e.label(gtx, x, y, "Go to line", e.th.Color("--fg")) + pad
		x += e.field(gtx, &s.line, x, y, "", &s.focusGoto) + pad
		e.button(gtx, &s.gotoB, x, y, "go")
		e.button(gtx, &s.gotoClose, e.full.X-pad-e.textWidth("×")-2*pad, y, "×")
		y += row + pad
	}
	if e.vim.on && (e.vim.cmdline || e.vim.notice != "") {
		y += pad / 2
		txt := e.vim.notice
		if e.vim.cmdline {
			txt = e.vim.prompt + e.vim.input
		}
		w := e.label(gtx, pad, y, txt, e.th.Color("--fg"))
		if e.vim.cmdline {
			fillRect(ops, image.Rect(pad+w, y+row/6, pad+w+int(max(1, 2*e.pxPerDp)), y+row-row/6), e.th.Color("--accent"))
		}
	}
}

func (e *Editor) textWidth(s string) int { return int(e.ls.line(s).width + 0.5) }

// label draws one line of text with its box's top-left at (x, y); it
// returns the width.
func (e *Editor) label(gtx layout.Context, x, y int, s string, c color.NRGBA) int {
	sl := e.ls.line(s)
	ty := float32(y) + (float32(e.panelRow())-e.lineH)/2
	e.drawGlyphRuns(gtx.Ops, sl, nil, float32(x), ty, c)
	return int(sl.width + 0.5)
}

func (e *Editor) button(gtx layout.Context, cl *widget.Clickable, x, y int, s string) int {
	pad := int(6 * e.pxPerDp)
	w := e.textWidth(s) + 2*pad
	h := e.panelRow()
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	hand.Layout(gtx, cl, func(gtx layout.Context) layout.Dimensions {
		bg := e.th.Color("--bg-editor")
		if cl.Hovered() {
			bg = e.th.Color("--bg-hover")
		}
		r := image.Rect(0, 0, w, h)
		fillRect(gtx.Ops, r, e.th.Color("--border"))
		fillRect(gtx.Ops, r.Inset(max(1, int(e.pxPerDp))), bg)
		sl := e.ls.line(s)
		e.drawGlyphRuns(gtx.Ops, sl, nil, float32(pad), (float32(h)-e.lineH)/2, e.th.Color("--fg"))
		return layout.Dimensions{Size: r.Max}
	})
	return w
}

func (e *Editor) checkbox(gtx layout.Context, cl *widget.Clickable, x, y int, s string, on bool) int {
	box := int(12 * e.pxPerDp)
	gap := int(4 * e.pxPerDp)
	w := box + gap + e.textWidth(s)
	h := e.panelRow()
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	hand.Layout(gtx, cl, func(gtx layout.Context) layout.Dimensions {
		by := (h - box) / 2
		r := image.Rect(0, by, box, by+box)
		fillRect(gtx.Ops, r, e.th.Color("--fg-muted"))
		fillRect(gtx.Ops, r.Inset(max(1, int(e.pxPerDp))), e.th.Color("--bg-editor"))
		if on {
			fillRect(gtx.Ops, r.Inset(int(3*e.pxPerDp)), e.th.Color("--accent"))
		}
		e.drawGlyphRuns(gtx.Ops, e.ls.line(s), nil, float32(box+gap), (float32(h)-e.lineH)/2, e.th.Color("--fg"))
		return layout.Dimensions{Size: image.Pt(w, h)}
	})
	return w
}

// field lays out a one-line text field of 24 characters with a
// placeholder; *focus asks for the keyboard focus (and selects the text).
func (e *Editor) field(gtx layout.Context, fld *widget.Editor, x, y int, placeholder string, focus *bool) int {
	fld.SingleLine = true
	w := int(24 * e.ls.cellW)
	h := e.panelRow()
	if *focus {
		*focus = false
		gtx.Execute(key.FocusCmd{Tag: fld})
		fld.SetCaret(fld.Len(), 0)
	}
	border := e.th.Color("--border")
	if gtx.Focused(fld) {
		border = e.th.Color("--accent")
	}
	r := image.Rect(x, y, x+w, y+h)
	fillRect(gtx.Ops, r, border)
	fillRect(gtx.Ops, r.Inset(max(1, int(e.pxPerDp))), e.th.Color("--bg-editor"))
	pad := int(4 * e.pxPerDp)
	if fld.Len() == 0 && placeholder != "" {
		e.label(gtx, x+pad, y, placeholder, e.th.Color("--fg-faint"))
	}
	defer op.Offset(image.Pt(x+pad, y+(h-int(e.lineH))/2)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(w-2*pad, int(e.lineH)))
	size := unit.Sp(e.fontSize())
	if gtx.Metric.PxPerSp > 0 && gtx.Metric.PxPerDp > 0 {
		size = unit.Sp(e.fontSize() * gtx.Metric.PxPerDp / gtx.Metric.PxPerSp)
	}
	sel := e.th.Color("--selection")
	fld.Layout(gtx, e.sh, e.face.Font, size, e.material(gtx, e.th.Color("--fg")), e.material(gtx, sel))
	return w
}
