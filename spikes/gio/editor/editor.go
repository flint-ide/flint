package main

// Editor is a virtualized code editor widget for Gio. Gio is immediate mode:
// Layout runs every frame, processes the input events queued for the widget,
// then records drawing operations for the visible lines only. Nothing is
// retained between frames except the editor's own state and caches (shaped
// lines, highlight tokens, and the text.Shaper's path cache).

import (
	"image"
	"image/color"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
)

type Stats struct {
	Layout    time.Duration // whole Layout call (events + edit + record ops)
	HL        time.Duration // re-highlighting (part of Layout)
	HLLines   int
	Shape     time.Duration // shaping new lines (part of Layout)
	Shaped    int
	EditApply time.Duration
	Groups    int // glyph groups drawn (one path each)
	Glyphs    int
	Scrolls   int // wheel events handled this frame
}

type Editor struct {
	buf     *Buffer
	hl      *Highlighter
	ls      *lineShaper
	sh      *text.Shaper
	px      float32
	basePx  float32 // font size at scale 1
	font    font.Font
	scale   float32 // physical px per dp (times SPIKE_UISCALE); see SetScale
	lineH   float32
	ascent  float32
	descent float32
	padX    float32
	gutterW float32

	cursors []Cursor
	primary int
	scrollY float32
	size    image.Point
	focused bool

	wantFocus  bool
	dragging   bool
	dragCursor int

	ime imeState
	gc  *glyphCache

	Stats Stats
	// OnEvent is called when an input event is handled (bench).
	OnEvent func(kind string, at time.Time)
	// Pending actions run at the start of the next Layout (bench).
	actions []func()

	// IMELog, when set (the IME test screen, imetest.go), is called for every
	// key and IME event the widget receives ("<-") and every IME command it
	// sends to the platform ("->"). It also makes the widget ask for every key
	// event, not only the ones it handles.
	IMELog func(dir, kind, detail string)
	// KeyHook sees every key press before the widget does; true consumes it.
	KeyHook func(k key.Event) bool
	// DebugIME draws the caret rectangle and the composition rectangle the
	// widget reports to the platform.
	DebugIME bool
}

var (
	colBg      = color.NRGBA{0x1e, 0x1f, 0x22, 0xff}
	colGutter  = color.NRGBA{0x1a, 0x1b, 0x1e, 0xff}
	colLineNo  = color.NRGBA{0x6b, 0x6f, 0x76, 0xff}
	colActive  = color.NRGBA{0x26, 0x28, 0x2d, 0xff}
	colSel     = color.NRGBA{0x26, 0x4f, 0x78, 0xff}
	colCaret   = color.NRGBA{0xe8, 0xe8, 0xe8, 0xff}
	colCompose = color.NRGBA{0xf0, 0xc0, 0x40, 0xff}
	kindColor  = [numKinds]color.NRGBA{
		KPlain:   {0xd4, 0xd4, 0xd4, 0xff},
		KKeyword: {0xc6, 0x78, 0xdd, 0xff},
		KType:    {0x4e, 0xc9, 0xb0, 0xff},
		KString:  {0xce, 0x91, 0x78, 0xff},
		KNumber:  {0xb5, 0xce, 0xa8, 0xff},
		KComment: {0x6a, 0x99, 0x55, 0xff},
		KFunc:    {0xdc, 0xdc, 0xaa, 0xff},
		KPunct:   {0xa0, 0xa8, 0xb0, 0xff},
	}
)

func NewEditor(sh *text.Shaper, f font.Font, px float32) *Editor {
	e := &Editor{sh: sh, basePx: px, font: f}
	e.SetScale(1)
	e.ime.reset()
	e.SetText("")
	return e
}

// SetScale sets the physical pixels per dp: the font, the line height and the
// padding scale with it, so a 2x display draws the same layout with twice as
// many pixels (phase 0b). Text, cursors and scroll position are kept; the
// shaped-line and glyph caches are dropped.
func (e *Editor) SetScale(s float32) {
	if s <= 0 {
		s = 1
	}
	e.scale = s
	e.px = e.basePx * s
	e.padX = 8 * s
	e.ls = newLineShaper(e.sh, e.font, e.px, 4)
	e.gc = nil
	// Line metrics from a shaped glyph.
	if gs := e.ls.shapeSegment("Mg"); len(gs) > 0 {
		e.ascent = float32(gs[0].Ascent) / 64
		e.descent = float32(gs[0].Descent) / 64
	}
	e.lineH = float32(int((e.ascent+e.descent)*1.3 + 0.5))
	e.ime.sentValid = false
}

