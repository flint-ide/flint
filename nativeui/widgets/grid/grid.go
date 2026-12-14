package grid

import (
	"image"
	"io"
	"runtime"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"flint/nativeui/widgets/controls"
)

type (
	// C is Gio's layout context.
	C = layout.Context
	// D is Gio's layout dimensions.
	D = layout.Dimensions
)

// Sizes in dp, from style.css (.grid-row 24px, .grid-cell padding 0 8px) and
// ResultsGrid.tsx (INDEX_WIDTH 56, EDITOR_MIN_WIDTH 180).
const (
	RowHeight    = 24
	HeaderHeight = 24
	GutterWidth  = 56
	cellPad      = 8
	editorMin    = 180
	gripSlop     = 4
	barThick     = 8
	doubleClick  = 500 * time.Millisecond
	pageOverlap  = 1
)

// CellFlag marks a cell that differs from the data (staged edits).
type CellFlag uint8

// Cell flags.
const (
	// CellEdited draws the cell as changed: a tinted background and a bar at
	// its left edge (.grid-cell.edited).
	CellEdited CellFlag = 1 << iota
)

// RowFlag marks a whole row.
type RowFlag uint8

// Row flags.
const (
	// RowInserted tints the row as new and shows "+" for its number.
	RowInserted RowFlag = 1 << iota
	// RowDeleted tints the row as deleted: faint, struck through.
	RowDeleted
)

// Props are what a Grid shows. They are given every frame; Version says when
// the data or the columns changed.
type Props struct {
	Columns []Column
	Source  Source
	// Version must change whenever Source's contents (or its row count)
	// change: the grid keeps the sorted order and the estimated widths until
	// it does. Changing the columns' names resets the widths too.
	Version int
	// NoRowNumbers hides the row-number gutter.
	NoRowNumbers bool
	// ExternalSort leaves the ordering to the caller: a header click is
	// reported with Sorted and the marks are drawn, but the rows keep the
	// order the Source has (the caller re-queries and bumps Version).
	ExternalSort bool
	// Editable says whether a cell (a source row and column) can be edited;
	// without it nothing is.
	Editable func(row, col int) bool
	// CellFlags and RowFlags, if set, give the look of staged changes.
	CellFlags func(row, col int) CellFlag
	RowFlags  func(row int) RowFlag
	// ExtraMenu adds entries (after a separator) to the cell context menu;
	// row is a source row.
	ExtraMenu func(row, col int) []controls.Entry
	// HeaderMenu adds entries (after a separator) to a column header's
	// context menu.
	HeaderMenu func(col int) []controls.Entry
	// Empty is shown when there are no rows ("No rows").
	Empty string
}

// Edit is a cell edit the user committed: a source row and column and the new
// text. Null is set by the context menu's "Set NULL".
type Edit struct {
	Row, Col int
	Text     string
	Null     bool
}

// Grid is the grid's state; keep it between frames.
type Grid struct {
	// Sel is the selection (display positions). Set it with Select.
	Sel Selection

	widths  []int // dp
	sig     string
	version int
	started bool
	n       int // rows at the last layout

	keys  []SortKey
	order []int // display position -> source row; nil is the identity

	scrollX, scrollY int // px
	revealSel        bool
	revealCell       Cell

	// Geometry of the last frame, px.
	size                 image.Point
	rowH, headH, gutterW int
	offs                 []int
	pageRows             int
	pxPerDp              float32

	// Pointer state.
	hoverCol    int // header column under the pointer, -1
	hoverEdge   int // column whose grip is under the pointer, -1
	selecting   bool
	resizing    int // column being resized, -1
	resizeStart int // its width in dp when the drag began
	resizeX0    float32
	headDown    int // column pressed in the header, -1
	headMoved   bool
	headShift   bool
	rowDown     bool
	sbDrag      int // 0 none, 1 vertical, 2 horizontal
	sbGrab      int
	lastClickT  time.Duration
	lastClickAt Cell
	lastClickOK bool
	focused     bool

	menu     controls.Menu
	menuCell Cell // display position, or Row -1 for a header menu
	menuCol  int
	menuPos  image.Point
	menuSrc  int // source row of the cell menu

	ed         controls.Bare
	editing    bool
	editRow    int // source row
	editCol    int
	editPos    int // display position
	focusTries int

	// Events not yet taken.
	sortOut    []SortKey
	sortFlag   bool
	editOut    Edit
	editFlag   bool
	resizeCol  int
	resizeW    int
	resizeFlag bool
	copied     string
	copyFlag   bool
}

