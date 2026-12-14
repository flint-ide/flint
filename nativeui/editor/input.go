package editor

import (
	"image"
	"io"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"flint/nativeui/editor/buffer"
)

// doubleClickDuration is the longest pause between the clicks of a double or
// triple click: Gio's own value (gesture/gesture.go).
const doubleClickDuration = 200 * time.Millisecond

// selection units for clicking and dragging.
const (
	unitChar = iota
	unitWord
	unitLine
)

type pointerState struct {
	dragging   bool
	unit       int
	anchorFrom buffer.Pos // the unit (word, line) the drag started in
	anchorTo   buffer.Pos
	clicks     int
	lastClick  time.Duration
	lastPos    f32.Point
}

type scrollbar struct {
	tag      bool // its address is the scrollbar's event tag
	dragging bool
	grabDY   float32 // pointer y minus thumb top, while dragging
	hover    bool
}

// handlePointer handles clicks, drags and the wheel over the text.
func (e *Editor) handlePointer(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  e,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll | pointer.Move | pointer.Leave,
			ScrollX: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
			ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		if e.notePointer(gtx, pe) {
			continue
		}
		switch pe.Kind {
		case pointer.Move:
			e.pointerMoved(gtx, pe)
		case pointer.Leave:
			e.pointerLeft()
		case pointer.Scroll:
			e.closeHover()
			e.wheel(pe)
		case pointer.Press:
			e.closeHover()
			if e.gutterPress(gtx, pe) {
				break
			}
			if pe.Buttons != 0 && !pe.Buttons.Contain(pointer.ButtonPrimary) {
				break // TODO: context menu on the secondary button; middle-click paste (X11 primary selection)
			}
			gtx.Execute(key.FocusCmd{Tag: e})
			gtx.Execute(key.SoftKeyboardCmd{Show: true})
			e.closeCompletion()
			if e.definitionClick(pe) {
				break
			}
			e.press(pe)
		case pointer.Drag:
			if e.ptr.dragging {
				// TODO: keep scrolling while the pointer is held still past an
				// edge (needs a timer); now it scrolls on each drag event.
				if pe.Position.Y < 0 {
					e.ScrollBy(-e.lineH)
				} else if pe.Position.Y > float32(e.size.Y) {
					e.ScrollBy(e.lineH)
				}
				e.dragTo(e.posAt(pe.Position))
			}
		case pointer.Release, pointer.Cancel:
			e.ptr.dragging = false
			e.doc.Seal()
		}
	}
}

// wheel scrolls. Gio reports the wheel in pixels; X11 sends 10 px a notch
// (app/os_x11.go), so a step smaller than a line is taken as one notch of a
// wheel and scrolls 3 lines, as the spike did.
// TODO: this makes touchpad scrolling coarse; tell wheel and touchpad apart
// where the platform reports it.
func (e *Editor) wheel(pe pointer.Event) {
	dx, dy := pe.Scroll.X, pe.Scroll.Y
	if pe.Modifiers.Contain(key.ModShift) && dx == 0 {
		dx, dy = dy, 0
	}
	if dy != 0 && abs32(dy) < e.lineH {
		dy = sign32(dy) * 3 * e.lineH
	}
	if dx != 0 && abs32(dx) < e.ls.cellW {
		dx = sign32(dx) * 6 * e.ls.cellW
	}
	e.ScrollBy(dy)
	e.scrollX = min(max(0, e.scrollX+dx), e.maxScrollX())
}

