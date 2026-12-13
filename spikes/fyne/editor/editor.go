package main

import (
	"image/color"
	"math"
	"sort"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/widget"
	"github.com/go-text/typesetting/segmenter"
)

// Editor is a prototype code editor widget. It draws only the visible lines:
// one canvas.Text per highlighted token (Fyne caches a GL texture per distinct
// (text, color, size, style), so common tokens are shared across lines), plus
// rectangles for selections and carets. All state is touched on Fyne's main
// goroutine only (widget callbacks and fyne.Do).
type Editor struct {
	widget.BaseWidget

	buf     *Buffer
	hl      *Highlighter
	cursors []Cursor // sorted by Head, non-overlapping
	primary int

	scrollX, scrollY float32
	focused          bool
	dragging         bool

	textSize      float32
	style         fyne.TextStyle
	cw, lineH     float32
	gutterW, padX float32
	tabWidth      int
	textDY        float32 // vertical offset of text in a line

	clusterWidth map[string]float32
	lineBreaks   map[string][]int
	seg          segmenter.Segmenter

	// Stats of the last layout, read by the benchmark harness.
	Stats struct {
		HL         time.Duration // re-highlighting in the last layout
		HLLines    int
		Layout     time.Duration // the whole layout of the visible part
		TextObjs   int
		EditApply  time.Duration
		LastEditAt time.Time
	}
	// OnLayout, when set, is called after each layout (bench harness hook).
	OnLayout func()
	// OnInput, when set, is called after each input handler with its start and
	// end time (bench harness hook).
	OnInput func(kind string, start, end time.Time)
}

func (e *Editor) input(kind string, start time.Time) {
	if e.OnInput != nil {
		e.OnInput(kind, start, time.Now())
	}
}

var palette = [numKinds]color.Color{
	KPlain:   color.NRGBA{0xd4, 0xd4, 0xd4, 0xff},
	KKeyword: color.NRGBA{0xc5, 0x86, 0xc0, 0xff},
	KType:    color.NRGBA{0x4e, 0xc9, 0xb0, 0xff},
	KString:  color.NRGBA{0xce, 0x91, 0x78, 0xff},
	KNumber:  color.NRGBA{0xb5, 0xce, 0xa8, 0xff},
	KComment: color.NRGBA{0x6a, 0x99, 0x55, 0xff},
	KFunc:    color.NRGBA{0xdc, 0xdc, 0xaa, 0xff},
	KPunct:   color.NRGBA{0xa0, 0xa0, 0xa0, 0xff},
}

var (
	colBg         = color.NRGBA{0x1e, 0x1e, 0x1e, 0xff}
	colGutter     = color.NRGBA{0x1e, 0x1e, 0x1e, 0xff}
	colLineNum    = color.NRGBA{0x85, 0x85, 0x85, 0xff}
	colActiveLine = color.NRGBA{0x2a, 0x2d, 0x2e, 0xff}
	colSelection  = color.NRGBA{0x26, 0x4f, 0x78, 0xff}
	colCaret      = color.NRGBA{0xae, 0xaf, 0xad, 0xff}
)

func NewEditor(text string) *Editor {
	e := &Editor{textSize: 14, tabWidth: 4, padX: 8}
	e.style = fyne.TextStyle{Monospace: true}
	e.clusterWidth = map[string]float32{}
	e.lineBreaks = map[string][]int{}
	e.SetText(text)
	e.ExtendBaseWidget(e)
	return e
}

func (e *Editor) SetText(text string) {
	e.buf = NewBuffer(text)
	e.hl = NewHighlighter(e.buf)
	e.cursors = []Cursor{{Goal: -1}}
	e.primary = 0
	e.scrollX, e.scrollY = 0, 0
}

func (e *Editor) Buffer() *Buffer { return e.buf }

func (e *Editor) measure() {
	if e.cw != 0 {
		return
	}
	s := fyne.MeasureText("MMMMMMMMMM", e.textSize, e.style)
	e.cw = s.Width / 10
	e.lineH = float32(math.Ceil(float64(s.Height * 1.25)))
	e.textDY = (e.lineH - s.Height) / 2
}

func (e *Editor) CreateRenderer() fyne.WidgetRenderer {
	e.measure()
	r := &edRenderer{e: e}
	r.bg = canvas.NewRectangle(colBg)
	r.active = canvas.NewRectangle(colActiveLine)
	r.gutter = canvas.NewRectangle(colGutter)
	return r
}