func (e *Editor) SetText(s string) {
	e.buf = NewBuffer(s)
	e.hl = NewHighlighter(e.buf)
	e.cursors = []Cursor{{Goal: -1}}
	e.primary = 0
	e.scrollY = 0
	e.ime.lines.reset(e.buf)
	e.ime.compose = key.Range{Start: -1, End: -1}
}

func (e *Editor) Focus() { e.wantFocus = true }

func (e *Editor) LineHeight() float32 { return e.lineH }

func (e *Editor) textX() float32 { return float32(int(e.gutterW + e.padX)) }

// lineBase is the baseline's offset from the top of a line box.
func (e *Editor) lineBase() float32 {
	return float32(int((e.lineH-e.ascent-e.descent)/2 + e.ascent + 0.5))
}

func (e *Editor) visibleLines() int { return int(float32(e.size.Y)/e.lineH) + 1 }

func (e *Editor) maxScrollY() float32 {
	m := float32(len(e.buf.Lines))*e.lineH - float32(e.size.Y)/2
	if m < 0 {
		return 0
	}
	return m
}

func (e *Editor) ScrollTo(y float32) {
	e.scrollY = min(max(0, y), e.maxScrollY())
}

func (e *Editor) ScrollBy(dy float32) { e.ScrollTo(e.scrollY + dy) }

// --- cursors and editing (as in the Fyne prototype) -------------------------

func (e *Editor) SetCursors(cs []Cursor) {
	prim := cs[len(cs)-1].Head
	e.cursors = append([]Cursor(nil), cs...)
	e.normalize()
	for i, c := range e.cursors {
		if c.Head == prim {
			e.primary = i
		}
	}
}

func (e *Editor) normalize() {
	for i := range e.cursors {
		e.cursors[i].Anchor = e.buf.Clamp(e.cursors[i].Anchor)
		e.cursors[i].Head = e.buf.Clamp(e.cursors[i].Head)
	}
	prim := e.cursors[min(e.primary, len(e.cursors)-1)].Head
	sort.SliceStable(e.cursors, func(i, j int) bool { return e.cursors[i].Head.Less(e.cursors[j].Head) })
	out := e.cursors[:0]
	for _, c := range e.cursors {
		if n := len(out); n > 0 {
			_, pto := out[n-1].Range()
			from, _ := c.Range()
			if from.Less(pto) || (from == pto && (c.Empty() || out[n-1].Empty())) {
				out[n-1] = c
				continue
			}
		}
		out = append(out, c)
	}
	e.cursors = out
	e.primary = len(e.cursors) - 1
	for i, c := range e.cursors {
		if c.Head == prim {
			e.primary = i
		}
	}
}

func (e *Editor) applyEdits(edits []Edit) {
	t0 := time.Now()
	ends, changes := e.buf.Apply(edits)
	e.ime.version++
	for _, c := range changes {
		e.hl.Changed(c)
		e.ime.lines.changed(c)
	}
	for i := range e.cursors {
		e.cursors[i] = Cursor{Anchor: ends[i], Head: ends[i], Goal: -1}
	}
	e.normalize()
	e.Stats.EditApply = time.Since(t0)
	e.revealHead()
}

func (e *Editor) Insert(s string) {
	edits := make([]Edit, len(e.cursors))
	for i, c := range e.cursors {
		from, to := c.Range()
		edits[i] = Edit{from, to, s}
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
					to.Col = e.ls.Line(e.buf.Lines[to.Line]).NextBreak(to.Col)
				} else if to.Line+1 < len(e.buf.Lines) {
					to = Pos{to.Line + 1, 0}
				}
			} else {
				if from.Col > 0 {
					from.Col = e.ls.Line(e.buf.Lines[from.Line]).PrevBreak(from.Col)
				} else if from.Line > 0 {
					from = Pos{from.Line - 1, len(e.buf.Lines[from.Line-1])}
				}
			}
		}
		edits[i] = Edit{from, to, ""}
	}
	for i := 1; i < len(edits); i++ {
		if edits[i].From.Less(edits[i-1].To) {
			edits[i].From = edits[i-1].To
			if edits[i].To.Less(edits[i].From) {
				edits[i].To = edits[i].From
			}
		}
	}
	e.applyEdits(edits)
}