// Sort returns the sort keys.
func (g *Grid) Sort() []SortKey { return append([]SortKey(nil), g.keys...) }

// Widths returns the column widths in dp.
func (g *Grid) Widths() []int { return append([]int(nil), g.widths...) }

// SetWidth sets a column's width in dp (at least MinColumnWidth).
func (g *Grid) SetWidth(col, w int) {
	if col >= 0 && col < len(g.widths) {
		g.widths[col] = max(w, MinColumnWidth/2)
	}
}

// Sorted reports whether the user changed the sort since the last call, and
// the new keys. With Props.ExternalSort this is the request to re-query.
func (g *Grid) Sorted() ([]SortKey, bool) {
	k, ok := g.sortOut, g.sortFlag
	g.sortOut, g.sortFlag = nil, false
	return k, ok
}

// Edited reports a committed cell edit, once.
func (g *Grid) Edited() (Edit, bool) {
	e, ok := g.editOut, g.editFlag
	g.editOut, g.editFlag = Edit{}, false
	return e, ok
}

// Resized reports a finished column resize: the column and its width in dp.
func (g *Grid) Resized() (col, width int, ok bool) {
	col, width, ok = g.resizeCol, g.resizeW, g.resizeFlag
	g.resizeFlag = false
	return
}

// Copied reports text the grid put on the clipboard (Ctrl+C or the menu),
// once; the app can show "Copied".
func (g *Grid) Copied() (string, bool) {
	s, ok := g.copied, g.copyFlag
	g.copied, g.copyFlag = "", false
	return s, ok
}

// Focus gives the grid the keyboard focus.
func (g *Grid) Focus(gtx C) { gtx.Execute(key.FocusCmd{Tag: g}) }

// Focused reports whether the grid has the keyboard focus.
func (g *Grid) Focused() bool { return g.focused }

// Editing reports whether a cell editor is open.
func (g *Grid) Editing() bool { return g.editing }

// Select selects a cell (a display position) and scrolls it into view.
func (g *Grid) Select(c Cell, extend bool) {
	g.Sel.Set(c, extend, g.n, len(g.widths))
	g.revealSel, g.revealCell = true, g.Sel.Active
}

// SetSort sets the sort keys from code (a saved view), as if clicked; with
// ExternalSort only the marks change.
func (g *Grid) SetSort(keys []SortKey) {
	g.keys = append([]SortKey(nil), keys...)
	g.order = nil
	g.version = -1
}

// Cursor returns the active cell as a source row and column.
func (g *Grid) Cursor() (row, col int, ok bool) {
	if !g.Sel.Has || g.Sel.Active.Row >= g.n {
		return 0, 0, false
	}
	return g.srcRow(g.Sel.Active.Row), g.Sel.Active.Col, true
}

func (g *Grid) srcRow(pos int) int {
	if g.order != nil && pos < len(g.order) {
		return g.order[pos]
	}
	return pos
}

// positionOf is the display position of a source row.
func (g *Grid) positionOf(inv []int, row int) int {
	if inv != nil && row < len(inv) {
		return inv[row]
	}
	return row
}

func inverse(order []int) []int {
	if order == nil {
		return nil
	}
	inv := make([]int, len(order))
	for pos, r := range order {
		inv[r] = pos
	}
	return inv
}

// sync takes the frame's props: widths, order and selection stay valid.
func (g *Grid) sync(p Props) {
	sig := ""
	for _, c := range p.Columns {
		sig += c.Name + "\x00"
	}
	n := 0
	if p.Source != nil {
		n = p.Source.Rows()
	}
	changed := !g.started || p.Version != g.version
	if !g.started || sig != g.sig || len(g.widths) != len(p.Columns) {
		g.widths = AutoWidths(p.Columns, p.Source)
		g.sig = sig
		changed = true
		if g.started {
			g.keys = nil
			g.Sel = Selection{}
		}
	}
	if !g.started {
		g.hoverCol, g.hoverEdge, g.resizing, g.headDown = -1, -1, -1, -1
	}
	if changed && p.Source != nil {
		oldSrc, oldAnchor := g.srcOrNeg(g.Sel.Active.Row), g.srcOrNeg(g.Sel.Anchor.Row)
		if p.ExternalSort {
			g.order = nil
		} else {
			g.order = Order(p.Source, g.keys)
		}
		if g.Sel.Has && g.order != nil && oldSrc >= 0 && oldSrc < n {
			// The selected rows follow their data through a new order.
			inv := inverse(g.order)
			g.Sel.Active.Row = inv[oldSrc]
			if oldAnchor >= 0 && oldAnchor < n {
				g.Sel.Anchor.Row = inv[oldAnchor]
			}
		}
	}
	g.started, g.version, g.n = true, p.Version, n
	g.Sel.Clamp(n, len(p.Columns))
	if g.editing && (g.editPos >= n) {
		g.editing = false
	}
}

