package editor

// The completion popup: @codemirror/autocomplete 6.20.4 (autocompletion()
// in lib/editorSetup.ts) with lib/lsp.ts as its source. The host answers
// Hooks.Complete with ShowCompletions; the editor filters and ranks the
// items as the user types (FuzzyMatcher, ported below), keeps the server's
// order among equal matches (lib/lsp.ts boost -i/10), and asks again when
// the list was incomplete or the typed text stops being a word
// (validFor /^[\w$]*$/).
//
// Keys (completionKeymap, Prec.highest): Ctrl-Space (macOS also Alt-` and
// Alt-i) opens; while open, Down/Up and PageDown/PageUp move (wrapping),
// Enter accepts, Escape closes. A click on an item accepts it.
//
// The language server's completions are plain text: Flint tells servers
// it has no snippet support (internal/lsp/server.go snippetSupport: false),
// so there is no snippet expansion here either.

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/io/key"
	"gioui.org/layout"

	"flint/nativeui/editor/buffer"
)

// CompletionItem is one completion (lib/lsp.ts maps LSP items to these).
type CompletionItem struct {
	Label  string
	Detail string // shown after the label, in --fg-faint
	Info   string // documentation, shown beside the list for the selected item
	// Type is CodeMirror's completion type, which picks the icon:
	// "function", "method", "class", "interface", "variable", "constant",
	// "type", "enum", "property", "keyword", "namespace", "text".
	Type string
	// Apply is the text inserted in place of [from, cursor); "" means Label.
	Apply    string
	SortText string
	// Boost raises (or lowers) the item among equal matches.
	Boost float64
}

type compOption struct {
	item    int
	score   float64
	matched []int
}

type completionState struct {
	open       bool
	from       buffer.Pos
	items      []CompletionItem
	incomplete bool
	options    []compOption
	selected   int
	first      int // first visible row
	asked      bool
	askedAt    buffer.Pos
}

// maxRendered is the rows shown (max-height: 10em at line-height 1.2).
const compRows = 8