func (e *Editor) Newline() {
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
}

func (e *Editor) colX(line, col int) float32 { return e.ls.Line(e.buf.Lines[line]).X(col) }

func (e *Editor) vertical(c Cursor, delta int) (Pos, float32) {
	goal := c.Goal
	if goal < 0 {
		goal = e.colX(c.Head.Line, c.Head.Col)
	}
	l := c.Head.Line + delta
	if l < 0 {
		return Pos{0, 0}, goal
	}
	if l >= len(e.buf.Lines) {
		l = len(e.buf.Lines) - 1
		return Pos{l, len(e.buf.Lines[l])}, goal
	}
	return Pos{l, e.ls.Line(e.buf.Lines[l]).Col(goal)}, goal
}

func (e *Editor) AddCursorBelow() {
	last := e.cursors[len(e.cursors)-1]
	p, g := e.vertical(last, 1)
	e.cursors = append(e.cursors, Cursor{Anchor: p, Head: p, Goal: g})
	e.primary = len(e.cursors) - 1
	e.normalize()
}

func (e *Editor) revealHead() {
	if e.size.Y == 0 {
		return
	}
	h := e.cursors[e.primary].Head
	y := float32(h.Line) * e.lineH
	if y < e.scrollY {
		e.scrollY = y
	} else if y+e.lineH > e.scrollY+float32(e.size.Y) {
		e.scrollY = y + e.lineH - float32(e.size.Y)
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

func (e *Editor) posAt(p f32.Point) Pos {
	l := int((p.Y + e.scrollY) / e.lineH)
	if l < 0 {
		return Pos{}
	}
	if l >= len(e.buf.Lines) {
		l = len(e.buf.Lines) - 1
		return Pos{l, len(e.buf.Lines[l])}
	}
	return Pos{l, e.ls.Line(e.buf.Lines[l]).Col(p.X - e.textX())}
}

// --- events --------------------------------------------------------------

func (e *Editor) note(kind string) {
	if kind == "scroll" {
		e.Stats.Scrolls++
	}
	if e.OnEvent != nil {
		e.OnEvent(kind, time.Now())
	}
}

func (e *Editor) keyFilters() []event.Filter {
	mods := key.ModShift
	nav := key.ModShift | key.ModShortcut | key.ModAlt
	fs := []event.Filter{
		key.FocusFilter{Target: e},
		transfer.TargetFilter{Target: e, Type: "application/text"},
		key.Filter{Focus: e, Name: key.NameReturn, Optional: mods},
		key.Filter{Focus: e, Name: key.NameEnter, Optional: mods},
		key.Filter{Focus: e, Name: key.NameDeleteBackward, Optional: nav},
		key.Filter{Focus: e, Name: key.NameDeleteForward, Optional: nav},
		key.Filter{Focus: e, Name: key.NameTab, Optional: mods},
		key.Filter{Focus: e, Name: key.NameEscape},
		key.Filter{Focus: e, Name: key.NameLeftArrow, Optional: nav},
		key.Filter{Focus: e, Name: key.NameRightArrow, Optional: nav},
		key.Filter{Focus: e, Name: key.NameUpArrow, Optional: nav},
		key.Filter{Focus: e, Name: key.NameDownArrow, Optional: nav},
		key.Filter{Focus: e, Name: key.NameHome, Optional: nav},
		key.Filter{Focus: e, Name: key.NameEnd, Optional: nav},
		key.Filter{Focus: e, Name: key.NamePageUp, Optional: mods},
		key.Filter{Focus: e, Name: key.NamePageDown, Optional: mods},
		key.Filter{Focus: e, Name: "A", Required: key.ModShortcut},
		key.Filter{Focus: e, Name: "C", Required: key.ModShortcut},
		key.Filter{Focus: e, Name: "V", Required: key.ModShortcut},
		key.Filter{Focus: e, Name: "X", Required: key.ModShortcut},
	}
	if e.IMELog != nil { // every other key too, for the log
		fs = append(fs, key.Filter{Focus: e, Optional: key.ModCtrl | key.ModCommand | key.ModShift | key.ModAlt | key.ModSuper})
	}
	return fs
}

func (e *Editor) update(gtx layout.Context) {
	if e.wantFocus {
		e.wantFocus = false
		gtx.Execute(key.FocusCmd{Tag: e})
	}
	// Pointer: click, Alt+click, drag selection, wheel.
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  e,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Scroll:
			e.note("scroll")
			// Gio reports wheel notches in px; scale to 3 lines per notch.
			dy := pe.Scroll.Y
			if dy != 0 && abs32(dy) < e.lineH {
				dy = sign32(dy) * 3 * e.lineH
			}
			e.ScrollBy(dy)
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: e})
			gtx.Execute(key.SoftKeyboardCmd{Show: true})
			p := e.posAt(pe.Position)
			if pe.Modifiers.Contain(key.ModAlt) {
				e.cursors = append(e.cursors, Cursor{Anchor: p, Head: p, Goal: -1})
				e.primary = len(e.cursors) - 1
				e.normalize()
			} else if pe.Modifiers.Contain(key.ModShift) {
				e.cursors = []Cursor{{Anchor: e.cursors[e.primary].Anchor, Head: p, Goal: -1}}
				e.primary = 0
			} else {
				e.cursors = []Cursor{{Anchor: p, Head: p, Goal: -1}}
				e.primary = 0
			}
			e.dragging = true
		case pointer.Drag:
			if e.dragging {
				pos := pe.Position
				if pos.Y < 0 {
					e.ScrollBy(-e.lineH)
				} else if pos.Y > float32(e.size.Y) {
					e.ScrollBy(e.lineH)
				}
				p := e.posAt(pos)
				c := e.cursors[e.primary]
				c.Head = p
				e.cursors[e.primary] = c
			}
		case pointer.Release, pointer.Cancel:
			e.dragging = false
		}
	}

	for {
		ev, ok := gtx.Event(e.keyFilters()...)
		if !ok {
			break
		}
		switch ke := ev.(type) {
		case key.FocusEvent:
			e.logIME("<-", "FocusEvent", "focus=%v", ke.Focus)
			e.focused = ke.Focus
			e.ime.compose = key.Range{Start: -1, End: -1}
			if ke.Focus {
				gtx.Execute(key.SoftKeyboardCmd{Show: true})
			}
		case key.Event:
			e.logIME("<-", "key.Event", "name=%q mods=%v state=%v", string(ke.Name), ke.Modifiers, ke.State)
			if ke.State != key.Press {
				break
			}
			if e.KeyHook != nil && e.KeyHook(ke) {
				break
			}
			e.note("key")
			e.command(gtx, ke)
		case key.EditEvent:
			e.logIME("<-", "EditEvent", "range=[%d,%d) text=%s", ke.Range.Start, ke.Range.End, quoteCP(ke.Text))
			e.note("edit")
			e.imeEdit(ke)
		case key.SelectionEvent:
			e.logIME("<-", "SelectionEvent", "range=[%d,%d)", ke.Start, ke.End)
			e.imeSelection(ke)
		case key.CompositionEvent:
			e.logIME("<-", "CompositionEvent", "range=[%d,%d)", ke.Start, ke.End)
			e.ime.compose = key.Range(ke)
		case key.SnippetEvent:
			e.logIME("<-", "SnippetEvent", "range=[%d,%d)", ke.Start, ke.End)
			e.ime.wantSnippet = key.Range(ke)
		case transfer.DataEvent:
			r := ke.Open()
			data, err := io.ReadAll(r)
			r.Close()
			if err == nil {
				e.Insert(string(data))
			}
		}
	}
}

