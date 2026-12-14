package database

import (
	"image"
	"strings"
	"time"

	"gioui.org/gesture"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The query history (console/QueryHistory.tsx): the connection's executed
// statements, newest first, filtered in Go. Enter inserts into the editor,
// Mod+Enter runs, Mod+C copies.

const (
	historyLimit = 300
)

// historyDebounce is FILTER_DEBOUNCE_MS.
var historyDebounce = 80 * time.Millisecond

type historyRow struct {
	click         gesture.Click
	ins, run, cpy controls.Button
}

type historyDlg struct {
	c     *console
	conn  db.Connection
	close func()

	query    controls.Input
	all      controls.Checkbox
	clearBtn controls.Button
	list     widget.List
	rows     map[int64]*historyRow

	entries []db.HistoryEntry
	loaded  bool
	err     string
	cursor  int
	seq     int
	timer   *time.Timer
	focus   bool
}

func openHistory(c *console, conn db.Connection) {
	h := &historyDlg{c: c, conn: conn, rows: map[int64]*historyRow{}}
	h.list.Axis = layout.Vertical
	c.historyOpen = true
	h.close = c.a.s.OpenModal(shell.Modal{Width: 720, Content: h.layout, OnClose: h.closed})
	h.load(0)
}

func (h *historyDlg) closed() {
	h.c.historyOpen = false
	h.c.ed.Focus()
}

func (h *historyDlg) dismiss() {
	h.close()
	h.c.historyOpen = false
}

// load asks for the entries after delay (the filter is debounced).
func (h *historyDlg) load(delay time.Duration) {
	h.seq++
	seq := h.seq
	connID := h.conn.ID
	f := db.HistoryFilter{Database: h.c.sc.Database, AllDatabases: h.all.Checked, Filter: h.query.Text(), Limit: historyLimit}
	a := h.c.a
	do := func() {
		shell.Go(a.s, func() ([]db.HistoryEntry, error) { return a.b.QueryHistory(connID, f) }, func(list []db.HistoryEntry, err error) {
			if seq != h.seq {
				return
			}
			if err != nil {
				h.err = err.Error()
				return
			}
			h.entries, h.err, h.loaded, h.cursor = list, "", true, 0
		})
	}
	if h.timer != nil {
		h.timer.Stop()
	}
	if delay == 0 {
		do()
		return
	}
	h.timer = time.AfterFunc(delay, func() { a.s.Post(do) })
}

func canRun(e db.HistoryEntry) bool { return e.Kind != "edit" }

func (h *historyDlg) insert(e db.HistoryEntry) {
	h.dismiss()
	h.c.insertSQL(e.SQL)
}

// rerun runs an entry again: a query, or its EXPLAIN (QueryPanel.tsx rerun).
func (h *historyDlg) rerun(e db.HistoryEntry) {
	h.dismiss()
	if e.Kind == "explain" || e.Kind == "explain-analyze" {
		h.c.explain(e.SQL, e.Kind == "explain-analyze")
		return
	}
	h.c.run(e.SQL)
}

func (h *historyDlg) copy(e db.HistoryEntry) {
	h.c.a.s.CopyText(e.SQL)
	h.c.a.s.Toast("Copied SQL", shell.ToastInfo)
}

func (h *historyDlg) clear() {
	a := h.c.a
	connID := h.conn.ID
	a.s.Confirm("Clear the query history of "+h.conn.Name+"?", "Clear History", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.ClearQueryHistory(connID) }, func(_ struct{}, err error) {
			if err != nil {
				a.fail(err)
				return
			}
			h.load(0)
		})
	})
}

func (h *historyDlg) layout(gtx C) D {
	a := h.c.a
	k := a.kit
	if !h.focus {
		h.focus = true
		h.query.Focus(gtx)
	}
	tag := h.query.Tag()
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: tag, Name: key.NameUpArrow}, key.Filter{Focus: tag, Name: key.NameDownArrow},
			key.Filter{Focus: tag, Name: "N", Required: key.ModCtrl}, key.Filter{Focus: tag, Name: "P", Required: key.ModCtrl},
			key.Filter{Focus: tag, Name: key.NameReturn, Required: key.ModShortcut},
			key.Filter{Focus: tag, Name: key.NameEnter, Required: key.ModShortcut},
			key.Filter{Focus: tag, Name: "C", Required: key.ModShortcut})
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		n := len(h.entries)
		switch e.Name {
		case key.NameDownArrow, "N":
			h.cursor = min(h.cursor+1, n-1)
		case key.NameUpArrow, "P":
			h.cursor = max(h.cursor-1, 0)
		case key.NameReturn, key.NameEnter:
			if h.cursor < n && canRun(h.entries[h.cursor]) {
				h.rerun(h.entries[h.cursor])
				return D{}
			}
		case "C":
			if s, t := h.query.Selection(); s == t && h.cursor < n {
				h.copy(h.entries[h.cursor])
			}
		}
		h.list.ScrollTo(max(h.cursor-3, 0))
	}
	if _, ok := h.query.Submitted(); ok && h.cursor < len(h.entries) {
		h.insert(h.entries[h.cursor])
		return D{}
	}
	if h.query.Changed() {
		h.load(historyDebounce)
	}
	if h.all.Changed() {
		h.load(0)
	}
	if h.clearBtn.Clicked() {
		h.clear()
	}
	now := time.Now().UnixMilli()
	muted := controls.TextStyle{Size: 12, Color: k.C("--fg-muted")}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return h.query.Layout(gtx, k, controls.InputProps{Size: controls.SM, Icon: "search", Placeholder: "Filter history of " + h.conn.Name + "…"})
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(func(gtx C) D { return h.all.Layout(gtx, k, controls.CheckboxProps{Label: "All databases"}) }))
		}),
		layout.Rigid(layout.Spacer{Height: 6}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(420))
			gtx.Constraints.Min.Y = 0
			switch {
			case h.err != "":
				return k.Text(gtx, h.err, controls.TextStyle{Size: 13, Wrap: true, Color: k.C("--danger")})
			case h.loaded && len(h.entries) == 0:
				t := "No statements run yet"
				if h.query.Text() != "" {
					t = "No matching statements"
				}
				return layout.UniformInset(12).Layout(gtx, func(gtx C) D { return k.Text(gtx, t, muted) })
			}
			return material.List(a.s.Mat, &h.list).Layout(gtx, len(h.entries), func(gtx C, i int) D { return h.row(gtx, i, now) })
		}),
		layout.Rigid(layout.Spacer{Height: 6}.Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return k.Text(gtx, "↵ insert · "+a.s.FormatKeys("Mod+Enter")+" run · "+a.s.FormatKeys("Mod+C")+" copy", muted)
				}),
				layout.Rigid(func(gtx C) D {
					return h.clearBtn.Layout(gtx, k, controls.ButtonProps{Label: "Clear History…", Variant: controls.Ghost, Size: controls.SM})
				}))
		}))
}