// --- geometry -------------------------------------------------------------

func isSimpleASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 || s[i] == '\t' {
			return false
		}
	}
	return true
}

// clusterBreaks returns the byte offsets of grapheme cluster starts in s,
// plus len(s). Only used for lines with non-ASCII text or tabs.
func (e *Editor) clusterBreaks(s string) []int {
	if b, ok := e.lineBreaks[s]; ok {
		return b
	}
	if len(e.lineBreaks) > 4096 {
		clear(e.lineBreaks)
	}
	var out []int
	if isASCIIOnly(s) {
		out = make([]int, 0, len(s)+1)
		for i := 0; i <= len(s); i++ {
			out = append(out, i)
		}
	} else {
		e.seg.Init([]rune(s))
		it := e.seg.GraphemeIterator()
		for it.Next() {
			out = append(out, it.Grapheme().OffsetInBytes)
		}
		out = append(out, len(s))
	}
	e.lineBreaks[s] = out
	return out
}

func isASCIIOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func (e *Editor) clusterW(cl string) float32 {
	if len(cl) == 1 && cl[0] < 0x80 {
		return e.cw
	}
	if w, ok := e.clusterWidth[cl]; ok {
		return w
	}
	w := fyne.MeasureText(cl, e.textSize, e.style).Width
	e.clusterWidth[cl] = w
	return w
}

func (e *Editor) tabStop(x float32) float32 {
	tw := e.cw * float32(e.tabWidth)
	return float32(math.Floor(float64(x/tw))+1) * tw
}

// colX is the x offset (from the text origin) of byte column col in line s.
func (e *Editor) colX(s string, col int) float32 {
	if col > len(s) {
		col = len(s)
	}
	if isSimpleASCII(s[:col]) {
		return float32(col) * e.cw
	}
	br := e.clusterBreaks(s)
	x := float32(0)
	for i := 0; i+1 < len(br) && br[i] < col; i++ {
		cl := s[br[i]:br[i+1]]
		if cl == "\t" {
			x = e.tabStop(x)
		} else {
			x += e.clusterW(cl)
		}
	}
	return x
}

// xCol is the column nearest to x in line s (on a cluster boundary).
func (e *Editor) xCol(s string, x float32) int {
	if x <= 0 {
		return 0
	}
	if isSimpleASCII(s) {
		c := int(x/e.cw + 0.5)
		if c > len(s) {
			c = len(s)
		}
		return c
	}
	br := e.clusterBreaks(s)
	cx := float32(0)
	for i := 0; i+1 < len(br); i++ {
		cl := s[br[i]:br[i+1]]
		nx := cx + e.clusterW(cl)
		if cl == "\t" {
			nx = e.tabStop(cx)
		}
		if x < (cx+nx)/2 {
			return br[i]
		}
		cx = nx
	}
	return len(s)
}

func (e *Editor) nextCol(s string, col int) int {
	if col >= len(s) {
		return len(s)
	}
	if isASCIIOnly(s) {
		return col + 1
	}
	br := e.clusterBreaks(s)
	i := sort.SearchInts(br, col+1)
	return br[i]
}

func (e *Editor) prevCol(s string, col int) int {
	if col <= 0 {
		return 0
	}
	if isASCIIOnly(s) {
		return col - 1
	}
	br := e.clusterBreaks(s)
	i := sort.SearchInts(br, col)
	return br[i-1]
}

func (e *Editor) textOriginX() float32 { return e.gutterW + e.padX - e.scrollX }

func (e *Editor) posAt(p fyne.Position) Pos {
	line := int((p.Y + e.scrollY) / e.lineH)
	if line >= len(e.buf.Lines) {
		line = len(e.buf.Lines) - 1
	}
	if line < 0 {
		line = 0
	}
	return Pos{line, e.xCol(e.buf.Lines[line], p.X-e.textOriginX())}
}

// --- scrolling ------------------------------------------------------------

func (e *Editor) maxScrollY() float32 {
	m := float32(len(e.buf.Lines))*e.lineH - e.Size().Height + e.lineH*3
	if m < 0 {
		return 0
	}
	return m
}