func (g *Grid) srcOrNeg(pos int) int {
	if !g.Sel.Has || pos < 0 || pos >= g.n {
		return -1
	}
	return g.srcRow(pos)
}

// setSort applies new sort keys the user asked for.
func (g *Grid) setSort(p Props, keys []SortKey) {
	g.keys = keys
	g.sortOut, g.sortFlag = append([]SortKey(nil), keys...), true
	if p.ExternalSort || p.Source == nil {
		return
	}
	oldSrc, oldAnchor := g.srcOrNeg(g.Sel.Active.Row), g.srcOrNeg(g.Sel.Anchor.Row)
	g.order = Order(p.Source, keys)
	if g.Sel.Has && oldSrc >= 0 {
		inv := inverse(g.order)
		g.Sel.Active.Row = g.positionOf(inv, oldSrc)
		g.Sel.Anchor.Row = g.positionOf(inv, max(oldAnchor, 0))
		g.revealSel, g.revealCell = true, g.Sel.Active
	}
}

// ---- the frame ----

// Layout lays the grid out filling the maximum constraints.
func (g *Grid) Layout(gtx C, k *controls.Kit, p Props) D {
	size := gtx.Constraints.Max
	if size.X >= 1<<20 {
		size.X = gtx.Constraints.Min.X
	}
	if size.Y >= 1<<20 {
		size.Y = gtx.Constraints.Min.Y
	}
	g.sync(p)
	g.size = size
	g.pxPerDp = gtx.Metric.PxPerDp
	g.rowH, g.headH = gtx.Dp(RowHeight), gtx.Dp(HeaderHeight)
	g.gutterW = 0
	if !p.NoRowNumbers {
		g.gutterW = gtx.Dp(GutterWidth)
	}
	wpx := make([]int, len(g.widths))
	for i, w := range g.widths {
		wpx[i] = gtx.Dp(unit.Dp(w))
	}
	g.offs = Offsets(wpx)
	bodyW, bodyH := size.X-g.gutterW, size.Y-g.headH
	g.pageRows = max(bodyH/g.rowH-pageOverlap, 1)

	g.update(gtx, k, p, bodyW, bodyH)

	// Scroll limits and the reveal of the selection.
	contentW, contentH := g.offs[len(g.offs)-1], g.n*g.rowH
	if g.revealSel {
		g.revealSel = false
		c := g.revealCell
		if c.Row >= 0 && c.Row < g.n && c.Col >= 0 && c.Col < len(wpx) {
			g.scrollY = Reveal(g.scrollY, c.Row*g.rowH, g.rowH, bodyH, 0)
			g.scrollX = Reveal(g.scrollX, g.offs[c.Col], wpx[c.Col], bodyW, 0)
		}
	}
	g.scrollX, g.scrollY = Clip(g.scrollX, contentW, bodyW), Clip(g.scrollY, contentH, bodyH)

	defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, k.C("--bg-editor"), clip.Rect(image.Rectangle{Max: size}).Op())
	pointer.CursorDefault.Add(gtx.Ops)
	if g.resizing >= 0 || g.hoverEdge >= 0 {
		pointer.CursorColResize.Add(gtx.Ops)
	}
	event.Op(gtx.Ops, g)

	g.draw(gtx, k, p, wpx, bodyW, bodyH, contentW, contentH)
	g.drawEditor(gtx, k, p, wpx, bodyW, bodyH)
	g.layoutMenu(gtx, k, p)
	return D{Size: size}
}