func (e *Editor) command(gtx layout.Context, k key.Event) {
	ext := k.Modifiers.Contain(key.ModShift)
	switch {
	case k.Modifiers.Contain(key.ModShortcut) && k.Name == "A":
		last := len(e.buf.Lines) - 1
		e.cursors = []Cursor{{Anchor: Pos{}, Head: Pos{last, len(e.buf.Lines[last])}, Goal: -1}}
		e.primary = 0
		return
	case k.Modifiers.Contain(key.ModShortcut) && (k.Name == "C" || k.Name == "X"):
		var parts []string
		for _, c := range e.cursors {
			f, t := c.Range()
			parts = append(parts, e.textRange(f, t))
		}
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(strings.Join(parts, "\n")))})
		if k.Name == "X" {
			e.Insert("")
		}
		return
	case k.Modifiers.Contain(key.ModShortcut) && k.Name == "V":
		gtx.Execute(clipboard.ReadCmd{Tag: e})
		return
	case k.Modifiers.Contain(key.ModShortcut|key.ModAlt) && k.Name == key.NameDownArrow:
		e.AddCursorBelow()
		return
	}
	switch k.Name {
	case key.NameReturn, key.NameEnter:
		e.Newline()
	case key.NameDeleteBackward:
		e.deleteBy(false)
	case key.NameDeleteForward:
		e.deleteBy(true)
	case key.NameTab:
		e.Insert("\t")
	case key.NameEscape:
		if len(e.cursors) > 1 {
			c := e.cursors[e.primary]
			e.cursors, e.primary = []Cursor{c}, 0
		}
	case key.NameLeftArrow:
		e.move(func(c Cursor) (Pos, float32) {
			if !ext && !c.Empty() {
				f, _ := c.Range()
				return f, -1
			}
			h := c.Head
			if h.Col > 0 {
				return Pos{h.Line, e.ls.Line(e.buf.Lines[h.Line]).PrevBreak(h.Col)}, -1
			}
			if h.Line > 0 {
				return Pos{h.Line - 1, len(e.buf.Lines[h.Line-1])}, -1
			}
			return h, -1
		}, ext)
	case key.NameRightArrow:
		e.move(func(c Cursor) (Pos, float32) {
			if !ext && !c.Empty() {
				_, t := c.Range()
				return t, -1
			}
			h := c.Head
			if h.Col < len(e.buf.Lines[h.Line]) {
				return Pos{h.Line, e.ls.Line(e.buf.Lines[h.Line]).NextBreak(h.Col)}, -1
			}
			if h.Line+1 < len(e.buf.Lines) {
				return Pos{h.Line + 1, 0}, -1
			}
			return h, -1
		}, ext)
	case key.NameUpArrow:
		e.move(func(c Cursor) (Pos, float32) { return e.vertical(c, -1) }, ext)
	case key.NameDownArrow:
		e.move(func(c Cursor) (Pos, float32) { return e.vertical(c, 1) }, ext)
	case key.NamePageUp, key.NamePageDown:
		n := int(float32(e.size.Y) / e.lineH)
		if k.Name == key.NamePageUp {
			n = -n
		}
		e.ScrollBy(float32(n) * e.lineH)
		e.move(func(c Cursor) (Pos, float32) { return e.vertical(c, n) }, ext)
	case key.NameHome:
		e.move(func(c Cursor) (Pos, float32) {
			s := e.buf.Lines[c.Head.Line]
			ind := len(s) - len(strings.TrimLeft(s, " \t"))
			if c.Head.Col == ind {
				ind = 0
			}
			return Pos{c.Head.Line, ind}, -1
		}, ext)
	case key.NameEnd:
		e.move(func(c Cursor) (Pos, float32) { return Pos{c.Head.Line, len(e.buf.Lines[c.Head.Line])}, -1 }, ext)
	}
}