// fuzzy is CodeMirror's FuzzyMatcher.match; it returns the score and the
// matched [from, to) byte ranges of word, or false.
func fuzzy(pattern, word string) (score float64, matched []int, ok bool) {
	const (
		notFull  = -100
		caseFold = -200
		byWord   = -100
		notStart = -700
		gap      = -1100
	)
	if pattern == "" {
		return notFull, nil, true
	}
	if len(word) < len(pattern) {
		return 0, nil, false
	}
	var chars, folded []rune
	for _, r := range pattern {
		chars = append(chars, r)
		u := unicode.ToUpper(r)
		if u == r {
			u = unicode.ToLower(r)
		}
		folded = append(folded, u)
	}
	n := len(chars)
	if n == 1 {
		first, size := utf8.DecodeRuneInString(word)
		s := float64(0)
		if size != len(word) {
			s = notFull
		}
		switch first {
		case chars[0]:
		case folded[0]:
			s += caseFold
		default:
			return 0, nil, false
		}
		return s, []int{0, size}, true
	}
	direct := strings.Index(word, pattern)
	if direct == 0 {
		s := float64(0)
		if len(word) != len(pattern) {
			s = notFull
		}
		return s, []int{0, len(pattern)}, true
	}
	any := make([]int, n)
	anyTo := 0
	if direct < 0 {
		for i := 0; i < len(word) && i < 200 && anyTo < n; {
			r, size := utf8.DecodeRuneInString(word[i:])
			if r == chars[anyTo] || r == folded[anyTo] {
				any[anyTo] = i
				anyTo++
			}
			i += size
		}
		if anyTo < n {
			return 0, nil, false
		}
	}
	precise := make([]int, n)
	preciseTo := 0
	byWordPos := make([]int, n)
	byWordTo, byWordFolded := 0, false
	adjacentTo, adjacentStart, adjacentEnd := 0, -1, -1
	hasLower := strings.IndexFunc(word, func(r rune) bool { return r >= 'a' && r <= 'z' }) >= 0
	wordAdjacent := true
	prevType := 0
	for i := 0; i < len(word) && i < 200 && byWordTo < n; {
		r, size := utf8.DecodeRuneInString(word[i:])
		if direct < 0 {
			if preciseTo < n && r == chars[preciseTo] {
				precise[preciseTo] = i
				preciseTo++
			}
			if adjacentTo < n {
				if r == chars[adjacentTo] || r == folded[adjacentTo] {
					if adjacentTo == 0 {
						adjacentStart = i
					}
					adjacentEnd = i + size
					adjacentTo++
				} else {
					adjacentTo = 0
				}
			}
		}
		typ := 0 // non-word
		switch {
		case unicode.IsUpper(r):
			typ = 1
		case unicode.IsLower(r) || unicode.IsDigit(r):
			typ = 2
		}
		if i == 0 || (typ == 1 && hasLower) || (prevType == 0 && typ != 0) {
			if chars[byWordTo] == r || folded[byWordTo] == r {
				if chars[byWordTo] != r {
					byWordFolded = true
				}
				byWordPos[byWordTo] = i
				byWordTo++
			} else if byWordTo > 0 {
				wordAdjacent = false
			}
		}
		prevType = typ
		i += size
	}
	result := func(s float64, pos []int) (float64, []int, bool) {
		var out []int
		for _, p := range pos {
			_, size := utf8.DecodeRuneInString(word[p:])
			if len(out) > 0 && out[len(out)-1] == p {
				out[len(out)-1] = p + size
			} else {
				out = append(out, p, p+size)
			}
		}
		return s - float64(len(word)), out, true
	}
	fold := func(b bool) float64 {
		if b {
			return caseFold
		}
		return 0
	}
	if byWordTo == n && byWordPos[0] == 0 && wordAdjacent {
		return result(byWord+fold(byWordFolded), byWordPos)
	}
	if adjacentTo == n && adjacentStart == 0 {
		s := float64(caseFold - len(word))
		if adjacentEnd != len(word) {
			s += notFull
		}
		return s, []int{0, adjacentEnd}, true
	}
	if direct > -1 {
		return float64(notStart - len(word)), []int{direct, direct + len(pattern)}, true
	}
	if adjacentTo == n {
		return float64(caseFold + notStart - len(word)), []int{adjacentStart, adjacentEnd}, true
	}
	if byWordTo == n {
		g := float64(0)
		if !wordAdjacent {
			g = gap
		}
		return result(byWord+fold(byWordFolded)+notStart+g, byWordPos)
	}
	if n == 2 {
		return 0, nil, false
	}
	ns := float64(0)
	if any[0] != 0 {
		ns = notStart
	}
	return result(ns+caseFold+gap, any)
}

// ShowCompletions answers Hooks.Complete: items that replace the text from
// `from` to the cursor. It is dropped if the cursor left the line or moved
// before `from` meanwhile.
func (e *Editor) ShowCompletions(from buffer.Pos, items []CompletionItem, incomplete bool) {
	c := e.doc.PrimaryCursor()
	if !c.Empty() || c.Head.Line != from.Line || c.Head.Col < from.Col || len(items) == 0 {
		e.closeCompletion()
		return
	}
	e.comp = completionState{open: true, from: from, items: slices.Clone(items), incomplete: incomplete}
	e.refilter()
}

// refilter ranks the items against the text typed since `from`
// (sortOptions); no match closes the popup.
func (e *Editor) refilter() {
	cs := &e.comp
	h := e.doc.PrimaryCursor().Head
	pattern := e.lineText(h.Line)[cs.from.Col:h.Col]
	cs.options = cs.options[:0]
	for i, it := range cs.items {
		s, m, ok := fuzzy(pattern, it.Label)
		if !ok {
			continue
		}
		cs.options = append(cs.options, compOption{item: i, score: s + it.Boost, matched: m})
	}
	slices.SortStableFunc(cs.options, func(a, b compOption) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		ka, kb := cs.items[a.item].SortText, cs.items[b.item].SortText
		if ka == "" {
			ka = cs.items[a.item].Label
		}
		if kb == "" {
			kb = cs.items[b.item].Label
		}
		return strings.Compare(ka, kb)
	})
	if len(cs.options) == 0 {
		e.closeCompletion()
		return
	}
	cs.selected, cs.first = 0, 0
}

// CompletionOpen reports whether the popup is open, and its items' labels
// in order.
func (e *Editor) CompletionOpen() ([]string, bool) {
	if !e.comp.open {
		return nil, false
	}
	out := make([]string, len(e.comp.options))
	for i, o := range e.comp.options {
		out[i] = e.comp.items[o.item].Label
	}
	return out, true
}

