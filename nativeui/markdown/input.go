package markdown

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
	"gioui.org/layout"
)

const (
	unitChar = iota
	unitWord
	unitBlock
)

type pointerState struct {
	down       bool
	moved      bool
	downPos    f32.Point
	downLink   string
	clicks     int
	lastClick  time.Duration
	lastPos    f32.Point
	unit       int
	anchorFrom pos
	anchorTo   pos
}

type scrollbar struct {
	tag      bool // its address is the scrollbar's event tag
	dragging bool
	grab     float32 // pointer y minus thumb top while dragging
	hover    bool
}

func (v *View) keyFilters() []event.Filter {
	fs := []event.Filter{
		key.FocusFilter{Target: v},
		key.Filter{Focus: v, Name: "C", Required: key.ModShortcut},
		key.Filter{Focus: v, Name: "A", Required: key.ModShortcut},
	}
	if !v.opt.Embedded {
		for _, n := range []key.Name{key.NameUpArrow, key.NameDownArrow, key.NamePageUp, key.NamePageDown, key.NameHome, key.NameEnd, key.NameSpace} {
			fs = append(fs, key.Filter{Focus: v, Name: n, Optional: key.ModShift})
		}
	}
	return fs
}

// handleEvents processes input for this frame. Pointer positions are in the
// content area's coordinates.
func (v *View) handleEvents(gtx layout.Context, area image.Rectangle) {
	v.handleScrollbar(gtx, area)
	pf := pointer.Filter{
		Target: v,
		Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Move | pointer.Leave,
	}
	if !v.opt.Embedded {
		pf.Kinds |= pointer.Scroll
		pf.ScrollX = pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30}
		pf.ScrollY = pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30}
	} else {
		// A code block still scrolls sideways.
		pf.Kinds |= pointer.Scroll
		pf.ScrollX = pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30}
	}
	filters := append([]event.Filter{pf}, v.keyFilters()...)
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			v.pointerEvent(gtx, e)
		case key.FocusEvent:
			v.focused = e.Focus
		case key.Event:
			if e.State == key.Press {
				v.keyEvent(gtx, e)
			}
		}
	}
}

func (v *View) docPoint(p f32.Point) (x, y float32) { return p.X, p.Y + v.scrollY }

func (v *View) pointerEvent(gtx layout.Context, e pointer.Event) {
	if v.sc == nil {
		return
	}
	switch e.Kind {
	case pointer.Scroll:
		v.wheel(e)
	case pointer.Leave:
		v.hoverOK = false
	case pointer.Move:
		x, y := v.docPoint(e.Position)
		v.hover, v.hoverOK = v.sc.hit(x, y, v.hscroll), true
	case pointer.Press:
		if e.Buttons != 0 && !e.Buttons.Contain(pointer.ButtonPrimary) {
			return
		}
		gtx.Execute(key.FocusCmd{Tag: v})
		v.press(e)
	case pointer.Drag:
		if !v.ptr.down {
			return
		}
		d := e.Position.Sub(v.ptr.downPos)
		if d.X*d.X+d.Y*d.Y > 16*v.dp*v.dp {
			v.ptr.moved = true
		}
		if !v.opt.Embedded {
			if e.Position.Y < 0 {
				v.ScrollTo(v.scrollY - v.lineH)
			} else if e.Position.Y > float32(v.size.Y-v.bannerH) {
				v.ScrollTo(v.scrollY + v.lineH)
			}
		}
		x, y := v.docPoint(e.Position)
		h := v.sc.hit(x, y, v.hscroll)
		v.hover, v.hoverOK = h, true
		v.extend(h.pos)
	case pointer.Release, pointer.Cancel:
		if !v.ptr.down {
			return
		}
		v.ptr.down = false
		if e.Kind == pointer.Release && !v.ptr.moved && v.ptr.downLink != "" {
			x, y := v.docPoint(e.Position)
			if h := v.sc.hit(x, y, v.hscroll); h.text && h.link == v.ptr.downLink {
				v.activate(v.ptr.downLink)
			}
		}
	}
}

func (v *View) press(e pointer.Event) {
	x, y := v.docPoint(e.Position)
	h := v.sc.hit(x, y, v.hscroll)
	p := &v.ptr
	d := e.Position.Sub(p.lastPos)
	if e.Time-p.lastClick < doubleClickDuration && d.X*d.X+d.Y*d.Y < 16*v.dp*v.dp {
		p.clicks = p.clicks%3 + 1
	} else {
		p.clicks = 1
	}
	p.lastClick, p.lastPos = e.Time, e.Position
	p.down, p.moved, p.downPos = true, false, e.Position
	p.downLink = ""
	if h.text {
		p.downLink = h.link
	}
	p.unit = p.clicks - 1
	if len(v.sc.texts) == 0 {
		return
	}
	from, to := v.unitAt(h.pos)
	p.anchorFrom, p.anchorTo = from, to
	if e.Modifiers.Contain(key.ModShift) && v.sel.has {
		p.anchorFrom, p.anchorTo = v.sel.anchor, v.sel.anchor
		v.sel.head = h.pos
		return
	}
	v.sel = selection{has: true, anchor: from, head: to}
}

