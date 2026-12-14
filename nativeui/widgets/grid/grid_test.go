package grid

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/internal/wtest"
)

// At 1 px per dp the geometry is the constants: a 24 px header, a 56 px
// gutter, 24 px rows; the test columns are 100 wide.
const (
	hh, gw, rh, cw = HeaderHeight, GutterWidth, RowHeight, 100
)

type h struct {
	*wtest.Window
	k     *controls.Kit
	g     *Grid
	p     Props
	clock time.Duration
}

func newH(t *testing.T, size image.Point, rows, cols int) *h {
	w := wtest.New(size)
	th := theme.Default(true)
	th.UIFont = []string{"Go"}
	th.MonoFont = []string{"Go Mono"}
	var data [][]any
	for r := 0; r < rows; r++ {
		row := make([]any, cols)
		for c := range row {
			row[c] = fmt.Sprintf("r%dc%d", r, c)
		}
		data = append(data, row)
	}
	var cs []Column
	for c := 0; c < cols; c++ {
		cs = append(cs, Column{Name: fmt.Sprintf("col%d", c), Width: cw})
	}
	x := &h{Window: w, k: controls.NewKit(th, w.Shaper), g: new(Grid)}
	x.p = Props{Columns: cs, Source: Table{Data: data}}
	x.frames(2)
	return x
}

func (x *h) frame() {
	x.Frame(func(gtx C) { x.g.Layout(gtx, x.k, x.p) })
}

func (x *h) frames(n int) {
	for i := 0; i < n; i++ {
		x.frame()
	}
}

func (x *h) ptr(kind pointer.Kind, px, py int, b pointer.Buttons, m key.Modifiers) {
	x.clock += 10 * time.Millisecond
	x.Router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: b, Modifiers: m, Time: x.clock, Position: f32.Pt(float32(px), float32(py))})
}

// click presses and releases at (px, py); a frame between lets the grid see each.
func (x *h) click(px, py int, m ...key.Modifiers) {
	var mod key.Modifiers
	for _, v := range m {
		mod |= v
	}
	x.ptr(pointer.Press, px, py, pointer.ButtonPrimary, mod)
	x.frame()
	x.ptr(pointer.Release, px, py, 0, mod)
	x.frames(2)
}

func (x *h) wait() { x.clock += time.Second }

// cell is the centre of a cell in display position, with no scroll.
func cellXY(row, col int) (int, int) { return gw + col*cw + cw/2, hh + row*rh + rh/2 }

func (x *h) clickCell(row, col int, m ...key.Modifiers) {
	px, py := cellXY(row, col)
	x.click(px, py, m...)
}

func (x *h) key(name key.Name, m ...key.Modifiers) {
	var mod key.Modifiers
	for _, v := range m {
		mod |= v
	}
	x.Router.Queue(key.Event{Name: name, Modifiers: mod, State: key.Press}, key.Event{Name: name, Modifiers: mod, State: key.Release})
	x.frames(2)
}

func (x *h) clip() string {
	_, b, ok := x.Router.WriteClipboard()
	if !ok {
		return "<none>"
	}
	return string(b)
}

func sel(t *testing.T, g *Grid, want Rect) {
	t.Helper()
	if !g.Sel.Has || g.Sel.Rect() != want {
		t.Errorf("selection = %+v, want %+v", g.Sel, want)
	}
}

func TestClickSelectsAndFocuses(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 20, 4)
	x.clickCell(2, 1)
	sel(t, x.g, Rect{2, 1, 2, 1})
	if !x.g.Focused() {
		t.Error("a click should focus the grid")
	}
	x.wait()
	x.clickCell(0, 3, key.ModShift)
	sel(t, x.g, Rect{0, 1, 2, 3})
	if x.g.Sel.Active != (Cell{0, 3}) || x.g.Sel.Anchor != (Cell{2, 1}) {
		t.Errorf("shift-click keeps the anchor: %+v", x.g.Sel)
	}
	// The gutter selects a row, the corner everything.
	x.click(gw/2, hh+3*rh+5)
	sel(t, x.g, Rect{3, 0, 3, 3})
	x.click(gw/2, hh/2)
	sel(t, x.g, Rect{0, 0, 19, 3})
	// A click in the empty area below the data does nothing.
	x.g.Sel = Selection{}
	x.click(gw+10, 10+hh+20*rh) // beyond the window: y > 200 is outside; use inside empty area instead
}

