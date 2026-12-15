package tree

import (
	"image"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/internal/draw"
)

// Tree draws a Model and turns pointer and keyboard input into Model calls.
// Set Model, and keep the Tree between frames (it holds the scroll position,
// the hover state and the keyboard focus tag).
type Tree struct {
	// Model is the data and selection.
	Model *Model
	// RowHeight and Indent default to 22 and 14 dp.
	RowHeight, Indent unit.Dp
	// OnActivate, if set, is called from Layout when a file is activated
	// (Enter, or a click on it).
	OnActivate func(Node)
	// OnMenu, if set, is called from Layout when the tree is pressed with
	// the secondary button: row is the row under the pointer (selected
	// first), -1 for the empty space below the rows.
	OnMenu func(row int)
	// OnKey, if set, gets F2, Delete, Escape and Backspace (with any
	// modifiers) pressed while the tree has the focus: a file tree's
	// rename and trash keys.
	OnKey func(e key.Event)
	// Icon, if set, draws a row's 16 dp icon between the twisty and the
	// name (a file tree's file and folder icons; open says a folder is
	// expanded).
	Icon func(gtx layout.Context, n Node, open bool) layout.Dimensions

	menuTag  byte
	focusReq bool
	focused  bool

	list     layout.List
	click    gesture.Click
	hoverTag byte // event tag for hover tracking
	hover    int  // row under the pointer, -1 for none
	started  bool
	viewH    int // viewport height at the last layout, pixels
	rowPx    int // row height at the last layout, pixels
	scrollY  int // scroll offset at the last layout, pixels
}

// navKeys maps Gio key names to Model keys.
var navKeys = map[key.Name]Key{
	key.NameUpArrow: Up, key.NameDownArrow: Down, key.NameLeftArrow: Left,
	key.NameRightArrow: Right, key.NameHome: Home, key.NameEnd: End,
	key.NameReturn: Enter, key.NameEnter: Enter,
	key.NamePageUp: PageUp, key.NamePageDown: PageDown,
}

// Focus asks for the keyboard focus, so the arrow keys drive the tree. A click
// on the tree does this too.
func (t *Tree) Focus(gtx layout.Context) { gtx.Execute(key.FocusCmd{Tag: t}) }

// RequestFocus asks for the keyboard focus at the next Layout (for callers
// without a gtx).
func (t *Tree) RequestFocus() { t.focusReq = true }

// Focused reports whether the tree had the keyboard focus at its last
// Layout.
func (t *Tree) Focused() bool { return t.focused }

// Layout lays the tree out filling the incoming maximum constraints, with the
// theme's colours and UI font. The shaper must have the fonts loaded.
func (t *Tree) Layout(gtx layout.Context, th *theme.Theme, shaper *text.Shaper) layout.Dimensions {
	if !t.started {
		t.started = true
		t.list.Axis = layout.Vertical
		t.hover = -1
	}
	rowH, indent := t.RowHeight, t.Indent
	if rowH == 0 {
		rowH = 22
	}
	if indent == 0 {
		indent = 14
	}
	rowPx := gtx.Dp(rowH)
	size := gtx.Constraints.Max
	t.rowPx, t.viewH = rowPx, size.Y

	if t.focusReq {
		t.focusReq = false
		t.Focus(gtx)
	}
	t.handleKeys(gtx)
	t.handlePointer(gtx)

	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	draw.Fill(gtx, th.Color("--bg-sidebar"), image.Rectangle{Max: size})
	pointer.CursorPointer.Add(gtx.Ops) // the kit's .fui-tree-row: cursor: pointer
	t.click.Add(gtx.Ops)
	event.Op(gtx.Ops, &t.hoverTag)
	event.Op(gtx.Ops, &t.menuTag)
	event.Op(gtx.Ops, t)

	focused := gtx.Source.Focused(t)
	t.focused = focused
	tf := draw.Typeface(th.UIFont)
	// The kit's TreeRow (ui/css/components.css): a file's name in
	// --fg-name, a folder's in --fg, the twisty in --fg-faint.
	fileFg, dirFg, marker, hoverBg := th.Color("--fg-name"), th.Color("--fg"), th.Color("--fg-faint"), th.Color("--bg-hover")
	selBg := th.Color("--bg-active")
	if focused {
		selBg = th.Color("--selection") // style.css .tree:focus .tree-row.selected
	}
	sel := t.Model.Selected()
	// The row: 8 dp, the depth's indent, a 12 dp twisty, then the icon
	// (16 dp and 2 dp after it) and the name, 4 dp apart.
	twisty, gap, iconW, start := gtx.Dp(12), gtx.Dp(4), 0, gtx.Dp(8)
	if t.Icon != nil {
		iconW = gtx.Dp(16) + gtx.Dp(2) + gap
	}
	dims := t.list.Layout(gtx, t.Model.Len(), func(gtx layout.Context, i int) layout.Dimensions {
		row := t.Model.Row(i)
		rowSize := image.Pt(size.X, rowPx)
		switch i {
		case sel:
			draw.Fill(gtx, selBg, image.Rectangle{Max: rowSize})
		case t.hover:
			draw.Fill(gtx, hoverBg, image.Rectangle{Max: rowSize})
		}
		left := start + row.Depth*gtx.Dp(indent)
		if row.Dir {
			st := op.Offset(image.Pt(left, (rowPx-twisty)/2)).Push(gtx.Ops)
			draw.Triangle(gtx, marker, twisty, row.Open)
			st.Pop()
		}
		tx := left + twisty + gap
		if t.Icon != nil {
			st := op.Offset(image.Pt(tx, (rowPx-gtx.Dp(16))/2)).Push(gtx.Ops)
			ig := gtx
			ig.Constraints = layout.Exact(image.Pt(gtx.Dp(16), gtx.Dp(16)))
			t.Icon(ig, row.Node, row.Open)
			st.Pop()
			tx += iconW
		}
		fg := fileFg
		if row.Dir {
			fg = dirFg
		}
		st := op.Offset(image.Pt(tx, 0)).Push(gtx.Ops)
		gtx.Constraints = layout.Constraints{Max: image.Pt(max(size.X-tx-gtx.Dp(8), 0), rowPx)}
		draw.Text(gtx, shaper, tf, unit.Sp(th.UISize), fg, row.Node.Name(), rowPx)
		st.Pop()
		return layout.Dimensions{Size: rowSize}
	})
	t.scrollY = t.list.Position.First*rowPx + t.list.Position.Offset
	return layout.Dimensions{Size: dims.Size}
}

