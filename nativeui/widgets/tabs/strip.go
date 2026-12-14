package tabs

import (
	"image"
	"image/color"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/internal/draw"
)

// Strip draws a State as a row of tabs. Keep it between frames: it holds the
// scroll position and per-tab pointer state.
type Strip struct {
	// State is the tabs; set it before the first Layout.
	State *State
	// OnClose, if set, is called from Layout when the user asks to close tab
	// i (close button or middle click); the caller decides, for instance after
	// asking about unsaved changes, and calls State.Close. If nil the tab is
	// closed at once.
	OnClose func(i int)
	// OnMenu, if set, is called from Layout when tab i is pressed with the
	// secondary button (its context menu).
	OnMenu func(i int)
	// Height is the strip's height (default 32 dp); MaxTabWidth caps a tab
	// (default 220 dp), longer titles are cut with an ellipsis.
	Height, MaxTabWidth unit.Dp
	// Icon, if set, draws a tab's Tab.Icon size px wide in colour c at the
	// origin; nil (or a tab without an icon) draws none.
	Icon func(gtx layout.Context, name string, size int, c color.NRGBA)

	list    layout.List
	tabs    map[string]*tabState
	started bool
	seenRev int
}

type tabState struct {
	hover bool
	mid   bool // a middle press is waiting for its release
	close gesture.Click
}

// Layout lays the strip out in the incoming width; its height is Height.
func (s *Strip) Layout(gtx layout.Context, th *theme.Theme, shaper *text.Shaper) layout.Dimensions {
	if !s.started {
		s.started = true
		s.list.Axis = layout.Horizontal
		s.list.ScrollAnyAxis = true // the vertical wheel scrolls the strip too
		s.tabs = map[string]*tabState{}
		s.seenRev = -1
	}
	h := s.Height
	if h == 0 {
		h = 32
	}
	maxW := s.MaxTabWidth
	if maxW == 0 {
		maxW = 220
	}
	height := gtx.Dp(h)
	width := gtx.Constraints.Max.X
	size := image.Pt(width, height)
	gtx.Constraints = layout.Exact(size)
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	draw.Fill(gtx, th.Color("--bg"), image.Rectangle{Max: size})

	// Bring a newly activated tab into view.
	p := s.list.Position
	if s.seenRev != s.State.rev {
		s.seenRev = s.State.rev
		if NeedsReveal(s.State.Active(), p.First, p.Count, p.Offset, p.OffsetLast) {
			s.list.ScrollTo(s.State.Active())
		}
	}

	var activate, closeReq, menu = -1, -1, -1
	n := s.State.Len()
	active := s.State.Active()
	tf := draw.Typeface(th.UIFont)
	dims := s.list.Layout(gtx, n, func(gtx layout.Context, i int) layout.Dimensions {
		tab := s.State.Tab(i)
		ts := s.tabs[tab.ID]
		if ts == nil {
			ts = &tabState{}
			s.tabs[tab.ID] = ts
		}
		a, c, m := s.update(gtx, ts)
		if a {
			activate = i
		}
		if m {
			menu = i
		}
		if c {
			closeReq = i
		}
		return s.layoutTab(gtx, th, shaper, tf, ts, tab, i == active, height, gtx.Dp(maxW))
	})
	if len(s.tabs) > n { // forget closed tabs
		live := make(map[string]bool, n)
		for i := 0; i < n; i++ {
			live[s.State.Tab(i).ID] = true
		}
		for id := range s.tabs {
			if !live[id] {
				delete(s.tabs, id)
			}
		}
	}
	if activate >= 0 {
		s.State.Activate(activate)
	}
	if closeReq >= 0 {
		if s.OnClose != nil {
			s.OnClose(closeReq)
		} else {
			s.State.Close(closeReq)
		}
	}
	if menu >= 0 && s.OnMenu != nil {
		s.OnMenu(menu)
	}
	if activate >= 0 || closeReq >= 0 {
		gtx.Execute(op.InvalidateCmd{}) // the strip changed after it was drawn
	}
	// Bottom hairline under the tabs.
	draw.Fill(gtx, th.Color("--border"), image.Rect(0, height-1, width, height))
	return layout.Dimensions{Size: image.Pt(dims.Size.X, height)}
}

// update consumes a tab's pointer events: a press activates (primary), a
// middle press followed by its release closes, the close button closes, a
// secondary press asks for the menu.
func (s *Strip) update(gtx layout.Context, ts *tabState) (activate, closeTab, menu bool) {
	for {
		ce, ok := ts.close.Update(gtx.Source)
		if !ok {
			break
		}
		if ce.Kind == gesture.KindClick {
			closeTab = true
		}
	}
	for {
		ev, ok := gtx.Source.Event(pointer.Filter{
			Target: ts,
			Kinds:  pointer.Press | pointer.Release | pointer.Enter | pointer.Leave | pointer.Cancel,
		})
		if !ok {
			return
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Enter:
			ts.hover = true
		case pointer.Leave:
			ts.hover = false
		case pointer.Cancel:
			ts.hover, ts.mid = false, false
		case pointer.Press:
			switch {
			case pe.Buttons == pointer.ButtonPrimary || pe.Source == pointer.Touch:
				activate = true
			case pe.Buttons == pointer.ButtonTertiary:
				ts.mid = true
			case pe.Buttons == pointer.ButtonSecondary:
				menu = true
			}
		case pointer.Release:
			if ts.mid {
				ts.mid = false
				closeTab = true
			}
		}
	}
}