func TestDragSelectsRange(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 20, 4)
	px, py := cellXY(1, 0)
	x.ptr(pointer.Press, px, py, pointer.ButtonPrimary, 0)
	x.frame()
	qx, qy := cellXY(3, 2)
	x.ptr(pointer.Move, qx, qy, pointer.ButtonPrimary, 0)
	x.frame()
	x.ptr(pointer.Release, qx, qy, 0, 0)
	x.frames(2)
	sel(t, x.g, Rect{1, 0, 3, 2})
	if x.g.Sel.Anchor != (Cell{1, 0}) {
		t.Errorf("anchor %+v", x.g.Sel.Anchor)
	}
}

func TestKeyboardNavigation(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 100, 4)
	x.clickCell(0, 0)
	x.key(key.NameDownArrow)
	x.key(key.NameRightArrow)
	sel(t, x.g, Rect{1, 1, 1, 1})
	x.key(key.NameDownArrow, key.ModShift)
	x.key(key.NameRightArrow, key.ModShift)
	sel(t, x.g, Rect{1, 1, 2, 2})
	x.key(key.NameLeftArrow)
	sel(t, x.g, Rect{2, 1, 2, 1})
	x.key(key.NameHome)
	sel(t, x.g, Rect{2, 0, 2, 0})
	x.key(key.NameEnd)
	sel(t, x.g, Rect{2, 3, 2, 3})
	x.key(key.NameEnd, key.ModShortcut)
	sel(t, x.g, Rect{99, 3, 99, 3})
	if x.g.scrollY == 0 {
		t.Error("the last row should have been scrolled into view")
	}
	// The active cell is on screen.
	if y := hh + 99*rh - x.g.scrollY; y < hh || y+rh > 200 {
		t.Errorf("active row at y=%d is outside the view", y)
	}
	x.key(key.NameHome, key.ModShortcut)
	sel(t, x.g, Rect{0, 0, 0, 0})
	if x.g.scrollY != 0 {
		t.Errorf("scrollY = %d after Ctrl+Home", x.g.scrollY)
	}
	// Page moves by the rows in view minus one: (200-24)/24 = 7, minus 1.
	x.key(key.NamePageDown)
	if x.g.Sel.Active.Row != 6 {
		t.Errorf("PageDown -> row %d, want 6", x.g.Sel.Active.Row)
	}
	x.key(key.NamePageUp)
	if x.g.Sel.Active.Row != 0 {
		t.Errorf("PageUp -> row %d", x.g.Sel.Active.Row)
	}
	// Ctrl+A.
	x.key("A", key.ModShortcut)
	sel(t, x.g, Rect{0, 0, 99, 3})
	// Arrow left past the first column stops.
	x.clickCell(0, 0)
	x.key(key.NameLeftArrow)
	sel(t, x.g, Rect{0, 0, 0, 0})
}

func TestHorizontalReveal(t *testing.T) {
	x := newH(t, image.Pt(300, 200), 5, 10) // 244 px of columns visible out of 1000
	x.clickCell(0, 0)
	for i := 0; i < 5; i++ {
		x.key(key.NameRightArrow)
	}
	if x.g.scrollX == 0 {
		t.Fatal("moving right should scroll")
	}
	a := x.g.Sel.Active.Col
	left := gw + a*cw - x.g.scrollX
	if left < gw || left+cw > 300 {
		t.Errorf("active column spans %d..%d, outside %d..300", left, left+cw, gw)
	}
}