func (e *Editor) ScrollTo(y float32) {
	if y < 0 {
		y = 0
	}
	if m := e.maxScrollY(); y > m {
		y = m
	}
	e.scrollY = y
	e.Refresh()
}

func (e *Editor) ScrollY() float32 { return e.scrollY }
func (e *Editor) LineHeight() float32 {
	e.measure()
	return e.lineH
}

func (e *Editor) Scrolled(ev *fyne.ScrollEvent) {
	defer e.input("scroll", time.Now())
	e.scrollY -= ev.Scrolled.DY
	e.scrollX -= ev.Scrolled.DX
	if e.scrollX < 0 {
		e.scrollX = 0
	}
	e.ScrollTo(e.scrollY)
}

func (e *Editor) revealHead() {
	h := e.cursors[e.primary].Head
	top := float32(h.Line) * e.lineH
	if top < e.scrollY {
		e.scrollY = top
	} else if bottom := top + e.lineH; bottom > e.scrollY+e.Size().Height {
		e.scrollY = bottom - e.Size().Height
	}
	textW := e.Size().Width - e.gutterW - e.padX*2
	x := e.colX(e.buf.Lines[h.Line], h.Col)
	if x < e.scrollX {
		e.scrollX = x
	} else if x > e.scrollX+textW-e.cw {
		e.scrollX = x - textW + e.cw*4
	}
}

// --- cursors and editing --------------------------------------------------

func (e *Editor) Cursors() []Cursor { return e.cursors }

// SetCursors replaces all cursors (sorted and merged); the last is primary.
func (e *Editor) SetCursors(cs []Cursor) {
	prim := cs[len(cs)-1].Head
	e.cursors = append([]Cursor(nil), cs...)
	e.normalize()
	for i, c := range e.cursors {
		if c.Head == prim {
			e.primary = i
		}
	}
	e.Refresh()
}

func (e *Editor) normalize() {
	for i := range e.cursors {
		e.cursors[i].Anchor = e.buf.Clamp(e.cursors[i].Anchor)
		e.cursors[i].Head = e.buf.Clamp(e.cursors[i].Head)
	}
	sort.SliceStable(e.cursors, func(i, j int) bool { return e.cursors[i].Head.Less(e.cursors[j].Head) })
	out := e.cursors[:0]
	for _, c := range e.cursors {
		if n := len(out); n > 0 {
			_, pto := out[n-1].Range()
			from, _ := c.Range()
			if from.Less(pto) || (from == pto && (c.Empty() || out[n-1].Empty())) {
				out[n-1] = c // merge overlapping: keep the later one
				continue
			}
		}
		out = append(out, c)
	}
	e.cursors = out
	if e.primary >= len(e.cursors) {
		e.primary = len(e.cursors) - 1
	}
}

// replaceSelections replaces every selection (or inserts at every caret) with
// text, or with what fn returns for that cursor when fn is set.
func (e *Editor) applyEdits(edits []Edit) {
	t0 := time.Now()
	ends, changes := e.buf.Apply(edits)
	for _, c := range changes {
		e.hl.Changed(c)
	}
	for i := range e.cursors {
		e.cursors[i] = Cursor{Anchor: ends[i], Head: ends[i], Goal: -1}
	}
	e.normalize()
	e.Stats.EditApply = time.Since(t0)
	e.Stats.LastEditAt = t0
	e.revealHead()
	e.Refresh()
}

func (e *Editor) Insert(text string) {
	edits := make([]Edit, len(e.cursors))
	for i, c := range e.cursors {
		from, to := c.Range()
		edits[i] = Edit{from, to, text}
	}
	e.applyEdits(edits)
}

func (e *Editor) deleteBy(forward bool) {
	edits := make([]Edit, len(e.cursors))
	for i, c := range e.cursors {
		from, to := c.Range()
		if c.Empty() {
			if forward {
				if to.Col < len(e.buf.Lines[to.Line]) {
					to.Col = e.nextCol(e.buf.Lines[to.Line], to.Col)
				} else if to.Line+1 < len(e.buf.Lines) {
					to = Pos{to.Line + 1, 0}
				}
			} else {
				if from.Col > 0 {
					from.Col = e.prevCol(e.buf.Lines[from.Line], from.Col)
				} else if from.Line > 0 {
					from = Pos{from.Line - 1, len(e.buf.Lines[from.Line-1])}
				}
			}
		}
		edits[i] = Edit{from, to, ""}
	}
	// Adjacent cursors deleting into each other would overlap; drop duplicates.
	e.applyEdits(dedupeEdits(edits))
}

