package ext

import (
	"image"
	"strings"
	"sync"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"gioui.org/x/component"
	"gioui.org/x/outlay"
)

type cellState struct {
	click widget.Clickable
}

// Table draws a table view model with x/component's Table (a scrollable outlay.Grid with a locked
// heading row), sortable headers, badge columns, row actions and commands.
type Table struct {
	h     Host
	m     *tableModel
	grid  component.GridState
	heads []widget.Clickable
	cells map[[2]int]*cellState
	// The context menu lives at table level: inside a grid cell, ContextArea's menu is clipped to the cell.
	ctx      component.ContextArea
	menu     component.MenuState
	menuRow  int
	acts     []widget.Clickable
	rowH     int
	widths   []int // dp
	selected string
	mu       sync.Mutex
}

func NewTable(v View, h Host) *Table {
	if len(v.Columns) > 30 {
		v.Columns = v.Columns[:30]
	}
	if len(v.Rows) > 5000 {
		v.Rows = v.Rows[:5000]
	}
	m := &tableModel{v: v, cols: v.Columns, sortCol: -1, actions: v.Actions}
	if v.Sort != nil {
		for i, c := range m.cols {
			if c.ID == v.Sort.Column {
				m.sortCol, m.desc = i, v.Sort.Descending
			}
		}
	}
	m.resort()
	t := &Table{h: h, m: m, heads: make([]widget.Clickable, len(m.cols)), cells: map[[2]int]*cellState{}}
	for _, c := range m.cols { // Gio's grid has fixed widths: estimate from content (no auto-size)
		w := len([]rune(c.Title))*9 + 40
		for _, r := range v.Rows[:min(len(v.Rows), 200)] {
			if tw := len([]rune(cellText(c, r.Cells[c.ID])))*8 + 28; tw > w {
				w = tw
			}
		}
		t.widths = append(t.widths, min(w, 360))
	}
	return t
}

func (t *Table) cell(row, col int) *cellState {
	k := [2]int{row, col}
	c := t.cells[k]
	if c == nil {
		c = &cellState{}
		t.cells[k] = c
	}
	return c
}

func (t *Table) Layout(gtx C, th *Theme) D {
	m := t.m
	for i := range t.heads {
		for t.heads[i].Clicked(gtx) {
			switch { // ascending, descending, then the extension's order again
			case m.sortCol != i:
				m.sortCol, m.desc = i, false
			case !m.desc:
				m.desc = true
			default:
				m.sortCol, m.desc = -1, false
			}
			m.resort()
		}
	}
	rowH := gtx.Dp(28)
	dim := func(axis layout.Axis, index, constraint int) int {
		if axis == layout.Vertical {
			return rowH
		}
		return gtx.Dp(dp(float32(t.widths[index])))
	}
	t.rowH = rowH
	ts := component.Table(th.Theme, &t.grid)
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx C) D { return t.grid2(gtx, th, ts, dim) }),
		layout.Expanded(func(gtx C) D { return t.overlay(gtx, th) }),
	)
}

func (t *Table) grid2(gtx C, th *Theme, ts component.TableStyle, dim outlay.Dimensioner) D {
	m := t.m
	return ts.Layout(gtx, len(m.order), len(m.cols), dim,
		func(gtx C, col int) D { return t.header(gtx, th, col) },
		func(gtx C, row, col int) D { return t.body(gtx, th, row, col) })
}

func (t *Table) header(gtx C, th *Theme, col int) D {
	c := t.m.cols[col]
	title := c.Title
	if title == "" {
		title = c.ID
	}
	arrow := ""
	if t.m.sortCol == col {
		arrow = " ▲"
		if t.m.desc {
			arrow = " ▼"
		}
	}
	return t.heads[col].Layout(gtx, func(gtx C) D {
		sz := gtx.Constraints.Max
		fill(gtx, th.C("--bg-sidebar"), image.Rectangle{Max: sz})
		if t.heads[col].Hovered() {
			fill(gtx, th.C("--bg-hover"), image.Rectangle{Max: sz})
		}
		fill(gtx, th.C("--border"), image.Rect(0, sz.Y-1, sz.X, sz.Y))
		return layout.Inset{Left: dp(8), Right: dp(8), Top: dp(5)}.Layout(gtx, func(gtx C) D {
			l := lbl(th, title+arrow, th.C("--fg"))
			l.Font.Weight = 700
			l.MaxLines = 1
			if c.Align == "end" || (c.Align == "" && c.Type == "number") {
				l.Alignment = text.End
			}
			return l.Layout(gtx)
		})
	})
}