// update handles the frame's input.
func (g *Grid) update(gtx C, k *controls.Kit, p Props, bodyW, bodyH int) {
	// Editor.
	if g.editing {
		if g.focusTries > 0 && !g.ed.Focused(gtx) {
			g.ed.Focus(gtx)
			g.focusTries--
		}
		if text, ok := g.ed.Submitted(); ok {
			g.commit(gtx, text)
		} else if g.ed.Cancelled() {
			g.endEdit(gtx)
		}
	}
	vr := pointer.ScrollRange{Min: -g.scrollY, Max: max(g.n*g.rowH-bodyH, 0) - g.scrollY}
	hr := pointer.ScrollRange{Min: -g.scrollX, Max: max(g.offs[len(g.offs)-1]-bodyW, 0) - g.scrollX}
	mods := key.ModShift | key.ModShortcut
	filters := []event.Filter{
		key.FocusFilter{Target: g},
		pointer.Filter{Target: g, Kinds: pointer.Press | pointer.Release | pointer.Drag | pointer.Move | pointer.Leave | pointer.Scroll | pointer.Cancel, ScrollX: hr, ScrollY: vr},
	}
	for _, n := range []key.Name{key.NameUpArrow, key.NameDownArrow, key.NameLeftArrow, key.NameRightArrow, key.NamePageUp, key.NamePageDown, key.NameHome, key.NameEnd} {
		filters = append(filters, key.Filter{Focus: g, Name: n, Optional: mods})
	}
	filters = append(filters,
		key.Filter{Focus: g, Name: "A", Required: key.ModShortcut},
		key.Filter{Focus: g, Name: "C", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Focus: g, Name: key.NameReturn},
		key.Filter{Focus: g, Name: key.NameEnter},
		key.Filter{Focus: g, Name: key.NameF2},
	)
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		switch e := ev.(type) {
		case key.FocusEvent:
			g.focused = e.Focus
		case key.Event:
			if e.State == key.Press {
				g.onKey(gtx, p, e)
			}
		case pointer.Event:
			g.onPointer(gtx, p, e, bodyW, bodyH)
		}
	}
}

func (g *Grid) cols() int { return len(g.widths) }

func (g *Grid) onKey(gtx C, p Props, e key.Event) {
	shift := e.Modifiers.Contain(key.ModShift)
	ctrl := e.Modifiers.Contain(key.ModShortcut)
	rows, cols := g.n, g.cols()
	move := func(dr, dc int) {
		g.Sel.Move(dr, dc, shift, rows, cols)
		g.revealSel, g.revealCell = true, g.Sel.Active
	}
	edge := func(dr, dc int) {
		g.Sel.Edge(dr, dc, shift, rows, cols)
		g.revealSel, g.revealCell = true, g.Sel.Active
	}
	switch e.Name {
	case key.NameUpArrow:
		if ctrl {
			edge(-1, 0)
		} else {
			move(-1, 0)
		}
	case key.NameDownArrow:
		if ctrl {
			edge(1, 0)
		} else {
			move(1, 0)
		}
	case key.NameLeftArrow:
		if ctrl {
			edge(0, -1)
		} else {
			move(0, -1)
		}
	case key.NameRightArrow:
		if ctrl {
			edge(0, 1)
		} else {
			move(0, 1)
		}
	case key.NamePageUp:
		move(-g.pageRows, 0)
	case key.NamePageDown:
		move(g.pageRows, 0)
	case key.NameHome:
		if ctrl {
			edge(-1, -1)
		} else {
			edge(0, -1)
		}
	case key.NameEnd:
		if ctrl {
			edge(1, 1)
		} else {
			edge(0, 1)
		}
	case "A":
		g.Sel.SelectAll(rows, cols)
	case "C":
		if g.Sel.Has {
			g.copy(gtx, p, g.Sel.Rect(), shift)
		}
	case key.NameReturn, key.NameEnter, key.NameF2:
		g.startEdit(gtx, p, g.Sel.Active)
	}
}

// copy writes the cells of r (with the column names when header) to the
// clipboard as TSV.
func (g *Grid) copy(gtx C, p Props, r Rect, header bool) {
	if p.Source == nil {
		return
	}
	s := TSV(p.Source, p.Columns, g.srcRow, r, header)
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
	g.copied, g.copyFlag = s, true
}

// cellAt returns the cell at a point in the body; ok is false off the data.
func (g *Grid) cellAt(pt f32.Point) (Cell, bool) {
	x, y := int(pt.X)-g.gutterW+g.scrollX, int(pt.Y)-g.headH+g.scrollY
	col := ColAt(g.offs, x)
	if y < 0 || col < 0 {
		return Cell{}, false
	}
	row := y / g.rowH
	if row >= g.n {
		return Cell{}, false
	}
	return Cell{row, col}, true
}