func dedupeEdits(edits []Edit) []Edit {
	for i := 1; i < len(edits); i++ {
		if edits[i].From.Less(edits[i-1].To) {
			edits[i].From = edits[i-1].To
			if edits[i].To.Less(edits[i].From) {
				edits[i].To = edits[i].From
			}
		}
	}
	return edits
}

func (e *Editor) newline() {
	edits := make([]Edit, len(e.cursors))
	for i, c := range e.cursors {
		from, to := c.Range()
		line := e.buf.Lines[from.Line]
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if from.Col > 0 && strings.HasSuffix(line[:from.Col], "{") {
			indent += "\t"
		}
		edits[i] = Edit{from, to, "\n" + indent}
	}
	e.applyEdits(edits)
}

func (e *Editor) move(fn func(c Cursor) (Pos, float32), extend bool) {
	for i, c := range e.cursors {
		p, goal := fn(c)
		c.Head, c.Goal = p, goal
		if !extend {
			c.Anchor = p
		}
		e.cursors[i] = c
	}
	e.normalize()
	e.revealHead()
	e.Refresh()
}

func (e *Editor) vertical(c Cursor, delta int) (Pos, float32) {
	goal := c.Goal
	if goal < 0 {
		goal = e.colX(e.buf.Lines[c.Head.Line], c.Head.Col)
	}
	l := c.Head.Line + delta
	if l < 0 {
		return Pos{0, 0}, goal
	}
	if l >= len(e.buf.Lines) {
		l = len(e.buf.Lines) - 1
		return Pos{l, len(e.buf.Lines[l])}, goal
	}
	return Pos{l, e.xCol(e.buf.Lines[l], goal)}, goal
}

// AddCursorBelow adds a cursor on the line below the last cursor.
func (e *Editor) AddCursorBelow() {
	last := e.cursors[len(e.cursors)-1]
	p, g := e.vertical(last, 1)
	e.cursors = append(e.cursors, Cursor{Anchor: p, Head: p, Goal: g})
	e.primary = len(e.cursors) - 1
	e.normalize()
	e.Refresh()
}

func (e *Editor) shift() bool {
	if d, ok := fyne.CurrentApp().Driver().(desktop.Driver); ok {
		return d.CurrentKeyModifiers()&fyne.KeyModifierShift != 0
	}
	return false
}

// --- fyne.Focusable, Tabbable, Shortcutable, Keyable ----------------------

func (e *Editor) FocusGained()     { e.focused = true; e.Refresh() }
func (e *Editor) FocusLost()       { e.focused = false; e.Refresh() }
func (e *Editor) AcceptsTab() bool { return true }

func (e *Editor) TypedRune(r rune) {
	defer e.input("rune", time.Now())
	e.Insert(string(r))
}