// unitAt returns the unit (character, word, block) around a position.
func (v *View) unitAt(p pos) (from, to pos) {
	tb := v.sc.texts[p.blk]
	switch v.ptr.unit {
	case unitWord:
		a, b := wordAt(tb.text, p.off)
		return pos{p.blk, a}, pos{p.blk, b}
	case unitBlock:
		return pos{p.blk, 0}, pos{p.blk, len(tb.text)}
	}
	return p, p
}

// extend moves the selection's head to p, in units of word or block when
// the drag started with a double or triple click.
func (v *View) extend(p pos) {
	if len(v.sc.texts) == 0 {
		return
	}
	pt := &v.ptr
	from, to := v.unitAt(p)
	if p.less(pt.anchorFrom) {
		v.sel = selection{has: true, anchor: pt.anchorTo, head: from}
	} else {
		v.sel = selection{has: true, anchor: pt.anchorFrom, head: to}
	}
}

func (v *View) copy(gtx layout.Context) {
	if s := v.SelectedText(); s != "" {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
	}
}

func (v *View) keyEvent(gtx layout.Context, e key.Event) {
	page := float32(v.size.Y-v.bannerH) * 0.9
	switch {
	case e.Name == "C" && e.Modifiers.Contain(key.ModShortcut):
		v.copy(gtx)
	case e.Name == "A" && e.Modifiers.Contain(key.ModShortcut):
		v.SelectAll()
	case e.Name == key.NameDownArrow:
		v.ScrollTo(v.scrollY + 3*v.lineH)
	case e.Name == key.NameUpArrow:
		v.ScrollTo(v.scrollY - 3*v.lineH)
	case e.Name == key.NamePageDown, e.Name == key.NameSpace && !e.Modifiers.Contain(key.ModShift):
		v.ScrollTo(v.scrollY + page)
	case e.Name == key.NamePageUp, e.Name == key.NameSpace:
		v.ScrollTo(v.scrollY - page)
	case e.Name == key.NameHome:
		v.ScrollTo(0)
	case e.Name == key.NameEnd:
		v.ScrollTo(v.sc.h)
	}
}

// wheel scrolls. Gio reports the wheel in pixels; X11 sends 10 px a notch,
// so a step smaller than a line is taken as one notch and scrolls 3 lines
// (the editor does the same).
func (v *View) wheel(e pointer.Event) {
	dx, dy := e.Scroll.X, e.Scroll.Y
	if e.Modifiers.Contain(key.ModShift) && dx == 0 {
		dx, dy = dy, 0
	}
	if dy != 0 && abs32(dy) < v.lineH {
		dy = sign32(dy) * 3 * v.lineH
	}
	if dx != 0 && abs32(dx) < v.lineH {
		dx = sign32(dx) * 3 * v.lineH
	}
	if dx != 0 {
		x, y := v.docPoint(e.Position)
		for _, tb := range v.sc.texts {
			if tb.code && x >= tb.x && x <= tb.x+tb.w && y >= tb.y && y <= tb.y+tb.h {
				v.hscroll[tb.codeIdx] = min(max(0, v.hscroll[tb.codeIdx]+dx), max(0, tb.contentW-tb.w))
				break
			}
		}
	}
	if dy != 0 && !v.opt.Embedded {
		v.ScrollTo(v.scrollY + dy)
	}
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

// ---- scrollbar -----------------------------------------------------------

func (v *View) sbWidth() float32 { return 10 * v.dp }

// thumb returns the scrollbar thumb's y and height in the content area.
func (v *View) thumb(area image.Rectangle) (y, h float32, ok bool) {
	if v.opt.Embedded || v.sc == nil {
		return 0, 0, false
	}
	vh := float32(area.Dy())
	if v.sc.h <= vh || vh <= 0 {
		return 0, 0, false
	}
	h = max(24*v.dp, vh*vh/v.sc.h)
	h = min(h, vh)
	y = v.scrollY / (v.sc.h - vh) * (vh - h)
	return y, h, true
}

func (v *View) handleScrollbar(gtx layout.Context, area image.Rectangle) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &v.sb.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Enter | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		ty, th, has := v.thumb(area)
		if !has {
			continue
		}
		vh := float32(area.Dy())
		switch e.Kind {
		case pointer.Enter:
			v.sb.hover = true
		case pointer.Leave:
			v.sb.hover = false
		case pointer.Press:
			if e.Position.Y < ty || e.Position.Y > ty+th {
				ty = e.Position.Y - th/2
				v.scrollY = ty / (vh - th) * (v.sc.h - vh)
				v.clampScroll()
			}
			v.sb.dragging = true
			v.sb.grab = e.Position.Y - ty
		case pointer.Drag:
			if v.sb.dragging {
				v.scrollY = (e.Position.Y - v.sb.grab) / (vh - th) * (v.sc.h - vh)
				v.clampScroll()
			}
		case pointer.Release, pointer.Cancel:
			v.sb.dragging = false
		}
	}
}