// CompletionSelected returns the selected row.
func (e *Editor) CompletionSelected() int { return e.comp.selected }

func (e *Editor) closeCompletion() {
	e.comp.open = false
	e.comp.asked = false
}

// StartCompletion asks for completions at the cursor (Ctrl-Space).
func (e *Editor) StartCompletion() {
	if e.Hooks.Complete == nil {
		return
	}
	h := e.doc.PrimaryCursor().Head
	e.comp.asked, e.comp.askedAt = true, h
	e.Hooks.Complete(h, true)
}

// typedCompletion asks for completions after typing, as lib/lsp.ts's source
// accepts: after a word character or one of . : > " ' /.
func (e *Editor) typedCompletion(s string) {
	if e.Hooks.Complete == nil || len(e.doc.Cursors()) > 1 {
		return
	}
	h := e.doc.PrimaryCursor().Head
	if e.comp.open && !e.comp.incomplete {
		text := e.lineText(h.Line)
		if h.Line == e.comp.from.Line && h.Col >= e.comp.from.Col && isWordText(text[e.comp.from.Col:h.Col]) {
			e.refilter()
			return
		}
	}
	r, _ := utf8.DecodeLastRuneInString(s)
	word := e.wordBefore(h)
	if word.Col == h.Col && !strings.ContainsRune(".:>\"'/", r) {
		e.closeCompletion()
		return
	}
	e.comp.asked, e.comp.askedAt = true, h
	e.Hooks.Complete(h, false)
}

func isWordText(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isIdentByte(s[i]) {
			return false
		}
	}
	return true
}

// completionFollow closes the popup when the cursor leaves the completed
// word and refilters when it moved within it (Backspace).
func (e *Editor) completionFollow() {
	cs := &e.comp
	if !cs.open {
		return
	}
	c := e.doc.PrimaryCursor()
	if !c.Empty() || len(e.doc.Cursors()) > 1 || c.Head.Line != cs.from.Line || c.Head.Col < cs.from.Col {
		e.closeCompletion()
		return
	}
	if !isWordText(e.lineText(c.Head.Line)[cs.from.Col:c.Head.Col]) {
		e.closeCompletion()
		return
	}
	if c.Head != cs.askedAt {
		sel := cs.selected
		e.refilter()
		cs.askedAt = c.Head
		if cs.open && sel < len(cs.options) && sel != 0 {
			cs.selected = sel
		}
	}
}

func (e *Editor) moveCompletion(by int, page bool) {
	cs := &e.comp
	n := len(cs.options)
	if n == 0 {
		return
	}
	if page {
		by *= compRows
		s := cs.selected + by
		cs.selected = min(max(s, 0), n-1)
	} else {
		cs.selected = ((cs.selected+by)%n + n) % n
	}
	if cs.selected < cs.first {
		cs.first = cs.selected
	} else if cs.selected >= cs.first+compRows {
		cs.first = cs.selected - compRows + 1
	}
}

// AcceptCompletion inserts the selected item at every cursor whose text
// before it matches the primary's (insertCompletionText).
func (e *Editor) AcceptCompletion() bool {
	cs := &e.comp
	if !cs.open || cs.selected >= len(cs.options) {
		return false
	}
	it := cs.items[cs.options[cs.selected].item]
	text := it.Apply
	if text == "" {
		text = it.Label
	}
	h := e.doc.PrimaryCursor().Head
	n := h.Col - cs.from.Col
	prefix := e.lineText(h.Line)[cs.from.Col:h.Col]
	var edits []buffer.Edit
	for _, c := range e.doc.Cursors() {
		f, t := c.Range()
		if c.Empty() && t.Col >= n && e.lineText(t.Line)[t.Col-n:t.Col] == prefix {
			f = buffer.Pos{Line: t.Line, Col: t.Col - n}
		}
		edits = append(edits, buffer.Edit{From: f, To: t, Text: text})
	}
	e.closeCompletion()
	e.doc.Seal()
	ok := e.apply(edits, buffer.EditOther)
	e.doc.Seal()
	return ok
}