func (e *Editor) TypedKey(k *fyne.KeyEvent) {
	defer e.input("key", time.Now())
	ext := e.shift()
	switch k.Name {
	case fyne.KeyReturn, fyne.KeyEnter:
		e.newline()
	case fyne.KeyBackspace:
		e.deleteBy(false)
	case fyne.KeyDelete:
		e.deleteBy(true)
	case fyne.KeyTab:
		e.Insert("\t")
	case fyne.KeyEscape:
		if len(e.cursors) > 1 {
			c := e.cursors[e.primary]
			e.cursors, e.primary = []Cursor{c}, 0
			e.Refresh()
		}
	case fyne.KeyLeft:
		e.move(func(c Cursor) (Pos, float32) {
			if !ext && !c.Empty() {
				f, _ := c.Range()
				return f, -1
			}
			h := c.Head
			if h.Col > 0 {
				return Pos{h.Line, e.prevCol(e.buf.Lines[h.Line], h.Col)}, -1
			}
			if h.Line > 0 {
				return Pos{h.Line - 1, len(e.buf.Lines[h.Line-1])}, -1
			}
			return h, -1
		}, ext)
	case fyne.KeyRight:
		e.move(func(c Cursor) (Pos, float32) {
			if !ext && !c.Empty() {
				_, t := c.Range()
				return t, -1
			}
			h := c.Head
			if h.Col < len(e.buf.Lines[h.Line]) {
				return Pos{h.Line, e.nextCol(e.buf.Lines[h.Line], h.Col)}, -1
			}
			if h.Line+1 < len(e.buf.Lines) {
				return Pos{h.Line + 1, 0}, -1
			}
			return h, -1
		}, ext)
	case fyne.KeyUp:
		e.move(func(c Cursor) (Pos, float32) { return e.vertical(c, -1) }, ext)
	case fyne.KeyDown:
		e.move(func(c Cursor) (Pos, float32) { return e.vertical(c, 1) }, ext)
	case fyne.KeyPageUp, fyne.KeyPageDown:
		n := int(e.Size().Height / e.lineH)
		if k.Name == fyne.KeyPageUp {
			n = -n
		}
		e.scrollY += float32(n) * e.lineH
		e.move(func(c Cursor) (Pos, float32) { return e.vertical(c, n) }, ext)
	case fyne.KeyHome:
		e.move(func(c Cursor) (Pos, float32) {
			s := e.buf.Lines[c.Head.Line]
			ind := len(s) - len(strings.TrimLeft(s, " \t"))
			if c.Head.Col == ind {
				ind = 0
			}
			return Pos{c.Head.Line, ind}, -1
		}, ext)
	case fyne.KeyEnd:
		e.move(func(c Cursor) (Pos, float32) { return Pos{c.Head.Line, len(e.buf.Lines[c.Head.Line])}, -1 }, ext)
	}
}

func (e *Editor) TypedShortcut(s fyne.Shortcut) {
	switch sc := s.(type) {
	case *fyne.ShortcutSelectAll:
		last := len(e.buf.Lines) - 1
		e.cursors = []Cursor{{Anchor: Pos{}, Head: Pos{last, len(e.buf.Lines[last])}, Goal: -1}}
		e.primary = 0
		e.Refresh()
	case *fyne.ShortcutCopy, *fyne.ShortcutCut:
		var parts []string
		for _, c := range e.cursors {
			f, t := c.Range()
			parts = append(parts, e.textRange(f, t))
		}
		cb := fyne.CurrentApp().Clipboard()
		cb.SetContent(strings.Join(parts, "\n"))
		if _, cut := sc.(*fyne.ShortcutCut); cut {
			e.Insert("")
		}
	case *fyne.ShortcutPaste:
		e.Insert(fyne.CurrentApp().Clipboard().Content())
	case *desktop.CustomShortcut:
		if sc.KeyName == fyne.KeyDown && sc.Modifier == fyne.KeyModifierControl|fyne.KeyModifierAlt {
			e.AddCursorBelow()
		}
	}
}

func (e *Editor) textRange(f, t Pos) string {
	if f.Line == t.Line {
		return e.buf.Lines[f.Line][f.Col:t.Col]
	}
	var sb strings.Builder
	sb.WriteString(e.buf.Lines[f.Line][f.Col:])
	for l := f.Line + 1; l < t.Line; l++ {
		sb.WriteByte('\n')
		sb.WriteString(e.buf.Lines[l])
	}
	sb.WriteByte('\n')
	sb.WriteString(e.buf.Lines[t.Line][:t.Col])
	return sb.String()
}

func (e *Editor) KeyDown(*fyne.KeyEvent) {}
func (e *Editor) KeyUp(*fyne.KeyEvent)   {}

// --- mouse ----------------------------------------------------------------

func (e *Editor) MouseDown(ev *desktop.MouseEvent) {
	if c := fyne.CurrentApp().Driver().CanvasForObject(e); c != nil {
		c.Focus(e)
	}
	p := e.posAt(ev.Position)
	switch {
	case ev.Modifier&fyne.KeyModifierAlt != 0:
		e.cursors = append(e.cursors, Cursor{Anchor: p, Head: p, Goal: -1})
		e.primary = len(e.cursors) - 1
		e.normalize()
	case ev.Modifier&fyne.KeyModifierShift != 0:
		e.cursors[e.primary].Head = p
		e.cursors = []Cursor{e.cursors[e.primary]}
		e.primary = 0
	default:
		e.cursors, e.primary = []Cursor{{Anchor: p, Head: p, Goal: -1}}, 0
	}
	e.Refresh()
}

func (e *Editor) MouseUp(*desktop.MouseEvent) {}

