package database

import (
	"bytes"
	"encoding/json"
	"image"
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"

	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/grid"
)

// The results of a query (results/EditableResults.tsx, ResultsGrid.tsx,
// GridHeader.tsx, gridMenu.ts): the summary bar with the local search, the
// row edits and the copies, over the grid. Sorting and filtering are local
// (the grid's ExternalSort: the order is computed here, as gridView.ts'
// applyView, so new rows stay at the end).

type resultsView struct {
	c                *console
	a                *Area
	r                *db.QueryResult
	connID, database string
	driver           string
	readOnly         bool

	target    *db.EditTarget
	lookupErr string
	ability   *Editability
	edits     StagedEdits

	view    GridView
	order   []int
	version int
	g       grid.Grid
	pending bool // select the new row's first cell next frame

	search                                            controls.Input
	clearFilters, addRow, delRow, revert, submit, tsv controls.Button
	jsonBtn                                           controls.Button
	focusSearch, focusGrid                            bool
	blockedTag                                        int
	filterClose                                       func()
	submitDlg                                         *submitDialog
	sql                                               string
}

func newResultsView(c *console, r *db.QueryResult, connID, database string) *resultsView {
	v := &resultsView{c: c, a: c.a, r: r, connID: connID, database: database, driver: c.st.driver, readOnly: c.st.readOnly, sql: c.st.sql}
	v.edits = StagedEdits{}
	v.reorder()
	if v.driver == string(db.Postgres) && r.TableOID != 0 {
		oid := r.TableOID
		shell.Go(c.a.s, func() (*db.EditTarget, error) { return c.a.b.EditTarget(connID, database, oid) }, func(t *db.EditTarget, err error) {
			if c.results != v {
				return
			}
			if err != nil {
				v.lookupErr = err.Error()
				return
			}
			v.target = t
			if t != nil {
				ab := EditabilityOf(r, t, v.readOnly)
				v.ability = &ab
			}
		})
	}
	return v
}

// editable reports whether rows can be edited now.
func (v *resultsView) editable() bool {
	return v.ability != nil && v.ability.Editable && v.target != nil
}

// blocked says why the rows can't be edited ("" when nothing to say).
func (v *resultsView) blocked() string {
	if v.driver != string(db.Postgres) {
		return ""
	}
	switch {
	case v.r.EditBlocked != "":
		return v.r.EditBlocked
	case v.lookupErr != "":
		return v.lookupErr
	case v.ability != nil && !v.ability.Editable:
		return v.ability.Reason
	}
	return ""
}

// reorder recomputes the shown rows after the view or the edits changed.
func (v *resultsView) reorder() {
	v.order = ApplyView(v.r.Rows, v.view)
	v.version++
}

func (v *resultsView) setView(n GridView) {
	v.view = n
	v.search.SetText(n.Search)
	v.g.SetSort(n.Sort)
	v.g.Sel = grid.Selection{}
	v.reorder()
}

func (v *resultsView) setEdits(e StagedEdits) {
	v.edits = e
	v.version++
}

// rowAt is the result row (new rows follow result.Rows) at a display position.
func (v *resultsView) rowAt(pos int) int {
	if pos < len(v.order) {
		return v.order[pos]
	}
	return len(v.r.Rows) + pos - len(v.order)
}

func (v *resultsView) value(row, col int) (any, bool) { return DisplayValue(v.r, v.edits, row, col) }

// source is the grid's data: the shown rows with their staged values.
type source struct{ v *resultsView }

func (s source) Rows() int { return len(s.v.order) + len(s.v.edits.Inserted) }
func (s source) Cell(pos, col int) grid.Value {
	val, def := s.v.value(s.v.rowAt(pos), col)
	switch {
	case def:
		return grid.Value{Default: true}
	case val == nil:
		return grid.Value{Null: true}
	}
	return grid.Value{Text: cellText(val)}
}

func (v *resultsView) columns() []grid.Column {
	cols := make([]grid.Column, len(v.r.Columns))
	for i, c := range v.r.Columns {
		cols[i] = grid.Column{Name: c.Name, Type: c.Type}
		if v.ability != nil {
			t := v.ability.Columns[i]
			cols[i].ReadOnly = t == nil || !t.Editable
			cols[i].PrimaryKey = t != nil && t.PrimaryKey
		}
	}
	return cols
}