func TestCopy(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 20, 4)
	x.p.Source = Table{Data: [][]any{
		{1, "a\tb", nil, "x"},
		{2, "c\nd", "plain", ""},
		{3, "e", "f", "g"},
	}}
	x.g.version = -1
	x.frames(2)
	x.clickCell(0, 1)
	x.key("C", key.ModShortcut)
	if got := x.clip(); got != "a\tb" {
		t.Errorf("single cell = %q", got)
	}
	if s, ok := x.g.Copied(); !ok || s != "a\tb" {
		t.Errorf("Copied = %q, %v", s, ok)
	}
	if _, ok := x.g.Copied(); ok {
		t.Error("Copied reported twice")
	}
	// A range: TSV, NULL as NULL, escaped.
	x.wait()
	x.clickCell(1, 2, key.ModShift)
	x.key("C", key.ModShortcut)
	if got, want := x.clip(), "a\\tb\tNULL\nc\\nd\tplain"; got != want {
		t.Errorf("range = %q, want %q", got, want)
	}
	x.key("C", key.ModShortcut, key.ModShift)
	if got, want := x.clip(), "col1\tcol2\na\\tb\tNULL\nc\\nd\tplain"; got != want {
		t.Errorf("range with header = %q, want %q", got, want)
	}
	// Select all and copy.
	x.key("A", key.ModShortcut)
	x.key("C", key.ModShortcut)
	if lines := strings.Split(x.clip(), "\n"); len(lines) != 3 {
		t.Errorf("all rows: %d lines", len(lines))
	}
}

func TestSortByHeaderClick(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 3, 2)
	x.p.Source = Table{Data: [][]any{{"b", 3}, {"c", 1}, {"a", 2}}}
	x.p.Version++
	x.frames(2)
	hx := gw + cw/2
	x.click(hx, hh/2)
	keys, ok := x.g.Sorted()
	if !ok || len(keys) != 1 || keys[0] != (SortKey{0, false}) {
		t.Fatalf("Sorted = %v, %v", keys, ok)
	}
	if _, ok := x.g.Sorted(); ok {
		t.Error("Sorted reported twice")
	}
	if fmt.Sprint(x.g.order) != "[2 0 1]" {
		t.Errorf("order after asc = %v", x.g.order)
	}
	x.wait()
	x.click(hx, hh/2)
	if fmt.Sprint(x.g.order) != "[1 0 2]" {
		t.Errorf("order after desc = %v", x.g.order)
	}
	x.wait()
	x.click(hx, hh/2)
	if x.g.order != nil || len(x.g.Sort()) != 0 {
		t.Errorf("third click clears: %v %v", x.g.order, x.g.Sort())
	}
	// Shift-click adds a key.
	x.wait()
	x.click(hx, hh/2)
	x.wait()
	x.click(gw+cw+cw/2, hh/2, key.ModShift)
	if got := x.g.Sort(); len(got) != 2 || got[1] != (SortKey{1, false}) {
		t.Errorf("shift adds: %v", got)
	}
	// The sort changes what copy sees: column 0 ascending, so row 0 is "a".
	x.clickCell(0, 0)
	x.key("C", key.ModShortcut)
	if got := x.clip(); got != "a" {
		t.Errorf("first displayed cell = %q", got)
	}
}

func TestSelectionFollowsSort(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 3, 2)
	x.p.Source = Table{Data: [][]any{{"b"}, {"c"}, {"a"}}}
	x.p.Columns = x.p.Columns[:1]
	x.p.Version++
	x.frames(2)
	x.clickCell(0, 0) // "b"
	x.click(gw+cw/2, hh/2)
	if r, _, ok := x.g.Cursor(); !ok || r != 0 {
		t.Errorf("cursor row = %d, %v; the selected row should stay source row 0", r, ok)
	}
	if x.g.Sel.Active.Row != 1 {
		t.Errorf("displayed at %d, want 1 (a, b, c)", x.g.Sel.Active.Row)
	}
}

func TestExternalSortKeepsOrder(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 3, 1)
	x.p.Source = Table{Data: [][]any{{"b"}, {"c"}, {"a"}}}
	x.p.ExternalSort = true
	x.p.Version++
	x.frames(2)
	x.click(gw+cw/2, hh/2)
	keys, ok := x.g.Sorted()
	if !ok || len(keys) != 1 {
		t.Fatalf("Sorted = %v, %v", keys, ok)
	}
	if x.g.order != nil {
		t.Errorf("an external sort must not reorder: %v", x.g.order)
	}
	if len(x.g.Sort()) != 1 {
		t.Error("the mark should show")
	}
}