func (e *Editor) press(pe pointer.Event) {
	p := e.posAt(pe.Position)
	d := pe.Position.Sub(e.ptr.lastPos)
	if pe.Time-e.ptr.lastClick < doubleClickDuration && d.X*d.X+d.Y*d.Y < 16*e.pxPerDp*e.pxPerDp {
		e.ptr.clicks = e.ptr.clicks%3 + 1
	} else {
		e.ptr.clicks = 1
	}
	e.ptr.lastClick, e.ptr.lastPos = pe.Time, pe.Position
	e.ptr.unit = e.ptr.clicks - 1
	from, to := e.unitAt(p)
	cs := e.doc.Cursors()
	switch {
	case pe.Modifiers.Contain(key.ModAlt):
		// Alt+click adds a cursor.
		nc := append(append([]buffer.Cursor(nil), cs...), buffer.Cursor{Anchor: from, Head: to, Goal: -1})
		e.doc.SetCursors(nc, len(nc)-1)
		e.ptr.anchorFrom, e.ptr.anchorTo = from, to
	case pe.Modifiers.Contain(key.ModShift):
		// Shift+click extends the primary selection.
		a := e.doc.PrimaryCursor().Anchor
		e.doc.SetCursors([]buffer.Cursor{{Anchor: a, Head: p, Goal: -1}}, 0)
		e.ptr.anchorFrom, e.ptr.anchorTo = a, a
	default:
		e.doc.SetCursors([]buffer.Cursor{{Anchor: from, Head: to, Goal: -1}}, 0)
		e.ptr.anchorFrom, e.ptr.anchorTo = from, to
	}
	e.ptr.dragging = true
	e.resetBlink = true
	e.doc.Seal()
}

// dragTo extends the primary selection to the unit at p.
func (e *Editor) dragTo(p buffer.Pos) {
	from, to := e.unitAt(p)
	c := buffer.Cursor{Anchor: e.ptr.anchorFrom, Head: to, Goal: -1}
	if from.Less(e.ptr.anchorFrom) {
		c = buffer.Cursor{Anchor: e.ptr.anchorTo, Head: from, Goal: -1}
	}
	cs := append([]buffer.Cursor(nil), e.doc.Cursors()...)
	prim := e.doc.Primary()
	cs[prim] = c
	e.doc.SetCursors(cs, prim)
	e.resetBlink = true
}

// unitAt returns the character position, word or line at p, by the current
// click count.
func (e *Editor) unitAt(p buffer.Pos) (from, to buffer.Pos) {
	buf := e.doc.Buffer()
	switch e.ptr.unit {
	case unitWord:
		return buf.WordAt(p)
	case unitLine:
		from = buffer.Pos{Line: p.Line}
		to = buffer.Pos{Line: p.Line + 1}
		if to.Line >= buf.LineCount() {
			to = buf.End()
		}
		return from, to
	}
	return p, p
}

// posAt returns the position under a point in the editor.
func (e *Editor) posAt(p f32.Point) buffer.Pos {
	buf := e.doc.Buffer()
	if p.Y+e.scrollY < 0 {
		return buffer.Pos{}
	}
	row := int((p.Y + e.scrollY) / e.lineH)
	if row >= buf.LineCount()-e.folds.hidden() {
		return buf.End()
	}
	l := e.folds.lineOfRow(row)
	return buffer.Pos{Line: l, Col: e.ls.line(buf.Line(l)).col(p.X - e.textX())}
}

// thumb returns the scrollbar thumb's top and height, and false if
// everything fits.
func (e *Editor) thumb() (y, h float32, ok bool) {
	ms := e.maxScrollY()
	if ms <= 0 {
		return 0, 0, false
	}
	view := float32(e.size.Y)
	h = max(20*e.pxPerDp, view*view/(ms+view))
	h = min(h, view)
	return e.scrollY / ms * (view - h), h, true
}