// selectedRow is the result row of the grid's cursor.
func (v *resultsView) selectedRow() (int, bool) {
	pos, _, ok := v.g.Cursor()
	if !ok {
		return 0, false
	}
	return v.rowAt(pos), true
}

func (v *resultsView) copy(text, what string) {
	v.a.s.CopyText(text)
	v.a.s.Toast("Copied "+what, shell.ToastInfo)
}

// shownRows are the shown rows (sorted, filtered) with their staged values.
func (v *resultsView) shownRows() [][]any {
	out := make([][]any, len(v.order))
	for i, row := range v.order {
		out[i] = v.rowValues(row)
	}
	return out
}

func (v *resultsView) rowValues(row int) []any {
	vals := make([]any, len(v.r.Columns))
	for c := range vals {
		vals[c], _ = v.value(row, c)
	}
	return vals
}

// toTSV is lib/format.ts' toTSV.
func (v *resultsView) toTSV() string {
	var b strings.Builder
	for i, c := range v.r.Columns {
		if i > 0 {
			b.WriteByte('\t')
		}
		b.WriteString(grid.Escape(c.Name))
	}
	for _, row := range v.shownRows() {
		b.WriteByte('\n')
		for i, x := range row {
			if i > 0 {
				b.WriteByte('\t')
			}
			if x == nil {
				b.WriteString("NULL")
			} else {
				b.WriteString(grid.Escape(cellText(x)))
			}
		}
	}
	return b.String()
}

// jsonValue is JSON.stringify(v, null, 2) of a value at an indent.
func jsonValue(x any, indent string) string {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	e.SetIndent(indent, "  ")
	_ = e.Encode(x)
	return strings.TrimSuffix(buf.String(), "\n")
}

// jsonObject writes one row as an object with the columns in order; skip
// leaves a column out (undefined: a new row's DEFAULT).
func jsonObject(names []string, vals []any, skip func(int) bool, indent string) string {
	var parts []string
	for i, n := range names {
		if skip != nil && skip(i) {
			continue
		}
		parts = append(parts, indent+"  "+jsonValue(n, "")+": "+jsonValue(vals[i], indent+"  "))
	}
	if len(parts) == 0 {
		return "{}"
	}
	return "{\n" + strings.Join(parts, ",\n") + "\n" + indent + "}"
}

func (v *resultsView) names() []string {
	n := make([]string, len(v.r.Columns))
	for i, c := range v.r.Columns {
		n[i] = c.Name
	}
	return n
}

// toJSON is the shown rows as an array of objects.
func (v *resultsView) toJSON() string {
	rows := v.shownRows()
	if len(rows) == 0 {
		return "[]"
	}
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = "  " + jsonObject(v.names(), r, nil, "  ")
	}
	return "[\n" + strings.Join(parts, ",\n") + "\n]"
}

func (v *resultsView) tableName() string {
	if v.target == nil {
		return "table_name"
	}
	return QualifiedTable(v.driver, v.target.Schema, v.target.Table)
}

func (v *resultsView) menuActions() GridMenuActions {
	return GridMenuActions{SetView: v.setView, OpenFilter: v.openFilter, Copy: v.copy}
}

// cellMenu is the grid's extra cell menu (gridMenu.ts cellMenu).
func (v *resultsView) cellMenu(pos, col int) []controls.Entry {
	row := v.rowAt(pos)
	base := len(v.r.Rows)
	var value any
	if row < base {
		value = v.r.Rows[row][col]
	} else {
		value, _ = v.value(row, col)
	}
	in := CellMenuInput{View: v.view, Col: col, ColumnName: v.r.Columns[col].Name, Value: value,
		Copies: CellCopies{
			RowJSON: func() string {
				vals := v.rowValues(row)
				return jsonObject(v.names(), vals, func(i int) bool { _, def := v.value(row, i); return def }, "")
			},
			RowInsert: func() string {
				var cols []string
				var vals []any
				for i, n := range v.names() {
					x, def := v.value(row, i)
					if def {
						continue
					}
					cols, vals = append(cols, n), append(vals, x)
				}
				return InsertRowStatement(v.driver, v.tableName(), cols, vals)
			},
			ColumnIn: func() string {
				var vals []any
				for _, r := range v.order {
					x, _ := v.value(r, col)
					vals = append(vals, x)
				}
				return InList(v.driver, vals)
			},
		}}
	if v.editable() {
		in.Edit = &CellEditActions{Deleted: v.edits.Deleted[row], ToggleDelete: func() { v.setEdits(ToggleDelete(v.r, v.edits, row)) }}
	}
	kbd := func(s string) string { return v.a.s.FormatKeys(s) }
	return CellMenu(in, kbd, v.menuActions())
}

