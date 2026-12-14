package extviews

import (
	"image"
	"io"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/x/component"
	"gioui.org/x/outlay"
)

// rowHeight is a table row's height in dp (ROW_HEIGHT in ViewTable.tsx is 24 px).
const rowHeight = 26

// tableView draws a table view with x/component's Table (a scrollable
// outlay.Grid with a locked heading row). As in ViewTable.tsx the user sorts
// by clicking a header (ascending, descending, then the extension's order
// again; the extension is not asked again), a row's command runs on a double
// click and its actions are in a context menu; a badge's colour is a severity
// of the theme.
type tableView struct {
	cb  callbacks
	t   *tableData
	loc *time.Location

	sort     *TableSort
	base     []int // the rows in the sort's order, before the toolbar filter
	order    []int // what is shown: base without the rows the filter hides
	query    string
	widths   []float32
	selected string

	grid  component.GridState
	heads []widget.Clickable
	cells map[[2]int]*widget.Clickable
	// The context menu is at table level: inside a grid cell a ContextArea's
	// menu would be clipped to the cell.
	menu    menu
	menuRow int // index in order of the row the menu is for
	rowPx   int
	copyBtn widget.Clickable
}

// tableData is a table view's content.
type tableData struct {
	Columns   []Column
	Rows      []Row
	Sort      *TableSort
	Actions   []Action
	Truncated bool
}

func newTable(v View, cb callbacks, loc *time.Location) *tableView {
	d := &tableData{Truncated: v.Truncated}
	if v.Table != nil {
		d.Columns, d.Rows, d.Sort, d.Actions = v.Table.Columns, v.Table.Rows, v.Table.Sort, v.Table.Actions
	}
	if loc == nil {
		loc = time.Local
	}
	t := &tableView{cb: cb, t: d, loc: loc, sort: d.Sort, menuRow: -1, heads: make([]widget.Clickable, len(d.Columns)), cells: map[[2]int]*widget.Clickable{}}
	t.base = sortRows(d.Columns, d.Rows, t.sort)
	t.order = t.base
	t.widths = columnWidths(d.Columns, d.Rows, 200)
	return t
}

// applyFilter shows the rows of base with a cell that matches the toolbar
// filter's text.
func (t *tableView) applyFilter() {
	t.order = filterTableRows(t.t.Columns, t.t.Rows, t.base, t.query, t.loc)
	t.cells = map[[2]int]*widget.Clickable{}
}

// setFilter is the toolbar filter's text (filterable).
func (t *tableView) setFilter(typed string) {
	if q := filterQuery(typed); q != t.query {
		t.query = q
		t.applyFilter()
	}
}

func (t *tableView) cell(row, col int) *widget.Clickable {
	k := [2]int{row, col}
	c := t.cells[k]
	if c == nil {
		c = &widget.Clickable{}
		t.cells[k] = c
	}
	return c
}

func alignOf(c Column) text.Alignment {
	switch c.Align {
	case "end":
		return text.End
	case "center":
		return text.Middle
	}
	return text.Start
}

// Layout draws the table and its status line.
func (t *tableView) Layout(gtx C, l *Look) D {
	for i := range t.heads {
		for t.heads[i].Clicked(gtx) {
			t.sort = toggleSort(t.sort, t.t.Columns[i].ID)
			t.base = sortRows(t.t.Columns, t.t.Rows, t.sort)
			t.applyFilter()
		}
	}
	for t.copyBtn.Clicked(gtx) {
		s := tableTSV(t.t.Columns, t.t.Rows, t.order, t.loc)
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			if len(t.order) == 0 {
				return layout.Stack{}.Layout(gtx,
					layout.Stacked(func(gtx C) D { return t.gridLayout(gtx, l) }),
					layout.Stacked(func(gtx C) D {
						return layout.Inset{Top: dp(rowHeight + 8), Left: 12}.Layout(gtx, l.label(t.emptyText(), "--fg-muted").Layout)
					}),
				)
			}
			return layout.Stack{}.Layout(gtx,
				layout.Stacked(func(gtx C) D { return t.gridLayout(gtx, l) }),
				layout.Expanded(func(gtx C) D { return t.overlay(gtx, l) }),
			)
		}),
		layout.Rigid(func(gtx C) D { return t.status(gtx, l) }),
	)
}

// emptyText says why no row is shown.
func (t *tableView) emptyText() string {
	if t.query != "" && len(t.base) > 0 {
		return "Nothing matches."
	}
	return "No rows."
}

func (t *tableView) status(gtx C, l *Look) D {
	n := strconv.Itoa(len(t.order))
	if len(n) > 3 {
		n = n[:len(n)-3] + "," + n[len(n)-3:]
	}
	s := n + " rows"
	if len(t.order) == 1 {
		s = n + " row"
	}
	if t.t.Truncated {
		s += " (only the first 5,000 are shown)"
	}
	return layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, l.label(s, "--fg-muted").Layout),
			layout.Rigid(func(gtx C) D {
				if len(t.order) == 0 {
					return D{}
				}
				return l.button(&t.copyBtn, "Copy").Layout(gtx)
			}),
		)
	})
}