func (e *Editor) handleScrollbar(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &e.sb.tag,
			Kinds:   pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Scroll | pointer.Enter | pointer.Leave,
			ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
		})
		if !ok {
			break
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		ty, th, ok := e.thumb()
		switch pe.Kind {
		case pointer.Scroll:
			e.wheel(pe)
		case pointer.Enter:
			e.sb.hover = true
		case pointer.Leave:
			e.sb.hover = false
		case pointer.Press:
			if !ok {
				break
			}
			e.sb.dragging = true
			e.sb.grabDY = pe.Position.Y - ty
			if pe.Position.Y < ty || pe.Position.Y > ty+th {
				e.sb.grabDY = th / 2 // a click on the track centres the thumb there
				e.scrollThumbTo(pe.Position.Y - e.sb.grabDY)
			}
		case pointer.Drag:
			if e.sb.dragging && ok {
				e.scrollThumbTo(pe.Position.Y - e.sb.grabDY)
			}
		case pointer.Release, pointer.Cancel:
			e.sb.dragging = false
		}
	}
}

func (e *Editor) scrollThumbTo(top float32) {
	_, h, ok := e.thumb()
	if !ok {
		return
	}
	track := float32(e.size.Y) - h
	if track <= 0 {
		return
	}
	e.ScrollTo(top / track * e.maxScrollY())
}

func (e *Editor) drawScrollbar(ops *op.Ops, r image.Rectangle) {
	area := clip.Rect(r).Push(ops)
	event.Op(ops, &e.sb.tag)
	pointer.CursorDefault.Add(ops)
	area.Pop()
	y, h, ok := e.thumb()
	if !ok {
		return
	}
	// --fg-faint, translucent; more opaque while used. The web UI leaves
	// scrollbars to the browser, so there is no theme variable for them.
	c := e.th.Color("--fg-faint")
	c.A = uint8(uint16(c.A) * 0x50 / 0xff)
	if e.sb.dragging || e.sb.hover {
		c.A = uint8(uint16(e.th.Color("--fg-faint").A) * 0xa0 / 0xff)
	}
	in := float32(int(2 * e.pxPerDp))
	fillRect(ops, rectF(float32(r.Min.X)+in, y, float32(r.Max.X)-in, y+h), c)
}

// keyFilters lists the keys the editor handles; typed text arrives as
// key.EditEvent (ime.go).
func (e *Editor) keyFilters() []event.Filter {
	shift := key.ModShift
	nav := key.ModShift | key.ModShortcut | key.ModShortcutAlt | key.ModAlt
	return []event.Filter{
		key.FocusFilter{Target: e},
		transfer.TargetFilter{Target: e, Type: "application/text"},
		key.Filter{Focus: e, Name: key.NameReturn, Optional: shift},
		key.Filter{Focus: e, Name: key.NameEnter, Optional: shift},
		key.Filter{Focus: e, Name: key.NameDeleteBackward, Optional: key.ModShortcutAlt | shift},
		key.Filter{Focus: e, Name: key.NameDeleteForward, Optional: key.ModShortcutAlt | shift},
		key.Filter{Focus: e, Name: key.NameTab, Optional: shift},
		key.Filter{Focus: e, Name: key.NameEscape},
		key.Filter{Focus: e, Name: key.NameLeftArrow, Optional: nav},
		key.Filter{Focus: e, Name: key.NameRightArrow, Optional: nav},
		key.Filter{Focus: e, Name: key.NameUpArrow, Optional: nav},
		key.Filter{Focus: e, Name: key.NameDownArrow, Optional: nav},
		key.Filter{Focus: e, Name: key.NameHome, Optional: key.ModShortcut | shift},
		key.Filter{Focus: e, Name: key.NameEnd, Optional: key.ModShortcut | shift},
		key.Filter{Focus: e, Name: key.NamePageUp, Optional: shift},
		key.Filter{Focus: e, Name: key.NamePageDown, Optional: shift},
		key.Filter{Focus: e, Name: "A", Required: key.ModShortcut},
		key.Filter{Focus: e, Name: "C", Required: key.ModShortcut},
		key.Filter{Focus: e, Name: "V", Required: key.ModShortcut},
		key.Filter{Focus: e, Name: "X", Required: key.ModShortcut},
		key.Filter{Focus: e, Name: "Z", Required: key.ModShortcut, Optional: shift},
		key.Filter{Focus: e, Name: "Y", Required: key.ModShortcut},
	}
}