// commitEdit stages an edit the grid reported (ResultsGrid.tsx commitEdit).
func (v *resultsView) commitEdit(e grid.Edit) {
	if !v.editable() {
		return
	}
	row := v.rowAt(e.Row)
	col := v.ability.Columns[e.Col]
	if col == nil || !col.Editable {
		return
	}
	val := CellValue{Text: e.Text, Null: e.Null}
	if msg := ValidateCell(col.Kind, val, col); msg != "" {
		v.a.s.Toast(msg, shell.ToastError)
		return
	}
	if row < len(v.r.Rows) && sameJSON(val, v.r.Rows[row][e.Col]) {
		val = ToCellValue(v.r.Rows[row][e.Col])
	}
	v.setEdits(SetCell(v.r, v.edits, row, e.Col, val))
}

func (v *resultsView) Layout(gtx C) D {
	a := v.a
	if v.pending {
		v.pending = false
		v.g.Select(grid.Cell{Row: len(v.order) + len(v.edits.Inserted) - 1}, false)
		v.focusGrid = true
	}
	if v.focusGrid {
		v.focusGrid = false
		v.g.Focus(gtx)
	}
	if v.focusSearch {
		v.focusSearch = false
		v.search.Focus(gtx)
	}
	// Keys the grid leaves: Mod+F (the search box), Mod+Backspace (delete).
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &v.g, Name: "F", Required: key.ModShortcut},
			key.Filter{Focus: &v.g, Name: key.NameDeleteBackward, Required: key.ModShortcut})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			switch e.Name {
			case "F":
				v.focusSearch = true
				a.s.Invalidate()
			case key.NameDeleteBackward:
				if row, ok := v.selectedRow(); ok && v.editable() {
					v.setEdits(ToggleDelete(v.r, v.edits, row))
				}
			}
		}
	}
	if keys, ok := v.g.Sorted(); ok {
		v.view.Sort = keys
		v.reorder()
	}
	if e, ok := v.g.Edited(); ok {
		v.commitEdit(e)
	}
	if _, ok := v.g.Copied(); ok {
		a.s.Toast("Copied cell", shell.ToastInfo)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(v.bar),
		layout.Flexed(1, func(gtx C) D {
			props := grid.Props{Columns: v.columns(), Source: source{v}, Version: v.version, ExternalSort: true,
				ExtraMenu: v.cellMenu, HeaderMenu: func(col int) []controls.Entry { return HeaderMenu(v.view, col, v.menuActions()) },
				Empty: "No rows"}
			if len(v.order) == 0 && len(v.r.Rows) > 0 {
				props.Empty = "No rows match the filters."
			}
			if v.editable() {
				props.Editable = func(pos, col int) bool {
					t := v.ability.Columns[col]
					return t != nil && t.Editable && !v.edits.Deleted[v.rowAt(pos)]
				}
				props.CellFlags = func(pos, col int) grid.CellFlag {
					if IsCellChanged(v.r, v.edits, v.rowAt(pos), col) {
						return grid.CellEdited
					}
					return 0
				}
				props.RowFlags = func(pos int) grid.RowFlag {
					row := v.rowAt(pos)
					var f grid.RowFlag
					if row >= len(v.r.Rows) {
						f |= grid.RowInserted
					}
					if v.edits.Deleted[row] {
						f |= grid.RowDeleted
					}
					return f
				}
			}
			return v.g.Layout(gtx, a.kit, props)
		}))
}