// --- drawing ----------------------------------------------------------------

func fillRect(ops *op.Ops, r image.Rectangle, c color.NRGBA) {
	st := clip.Rect(r).Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
}

var (
	colDbgCaret = color.NRGBA{0xff, 0x40, 0xd0, 0xff} // caret rectangle reported to the platform
	colDbgComp  = color.NRGBA{0x40, 0xe0, 0xff, 0xff} // composition rectangle reported
)

// frameRect draws a 1 px outline.
func frameRect(ops *op.Ops, r image.Rectangle, c color.NRGBA) {
	fillRect(ops, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+1), c)
	fillRect(ops, image.Rect(r.Min.X, r.Max.Y-1, r.Max.X, r.Max.Y), c)
	fillRect(ops, image.Rect(r.Min.X, r.Min.Y, r.Min.X+1, r.Max.Y), c)
	fillRect(ops, image.Rect(r.Max.X-1, r.Min.Y, r.Max.X, r.Max.Y), c)
}

func rectF(x0, y0, x1, y1 float32) image.Rectangle {
	return image.Rect(int(x0+0.5), int(y0+0.5), int(x1+0.5), int(y1+0.5))
}

// Layout handles this frame's events and draws the visible part.
func (e *Editor) Layout(gtx layout.Context) layout.Dimensions {
	t0 := time.Now()
	e.size = gtx.Constraints.Max
	e.Stats.Scrolls = 0
	if e.gc != nil {
		e.gc.frame++
	}
	for _, a := range e.actions {
		a()
	}
	e.actions = e.actions[:0]
	e.update(gtx)
	e.ScrollTo(e.scrollY)

	ops := gtx.Ops
	defer clip.Rect(image.Rectangle{Max: e.size}).Push(ops).Pop()
	// Input area: the whole editor.
	event.Op(ops, e)
	pointer.CursorText.Add(ops)
	semantic.Editor.Add(ops)

	first := int(e.scrollY / e.lineH)
	last := min(len(e.buf.Lines)-1, first+e.visibleLines())
	th := time.Now()
	e.Stats.HLLines = e.hl.Update(last)
	e.Stats.HL = time.Since(th)

	digits := len(strconv.Itoa(len(e.buf.Lines)))
	e.gutterW = float32(digits+2) * e.ls.cellW
	paint.Fill(ops, colBg)
	fillRect(ops, rectF(0, 0, e.gutterW, float32(e.size.Y)), colGutter)

	tx := e.textX()
	prim := e.cursors[e.primary]
	shaped0 := e.ls.Shaped
	var shapeT time.Duration
	e.Stats.Groups, e.Stats.Glyphs = 0, 0
	for l := first; l <= last; l++ {
		y := float32(l)*e.lineH - e.scrollY
		ts := time.Now()
		sl := e.ls.Line(e.buf.Lines[l])
		shapeT += time.Since(ts)
		if l == prim.Head.Line && prim.Empty() {
			fillRect(ops, rectF(e.gutterW, y, float32(e.size.X), y+e.lineH), colActive)
		}
		// Selections.
		for _, c := range e.cursors {
			if c.Empty() {
				continue
			}
			f, t := c.Range()
			if l < f.Line || l > t.Line {
				continue
			}
			a, b := float32(0), sl.width
			if l == f.Line {
				a = sl.X(f.Col)
			}
			if l == t.Line {
				b = sl.X(t.Col)
			} else {
				b += e.ls.cellW / 2
			}
			if a > b {
				a, b = b, a
			}
			fillRect(ops, rectF(tx+a, y, tx+b, y+e.lineH), colSel)
		}
		base := y + e.lineBase()
		e.drawLine(gtx, sl, e.hl.Tokens(l), tx, base)
		// Line number, right-aligned in the gutter.
		num := strconv.Itoa(l + 1)
		nsl := e.ls.Line(num)
		if drawMode == "atlas" {
			e.drawLineAtlas(ops, nsl, nil, e.gutterW-e.ls.cellW-nsl.width, y, base, &colLineNo)
		} else {
			e.drawGlyphs(ops, nsl.glyphs, e.gutterW-e.ls.cellW-nsl.width, base, colLineNo, false)
		}
		// Composition underline.
		if e.ime.compose.Start >= 0 {
			if a, b, ok := e.composeOnLine(l, sl); ok {
				fillRect(ops, rectF(tx+a, base+e.descent-1, tx+b, base+e.descent+1), colCompose)
			}
		}
	}
	// Carets.
	if e.focused || true {
		for _, c := range e.cursors {
			l := c.Head.Line
			if l < first || l > last {
				continue
			}
			y := float32(l)*e.lineH - e.scrollY
			x := tx + e.colX(l, c.Head.Col)
			fillRect(ops, rectF(x, y+2*e.scale, x+max(2, float32(int(1.5*e.scale+0.5))), y+e.lineH-2*e.scale), colCaret)
		}
	}
	if e.DebugIME && e.ime.sentValid {
		c := e.ime.sentCaret
		frameRect(ops, rectF(c.Pos.X-1, c.Pos.Y-c.Ascent-1, c.Pos.X+2, c.Pos.Y+c.Descent+1), colDbgCaret)
		if b := e.ime.sentBounds; !b.Empty() {
			frameRect(ops, b.Inset(-1), colDbgComp)
		}
	}
	e.Stats.Shaped = e.ls.Shaped - shaped0
	e.Stats.Shape = shapeT
	e.updateIME(gtx)
	e.Stats.Layout = time.Since(t0)
	return layout.Dimensions{Size: e.size}
}