// allKeyFilters is keyFilters plus the features' keys (features.go).
func (e *Editor) allKeyFilters() []event.Filter {
	if e.filters == nil {
		e.filters = append(e.keyFilters(), e.featureKeyFilters()...)
	}
	return e.filters
}

func (e *Editor) handleKeys(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(e.allKeyFilters()...)
		if !ok {
			break
		}
		switch ke := ev.(type) {
		case key.FocusEvent:
			e.focused = ke.Focus
			e.ime.compose = key.Range{Start: -1, End: -1}
			e.resetBlink = true
			if ke.Focus {
				gtx.Execute(key.SoftKeyboardCmd{Show: true})
			}
		case key.Event:
			if ke.State == key.Press {
				e.command(gtx, ke)
				e.resetBlink = true
			}
		case key.EditEvent:
			if e.vimEdit(ke) {
				break
			}
			e.imeEdit(ke)
			e.typed(ke.Text)
		case key.SelectionEvent:
			e.imeSelection(ke)
		case key.CompositionEvent:
			e.ime.compose = key.Range(ke)
		case key.SnippetEvent:
			e.ime.wantSnippet = key.Range(ke)
		case transfer.DataEvent:
			r := ke.Open()
			data, err := io.ReadAll(r)
			r.Close()
			if err == nil {
				e.Paste(string(data))
			}
		}
	}
}

// command runs a key binding.
func (e *Editor) command(gtx layout.Context, k key.Event) {
	if e.featureKey(gtx, k) {
		return
	}
	m := k.Modifiers
	ext := m.Contain(key.ModShift)
	if m.Contain(key.ModShortcut) {
		switch k.Name {
		case "A":
			e.SelectAll()
			return
		case "C", "X":
			if s, ok := e.selectedText(); ok {
				gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
				if k.Name == "X" {
					e.Insert("")
				}
			}
			return
		case "V":
			gtx.Execute(clipboard.ReadCmd{Tag: e})
			return
		case "Z":
			if ext {
				e.Redo()
			} else {
				e.Undo()
			}
			return
		case "Y":
			e.Redo()
			return
		}
	}
	// Ctrl+Alt+Up/Down (Cmd+Alt on macOS) adds a cursor.
	if m.Contain(key.ModShortcut|key.ModAlt) && (k.Name == key.NameUpArrow || k.Name == key.NameDownArrow) {
		if k.Name == key.NameUpArrow {
			e.AddCursor(-1)
		} else {
			e.AddCursor(1)
		}
		return
	}
	byWord := m.Contain(key.ModShortcutAlt)
	// On macOS, Cmd+Left/Right go to the line's start and end (there,
	// ModShortcut is Cmd and ModShortcutAlt is Alt; elsewhere both are Ctrl).
	lineEnds := key.ModShortcut != key.ModShortcutAlt && m.Contain(key.ModShortcut)
	buf := e.doc.Buffer()
	switch k.Name {
	case key.NameReturn, key.NameEnter:
		e.Newline()
	case key.NameDeleteBackward:
		if byWord {
			e.deleteTo(buf.PrevWord)
		} else {
			e.deleteTo(buf.PrevGrapheme)
		}
	case key.NameDeleteForward:
		if byWord {
			e.deleteTo(buf.NextWord)
		} else {
			e.deleteTo(buf.NextGrapheme)
		}
	case key.NameTab:
		e.Indent(ext)
	case key.NameEscape:
		e.escape(gtx)
	case key.NameLeftArrow, key.NameRightArrow:
		left := k.Name == key.NameLeftArrow
		e.move(func(c buffer.Cursor) (buffer.Pos, float32) {
			if !ext && !c.Empty() && !byWord && !lineEnds {
				f, t := c.Range()
				if left {
					return f, -1
				}
				return t, -1
			}
			switch {
			case lineEnds && left:
				return e.home(c.Head), -1
			case lineEnds:
				return buffer.Pos{Line: c.Head.Line, Col: len(buf.Line(c.Head.Line))}, -1
			case byWord && left:
				return buf.PrevWord(c.Head), -1
			case byWord:
				return buf.NextWord(c.Head), -1
			case left:
				return buf.PrevGrapheme(c.Head), -1
			}
			return buf.NextGrapheme(c.Head), -1
		}, ext)
	case key.NameUpArrow:
		e.move(func(c buffer.Cursor) (buffer.Pos, float32) { return e.vertical(c, -1) }, ext)
	case key.NameDownArrow:
		e.move(func(c buffer.Cursor) (buffer.Pos, float32) { return e.vertical(c, 1) }, ext)
	case key.NamePageUp, key.NamePageDown:
		n := max(1, int(float32(e.size.Y)/e.lineH))
		if k.Name == key.NamePageUp {
			n = -n
		}
		e.ScrollBy(float32(n) * e.lineH)
		e.move(func(c buffer.Cursor) (buffer.Pos, float32) { return e.vertical(c, n) }, ext)
	case key.NameHome:
		if m.Contain(key.ModShortcut) {
			e.move(func(buffer.Cursor) (buffer.Pos, float32) { return buffer.Pos{}, -1 }, ext)
		} else {
			e.move(func(c buffer.Cursor) (buffer.Pos, float32) { return e.home(c.Head), -1 }, ext)
		}
	case key.NameEnd:
		if m.Contain(key.ModShortcut) {
			e.move(func(buffer.Cursor) (buffer.Pos, float32) { return buf.End(), -1 }, ext)
		} else {
			e.move(func(c buffer.Cursor) (buffer.Pos, float32) {
				return buffer.Pos{Line: c.Head.Line, Col: len(buf.Line(c.Head.Line))}, -1
			}, ext)
		}
	}
}