func (h *historyDlg) row(gtx C, i int, now int64) D {
	a := h.c.a
	k := a.kit
	e := h.entries[i]
	r := h.rows[e.ID]
	if r == nil {
		r = &historyRow{}
		h.rows[e.ID] = r
	}
	for {
		ev, ok := r.click.Update(gtx.Source)
		if !ok {
			break
		}
		if ev.Kind == gesture.KindClick {
			h.cursor = i
			if ev.NumClicks >= 2 {
				h.insert(e)
				return D{}
			}
		}
	}
	if r.ins.Clicked() {
		h.insert(e)
		return D{}
	}
	if r.run.Clicked() && canRun(e) {
		h.rerun(e)
		return D{}
	}
	if r.cpy.Clicked() {
		h.copy(e)
	}
	if r.click.Hovered() {
		h.cursor = i
	}
	meta := []string{RelativeTime(e.At, now), FormatDuration(e.DurationMs)}
	if e.Error == "" && e.Kind != "explain" && e.Kind != "explain-analyze" {
		meta = append(meta, groupDigits(int(e.Rows))+" rows")
	}
	if h.all.Checked {
		d := e.Database
		if d == "" {
			d = "default"
		}
		meta = append(meta, d)
	}
	if e.Truncated {
		meta = append(meta, "truncated")
	}
	fg := "--fg"
	if e.Error != "" {
		fg = "--fg-muted"
	}
	badge := HistoryKindLabel(e.Kind, string(h.conn.Driver))
	m := shell.Record(gtx, func(gtx C) D {
		return layout.Inset{Left: 8, Right: 6, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if badge == "" {
						return D{}
					}
					return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D { return drawBadge(gtx, k, badge, k.C("--accent")) })
				}),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return k.Text(gtx, SQLPreview(e.SQL, 200), controls.TextStyle{Size: 12, Mono: true, Color: k.C(fg)})
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Flex{}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									return k.Text(gtx, strings.Join(meta, " · "), controls.TextStyle{Size: 11, Color: k.C("--fg-faint")})
								}),
								layout.Flexed(1, func(gtx C) D {
									if e.Error == "" {
										return D{}
									}
									return k.Text(gtx, " · "+e.Error, controls.TextStyle{Size: 11, Color: k.C("--danger")})
								}))
						}))
				}),
				layout.Rigid(func(gtx C) D {
					if i != h.cursor {
						return D{}
					}
					btn := func(b *controls.Button, l string) layout.FlexChild {
						return layout.Rigid(func(gtx C) D {
							return b.Layout(gtx, k, controls.ButtonProps{Label: l, Variant: controls.Ghost, Size: controls.SM})
						})
					}
					kids := []layout.FlexChild{btn(&r.ins, "Insert")}
					if canRun(e) {
						kids = append(kids, btn(&r.run, "Run"))
					}
					kids = append(kids, btn(&r.cpy, "Copy"))
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
				}))
		})
	})
	if i == h.cursor {
		shell.FillRRect(gtx, a.s.Color("--bg-active"), image.Rectangle{Max: m.Dims.Size}, gtx.Dp(4))
	}
	func() {
		defer clip.Rect(image.Rectangle{Max: m.Dims.Size}).Push(gtx.Ops).Pop()
		r.click.Add(gtx.Ops)
	}()
	m.Call.Add(gtx.Ops)
	if r.click.Hovered() && len(e.SQL) > 0 {
		t := e.SQL
		if len([]rune(t)) > 2000 {
			t = string([]rune(t)[:2000]) + "…"
		}
		a.s.Tooltip(t)
	}
	return m.Dims
}