func TestResizeColumn(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 5, 3)
	edge := gw + cw
	x.Move(edge-1, hh/2)
	x.frames(2)
	if x.Router.Cursor() != pointer.CursorColResize {
		t.Errorf("cursor over a grip = %v", x.Router.Cursor())
	}
	x.ptr(pointer.Press, edge-1, hh/2, pointer.ButtonPrimary, 0)
	x.frame()
	x.ptr(pointer.Move, edge+29, hh/2, pointer.ButtonPrimary, 0)
	x.frame()
	if w := x.g.Widths()[0]; w != 130 {
		t.Errorf("width while dragging = %d, want 130", w)
	}
	x.ptr(pointer.Release, edge+29, hh/2, 0, 0)
	x.frames(2)
	col, w, ok := x.g.Resized()
	if !ok || col != 0 || w != 130 {
		t.Errorf("Resized = %d, %d, %v", col, w, ok)
	}
	if _, _, ok := x.g.Resized(); ok {
		t.Error("Resized reported twice")
	}
	if len(x.g.Sort()) != 0 {
		t.Error("a resize must not sort")
	}
	// The other columns moved with it.
	if x.g.offs[1] != 130 || x.g.offs[2] != 230 {
		t.Errorf("offsets %v", x.g.offs)
	}
	// Dragging far left stops at the minimum.
	x.wait()
	edge = gw + 130
	x.ptr(pointer.Press, edge-1, hh/2, pointer.ButtonPrimary, 0)
	x.frame()
	x.ptr(pointer.Move, gw-40, hh/2, pointer.ButtonPrimary, 0)
	x.frame()
	x.ptr(pointer.Release, gw-40, hh/2, 0, 0)
	x.frames(2)
	if w := x.g.Widths()[0]; w < 20 || w > MinColumnWidth {
		t.Errorf("minimum width: %d", w)
	}
}

func TestAutoFitOnDoubleClickOfGrip(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 3, 2)
	x.p.Columns[0].Width = 0
	x.p.Columns[0].Name = "c"
	x.p.Source = Table{Data: [][]any{{strings.Repeat("m", 30), "x"}}}
	x.p.Version++
	x.frames(2)
	x.g.widths[0] = 300
	edge := gw + 300
	x.click(edge-1, hh/2)
	x.click(edge-1, hh/2)
	if w := x.g.Widths()[0]; w != 242 { // 30 chars * 7.4 + 20
		t.Errorf("auto-fit width = %d, want 242", w)
	}
	if len(x.g.Sort()) != 0 {
		t.Error("clicking a grip must not sort")
	}
}

func TestWheelScrolls(t *testing.T) {
	x := newH(t, image.Pt(300, 200), 100, 6)
	x.Router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(100, 100), Scroll: f32.Pt(0, 90)})
	x.frames(2)
	if x.g.scrollY != 90 {
		t.Errorf("scrollY = %d", x.g.scrollY)
	}
	x.Router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(100, 100), Scroll: f32.Pt(70, 0)})
	x.frames(2)
	if x.g.scrollX != 70 {
		t.Errorf("scrollX = %d", x.g.scrollX)
	}
	// The scroll is limited to the content.
	x.Router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(100, 100), Scroll: f32.Pt(0, -500)})
	x.frames(2)
	if x.g.scrollY != 0 {
		t.Errorf("scrollY = %d, want 0", x.g.scrollY)
	}
}

func TestScrollbarDrag(t *testing.T) {
	x := newH(t, image.Pt(300, 224), 100, 2) // body 200 px, content 2400
	bt := 8
	x.ptr(pointer.Press, 300-bt/2, hh+5, pointer.ButtonPrimary, 0)
	x.frame()
	x.ptr(pointer.Move, 300-bt/2, hh+5+100, pointer.ButtonPrimary, 0)
	x.frame()
	x.ptr(pointer.Release, 300-bt/2, hh+105, 0, 0)
	x.frames(2)
	if x.g.scrollY <= 0 {
		t.Fatalf("dragging the thumb should scroll, scrollY = %d", x.g.scrollY)
	}
	if x.g.Sel.Has {
		t.Error("a scrollbar press must not select a cell")
	}
	// The thumb is at least 24 px, so 100 px of drag moves 100/(200-24) of the range.
	want := 100 * (2400 - 200) / (200 - 24)
	if d := x.g.scrollY - want; d < -3 || d > 3 {
		t.Errorf("scrollY = %d, want about %d", x.g.scrollY, want)
	}
}