// clampedCell is cellAt that clamps to the data (for drags outside it).
func (g *Grid) clampedCell(pt f32.Point) Cell {
	x, y := int(pt.X)-g.gutterW+g.scrollX, int(pt.Y)-g.headH+g.scrollY
	col := ColAt(g.offs, max(x, 0))
	if col < 0 {
		col = g.cols() - 1
		if x < 0 {
			col = 0
		}
	}
	return Cell{clamp(y/g.rowH, 0, max(g.n-1, 0)), col}
}

func (g *Grid) dp(px float32) int {
	if g.pxPerDp <= 0 {
		return int(px)
	}
	return int(px/g.pxPerDp + 0.5)
}

// thumb returns the scrollbar thumb of an axis: start and length along the
// track, in px; ok is false when there is nothing to scroll.
func thumb(off, content, view, track, minLen int) (start, length int, ok bool) {
	if content <= view || track <= 0 {
		return 0, 0, false
	}
	length = max(track*view/content, minLen)
	length = min(length, track)
	rng := content - view
	start = (track - length) * off / rng
	return start, length, true
}

func (g *Grid) onPointer(gtx C, p Props, e pointer.Event, bodyW, bodyH int) {
	pos := e.Position
	switch e.Kind {
	case pointer.Scroll:
		g.scrollX = Clip(g.scrollX+int(e.Scroll.X), g.offs[len(g.offs)-1], bodyW)
		g.scrollY = Clip(g.scrollY+int(e.Scroll.Y), g.n*g.rowH, bodyH)
	case pointer.Leave, pointer.Cancel:
		g.hoverCol, g.hoverEdge = -1, -1
		g.selecting, g.rowDown, g.sbDrag = false, false, 0
		if g.resizing >= 0 {
			g.finishResize()
		}
		g.headDown = -1
	case pointer.Move:
		g.hoverCol, g.hoverEdge = -1, -1
		if int(pos.Y) < g.headH && int(pos.X) >= g.gutterW {
			x := int(pos.X) - g.gutterW + g.scrollX
			g.hoverCol = ColAt(g.offs, x)
			g.hoverEdge = EdgeAt(g.offs, x, gtx.Dp(gripSlop))
		}
	case pointer.Press:
		g.onPress(gtx, p, e, bodyW, bodyH)
	case pointer.Drag:
		g.onDrag(gtx, e, bodyW, bodyH)
	case pointer.Release:
		g.onRelease(gtx, p, e)
	}
}

func (g *Grid) onPress(gtx C, p Props, e pointer.Event, bodyW, bodyH int) {
	pos := e.Position
	gtx.Execute(key.FocusCmd{Tag: g})
	shift := e.Modifiers.Contain(key.ModShift)
	secondary := e.Buttons.Contain(pointer.ButtonSecondary)
	if !secondary && !e.Buttons.Contain(pointer.ButtonPrimary) {
		return
	}
	if g.editing {
		// A press elsewhere applies the edit, as leaving the editor does.
		g.commit(gtx, g.ed.Text())
	}
	// Scrollbars first.
	if !secondary && g.pressBar(gtx, pos, bodyW, bodyH) {
		return
	}
	double := g.lastClickOK && e.Time >= g.lastClickT && e.Time-g.lastClickT < doubleClick
	switch {
	case int(pos.Y) < g.headH:
		g.pressHeader(gtx, p, e, secondary, shift)
		return
	case int(pos.X) < g.gutterW:
		g.lastClickOK = false
		row := clamp((int(pos.Y)-g.headH+g.scrollY)/g.rowH, 0, max(g.n-1, 0))
		if g.n == 0 {
			return
		}
		if shift && g.Sel.Has {
			g.Sel.Set(Cell{row, g.cols() - 1}, true, g.n, g.cols())
		} else {
			g.Sel.SelectRow(row, g.cols())
		}
		g.rowDown = true
		return
	}
	lastAt := g.lastClickAt
	g.lastClickOK = false
	cell, ok := g.cellAt(pos)
	if !ok {
		return
	}
	if secondary {
		if !g.Sel.Contains(cell.Row, cell.Col) {
			g.Sel.Set(cell, false, g.n, g.cols())
		}
		g.menuCell, g.menuSrc = cell, g.srcRow(cell.Row)
		g.menuPos = image.Pt(int(pos.X), int(pos.Y))
		g.menu.OpenAt(g.menuPos)
		return
	}
	g.Sel.Set(cell, shift, g.n, g.cols())
	g.selecting = true
	if double && cell == lastAt {
		g.selecting = false
		if !g.startEdit(gtx, p, cell) {
			g.copy(gtx, p, Rect{cell.Row, cell.Col, cell.Row, cell.Col}, false)
		}
		return
	}
	g.lastClickT, g.lastClickAt, g.lastClickOK = e.Time, cell, true
}