// home is "smart home": the first non-blank character, or the line's start
// when already there.
func (e *Editor) home(p buffer.Pos) buffer.Pos {
	s := e.doc.Buffer().Line(p.Line)
	ind := len(s) - len(strings.TrimLeft(s, " \t"))
	if p.Col == ind {
		ind = 0
	}
	return buffer.Pos{Line: p.Line, Col: ind}
}

func (e *Editor) move(fn func(c buffer.Cursor) (buffer.Pos, float32), extend bool) {
	cs := append([]buffer.Cursor(nil), e.doc.Cursors()...)
	for i, c := range cs {
		p, goal := fn(c)
		c.Head, c.Goal = p, goal
		if !extend {
			c.Anchor = p
		}
		cs[i] = c
	}
	e.doc.SetCursors(cs, e.doc.Primary())
	e.doc.Seal()
	e.reveal = true
}

// vertical moves a cursor by delta lines, keeping its goal x.
func (e *Editor) vertical(c buffer.Cursor, delta int) (buffer.Pos, float32) {
	buf := e.doc.Buffer()
	goal := c.Goal
	if goal < 0 {
		goal = e.ls.line(buf.Line(c.Head.Line)).x(c.Head.Col)
	}
	row := e.folds.row(c.Head.Line) + delta
	if row < 0 {
		return buffer.Pos{}, goal
	}
	if row >= buf.LineCount()-e.folds.hidden() {
		return buf.End(), goal
	}
	l := e.folds.lineOfRow(row)
	return buffer.Pos{Line: l, Col: e.ls.line(buf.Line(l)).col(goal)}, goal
}