// drawLine draws a line's glyphs, one path per run of glyphs with the same
// token kind (Gio fills a clip path with a color, so each color needs its own
// path). Bitmap glyphs (color emoji) are drawn by the shaper's Bitmaps op.
func (e *Editor) drawLine(gtx layout.Context, sl *shapedLine, toks []Token, x, base float32) {
	if len(sl.glyphs) == 0 {
		return
	}
	kindOf := func(b int) Kind {
		i := sort.Search(len(toks), func(i int) bool { return int(toks[i].End) > b })
		if i < len(toks) && int(toks[i].Start) <= b {
			return toks[i].Kind
		}
		return KPlain
	}
	// Kind per glyph from its cluster's logical start.
	kinds := make([]Kind, len(sl.glyphs))
	for _, c := range sl.clusters {
		k := kindOf(c.b0)
		for g := c.g0; g < c.g1; g++ {
			kinds[g] = k
		}
	}
	switch drawMode {
	case "none":
		return
	case "line":
		e.drawLineOnePath(gtx.Ops, sl, kinds, x, base)
		return
	case "atlas":
		e.drawLineAtlas(gtx.Ops, sl, kinds, x, base-e.lineBase(), base, nil)
		return
	}
	start := 0
	for i := 1; i <= len(sl.glyphs); i++ {
		if i < len(sl.glyphs) && kinds[i] == kinds[start] {
			continue
		}
		e.drawGlyphs(gtx.Ops, sl.glyphs[start:i], x, base, kindColor[kinds[start]], !sl.ascii)
		start = i
	}
}