// pressBar handles a press on a scrollbar; true when it was one.
func (g *Grid) pressBar(gtx C, pos f32.Point, bodyW, bodyH int) bool {
	bt := gtx.Dp(barThick)
	x, y := int(pos.X), int(pos.Y)
	if s, l, ok := thumb(g.scrollY, g.n*g.rowH, bodyH, bodyH, gtx.Dp(24)); ok && x >= g.size.X-bt && y >= g.headH {
		ty := y - g.headH
		if ty < s || ty >= s+l {
			// A click on the track centres the thumb there.
			g.scrollY = Clip((ty-l/2)*(g.n*g.rowH-bodyH)/max(bodyH-l, 1), g.n*g.rowH, bodyH)
			s, _, _ = thumb(g.scrollY, g.n*g.rowH, bodyH, bodyH, gtx.Dp(24))
		}
		g.sbDrag, g.sbGrab = 1, ty-s
		return true
	}
	cw := g.offs[len(g.offs)-1]
	if s, l, ok := thumb(g.scrollX, cw, bodyW, bodyW, gtx.Dp(24)); ok && y >= g.size.Y-bt && x >= g.gutterW {
		tx := x - g.gutterW
		if tx < s || tx >= s+l {
			g.scrollX = Clip((tx-l/2)*(cw-bodyW)/max(bodyW-l, 1), cw, bodyW)
			s, _, _ = thumb(g.scrollX, cw, bodyW, bodyW, gtx.Dp(24))
		}
		g.sbDrag, g.sbGrab = 2, tx-s
		return true
	}
	return false
}

func (g *Grid) pressHeader(gtx C, p Props, e pointer.Event, secondary, shift bool) {
	pos := e.Position
	if int(pos.X) < g.gutterW {
		if !secondary {
			g.Sel.SelectAll(g.n, g.cols())
		}
		return
	}
	x := int(pos.X) - g.gutterW + g.scrollX
	col := ColAt(g.offs, x)
	if secondary {
		if col >= 0 {
			g.menuCell, g.menuCol = Cell{Row: -1, Col: col}, col
			g.menuPos = image.Pt(int(pos.X), int(pos.Y))
			g.menu.OpenAt(g.menuPos)
		}
		return
	}
	if edge := EdgeAt(g.offs, x, gtx.Dp(gripSlop)); edge >= 0 {
		// A second press on the same grip applies the auto-fit width.
		if g.lastClickOK && g.lastClickAt == (Cell{Row: -2, Col: edge}) && e.Time >= g.lastClickT && e.Time-g.lastClickT < doubleClick {
			g.lastClickOK = false
			g.autoFit(edge, p)
			return
		}
		g.resizing, g.resizeStart, g.resizeX0 = edge, g.widths[edge], pos.X
		g.lastClickT, g.lastClickAt, g.lastClickOK = e.Time, Cell{Row: -2, Col: edge}, true
		return
	}
	if col >= 0 {
		g.headDown, g.headMoved, g.headShift = col, false, shift
	}
}

func (g *Grid) autoFit(col int, p Props) {
	c := p.Columns[col]
	c.Width = 0
	w := AutoWidths([]Column{c}, colSource{p.Source, col})[0]
	g.widths[col] = w
	g.resizeCol, g.resizeW, g.resizeFlag = col, w, true
}

// colSource shows one column of a source as column 0.
type colSource struct {
	Source
	col int
}

func (c colSource) Cell(row, _ int) Value { return c.Source.Cell(row, c.col) }