// AddCursor adds a cursor on the line below (dir 1) the last cursor, or
// above (dir -1) the first one, at the same x.
func (e *Editor) AddCursor(dir int) {
	if e.ls == nil {
		return // before the first frame there are no metrics
	}
	cs := append([]buffer.Cursor(nil), e.doc.Cursors()...)
	from := cs[len(cs)-1]
	if dir < 0 {
		from = cs[0]
	}
	p, g := e.vertical(from, dir)
	cs = append(cs, buffer.Cursor{Anchor: p, Head: p, Goal: g})
	e.doc.SetCursors(cs, len(cs)-1)
	e.reveal = true
}

// SelectAll selects the whole text with one cursor.
func (e *Editor) SelectAll() {
	e.doc.SetCursors([]buffer.Cursor{{Anchor: buffer.Pos{}, Head: e.doc.Buffer().End(), Goal: -1}}, 0)
}

// selectedText returns the selections' text, one per line, and false if all
// are empty.
func (e *Editor) selectedText() (string, bool) {
	var parts []string
	for _, c := range e.doc.Cursors() {
		if !c.Empty() {
			f, t := c.Range()
			parts = append(parts, e.doc.Buffer().Slice(f, t))
		}
	}
	return strings.Join(parts, "\n"), len(parts) > 0
}

// SelectedText returns the text of the selections, joined by "\n".
func (e *Editor) SelectedText() string {
	s, _ := e.selectedText()
	return s
}

func (e *Editor) apply(edits []buffer.Edit, kind buffer.EditKind) bool {
	if e.ReadOnly || len(edits) == 0 {
		return false
	}
	changes, err := e.doc.Apply(edits, kind)
	if err != nil {
		return false // edits are built from normalized cursors; not expected
	}
	e.changed = true
	e.ime.version++
	for _, c := range changes {
		e.hl.Changed(c)
	}
	e.edited(changes, edits)
	e.reveal = true
	e.resetBlink = true
	return true
}

// Insert replaces every selection with s, as typing does.
func (e *Editor) Insert(s string) {
	e.insertKind(s, buffer.EditInsert)
}

func (e *Editor) insertKind(s string, kind buffer.EditKind) {
	cs := e.doc.Cursors()
	edits := make([]buffer.Edit, len(cs))
	for i, c := range cs {
		f, t := c.Range()
		edits[i] = buffer.Edit{From: f, To: t, Text: s}
	}
	e.apply(edits, kind)
}

// Paste inserts s at every cursor; if s has as many lines as there are
// cursors (more than one), each cursor gets one line.
func (e *Editor) Paste(s string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	cs := e.doc.Cursors()
	parts := strings.Split(s, "\n")
	if len(cs) < 2 || len(parts) != len(cs) {
		e.insertKind(s, buffer.EditOther)
		return
	}
	edits := make([]buffer.Edit, len(cs))
	for i, c := range cs {
		f, t := c.Range()
		edits[i] = buffer.Edit{From: f, To: t, Text: parts[i]}
	}
	e.apply(edits, buffer.EditOther)
}

// deleteTo deletes each selection, or for an empty one the text between the
// cursor and to(cursor).
func (e *Editor) deleteTo(to func(buffer.Pos) buffer.Pos) {
	cs := e.doc.Cursors()
	edits := make([]buffer.Edit, len(cs))
	for i, c := range cs {
		f, t := c.Range()
		if c.Empty() {
			p := to(c.Head)
			if p.Less(f) {
				f = p
			} else {
				t = p
			}
		}
		edits[i] = buffer.Edit{From: f, To: t}
	}
	// Ranges grown from neighbouring cursors may overlap: clip each to the
	// end of the one before (the cursors are sorted).
	for i := 1; i < len(edits); i++ {
		if edits[i].From.Less(edits[i-1].To) {
			edits[i].From = edits[i-1].To
			if edits[i].To.Less(edits[i].From) {
				edits[i].To = edits[i].From
			}
		}
	}
	e.apply(edits, buffer.EditDelete)
}