func (t *tableView) gridLayout(gtx C, l *Look) D {
	rowH := gtx.Dp(rowHeight)
	t.rowPx = rowH
	if len(t.t.Columns) == 0 {
		// outlay asks for column 0's width even when there is none.
		return D{Size: gtx.Constraints.Min}
	}
	dim := func(axis layout.Axis, index, constraint int) int {
		if axis == layout.Vertical {
			return rowH
		}
		if index >= len(t.widths) {
			return gtx.Dp(dp(minColWidth))
		}
		return gtx.Dp(dp(t.widths[index]))
	}
	ts := component.Table(l.Mat, &t.grid)
	return ts.Layout(gtx, len(t.order), len(t.t.Columns), outlay.Dimensioner(dim),
		func(gtx C, col int) D { return t.header(gtx, l, col) },
		func(gtx C, row, col int) D { return t.body(gtx, l, row, col) })
}

func (t *tableView) header(gtx C, l *Look, col int) D {
	c := t.t.Columns[col]
	title := c.Title
	if title == "" {
		title = c.ID
	}
	if t.sort != nil && t.sort.Column == c.ID {
		if t.sort.Descending {
			title += " ▼"
		} else {
			title += " ▲"
		}
	}
	return t.heads[col].Layout(gtx, func(gtx C) D {
		sz := gtx.Constraints.Max
		fill(gtx, l.C("--bg-sidebar"), image.Rectangle{Max: sz})
		if t.heads[col].Hovered() {
			fill(gtx, l.C("--bg-hover"), image.Rectangle{Max: sz})
		}
		fill(gtx, l.C("--border"), image.Rect(0, sz.Y-1, sz.X, sz.Y))
		return layout.Inset{Left: 8, Right: 8, Top: 5}.Layout(gtx, func(gtx C) D {
			lb := l.label(title, "--fg")
			lb.Font.Weight = 700
			lb.MaxLines = 1
			lb.Alignment = alignOf(c)
			return lb.Layout(gtx)
		})
	})
}

func (t *tableView) body(gtx C, l *Look, ri, ci int) D {
	r := t.t.Rows[t.order[ri]]
	c := t.t.Columns[ci]
	cs := t.cell(ri, ci)
	for {
		ck, ok := cs.Update(gtx)
		if !ok {
			break
		}
		t.selected = r.ID
		if ck.NumClicks == 2 {
			runCommand(t.cb, r.Command)
		}
	}
	var v any
	if ci < len(r.Cells) {
		v = r.Cells[ci]
	}
	txt := cellText(c, v, t.loc)
	content := func(gtx C) D {
		sz := gtx.Constraints.Max
		switch {
		case t.selected == r.ID:
			fill(gtx, l.C("--accent-dim"), image.Rectangle{Max: sz})
		case cs.Hovered():
			fill(gtx, l.C("--bg-hover"), image.Rectangle{Max: sz})
		}
		fill(gtx, withAlpha(l.C("--border"), 90), image.Rect(0, sz.Y-1, sz.X, sz.Y))
		return layout.Inset{Left: 8, Right: 8, Top: 5}.Layout(gtx, func(gtx C) D {
			if c.Type == "badge" && txt != "" {
				return layout.W.Layout(gtx, func(gtx C) D { return t.badge(gtx, l, txt, badgeSeverity(c, v)) })
			}
			lb := l.label(txt, "--fg")
			lb.MaxLines = 1
			lb.Truncator = "…"
			lb.Alignment = alignOf(c)
			return lb.Layout(gtx)
		})
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return content(gtx)
		}),
		layout.Expanded(func(gtx C) D {
			return cs.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Min} })
		}),
	)
}

// badge draws a pill in the severity's colour (Look.pill).
func (t *tableView) badge(gtx C, l *Look, txt, severity string) D { return l.pill(gtx, txt, severity) }

// rowActions are the row's own actions, else the table's.
func (t *tableView) rowActions(i int) []Action {
	if i < 0 || i >= len(t.order) {
		return nil
	}
	if a := t.t.Rows[t.order[i]].Actions; len(a) > 0 {
		return a
	}
	return t.t.Actions
}

// overlay finds the row under a right click (the grid's scroll state gives
// the first visible row) and shows its context menu above the grid, unclipped.
func (t *tableView) overlay(gtx C, l *Look) D {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: t, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			if y := int(e.Position.Y); y >= t.rowPx && t.rowPx > 0 {
				t.menuRow = t.grid.Vertical.First + (y-t.rowPx+t.grid.Vertical.Offset)/t.rowPx
				if t.menuRow >= len(t.order) {
					t.menuRow = -1
				} else {
					t.selected = t.t.Rows[t.order[t.menuRow]].ID
				}
			} else {
				t.menuRow = -1
			}
		}
	}
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Min}).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, t)
	}()
	acts := t.rowActions(t.menuRow)
	return t.menu.layout(gtx, l, actionEntries(acts), func(i int) {
		if t.menuRow >= 0 && t.menuRow < len(t.order) {
			t.cb.action(t.t.Rows[t.order[t.menuRow]].ID, acts[i].ID)
		}
	})
}