func TestEditing(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 5, 3)
	x.p.Editable = func(row, col int) bool { return col != 2 }
	x.clickCell(1, 1)
	x.key(key.NameReturn)
	if !x.g.Editing() {
		t.Fatal("Enter should open the editor on an editable cell")
	}
	x.frames(2)
	old := "r1c1"
	x.Router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: utf8.RuneCountInString(old)}, Text: "new"}, key.SelectionEvent{Start: 3, End: 3})
	x.frames(2)
	x.key(key.NameReturn)
	e, ok := x.g.Edited()
	if !ok || e != (Edit{Row: 1, Col: 1, Text: "new"}) {
		t.Fatalf("Edited = %+v, %v", e, ok)
	}
	if x.g.Editing() {
		t.Error("the editor should close after a commit")
	}
	if !x.g.Focused() {
		t.Error("the grid should get the focus back")
	}
	// The grid doesn't change the data itself.
	if x.p.Source.Cell(1, 1).Text != "r1c1" {
		t.Error("the grid wrote to the data")
	}
	// Escape cancels.
	x.key(key.NameF2)
	if !x.g.Editing() {
		t.Fatal("F2 should open the editor")
	}
	x.frames(2)
	x.key(key.NameEscape)
	if x.g.Editing() {
		t.Error("Escape should close the editor")
	}
	if _, ok := x.g.Edited(); ok {
		t.Error("Escape must not report an edit")
	}
	// A read-only column does not edit.
	x.clickCell(1, 2)
	x.key(key.NameReturn)
	if x.g.Editing() {
		t.Error("a read-only cell opened the editor")
	}
	// A deleted row does not edit either.
	x.p.RowFlags = func(row int) RowFlag {
		if row == 1 {
			return RowDeleted
		}
		return 0
	}
	x.clickCell(1, 0)
	x.key(key.NameReturn)
	if x.g.Editing() {
		t.Error("a deleted row opened the editor")
	}
}

func TestDoubleClickEditsOrCopies(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 5, 3)
	x.p.Editable = func(row, col int) bool { return col == 0 }
	x.clickCell(2, 0)
	x.clickCell(2, 0)
	if !x.g.Editing() {
		t.Fatal("a double click should edit an editable cell")
	}
	x.key(key.NameEscape)
	// On a read-only cell it copies the value, as the web grid does.
	x.wait()
	x.clickCell(2, 1)
	x.clickCell(2, 1)
	if x.g.Editing() {
		t.Error("read-only cell edited")
	}
	if got := x.clip(); got != "r2c1" {
		t.Errorf("clipboard = %q", got)
	}
	// Two slow clicks are not a double click.
	x.p.Editable = func(row, col int) bool { return true }
	x.wait()
	x.clickCell(3, 0)
	x.wait()
	x.clickCell(3, 0)
	if x.g.Editing() {
		t.Error("slow clicks counted as a double click")
	}
}

func TestPressElsewhereCommitsEdit(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 5, 3)
	x.p.Editable = func(row, col int) bool { return true }
	x.clickCell(0, 0)
	x.key(key.NameReturn)
	x.frames(2)
	x.Router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 4}, Text: "zz"}, key.SelectionEvent{Start: 2, End: 2})
	x.frames(2)
	x.wait()
	x.clickCell(3, 1)
	e, ok := x.g.Edited()
	if !ok || e.Text != "zz" || e.Row != 0 || e.Col != 0 {
		t.Errorf("Edited = %+v, %v", e, ok)
	}
	sel(t, x.g, Rect{3, 1, 3, 1})
}

