package main

import (
	"fmt"
	"image"

	"gioui.org/layout"

	"flint/nativeui/widgets/controls"
	"flint/nativeui/widgets/grid"
)

const gridRows = 100_000

// overlay is a data source with staged edits on top, as the DB editor has.
type overlay struct {
	base  grid.Table
	edits map[[2]int]*string // nil value: NULL
}

func (o *overlay) Rows() int { return o.base.Rows() }
func (o *overlay) Cell(r, c int) grid.Value {
	if v, ok := o.edits[[2]int{r, c}]; ok {
		if v == nil {
			return grid.Value{Null: true}
		}
		return grid.Value{Text: *v}
	}
	return o.base.Cell(r, c)
}

type gridScene struct {
	g      grid.Grid
	src    *overlay
	cols   []grid.Column
	status string
}

func newGridScene() *gridScene {
	data := make([][]any, gridRows)
	names := []string{"Ada", "Grace", "Linus", "Margaret", "Dennis", "Barbara", "Ken", "Edsger", "Donald", "Frances"}
	for i := range data {
		var note any
		if i%7 != 0 {
			note = fmt.Sprintf("note %d", i%113)
		}
		data[i] = []any{
			i + 1,
			fmt.Sprintf("%s %c.", names[(i*31)%len(names)], 'A'+rune(i%26)),
			fmt.Sprintf("user%d@example.com", i),
			fmt.Sprintf("2026-%02d-%02d 09:%02d:00", i%12+1, i%28+1, i%60),
			float64((i*7919)%100000) / 100,
			i%3 != 0,
			map[string]any{"plan": []string{"free", "pro", "team"}[i%3], "seats": i % 9},
			note,
		}
	}
	return &gridScene{
		src: &overlay{base: grid.Table{Data: data}, edits: map[[2]int]*string{}},
		cols: []grid.Column{
			{Name: "id", Type: "int4", PrimaryKey: true, ReadOnly: true, Right: true},
			{Name: "name", Type: "text"},
			{Name: "email", Type: "varchar(120)"},
			{Name: "created_at", Type: "timestamp"},
			{Name: "score", Type: "numeric", Right: true},
			{Name: "active", Type: "bool"},
			{Name: "meta", Type: "jsonb"},
			{Name: "note", Type: "text"},
		},
		status: "Click a cell, drag to select a range, Ctrl+C copies TSV. Enter edits. Drag a column edge to resize; click a header to sort.",
	}
}

func (s *gridScene) layout(gtx C, k *controls.Kit) D {
	if e, ok := s.g.Edited(); ok {
		if e.Null {
			s.src.edits[[2]int{e.Row, e.Col}] = nil
		} else {
			t := e.Text
			s.src.edits[[2]int{e.Row, e.Col}] = &t
		}
		s.status = fmt.Sprintf("Staged edit: row %d, %s", e.Row+1, s.cols[e.Col].Name)
	}
	if t, ok := s.g.Copied(); ok {
		s.status = fmt.Sprintf("Copied %d characters", len(t))
	}
	if keys, ok := s.g.Sorted(); ok {
		s.status = fmt.Sprintf("Sorted by %d key(s), local", len(keys))
	}
	h := gtx.Constraints.Max.Y - gtx.Dp(70)
	return vcol(gtx, 10,
		func(gtx C) D {
			return hrowAlign(gtx, layout.Middle, 12,
				func(gtx C) D {
					return k.Text(gtx, fmt.Sprintf("%d rows", gridRows), controls.TextStyle{Size: 13, Weight: 600})
				},
				func(gtx C) D { return k.Text(gtx, s.status, controls.TextStyle{Size: 12, Color: k.C("--fg-muted")}) },
			)
		},
		func(gtx C) D {
			gtx.Constraints.Max.Y = h
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, h)
			return s.g.Layout(gtx, k, grid.Props{
				Columns: s.cols, Source: s.src, Version: 1,
				Editable: func(row, col int) bool { return col != 0 },
				CellFlags: func(row, col int) grid.CellFlag {
					if _, ok := s.src.edits[[2]int{row, col}]; ok {
						return grid.CellEdited
					}
					return 0
				},
			})
		},
	)
}