// Newline inserts a line break at every cursor, keeping the line's
// indentation, one level deeper after an opening brace.
func (e *Editor) Newline() {
	buf := e.doc.Buffer()
	cs := e.doc.Cursors()
	edits := make([]buffer.Edit, len(cs))
	for i, c := range cs {
		f, t := c.Range()
		line := buf.Line(f.Line)
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if strings.HasSuffix(strings.TrimRight(line[:f.Col], " \t"), "{") {
			indent += e.indentUnit(indent)
		}
		edits[i] = buffer.Edit{From: f, To: t, Text: "\n" + indent}
	}
	e.apply(edits, buffer.EditOther)
}

// indentUnit is a tab, or TabWidth spaces in a line indented with spaces.
func (e *Editor) indentUnit(indent string) string {
	if strings.HasPrefix(indent, " ") {
		return strings.Repeat(" ", e.tabWidth)
	}
	return "\t"
}

// Indent handles Tab: with empty selections on one line it inserts a tab;
// otherwise (or with outdent, Shift+Tab) it indents or outdents every line
// the selections touch by one level.
func (e *Editor) Indent(outdent bool) {
	buf := e.doc.Buffer()
	cs := e.doc.Cursors()
	multi := false
	for _, c := range cs {
		multi = multi || c.Anchor.Line != c.Head.Line
	}
	if !outdent && !multi {
		e.insertKind("\t", buffer.EditInsert)
		return
	}
	seen := map[int]bool{}
	var edits []buffer.Edit
	for _, c := range cs {
		f, t := c.Range()
		last := t.Line
		if t.Col == 0 && t.Line > f.Line {
			last-- // a selection ending at a line's start doesn't touch it
		}
		for l := f.Line; l <= last; l++ {
			if seen[l] {
				continue
			}
			seen[l] = true
			s := buf.Line(l)
			ind := s[:len(s)-len(strings.TrimLeft(s, " \t"))]
			if !outdent {
				if s != "" {
					edits = append(edits, buffer.Edit{From: buffer.Pos{Line: l}, To: buffer.Pos{Line: l}, Text: e.indentUnit(ind)})
				}
				continue
			}
			n := 0
			switch {
			case strings.HasPrefix(ind, "\t"):
				n = 1
			default:
				for n < len(ind) && n < e.tabWidth && ind[n] == ' ' {
					n++
				}
			}
			if n > 0 {
				edits = append(edits, buffer.Edit{From: buffer.Pos{Line: l}, To: buffer.Pos{Line: l, Col: n}})
			}
		}
	}
	if len(edits) == 0 {
		return
	}
	// Keep the selections: map them through the edits by hand, since Apply
	// collapses cursors to the edits' ends.
	keep := append([]buffer.Cursor(nil), cs...)
	prim := e.doc.Primary()
	if !e.apply(edits, buffer.EditOther) {
		return
	}
	shift := map[int]int{}
	for _, ed := range edits {
		shift[ed.From.Line] = len(ed.Text) - (ed.To.Col - ed.From.Col)
	}
	adj := func(p buffer.Pos) buffer.Pos {
		if d, ok := shift[p.Line]; ok {
			p.Col = max(0, p.Col+d)
		}
		return p
	}
	for i := range keep {
		keep[i].Anchor, keep[i].Head, keep[i].Goal = adj(keep[i].Anchor), adj(keep[i].Head), -1
	}
	e.doc.SetCursors(keep, prim)
}

// Undo undoes the last group of edits.
func (e *Editor) Undo() { e.history(e.doc.Undo) }

// Redo redoes the last undone group.
func (e *Editor) Redo() { e.history(e.doc.Redo) }

func (e *Editor) history(fn func() ([]buffer.Change, bool)) {
	if e.ReadOnly {
		return
	}
	changes, ok := fn()
	if !ok {
		return
	}
	for _, c := range changes {
		e.hl.Changed(c)
	}
	e.edited(changes, nil)
	e.changed = true
	e.ime.version++
	e.reveal = true
	e.resetBlink = true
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