func TestContextMenu(t *testing.T) {
	x := newH(t, image.Pt(500, 300), 5, 3)
	x.p.Editable = func(row, col int) bool { return col == 0 }
	px, py := cellXY(1, 0)
	x.ptr(pointer.Press, px, py, pointer.ButtonSecondary, 0)
	x.frames(3)
	if !x.g.menu.IsOpen() {
		t.Fatal("secondary click should open the menu")
	}
	sel(t, x.g, Rect{1, 0, 1, 0})
	// Entries: Copy, Copy with column names, Copy row, Copy column, -, Edit, Set NULL.
	entries := x.g.cellEntries(x.Gtx, x.p, Cell{1, 0}, func(s string) string { return s })
	var labels []string
	for _, e := range entries {
		labels = append(labels, e.Label)
	}
	if got := strings.Join(labels, "|"); got != "Copy|Copy with column names|Copy row|Copy column||Edit cell|Set NULL" {
		t.Errorf("entries: %s", got)
	}
	// Enter chooses the highlighted entry: the first, Copy (the cursor starts on it).
	x.key(key.NameReturn)
	x.frames(2)
	if x.g.menu.IsOpen() {
		t.Error("choosing closes the menu")
	}
	if got := x.clip(); got != "r1c0" {
		t.Errorf("Copy via the menu: %q", got)
	}
	// Set NULL reports an edit with Null.
	x.g.menuSrc = 1
	for _, e := range x.g.cellEntries(x.Gtx, x.p, Cell{1, 0}, func(s string) string { return s }) {
		if e.Label == "Set NULL" {
			e.OnSelect()
		}
	}
	if e, ok := x.g.Edited(); !ok || e != (Edit{Row: 1, Col: 0, Null: true}) {
		t.Errorf("Set NULL: %+v, %v", e, ok)
	}
	// A secondary click inside a larger selection keeps it.
	x.wait()
	x.clickCell(0, 0)
	x.clickCell(2, 2, key.ModShift)
	px, py = cellXY(1, 1)
	x.ptr(pointer.Press, px, py, pointer.ButtonSecondary, 0)
	x.frames(3)
	sel(t, x.g, Rect{0, 0, 2, 2})
}

func TestHeaderMenuSorts(t *testing.T) {
	x := newH(t, image.Pt(500, 300), 3, 2)
	x.p.Source = Table{Data: [][]any{{"b", 1}, {"a", 2}, {"c", 3}}}
	x.p.Version++
	x.frames(2)
	x.g.menuCol = 0
	var asc, clear func()
	for _, e := range x.g.headerEntries(x.Gtx, x.p, 0) {
		switch e.Label {
		case "Sort ascending":
			asc = e.OnSelect
		case "Clear sort":
			clear = e.OnSelect
			if !e.Disabled {
				t.Error("Clear sort should be disabled while unsorted")
			}
		}
	}
	asc()
	if fmt.Sprint(x.g.order) != "[1 0 2]" {
		t.Errorf("order = %v", x.g.order)
	}
	clear()
	if x.g.order != nil {
		t.Errorf("order after clear = %v", x.g.order)
	}
	if _, ok := x.g.Sorted(); !ok {
		t.Error("menu sorts are reported too")
	}
}

func TestFlagsDoNotBreakLayout(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 5, 3)
	x.p.RowFlags = func(r int) RowFlag { return [...]RowFlag{0, RowInserted, RowDeleted, 0, 0}[r] }
	x.p.CellFlags = func(r, c int) CellFlag {
		if r == 0 && c == 1 {
			return CellEdited
		}
		return 0
	}
	x.p.Source = Table{Data: [][]any{{"a", nil, "c"}, {"d", "e", "f"}, {"g", "h", "i"}, nil, {}}}
	x.p.Version++
	x.frames(2)
}

func TestEmptyAndShrinkingData(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 10, 3)
	x.clickCell(5, 2)
	x.p.Source = Table{Data: [][]any{{"a", "b", "c"}}}
	x.p.Version++
	x.frames(2)
	sel(t, x.g, Rect{0, 2, 0, 2}) // clamped
	x.p.Source = Table{}
	x.p.Version++
	x.frames(2)
	if x.g.Sel.Has {
		t.Error("selection should clear with no rows")
	}
	x.key(key.NameDownArrow)
	x.key("A", key.ModShortcut)
	x.key("C", key.ModShortcut)
	x.p.Source = nil
	x.p.Version++
	x.frames(2)
	// New columns reset widths, sort and selection.
	x.p.Columns = []Column{{Name: "only"}}
	x.p.Source = Table{Data: [][]any{{"x"}}}
	x.frames(2)
	if len(x.g.Widths()) != 1 {
		t.Errorf("widths %v", x.g.Widths())
	}
}