func (g *Grid) onDrag(gtx C, e pointer.Event, bodyW, bodyH int) {
	pos := e.Position
	switch {
	case g.sbDrag == 1:
		l := max(bodyH*bodyH/max(g.n*g.rowH, 1), gtx.Dp(24))
		l = min(l, bodyH)
		g.scrollY = Clip((int(pos.Y)-g.headH-g.sbGrab)*(g.n*g.rowH-bodyH)/max(bodyH-l, 1), g.n*g.rowH, bodyH)
	case g.sbDrag == 2:
		cw := g.offs[len(g.offs)-1]
		l := min(max(bodyW*bodyW/max(cw, 1), gtx.Dp(24)), bodyW)
		g.scrollX = Clip((int(pos.X)-g.gutterW-g.sbGrab)*(cw-bodyW)/max(bodyW-l, 1), cw, bodyW)
	case g.resizing >= 0:
		g.widths[g.resizing] = ResizeWidth(g.resizeStart, g.dp(pos.X-g.resizeX0), MinColumnWidth/2)
	case g.headDown >= 0:
		// Leaving the header cancels the sort click.
		if int(pos.Y) >= g.headH || int(pos.Y) < 0 {
			g.headMoved = true
		}
	case g.selecting || g.rowDown:
		c := g.clampedCell(pos)
		if g.rowDown {
			c.Col = g.cols() - 1
		}
		// Dragging past the body scrolls it.
		if int(pos.Y) > g.size.Y {
			g.scrollY = Clip(g.scrollY+g.rowH/2, g.n*g.rowH, bodyH)
		} else if int(pos.Y) < g.headH {
			g.scrollY = Clip(g.scrollY-g.rowH/2, g.n*g.rowH, bodyH)
		}
		if int(pos.X) > g.size.X {
			g.scrollX = Clip(g.scrollX+gtx.Dp(16), g.offs[len(g.offs)-1], bodyW)
		} else if int(pos.X) < g.gutterW && !g.rowDown {
			g.scrollX = Clip(g.scrollX-gtx.Dp(16), g.offs[len(g.offs)-1], bodyW)
		}
		g.Sel.Set(c, true, g.n, g.cols())
	}
}

func (g *Grid) onRelease(gtx C, p Props, e pointer.Event) {
	if g.headDown >= 0 && !g.headMoved && int(e.Position.Y) < g.headH {
		x := int(e.Position.X) - g.gutterW + g.scrollX
		if ColAt(g.offs, x) == g.headDown {
			g.setSort(p, ToggleSort(g.keys, g.headDown, g.headShift))
		}
	}
	if g.resizing >= 0 {
		g.finishResize()
	}
	g.headDown, g.selecting, g.rowDown, g.sbDrag = -1, false, false, 0
}

func (g *Grid) finishResize() {
	g.resizeCol, g.resizeW, g.resizeFlag = g.resizing, g.widths[g.resizing], true
	g.resizing = -1
}

// ---- editing ----

// startEdit opens the editor on a cell if it can be edited.
func (g *Grid) startEdit(gtx C, p Props, c Cell) bool {
	if !g.Sel.Has || p.Editable == nil || p.Source == nil || c.Row >= g.n {
		return false
	}
	row := g.srcRow(c.Row)
	if !p.Editable(row, c.Col) {
		return false
	}
	if p.RowFlags != nil && p.RowFlags(row)&RowDeleted != 0 {
		return false
	}
	v := p.Source.Cell(row, c.Col)
	g.ed.SetText(v.Text)
	g.editing, g.editRow, g.editCol, g.editPos = true, row, c.Col, c.Row
	g.focusTries = 3
	g.ed.Focus(gtx)
	g.revealSel, g.revealCell = true, c
	return true
}

func (g *Grid) commit(gtx C, text string) {
	if !g.editing {
		return
	}
	g.editOut, g.editFlag = Edit{Row: g.editRow, Col: g.editCol, Text: text}, true
	g.endEdit(gtx)
}

func (g *Grid) endEdit(gtx C) {
	g.editing = false
	gtx.Execute(key.FocusCmd{Tag: g})
}

// drawEditor draws the open editor over its cell: at least as wide as the
// column and 180 dp (EDITOR_MIN_WIDTH), a 1 px accent border.
func (g *Grid) drawEditor(gtx C, k *controls.Kit, p Props, wpx []int, bodyW, bodyH int) {
	if !g.editing {
		return
	}
	c := g.editCol
	if c >= len(wpx) {
		return
	}
	x := g.gutterW + g.offs[c] - g.scrollX
	y := g.headH + g.editPos*g.rowH - g.scrollY
	w := max(wpx[c], gtx.Dp(editorMin))
	r := image.Rect(x, y, x+w, y+g.rowH)
	paint.FillShape(gtx.Ops, k.C("--accent"), clip.Rect(r).Op())
	inner := r.Inset(1)
	paint.FillShape(gtx.Ops, k.C("--bg-raised"), clip.Rect(inner).Op())
	defer op.Offset(image.Pt(inner.Min.X+gtx.Dp(cellPad-1), inner.Min.Y)).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: image.Pt(inner.Dx()-gtx.Dp(cellPad-1), inner.Dy())}).Push(gtx.Ops).Pop()
	g2 := gtx
	g2.Constraints = layout.Exact(image.Pt(inner.Dx()-gtx.Dp(cellPad-1)*2, inner.Dy()))
	centerY(g2, inner.Dy(), func(gtx C) D {
		return g.ed.Layout(gtx, k, controls.BareProps{Mono: true, Size: 12})
	})
}