// drawMode selects how glyphs become paths (SPIKE_DRAW): "groups" (default)
// is one path per same-color run; "line" is one path per line, colored by
// rectangles clipped to it; "none" draws no text (the frame cost floor).
var drawMode = os.Getenv("SPIKE_DRAW")

func (e *Editor) drawLineOnePath(ops *op.Ops, sl *shapedLine, kinds []Kind, x, base float32) {
	gs := sl.glyphs
	x0 := float32(gs[0].X) / 64
	t := op.Affine(f32.AffineId().Offset(f32.Pt(x+x0, base))).Push(ops)
	st := clip.Outline{Path: e.sh.Shape(gs)}.Op().Push(ops)
	e.Stats.Groups++
	e.Stats.Glyphs += len(gs)
	top, bot := int(-e.ascent-2), int(e.descent+2)
	start := 0
	for i := 1; i <= len(gs); i++ {
		if i < len(gs) && kinds[i] == kinds[start] {
			continue
		}
		a := float32(gs[start].X)/64 - x0
		b := float32(gs[i-1].X+gs[i-1].Advance)/64 - x0
		r := clip.Rect(image.Rect(int(a)-1, top, int(b+0.99)+1, bot)).Push(ops)
		paint.ColorOp{Color: kindColor[kinds[start]]}.Add(ops)
		paint.PaintOp{}.Add(ops)
		r.Pop()
		start = i
	}
	st.Pop()
	if !sl.ascii {
		e.sh.Bitmaps(gs).Add(ops)
	}
	t.Pop()
}

func (e *Editor) drawGlyphs(ops *op.Ops, gs []text.Glyph, x, base float32, c color.NRGBA, bitmaps bool) {
	if len(gs) == 0 {
		return
	}
	e.Stats.Groups++
	e.Stats.Glyphs += len(gs)
	gx := x + float32(gs[0].X)/64
	t := op.Affine(f32.AffineId().Offset(f32.Pt(gx, base))).Push(ops)
	path := e.sh.Shape(gs)
	st := clip.Outline{Path: path}.Op().Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
	if bitmaps {
		e.sh.Bitmaps(gs).Add(ops)
	}
	t.Pop()
}

func abs32(f float32) float32 {
	if f < 0 {
		return -f
	}
	return f
}

func sign32(f float32) float32 {
	if f < 0 {
		return -1
	}
	return 1
}