func (t *Tree) handleKeys(gtx layout.Context) {
	// The FocusFilter makes the tree focusable (a handler without one loses
	// the focus at the next frame).
	filters := make([]event.Filter, 1, len(navKeys)+1)
	filters[0] = key.FocusFilter{Target: t}
	for name := range navKeys {
		filters = append(filters, key.Filter{Focus: t, Name: name, Optional: key.ModShift})
	}
	if t.OnKey != nil {
		for _, name := range []key.Name{key.NameF2, key.NameDeleteForward, key.NameDeleteBackward, key.NameEscape} {
			filters = append(filters, key.Filter{Focus: t, Name: name, Optional: key.ModShortcut | key.ModShift | key.ModAlt | key.ModCtrl})
		}
	}
	for {
		ev, ok := gtx.Source.Event(filters...)
		if !ok {
			return
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		k, ok := navKeys[ke.Name]
		if !ok {
			if t.OnKey != nil {
				t.OnKey(ke)
			}
			continue
		}
		page := 1
		if t.rowPx > 0 {
			page = t.viewH / t.rowPx
		}
		t.apply(t.Model.Press(k, page))
	}
}

func (t *Tree) handlePointer(gtx layout.Context) {
	for {
		ce, ok := t.click.Update(gtx.Source)
		if !ok {
			break
		}
		if ce.Kind == gesture.KindClick {
			t.Focus(gtx)
			t.apply(t.Model.Click(t.rowAt(ce.Position.Y)))
		}
	}
	for {
		ev, ok := gtx.Source.Event(pointer.Filter{Target: &t.menuTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok && pe.Buttons == pointer.ButtonSecondary && t.OnMenu != nil {
			t.Focus(gtx)
			i := t.rowAt(int(pe.Position.Y))
			if i >= 0 {
				t.Model.Select(i)
			}
			t.OnMenu(i)
		}
	}
	for {
		ev, ok := gtx.Source.Event(pointer.Filter{
			Target: &t.hoverTag,
			Kinds:  pointer.Enter | pointer.Move | pointer.Leave | pointer.Cancel,
		})
		if !ok {
			return
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch pe.Kind {
		case pointer.Leave, pointer.Cancel:
			t.hover = -1
		default:
			t.hover = t.rowAt(int(pe.Position.Y))
		}
	}
}

// rowAt returns the visible row at y pixels from the top of the viewport, or
// -1. Rows have a fixed height, so no hit testing against laid out children
// is needed.
func (t *Tree) rowAt(y int) int {
	if t.rowPx <= 0 || y < 0 {
		return -1
	}
	i := (y + t.scrollY) / t.rowPx
	if i >= t.Model.Len() {
		return -1
	}
	return i
}

// apply reports an action and scrolls the selection into view.
func (t *Tree) apply(a Action) {
	if a.Kind == Activate && t.OnActivate != nil {
		t.OnActivate(a.Node)
	}
	if y := ScrollTarget(t.scrollY, t.Model.Selected(), t.rowPx, t.viewH); y != t.scrollY {
		t.list.Position.First = y / t.rowPx
		t.list.Position.Offset = y % t.rowPx
		t.list.Position.BeforeEnd = true
		t.scrollY = y
	}
}