func (t *Table) body(gtx C, th *Theme, ri, col int) D {
	m := t.m
	r := m.v.Rows[m.order[ri]]
	c := m.cols[col]
	cs := t.cell(ri, col)
	for {
		ck, ok := cs.click.Update(gtx)
		if !ok {
			break
		}
		t.selected = r.ID
		if ck.NumClicks == 2 && r.Command != nil {
			t.h.Command(*r.Command)
		}
	}
	txt := cellText(c, r.Cells[c.ID])
	align := text.Start
	if c.Align == "end" || (c.Align == "" && c.Type == "number") {
		align = text.End
	} else if c.Align == "center" {
		align = text.Middle
	}
	body := func(gtx C) D {
		sz := gtx.Constraints.Max
		switch {
		case t.selected == r.ID:
			fill(gtx, th.C("--bg-active"), image.Rectangle{Max: sz})
		case cs.click.Hovered():
			fill(gtx, th.C("--bg-hover"), image.Rectangle{Max: sz})
		}
		fill(gtx, withAlpha(th.C("--border"), 90), image.Rect(0, sz.Y-1, sz.X, sz.Y))
		return layout.Inset{Left: dp(8), Right: dp(8), Top: dp(5)}.Layout(gtx, func(gtx C) D {
			if c.Type == "badge" && txt != "" {
				col := th.Severity(c.Badges[txt])
				return layout.W.Layout(gtx, func(gtx C) D {
					return layout.Stack{Alignment: layout.Center}.Layout(gtx,
						layout.Expanded(func(gtx C) D {
							fillRR(gtx, withAlpha(col, 60), image.Rectangle{Max: gtx.Constraints.Min}, gtx.Dp(8))
							return D{Size: gtx.Constraints.Min}
						}),
						layout.Stacked(func(gtx C) D {
							return layout.Inset{Left: dp(8), Right: dp(8), Top: dp(1), Bottom: dp(1)}.Layout(gtx, func(gtx C) D {
								l := material.Caption(th.Theme, txt)
								l.Color = col
								return l.Layout(gtx)
							})
						}),
					)
				})
			}
			l := lbl(th, txt, th.C("--fg"))
			l.MaxLines = 1
			l.Truncator = "…"
			l.Alignment = align
			return l.Layout(gtx)
		})
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return body(gtx)
		}),
		layout.Expanded(func(gtx C) D {
			return cs.click.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Min} })
		}),
	)
}

// rowActions are the row's own actions, else the table's.
func (t *Table) rowActions(i int) []Action {
	if i < 0 || i >= len(t.m.order) {
		return nil
	}
	if a := t.m.v.Rows[t.m.order[i]].Actions; len(a) > 0 {
		return a
	}
	return t.m.actions
}

// overlay finds the row under a right click (grid scroll state gives the first visible row) and
// shows the context menu above the grid, unclipped.
func (t *Table) overlay(gtx C, th *Theme) D {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: t, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			y := int(e.Position.Y)
			if y >= t.rowH {
				t.menuRow = t.grid.Vertical.First + (y-t.rowH+t.grid.Vertical.Offset)/t.rowH
				t.selected = t.m.v.Rows[t.m.order[min(t.menuRow, len(t.m.order)-1)]].ID
			} else {
				t.menuRow = -1
			}
		}
	}
	acts := t.rowActions(t.menuRow)
	if len(t.acts) != len(acts) {
		t.acts = make([]widget.Clickable, len(acts))
	}
	for i := range t.acts {
		for t.acts[i].Clicked(gtx) {
			t.h.Action(t.m.v.Rows[t.m.order[t.menuRow]].ID, acts[i].ID)
			t.ctx.Dismiss()
		}
	}
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Min}).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, t)
	}()
	if len(acts) == 0 {
		return D{Size: gtx.Constraints.Min}
	}
	return t.ctx.Layout(gtx, func(gtx C) D {
		t.menu.Options = t.menu.Options[:0]
		for i, a := range acts {
			i, a := i, a
			t.menu.Options = append(t.menu.Options, func(gtx C) D {
				mi := component.MenuItem(th.Theme, &t.acts[i], a.Label)
				mi.Label.Color = th.C("--fg")
				mi.HoverColor = th.C("--bg-hover")
				return mi.Layout(gtx)
			})
		}
		return menuSurface(gtx, th, &t.menu)
	})
}

var _ = outlay.Cell(nil)
var _ = strings.TrimSpace