func (e *Editor) Dragged(ev *fyne.DragEvent) {
	p := e.posAt(ev.Position)
	e.cursors[e.primary].Head = p
	e.cursors[e.primary].Goal = -1
	if ev.Position.Y > e.Size().Height {
		e.scrollY += e.lineH
	} else if ev.Position.Y < 0 {
		e.scrollY -= e.lineH
	}
	e.ScrollTo(e.scrollY)
}

func (e *Editor) DragEnd() {}

// --- renderer -------------------------------------------------------------

type edRenderer struct {
	e                  *Editor
	bg, active, gutter *canvas.Rectangle
	texts, nums        []*canvas.Text
	sels, carets       []*canvas.Rectangle
	objs               []fyne.CanvasObject
	nText, nNum        int
	nSel, nCaret       int
	poolChanged        bool
}

func (r *edRenderer) Destroy()                     {}
func (r *edRenderer) MinSize() fyne.Size           { return fyne.NewSize(100, 100) }
func (r *edRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *edRenderer) Layout(size fyne.Size)        { r.layout(size) }
func (r *edRenderer) Refresh() {
	r.layout(r.e.Size())
	canvas.Refresh(r.e)
}

func (r *edRenderer) text() *canvas.Text {
	if r.nText == len(r.texts) {
		t := canvas.NewText("", palette[KPlain])
		t.TextSize = r.e.textSize
		t.TextStyle = r.e.style
		r.texts = append(r.texts, t)
		r.poolChanged = true
	}
	t := r.texts[r.nText]
	r.nText++
	return t
}

func (r *edRenderer) num() *canvas.Text {
	if r.nNum == len(r.nums) {
		t := canvas.NewText("", colLineNum)
		t.TextSize = r.e.textSize
		t.TextStyle = r.e.style
		t.Alignment = fyne.TextAlignTrailing
		r.nums = append(r.nums, t)
		r.poolChanged = true
	}
	t := r.nums[r.nNum]
	r.nNum++
	return t
}

func (r *edRenderer) rect(pool *[]*canvas.Rectangle, n *int, c color.Color) *canvas.Rectangle {
	if *n == len(*pool) {
		*pool = append(*pool, canvas.NewRectangle(c))
		r.poolChanged = true
	}
	rc := (*pool)[*n]
	*n++
	return rc
}