func centerY(gtx C, h int, w func(gtx C) D) {
	gtx.Constraints.Min.Y = 0
	rec := op.Record(gtx.Ops)
	d := w(gtx)
	call := rec.Stop()
	defer op.Offset(image.Pt(0, (h-d.Size.Y)/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// ---- menu ----

func (g *Grid) layoutMenu(gtx C, k *controls.Kit, p Props) {
	g.menu.ReturnTo(g)
	if !g.menu.IsOpen() {
		return
	}
	mac := runtime.GOOS == "darwin"
	kbd := func(spec string) string { s, _ := controls.FormatKeys(spec, mac); return s }
	var entries []controls.Entry
	if g.menuCell.Row < 0 {
		entries = g.headerEntries(gtx, p, g.menuCol)
	} else {
		entries = g.cellEntries(gtx, p, g.menuCell, kbd)
	}
	g.menu.Layout(gtx, k, image.Point{}, controls.MenuProps{Entries: entries, MinWidth: 200, Search: controls.SearchOff})
}

func (g *Grid) cellEntries(gtx C, p Props, c Cell, kbd func(string) string) []controls.Entry {
	rect := Rect{c.Row, c.Col, c.Row, c.Col}
	if g.Sel.Contains(c.Row, c.Col) {
		rect = g.Sel.Rect()
	}
	last := g.n - 1
	e := []controls.Entry{
		{Label: "Copy", Kbd: kbd("Mod+C"), OnSelect: func() { g.copy(gtx, p, rect, false) }},
		{Label: "Copy with column names", Kbd: kbd("Mod+Shift+C"), OnSelect: func() { g.copy(gtx, p, rect, true) }},
		{Label: "Copy row", OnSelect: func() { g.copy(gtx, p, Rect{c.Row, 0, c.Row, g.cols() - 1}, false) }},
		{Label: "Copy column", OnSelect: func() { g.copy(gtx, p, Rect{0, c.Col, last, c.Col}, false) }},
	}
	if p.Editable != nil && p.Editable(g.menuSrc, c.Col) {
		e = append(e, controls.Separator(),
			controls.Entry{Label: "Edit cell", Kbd: kbd("Enter"), OnSelect: func() { g.startEdit(gtx, p, c) }},
			controls.Entry{Label: "Set NULL", OnSelect: func() {
				g.editOut, g.editFlag = Edit{Row: g.menuSrc, Col: c.Col, Null: true}, true
			}},
		)
	}
	if p.ExtraMenu != nil {
		if extra := p.ExtraMenu(g.menuSrc, c.Col); len(extra) > 0 {
			e = append(e, controls.Separator())
			e = append(e, extra...)
		}
	}
	return e
}

func (g *Grid) headerEntries(gtx C, p Props, col int) []controls.Entry {
	desc := func(d bool) func() {
		return func() { g.setSort(p, SetSort(col, &d)) }
	}
	sorted := false
	for _, k := range g.keys {
		if k.Col == col {
			sorted = true
		}
	}
	last := g.n - 1
	e := []controls.Entry{
		{Label: "Sort ascending", OnSelect: desc(false)},
		{Label: "Sort descending", OnSelect: desc(true)},
		{Label: "Clear sort", Disabled: !sorted, OnSelect: func() { g.setSort(p, nil) }},
		controls.Separator(),
		{Label: "Copy column", OnSelect: func() { g.copy(gtx, p, Rect{0, col, last, col}, true) }},
		{Label: "Copy column name", OnSelect: func() {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(p.Columns[col].Name))})
			g.copied, g.copyFlag = p.Columns[col].Name, true
		}},
		{Label: "Auto-fit width", OnSelect: func() { g.autoFit(col, p) }},
	}
	if p.HeaderMenu != nil {
		if extra := p.HeaderMenu(col); len(extra) > 0 {
			e = append(e, controls.Separator())
			e = append(e, extra...)
		}
	}
	return e
}

func f32pt(x, y float32) f32.Point { return f32.Pt(x, y) }