// bar is the result summary: counts, the statement, the filter status, the
// search box, the edit actions and the copies.
func (v *resultsView) bar(gtx C) D {
	a := v.a
	k := a.kit
	if v.search.Changed() {
		v.view.Search = v.search.Text()
		v.g.Sel = grid.Selection{}
		v.reorder()
	}
	if v.search.Cancelled() {
		v.setView(GridView{Sort: v.view.Sort, Filters: v.view.Filters})
		v.focusGrid = true
	}
	if _, ok := v.search.Submitted(); ok {
		v.focusGrid = true
		if !v.g.Sel.Has && len(v.order) > 0 {
			v.g.Select(grid.Cell{}, false)
		}
	}
	if v.clearFilters.Clicked() {
		v.setView(v.view.ClearFilters())
	}
	if v.tsv.Clicked() {
		v.copy(v.toTSV(), "as TSV")
	}
	if v.jsonBtn.Clicked() {
		v.copy(v.toJSON(), "as JSON")
	}
	selRow, hasSel := v.selectedRow()
	if v.addRow.Clicked() && v.editable() {
		v.setEdits(AddRow(v.edits))
		v.pending = true
		a.s.Invalidate()
	}
	if v.delRow.Clicked() && hasSel && v.editable() {
		v.setEdits(ToggleDelete(v.r, v.edits, selRow))
	}
	count := ChangeCount(v.edits)
	if v.revert.Clicked() && count > 0 {
		a.s.Confirm("Discard "+plural(count, "staged change")+"?", "Revert", func(ok bool) {
			if ok {
				v.setEdits(StagedEdits{})
			}
		})
	}
	if v.submit.Clicked() && count > 0 {
		v.openSubmit()
	}
	muted := controls.TextStyle{Size: 12, Color: k.C("--fg-muted")}
	sp := layout.Rigid(layout.Spacer{Width: 8}.Layout)
	btn := func(b *controls.Button, label string, variant controls.Variant, disabled bool, tip string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			if tip != "" && b.Hovered() {
				a.s.Tooltip(tip)
			}
			return b.Layout(gtx, k, controls.ButtonProps{Label: label, Variant: variant, Size: controls.SM, Disabled: disabled})
		})
	}
	kids := []layout.FlexChild{
		layout.Rigid(func(gtx C) D { return k.Text(gtx, summary(v.r), controls.TextStyle{Size: 12}) }),
		sp,
		layout.Flexed(1, func(gtx C) D {
			st := muted
			st.Mono = true
			return k.Text(gtx, Abbreviate(v.sql), st)
		}),
	}
	if v.view.IsFiltered() {
		kids = append(kids, sp, layout.Rigid(func(gtx C) D {
			return k.Text(gtx, groupDigits(len(v.order))+" of "+groupDigits(len(v.r.Rows))+" shown", muted)
		}), btn(&v.clearFilters, "Clear filters", controls.Ghost, false, "Rows hidden by local filters (the query wasn't re-run)"))
	}
	kids = append(kids, sp, layout.Rigid(func(gtx C) D {
		gtx.Constraints.Max.X = gtx.Dp(180)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return v.search.Layout(gtx, k, controls.InputProps{Size: controls.SM, Placeholder: "Filter rows…"})
	}))
	if v.editable() {
		t := v.target
		kids = append(kids, sp, layout.Rigid(func(gtx C) D {
			d := k.Text(gtx, "✎ "+t.Table, controls.TextStyle{Size: 12, Color: k.C("--accent")})
			return d
		}), btn(&v.addRow, "+ Row", controls.Ghost, false, "Add a row"))
		del := "− Row"
		if hasSel && v.edits.Deleted[selRow] {
			del = "Restore Row"
		}
		kids = append(kids, btn(&v.delRow, del, controls.Ghost, !hasSel, "Delete the selected row ("+a.s.FormatKeys("Mod+Backspace")+")"))
		if count > 0 {
			kids = append(kids, sp, layout.Rigid(func(gtx C) D {
				return k.Text(gtx, plural(count, "change"), controls.TextStyle{Size: 12, Color: k.C("--warn")})
			}), btn(&v.revert, "Revert", controls.Ghost, false, ""), btn(&v.submit, "Submit…", controls.Primary, false, ""))
		}
	} else if b := v.blocked(); b != "" {
		kids = append(kids, sp, layout.Rigid(func(gtx C) D {
			d := k.Text(gtx, "read-only", muted)
			hoverTip(gtx, a, &v.blockedTag, d.Size, "Rows can’t be edited: "+b)
			return d
		}))
	}
	kids = append(kids, sp, btn(&v.tsv, "Copy TSV", controls.Ghost, false, ""), btn(&v.jsonBtn, "Copy JSON", controls.Ghost, false, ""))
	return layout.Inset{Left: 8, Right: 6, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	})
}

// ---- the column filter (results/ColumnFilter.tsx), in a modal ----

const maxFilterList = 1000

type filterDialog struct {
	v      *resultsView
	col    int
	values []DistinctValue
	cut    bool
	query  controls.Input
	all    controls.Button
	none   controls.Button
	clear  controls.Button
	checks map[string]*controls.Checkbox
	list   layout.List
	focus  bool
}