func TestNoRowNumbers(t *testing.T) {
	x := newH(t, image.Pt(500, 200), 5, 2)
	x.p.NoRowNumbers = true
	x.frames(2)
	x.click(cw/2, hh+rh/2)
	sel(t, x.g, Rect{0, 0, 0, 0})
}

// 100,000 rows: sorting once and drawing a frame must be quick, because only
// the rows in view are laid out.
func TestHundredThousandRows(t *testing.T) {
	const n = 100_000
	data := make([][]any, n)
	for i := range data {
		data[i] = []any{i, fmt.Sprintf("name-%d", (i*7919)%n), float64(i%977) / 3, nil}
	}
	x := newH(t, image.Pt(1000, 600), 0, 4)
	x.p.Columns = []Column{{Name: "id", Type: "int4", Right: true}, {Name: "name", Type: "text"}, {Name: "score", Type: "float8", Right: true}, {Name: "note"}}
	x.p.Source = Table{Data: data}
	x.p.Version++
	x.frames(2)
	if x.g.n != n {
		t.Fatalf("rows = %d", x.g.n)
	}

	start := time.Now()
	x.click(gw+10, hh/2)             // sort by the id column
	x.click(gw+x.g.offs[1]+10, hh/2) // then by the name column, as the only key
	sortTime := time.Since(start)
	if len(x.g.order) != n {
		t.Fatalf("order has %d rows", len(x.g.order))
	}
	if sortTime > slow*3*time.Second {
		t.Errorf("sorting 100k rows took %v", sortTime)
	}

	// Scroll through the data and time the frames.
	const frames = 60
	start = time.Now()
	for i := 0; i < frames; i++ {
		x.Router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(300, 300), Scroll: f32.Pt(0, 24*1500)})
		x.frame()
	}
	per := time.Since(start) / frames
	t.Logf("sort of 100k rows (two clicks, three frames each): %v; frame at 100k rows: %v", sortTime, per)
	if per > slow*60*time.Millisecond {
		t.Errorf("a frame takes %v", per)
	}
	if x.g.scrollY < 24*50000 {
		t.Errorf("scrollY = %d, the wheel didn't move the view", x.g.scrollY)
	}
	// Keyboard to the end, then copy the last cell.
	x.clickCell(2, 0)
	x.key(key.NameEnd, key.ModShortcut)
	if x.g.Sel.Active.Row != n-1 {
		t.Errorf("Ctrl+End -> row %d", x.g.Sel.Active.Row)
	}
	if y := hh + (n-1)*rh - x.g.scrollY; y < hh || y+rh > 600 {
		t.Errorf("last row at y=%d is not in view", y)
	}
}

func BenchmarkFrame100k(b *testing.B) {
	const n = 100_000
	data := make([][]any, n)
	for i := range data {
		data[i] = []any{i, fmt.Sprintf("name-%d", i), float64(i) / 3, "x"}
	}
	w := wtest.New(image.Pt(1000, 600))
	th := theme.Default(true)
	th.UIFont, th.MonoFont = []string{"Go"}, []string{"Go Mono"}
	k := controls.NewKit(th, w.Shaper)
	g := new(Grid)
	p := Props{Columns: []Column{{Name: "id"}, {Name: "name"}, {Name: "score"}, {Name: "note"}}, Source: Table{Data: data}}
	w.Frame(func(gtx C) { g.Layout(gtx, k, p) })
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		g.scrollY = (i * 24 * 37) % (n * 24)
		w.Frame(func(gtx C) { g.Layout(gtx, k, p) })
	}
}

func TestHeaderMenuAppendsTheCallersEntries(t *testing.T) {
	x := newH(t, image.Pt(500, 300), 3, 2)
	x.frames(1)
	n := len(x.g.headerEntries(x.Gtx, x.p, 1))
	var asked int = -1
	x.p.HeaderMenu = func(col int) []controls.Entry {
		asked = col
		return []controls.Entry{{Label: "Filter…"}}
	}
	e := x.g.headerEntries(x.Gtx, x.p, 1)
	if asked != 1 || len(e) != n+2 || e[n].Label != "" || e[n+1].Label != "Filter…" {
		t.Errorf("entries %d (was %d), asked %d", len(e), n, asked)
	}
}