func (r *edRenderer) layout(size fyne.Size) {
	e := r.e
	t0 := time.Now()
	e.measure()
	digits := len(itoa(len(e.buf.Lines)))
	if digits < 3 {
		digits = 3
	}
	e.gutterW = float32(digits+2) * e.cw

	r.bg.Resize(size)
	r.gutter.Resize(fyne.NewSize(e.gutterW, size.Height))

	first := int(e.scrollY / e.lineH)
	last := int((e.scrollY+size.Height)/e.lineH) + 1
	if last >= len(e.buf.Lines) {
		last = len(e.buf.Lines) - 1
	}

	th := time.Now()
	e.Stats.HLLines = e.hl.Update(last)
	e.Stats.HL = time.Since(th)

	r.nText, r.nNum, r.nSel, r.nCaret = 0, 0, 0, 0
	ox := e.textOriginX()
	textW := size.Width
	for l := first; l <= last && l >= 0; l++ {
		y := float32(l)*e.lineH - e.scrollY
		s := e.buf.Lines[l]

		n := r.num()
		n.Text = itoa(l + 1)
		n.Move(fyne.NewPos(0, y))
		n.Resize(fyne.NewSize(e.gutterW-e.cw, e.lineH))

		simple := isSimpleASCII(s)
		for _, tk := range e.hl.Tokens(l) {
			a, b := int(tk.Start), int(tk.End)
			col := palette[tk.Kind]
			if simple {
				x := ox + float32(a)*e.cw
				w := float32(b-a) * e.cw
				if x > textW || x+w < e.gutterW {
					continue
				}
				r.place(s[a:b], col, x, y, w)
				continue
			}
			r.placeComplex(s, a, b, col, ox, y, textW)
		}
	}

	// Active line, selections and carets.
	r.active.Hide()
	for i, c := range e.cursors {
		if c.Head.Line < first-1 && c.Anchor.Line < first-1 {
			continue
		}
		if c.Head.Line > last+1 && c.Anchor.Line > last+1 {
			continue
		}
		if !c.Empty() {
			from, to := c.Range()
			for l := max(from.Line, first); l <= min(to.Line, last); l++ {
				s := e.buf.Lines[l]
				a, b := 0, len(s)
				if l == from.Line {
					a = from.Col
				}
				x1 := e.colX(s, a)
				x2 := e.colX(s, b) + e.cw/2
				if l == to.Line {
					x2 = e.colX(s, to.Col)
				}
				sr := r.rect(&r.sels, &r.nSel, colSelection)
				sr.Move(fyne.NewPos(ox+x1, float32(l)*e.lineH-e.scrollY))
				sr.Resize(fyne.NewSize(x2-x1, e.lineH))
				sr.Show()
			}
		}
		h := c.Head
		if h.Line < first || h.Line > last {
			continue
		}
		y := float32(h.Line)*e.lineH - e.scrollY
		if i == e.primary && c.Empty() {
			r.active.Move(fyne.NewPos(0, y))
			r.active.Resize(fyne.NewSize(size.Width, e.lineH))
			r.active.Show()
		}
		cr := r.rect(&r.carets, &r.nCaret, colCaret)
		cr.Move(fyne.NewPos(ox+e.colX(e.buf.Lines[h.Line], h.Col)-1, y))
		cr.Resize(fyne.NewSize(2, e.lineH))
		cr.Show()
	}

	for i := r.nText; i < len(r.texts); i++ {
		r.texts[i].Hide()
	}
	for i := r.nNum; i < len(r.nums); i++ {
		r.nums[i].Hide()
	}
	for i := r.nSel; i < len(r.sels); i++ {
		r.sels[i].Hide()
	}
	for i := r.nCaret; i < len(r.carets); i++ {
		r.carets[i].Hide()
	}
	if r.poolChanged || r.objs == nil {
		r.objs = r.objs[:0]
		r.objs = append(r.objs, r.bg, r.active)
		for _, o := range r.sels {
			r.objs = append(r.objs, o)
		}
		for _, o := range r.texts {
			r.objs = append(r.objs, o)
		}
		for _, o := range r.carets {
			r.objs = append(r.objs, o)
		}
		r.objs = append(r.objs, r.gutter)
		for _, o := range r.nums {
			r.objs = append(r.objs, o)
		}
		r.poolChanged = false
	}
	e.Stats.TextObjs = r.nText
	e.Stats.Layout = time.Since(t0)
	if e.OnLayout != nil {
		e.OnLayout()
	}
}

func (r *edRenderer) place(s string, col color.Color, x, y, w float32) {
	t := r.text()
	t.Text = s
	t.Color = col
	// No Resize: canvas.Text.Resize queues the object for a texture refresh
	// (canvas.Refresh) and Move takes the driver's canvas lookup lock, both per
	// object per frame. The painter draws text at MinSize anyway, so we centre
	// it vertically ourselves and only Move.
	t.Move(fyne.NewPos(x, y+r.e.textDY))
	t.Show()
}

// placeComplex lays out a token that has tabs or non-ASCII text: runs of ASCII
// are drawn together, each other grapheme cluster on its own at the x our own
// measurement gives, so drawing and caret positions agree by construction.
func (r *edRenderer) placeComplex(s string, a, b int, col color.Color, ox, y, maxX float32) {
	e := r.e
	br := e.clusterBreaks(s)
	x := ox
	runStart, runX := -1, float32(0)
	flush := func(end int) {
		if runStart >= 0 {
			r.place(s[runStart:end], col, runX, y, float32(end-runStart)*e.cw)
			runStart = -1
		}
	}
	for i := 0; i+1 < len(br); i++ {
		cs, ce := br[i], br[i+1]
		cl := s[cs:ce]
		var nx float32
		if cl == "\t" {
			nx = ox + e.tabStop(x-ox)
		} else {
			nx = x + e.clusterW(cl)
		}
		if cs >= a && ce <= b {
			switch {
			case cl == "\t":
				flush(cs)
			case len(cl) == 1 && cl[0] < 0x80:
				if runStart < 0 {
					runStart, runX = cs, x
				}
			default:
				flush(cs)
				if x < maxX && nx > e.gutterW {
					r.place(cl, col, x, y, nx-x)
				}
			}
		}
		x = nx
		if cs >= b {
			break
		}
	}
	flush(b)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