func (v *resultsView) openFilter(col int) {
	all := DistinctValues(v.r.Rows, col, v.view, maxFilterList+1)
	f := &filterDialog{v: v, col: col, values: all, checks: map[string]*controls.Checkbox{}}
	if len(all) > maxFilterList {
		f.values, f.cut = all[:maxFilterList], true
	}
	f.list.Axis = layout.Vertical
	v.filterClose = v.a.s.OpenModal(shell.Modal{Title: "Filter " + v.r.Columns[col].Name + " (local)", Width: 320, Content: f.layout})
}

func (f *filterDialog) layout(gtx C) D {
	v, k := f.v, f.v.a.kit
	if !f.focus {
		f.focus = true
		f.query.Focus(gtx)
	}
	needle := strings.ToLower(strings.TrimSpace(f.query.Text()))
	var visible []DistinctValue
	for _, d := range f.values {
		if needle == "" || strings.Contains(strings.ToLower(d.Label), needle) {
			visible = append(visible, d)
		}
	}
	cur, has := v.view.Filters[f.col]
	var filter *ColumnFilter
	if has {
		filter = &cur
	}
	selectVisible := func() {
		if needle == "" {
			v.setView(v.view.SetFilter(f.col, nil))
			return
		}
		keys := make([]string, len(visible))
		for i, d := range visible {
			keys[i] = d.Key
		}
		v.setView(v.view.SetFilter(f.col, &ColumnFilter{In: true, Keys: keys}))
	}
	if _, ok := f.query.Submitted(); ok {
		selectVisible()
	}
	if f.all.Clicked() {
		selectVisible()
	}
	if f.none.Clicked() {
		v.setView(v.view.SetFilter(f.col, &ColumnFilter{In: true}))
	}
	if f.clear.Clicked() {
		v.setView(v.view.SetFilter(f.col, nil))
	}
	allLabel := "Select all"
	if needle != "" {
		allLabel = "Only matching"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return f.query.Layout(gtx, k, controls.InputProps{Size: controls.SM, Placeholder: "Search values…"})
		}),
		layout.Rigid(func(gtx C) D {
			kids := []layout.FlexChild{
				layout.Rigid(func(gtx C) D {
					return f.all.Layout(gtx, k, controls.ButtonProps{Label: allLabel, Variant: controls.Ghost, Size: controls.SM})
				}),
				layout.Rigid(func(gtx C) D {
					return f.none.Layout(gtx, k, controls.ButtonProps{Label: "Select none", Variant: controls.Ghost, Size: controls.SM})
				}),
				layout.Flexed(1, layout.Spacer{}.Layout),
			}
			if filter != nil {
				kids = append(kids, layout.Rigid(func(gtx C) D {
					return f.clear.Layout(gtx, k, controls.ButtonProps{Label: "Clear", Variant: controls.Ghost, Size: controls.SM})
				}))
			}
			return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...) })
		}),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(320))
			if len(visible) == 0 {
				return k.Text(gtx, "No values", controls.TextStyle{Size: 12, Color: k.C("--fg-muted")})
			}
			return f.list.Layout(gtx, len(visible), func(gtx C, i int) D {
				d := visible[i]
				cb := f.checks[d.Key]
				if cb == nil {
					cb = &controls.Checkbox{}
					f.checks[d.Key] = cb
				}
				cb.Checked = IsKeyShown(filter, d.Key)
				if cb.Changed() {
					// Ticking keeps the filter's kind (ColumnFilter.tsx toggle).
					var keys []string
					in := false
					if filter != nil {
						keys, in = append([]string(nil), filter.Keys...), filter.In
					}
					found := -1
					for j, kk := range keys {
						if kk == d.Key {
							found = j
						}
					}
					if found >= 0 {
						keys = append(keys[:found], keys[found+1:]...)
					} else {
						keys = append(keys, d.Key)
					}
					v.setView(v.view.SetFilter(f.col, &ColumnFilter{In: in, Keys: keys}))
				}
				col := "--fg"
				if IsNullKey(d.Key) || d.Key == "" {
					col = "--fg-muted"
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return cb.Layout(gtx, k, controls.CheckboxProps{}) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Flexed(1, func(gtx C) D { return k.Text(gtx, d.Label, controls.TextStyle{Size: 12, Color: k.C(col)}) }),
					layout.Rigid(func(gtx C) D {
						return k.Text(gtx, groupDigits(d.Count), controls.TextStyle{Size: 12, Color: k.C("--fg-faint")})
					}))
			})
		}),
		layout.Rigid(func(gtx C) D {
			if !f.cut {
				return D{}
			}
			return k.Text(gtx, "Showing the 1000 most frequent values", controls.TextStyle{Size: 12, Color: k.C("--fg-muted")})
		}))
}