// completionKey handles completionKeymap.
func (e *Editor) completionKey(k key.Event) bool {
	m := k.Modifiers
	if (k.Name == key.NameSpace && m == key.ModCtrl) || (isMac() && m == key.ModAlt && (k.Name == "`" || k.Name == "I")) {
		e.StartCompletion()
		return e.Hooks.Complete != nil
	}
	if !e.comp.open || m != 0 {
		return false
	}
	switch k.Name {
	case key.NameEscape:
		e.closeCompletion()
	case key.NameDownArrow:
		e.moveCompletion(1, false)
	case key.NameUpArrow:
		e.moveCompletion(-1, false)
	case key.NamePageDown:
		e.moveCompletion(1, true)
	case key.NamePageUp:
		e.moveCompletion(-1, true)
	case key.NameReturn, key.NameEnter:
		e.AcceptCompletion()
	default:
		return false
	}
	return true
}

// completionIcons are CodeMirror's icons by type (.cm-completionIcon-*).
var completionIcons = map[string]string{
	"function": "ƒ", "method": "ƒ", "class": "○", "interface": "◌", "variable": "𝑥",
	"constant": "𝐶", "type": "𝑡", "enum": "∪", "property": "□", "keyword": "🔑︎",
	"namespace": "▢", "text": "abc",
}

func (e *Editor) drawCompletion(gtx layout.Context) {
	cs := &e.comp
	if !cs.open || len(cs.options) == 0 {
		return
	}
	fg, faint := e.th.Color("--fg"), e.th.Color("--fg-faint")
	icon := fg
	icon.A = uint8(int(icon.A) * 6 / 10) // opacity: 0.6
	last := min(len(cs.options), cs.first+compRows)
	var lines []popLine
	for i := cs.first; i < last; i++ {
		o := cs.options[i]
		it := cs.items[o.item]
		ic := completionIcons[it.Type]
		segs := []popSeg{{text: padCells(ic, 2) + " ", c: icon}}
		// The label with its matched characters underlined
		// (.cm-completionMatchedText).
		at := 0
		for k := 0; k+1 < len(o.matched); k += 2 {
			a, b := o.matched[k], o.matched[k+1]
			if a > at {
				segs = append(segs, popSeg{text: it.Label[at:a], c: fg})
			}
			segs = append(segs, popSeg{text: it.Label[a:b], c: fg, underline: true})
			at = b
		}
		if at < len(it.Label) {
			segs = append(segs, popSeg{text: it.Label[at:], c: fg})
		}
		if it.Detail != "" {
			segs = append(segs, popSeg{text: "  " + truncateCells(it.Detail, 60), c: faint})
		}
		l := popLine{segs: segs}
		if i == cs.selected {
			l.bg = e.th.Color("--accent-dim")
		}
		lines = append(lines, l)
	}
	anchor := e.PosRect(cs.from)
	x, y := float32(anchor.Min.X)-3*e.pxPerDp-e.ls.line(padCells("", 3)).width, float32(anchor.Max.Y)
	above := false
	if y+float32(len(lines))*e.lineH+2 > float32(e.size.Y) && float32(anchor.Min.Y) > float32(len(lines))*e.lineH {
		y, above = float32(anchor.Min.Y), true
	}
	box, rows := e.drawPopup(gtx.Ops, lines, x, y, above, 3*e.pxPerDp, 0, 250*e.pxPerDp)
	e.popups = append(e.popups, popupArea{r: box, kind: popCompletion, rows: rows})
	// The selected item's documentation beside the list (.cm-completionInfo).
	if info := cs.items[cs.options[cs.selected].item].Info; info != "" {
		cols := int(420 * e.pxPerDp / e.ls.cellW)
		var il []popLine
		for _, s := range wrapText(info, cols, e.tabWidth) {
			il = append(il, popLine{segs: []popSeg{{text: s, c: fg}}})
		}
		if len(il) > compRows*2 {
			il = append(il[:compRows*2-1], popLine{segs: []popSeg{{text: "…", c: faint}}})
		}
		ib, _ := e.drawPopup(gtx.Ops, il, float32(box.Max.X), float32(box.Min.Y), false, 6*e.pxPerDp, 3*e.pxPerDp, 0)
		e.popups = append(e.popups, popupArea{r: ib, kind: popCompletion})
	}
}

// padCells pads s with spaces to n characters.
func padCells(s string, n int) string {
	if k := utf8.RuneCountInString(s); k < n {
		return s + strings.Repeat(" ", n-k)
	}
	return s
}