func (s *Strip) layoutTab(gtx layout.Context, th *theme.Theme, shaper *text.Shaper, tf font.Typeface, ts *tabState,
	tab Tab, active bool, height, maxW int) layout.Dimensions {
	padL, gap, padR, box := gtx.Dp(12), gtx.Dp(8), gtx.Dp(6), gtx.Dp(16)

	// Record the content to learn the tab's width before painting its background.
	rec := op.Record(gtx.Ops)
	tg := gtx
	tg.Constraints = layout.Constraints{Max: image.Pt(max(maxW-padL-gap-box-padR, 0), height)}
	fg := th.Color("--fg-muted")
	if active {
		fg = th.Color("--fg")
	}
	if tab.Faint {
		fg = th.Color("--fg-faint")
	}
	x := padL
	if s.Icon != nil && tab.Icon != "" {
		is := gtx.Dp(14)
		st := op.Offset(image.Pt(x, (height-is)/2)).Push(gtx.Ops)
		s.Icon(gtx, tab.Icon, is, fg)
		st.Pop()
		x += is + gtx.Dp(6)
		tg.Constraints.Max.X = max(tg.Constraints.Max.X-is-gtx.Dp(6), 0)
	}
	st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
	td := draw.Text(tg, shaper, tf, unit.Sp(th.UISize), fg, tab.Title, height)
	st.Pop()
	x += td.Size.X
	if tab.Badge != "" {
		bc := tab.BadgeColor
		if bc == "" {
			bc = "--fg-muted"
		}
		bg := tg
		bg.Constraints.Max.X = gtx.Dp(90)
		x += gtx.Dp(6)
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		bd := draw.Text(bg, shaper, tf, unit.Sp(max(th.UISize-2, 9)), th.Color(bc), tab.Badge, height)
		st.Pop()
		x += bd.Size.X
	}
	boxRect := image.Rect(x+gap, (height-box)/2, x+gap+box, (height+box)/2)
	hovered := ts.hover || ts.close.Hovered()
	switch {
	case hovered || (active && !tab.Dirty):
		cross(gtx, boxRect, th.Color("--fg-muted"), ts.close.Hovered(), th.Color("--bg-hover"))
	case tab.Dirty:
		d := gtx.Dp(8)
		c := boxRect.Min.Add(image.Pt((box-d)/2, (box-d)/2))
		paintDot(gtx, image.Rectangle{Min: c, Max: c.Add(image.Pt(d, d))}, th.Color("--fg"))
	}
	content := rec.Stop()
	w := boxRect.Max.X + padR
	area := image.Rect(0, 0, w, height)

	bg := th.Color("--bg-sidebar")
	switch {
	case active:
		bg = th.Color("--bg-editor")
	case ts.hover:
		bg = th.Color("--bg-hover")
	}
	draw.Fill(gtx, bg, area)
	if active {
		draw.Fill(gtx, th.Color("--accent"), image.Rect(0, 0, w, gtx.Dp(2)))
	}
	draw.Fill(gtx, th.Color("--border"), image.Rect(w-1, 0, w, height))
	content.Add(gtx.Ops)

	// Input: the tab, then the close button on top of it.
	func() {
		defer clip.Rect(area).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, ts)
	}()
	func() {
		defer clip.Rect(boxRect).Push(gtx.Ops).Pop()
		pointer.CursorPointer.Add(gtx.Ops)
		ts.close.Add(gtx.Ops)
	}()
	return layout.Dimensions{Size: area.Max}
}

// cross draws an x in r, on a rounded square background when hot.
func cross(gtx layout.Context, r image.Rectangle, c color.NRGBA, hot bool, hotBg color.NRGBA) {
	if hot {
		defer clip.UniformRRect(r, gtx.Dp(3)).Push(gtx.Ops).Pop()
		paint.ColorOp{Color: hotBg}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}
	m := r.Dx() / 4
	a, b := r.Min.Add(image.Pt(m+1, m+1)), r.Max.Sub(image.Pt(m+1, m+1))
	t := max(gtx.Dp(1), 1) // half the horizontal thickness of a stroke
	stroke := func(x0, y0, x1, y1 int) {
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(pt(x0-t, y0))
		p.LineTo(pt(x1-t, y1))
		p.LineTo(pt(x1+t, y1))
		p.LineTo(pt(x0+t, y0))
		p.Close()
		defer clip.Outline{Path: p.End()}.Op().Push(gtx.Ops).Pop()
		paint.ColorOp{Color: c}.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
	}
	stroke(a.X, a.Y, b.X, b.Y)
	stroke(a.X, b.Y, b.X, a.Y)
}

func pt(x, y int) f32.Point { return f32.Pt(float32(x), float32(y)) }

func paintDot(gtx layout.Context, r image.Rectangle, c color.NRGBA) {
	defer clip.Ellipse(r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