// ---- Submit (EditableResults.tsx SubmitDialog) ----

type submitDialog struct {
	v                   *resultsView
	sql                 string
	close               func()
	copyBtn, cancel, ok controls.Button
	busy                bool
	err                 string
}

func (v *resultsView) openSubmit() {
	if v.target == nil {
		return
	}
	batch, err := BuildBatch(v.r, v.target, v.edits)
	if err != nil {
		v.a.fail(err)
		return
	}
	connID, database := v.connID, v.database
	shell.Go(v.a.s, func() (string, error) { return v.a.b.PreviewEdits(connID, database, batch) }, func(sql string, err error) {
		if err != nil {
			v.a.fail(err)
			return
		}
		d := &submitDialog{v: v, sql: sql}
		v.submitDlg = d
		d.close = v.a.s.OpenModal(shell.Modal{Title: "Submit changes to " + v.target.Schema + "." + v.target.Table, Width: 640,
			Content: d.layout, OnClose: func() { v.submitDlg = nil }})
	})
}

func (d *submitDialog) apply() {
	v := d.v
	batch, err := BuildBatch(v.r, v.target, v.edits)
	if err != nil {
		d.err = err.Error()
		return
	}
	d.busy, d.err = true, ""
	connID, database := v.connID, v.database
	shell.Go(v.a.s, func() (*db.EditResult, error) { return v.a.b.ApplyEdits(connID, database, batch) }, func(res *db.EditResult, err error) {
		if err != nil {
			d.err, d.busy = err.Error(), false
			return
		}
		d.close()
		v.submitDlg = nil
		v.setEdits(StagedEdits{})
		v.a.s.Toast("Applied "+plural(res.Statements, "statement")+" ("+plural(int(res.Affected), "row")+")", shell.ToastInfo)
		v.c.run(v.sql) // the console re-runs its query
	})
}

func (d *submitDialog) layout(gtx C) D {
	v := d.v
	k := v.a.kit
	if d.copyBtn.Clicked() {
		v.a.s.CopyText(d.sql)
		v.a.s.Toast("Copied SQL", shell.ToastInfo)
	}
	if d.cancel.Clicked() {
		d.close()
		v.submitDlg = nil
		return D{}
	}
	if d.ok.Clicked() && !d.busy {
		d.apply()
	}
	label := "Apply"
	if d.busy {
		label = "Applying…"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return shell.Card(gtx, k.C("--bg-editor"), k.C("--border"), func(gtx C) D {
				return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
					gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(360))
					return k.Text(gtx, d.sql, controls.TextStyle{Size: 12, Mono: true, Wrap: true})
				})
			})
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			return k.Text(gtx, "Runs in one transaction; values are sent as bind parameters (inlined above only for reading). An UPDATE or DELETE that doesn’t hit exactly one row rolls everything back.",
				controls.TextStyle{Size: 12, Wrap: true, Color: k.C("--fg-muted")})
		}),
		layout.Rigid(func(gtx C) D {
			if d.err == "" {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				return k.Text(gtx, d.err, controls.TextStyle{Size: 12, Wrap: true, Color: k.C("--danger")})
			})
		}),
		layout.Rigid(layout.Spacer{Height: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return d.copyBtn.Layout(gtx, k, controls.ButtonProps{Label: "Copy SQL", Variant: controls.Ghost, Size: controls.SM})
				}),
				layout.Flexed(1, layout.Spacer{}.Layout),
				layout.Rigid(func(gtx C) D {
					return d.cancel.Layout(gtx, k, controls.ButtonProps{Label: "Cancel", Variant: controls.Plain, Size: controls.SM})
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					return d.ok.Layout(gtx, k, controls.ButtonProps{Label: label, Variant: controls.Primary, Size: controls.SM, Disabled: d.busy})
				}))
		}))
}

// ---- helpers ----

func imageRect(w, h int) image.Rectangle { return image.Rectangle{Max: image.Pt(w, h)} }
func imagePt(w, h int) image.Point       { return image.Pt(w, h) }
