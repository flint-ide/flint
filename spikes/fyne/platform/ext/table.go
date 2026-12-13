package ext

import (
	"fmt"
	"image/color"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// cell is a table cell: a label, or a badge (a rounded colored pill with text).
type cell struct {
	widget.BaseWidget
	h     Host
	label *widget.Label
	pill  *canvas.Rectangle
	text  *canvas.Text
	badge bool
	row   Row
	tbl   *tableModel
}

func (c *cell) CreateRenderer() fyne.WidgetRenderer {
	pill := container.NewStack(c.pill, container.NewCenter(c.text))
	return &cellRenderer{c: c, objs: []fyne.CanvasObject{c.label, pill}, pill: pill}
}

type cellRenderer struct {
	c    *cell
	objs []fyne.CanvasObject
	pill *fyne.Container
}

func (r *cellRenderer) Layout(s fyne.Size) {
	r.c.label.Resize(s)
	r.c.label.Move(fyne.NewPos(0, 0))
	ts := r.c.text.MinSize()
	w := ts.Width + 12
	r.pill.Resize(fyne.NewSize(w, ts.Height+2))
	r.pill.Move(fyne.NewPos(theme.InnerPadding(), (s.Height-ts.Height-2)/2))
}
func (r *cellRenderer) MinSize() fyne.Size           { return r.c.label.MinSize() }
func (r *cellRenderer) Refresh()                     { r.Layout(r.c.Size()) }
func (r *cellRenderer) Objects() []fyne.CanvasObject { return r.objs }
func (r *cellRenderer) Destroy()                     {}

// TappedSecondary shows the row's actions (or the table's).
func (c *cell) TappedSecondary(e *fyne.PointEvent) {
	acts := c.row.Actions
	if len(acts) == 0 {
		acts = c.tbl.actions
	}
	if len(acts) == 0 {
		return
	}
	var items []*fyne.MenuItem
	for _, a := range acts {
		a := a
		items = append(items, fyne.NewMenuItem(a.Label, func() { c.h.Action(c.row.ID, a.ID) }))
	}
	widget.ShowPopUpMenuAtPosition(fyne.NewMenu("", items...), fyne.CurrentApp().Driver().CanvasForObject(c), e.AbsolutePosition)
}

// DoubleTapped runs the row's command (Enter or double click in Flint).
func (c *cell) DoubleTapped(*fyne.PointEvent) {
	if c.row.Command != nil {
		c.h.Command(*c.row.Command)
	}
}

// header is a clickable column title with a sort arrow.
type header struct {
	widget.BaseWidget
	l   *widget.Label
	tap func(col int)
	col int
}

func (hd *header) CreateRenderer() fyne.WidgetRenderer { return widget.NewSimpleRenderer(hd.l) }

// Tapped cycles the sort of this column.
func (hd *header) Tapped(*fyne.PointEvent) { hd.tap(hd.col) }

type tableModel struct {
	v       View
	cols    []Column
	order   []int // row indexes in display order
	sortCol int   // -1 = extension's order
	desc    bool
	actions []Action
}

func cellText(c Column, v any) string {
	if v == nil {
		return ""
	}
	switch c.Type {
	case "number":
		if f, ok := v.(float64); ok {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
		return ""
	case "date":
		if t, ok := parseDate(v); ok {
			if len(fmt.Sprint(v)) <= 10 {
				return t.Format("2006-01-02")
			}
			return t.Local().Format("2006-01-02 15:04")
		}
		return ""
	}
	return fmt.Sprint(v)
}

func parseDate(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	for _, f := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, s, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// naturalLess compares text without case and with digit runs by value, as the protocol asks.
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		if unicode.IsDigit(rune(a[0])) && unicode.IsDigit(rune(b[0])) {
			i, j := 0, 0
			for i < len(a) && unicode.IsDigit(rune(a[i])) {
				i++
			}
			for j < len(b) && unicode.IsDigit(rune(b[j])) {
				j++
			}
			x, _ := strconv.ParseUint(a[:i], 10, 64)
			y, _ := strconv.ParseUint(b[:j], 10, 64)
			if x != y {
				return x < y
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func (m *tableModel) resort() {
	m.order = m.order[:0]
	for i := range m.v.Rows {
		m.order = append(m.order, i)
	}
	if m.sortCol < 0 {
		return
	}
	c := m.cols[m.sortCol]
	val := func(i int) any { return m.v.Rows[i].Cells[c.ID] }
	empty := func(i int) bool { return cellText(c, val(i)) == "" }
	sort.SliceStable(m.order, func(x, y int) bool {
		i, j := m.order[x], m.order[y]
		ei, ej := empty(i), empty(j)
		if ei || ej {
			return !ei && ej // empty cells last, in both directions
		}
		var less, greater bool
		switch c.Type {
		case "number":
			a, _ := val(i).(float64)
			b, _ := val(j).(float64)
			less, greater = a < b, a > b
		case "date":
			a, _ := parseDate(val(i))
			b, _ := parseDate(val(j))
			less, greater = a.Before(b), a.After(b)
		default:
			a, b := fmt.Sprint(val(i)), fmt.Sprint(val(j))
			less, greater = naturalLess(a, b), naturalLess(b, a)
		}
		if m.desc {
			return greater
		}
		return less
	})
}

// NewTable draws a table view model with sortable headers, badge columns, row actions and commands.
func NewTable(v View, h Host) fyne.CanvasObject {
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
	var t *widget.Table
	t = widget.NewTableWithHeaders(
		func() (int, int) { return len(m.order), len(m.cols) },
		func() fyne.CanvasObject {
			c := &cell{h: h, tbl: m, label: widget.NewLabel(""), pill: canvas.NewRectangle(color.Transparent), text: canvas.NewText("", color.White)}
			c.pill.CornerRadius = 8
			c.text.TextSize = 11
			c.ExtendBaseWidget(c)
			return c
		},
		func(id widget.TableCellID, o fyne.CanvasObject) {
			c := o.(*cell)
			r := m.v.Rows[m.order[id.Row]]
			col := m.cols[id.Col]
			c.row = r
			txt := cellText(col, r.Cells[col.ID])
			align := col.Align
			if align == "" && col.Type == "number" {
				align = "end"
			}
			switch align {
			case "end":
				c.label.Alignment = fyne.TextAlignTrailing
			case "center":
				c.label.Alignment = fyne.TextAlignCenter
			default:
				c.label.Alignment = fyne.TextAlignLeading
			}
			c.label.Truncation = fyne.TextTruncateEllipsis
			if col.Type == "badge" && txt != "" {
				c.label.SetText("")
				col := current().Severity(col.Badges[txt])
				n := color.NRGBAModel.Convert(col).(color.NRGBA)
				c.pill.FillColor = color.NRGBA{n.R, n.G, n.B, 60}
				c.pill.StrokeColor = n
				c.pill.StrokeWidth = 1
				c.text.Text, c.text.Color = txt, n
				c.pill.Show()
				c.text.Show()
				c.text.Refresh()
				c.pill.Refresh()
			} else {
				c.label.SetText(txt)
				c.pill.Hide()
				c.text.Hide()
			}
			c.Refresh()
		})
	t.ShowHeaderRow = true
	t.ShowHeaderColumn = false
	t.StickyRowCount = 0
	t.CreateHeader = func() fyne.CanvasObject {
		hd := &header{l: widget.NewLabel("Column"), col: -1}
		hd.l.TextStyle.Bold = true
		hd.ExtendBaseWidget(hd)
		return hd
	}
	t.UpdateHeader = func(id widget.TableCellID, o fyne.CanvasObject) {
		hd := o.(*header)
		if id.Col < 0 || id.Col >= len(m.cols) {
			hd.l.SetText("")
			return
		}
		c := m.cols[id.Col]
		title := c.Title
		if title == "" {
			title = c.ID
		}
		if m.sortCol == id.Col {
			if m.desc {
				title += " ▼"
			} else {
				title += " ▲"
			}
		}
		hd.col = id.Col
		hd.l.SetText(title)
		hd.tap = func(col int) {
			switch { // ascending, descending, then the extension's order again
			case m.sortCol != col:
				m.sortCol, m.desc = col, false
			case !m.desc:
				m.desc = true
			default:
				m.sortCol, m.desc = -1, false
			}
			m.resort()
			t.Refresh()
		}
	}
	for i, c := range m.cols { // widths: Fyne has no auto-size, so estimate from content
		w := float32(len(c.Title)*9 + 40)
		for _, r := range m.v.Rows[:min(len(m.v.Rows), 200)] {
			if tw := float32(len(cellText(c, r.Cells[c.ID]))*8 + 24); tw > w {
				w = tw
			}
		}
		t.SetColumnWidth(i, min(w, 360))
	}
	return t
}
