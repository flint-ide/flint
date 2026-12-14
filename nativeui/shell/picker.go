package shell

import (
	"image"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// A picker is the palette-shaped list over the window (the web UI's Modal
// with PaletteSearch and a quick-list): a query field and the rows its
// source gives for the query. The command palette (⇧⌘P), Go to File (⌘P,
// the search area's), Recent Folders (⌘O) and other "choose one" lists are
// pickers. Up/Down (Ctrl+P/Ctrl+N) move, Return picks, Escape or a click
// outside closes.

// PickItem is a row of a picker.
type PickItem struct {
	// Label is the main text; Positions are its runes drawn bold (matched).
	Label     string
	Positions []int
	// Detail is muted text after the label (a category, a folder).
	Detail string
	// Keys is a shortcut shown at the end (unformatted, "Mod+S").
	Keys string
	// Separated draws a line above the row (after the recently used).
	Separated bool
	// Run runs on the UI goroutine once the picker closed.
	Run func()
}

// Picker says what a picker lists.
type Picker struct {
	// Placeholder is the query field's hint ("Find action…").
	Placeholder string
	// Empty is shown when there is no row ("No matching actions").
	Empty string
	// Query gives the rows for a query. It is called on the UI goroutine
	// when the picker opens and whenever the query changes; reply may be
	// called then or later from the UI goroutine (after Shell.Go), and a
	// reply for a query that is no longer the current one is dropped.
	Query func(query string, reply func([]PickItem))
}

type pickerState struct {
	spec   Picker
	query  widget.Editor
	last   string
	seq    int
	items  []PickItem
	sel    int
	list   widget.List
	clicks []widget.Clickable
	focus  bool
}

// OpenPicker shows a picker (replacing one that is open).
func (s *Shell) OpenPicker(p Picker) {
	st := &pickerState{spec: p, focus: true}
	st.query.SingleLine, st.query.Submit = true, true
	st.list.Axis = layout.Vertical
	s.picker = st
	s.ask(st, "")
	s.Invalidate()
}

// ClosePicker closes the open picker.
func (s *Shell) ClosePicker() { s.picker = nil }

// PickerOpen reports whether a picker is open.
func (s *Shell) PickerOpen() bool { return s.picker != nil }

func (s *Shell) ask(st *pickerState, q string) {
	st.last = q
	st.seq++
	seq := st.seq
	if st.spec.Query == nil {
		return
	}
	st.spec.Query(q, func(items []PickItem) {
		if s.picker != st || st.seq != seq {
			return // stale
		}
		st.items, st.sel = items, 0
		s.Invalidate()
	})
}

func (st *pickerState) move(d int) {
	if len(st.items) == 0 {
		st.sel = 0
		return
	}
	st.sel = min(max(st.sel+d, 0), len(st.items)-1)
}

func (s *Shell) pick(st *pickerState, i int) {
	if i < 0 || i >= len(st.items) {
		return
	}
	run := st.items[i].Run
	s.picker = nil
	if run != nil {
		run()
	}
}

func (s *Shell) layoutPicker(gtx C) {
	st := s.picker
	if st.focus {
		st.focus = false
		gtx.Execute(key.FocusCmd{Tag: &st.query})
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &st.query, Name: key.NameEscape},
			key.Filter{Focus: &st.query, Name: key.NameUpArrow},
			key.Filter{Focus: &st.query, Name: key.NameDownArrow},
			key.Filter{Focus: &st.query, Name: "N", Required: key.ModCtrl},
			key.Filter{Focus: &st.query, Name: "P", Required: key.ModCtrl},
			// Tab would move the focus to the window behind.
			key.Filter{Focus: &st.query, Name: key.NameTab, Optional: key.ModShift},
		)
		if !ok {
			break
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			s.picker = nil
			return
		case key.NameUpArrow, "P":
			st.move(-1)
		case key.NameDownArrow, "N":
			st.move(1)
		}
	}
	for {
		ev, ok := st.query.Update(gtx)
		if !ok {
			break
		}
		if _, submit := ev.(widget.SubmitEvent); submit {
			s.pick(st, st.sel)
			return
		}
	}
	if q := st.query.Text(); q != st.last {
		s.ask(st, q)
		if s.picker != st {
			return
		}
	}
	if len(st.clicks) < len(st.items) {
		st.clicks = make([]widget.Clickable, len(st.items))
	}
	for i := range st.items {
		if st.clicks[i].Clicked(gtx) {
			s.pick(st, i)
			return
		}
	}
	if Scrim(gtx, st) {
		s.picker = nil
		return
	}
	layout.N.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X*92/100, gtx.Dp(640))
		gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y/2+gtx.Dp(60), gtx.Constraints.Max.Y-gtx.Dp(96))
		return layout.Inset{Top: dp(56)}.Layout(gtx, func(gtx C) D {
			rec := Record(gtx, func(gtx C) D {
				return Card(gtx, s.Color("--bg-raised"), s.Color("--border"), func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.UniformInset(dp(10)).Layout(gtx, func(gtx C) D {
								e := material.Editor(s.Mat, &st.query, st.spec.Placeholder)
								e.Color = s.Color("--fg")
								e.HintColor = s.Color("--fg-faint")
								return e.Layout(gtx)
							})
						}),
						layout.Rigid(func(gtx C) D {
							Fill(gtx, s.Color("--border"), image.Rect(0, 0, gtx.Constraints.Max.X, 1))
							return D{Size: image.Pt(gtx.Constraints.Max.X, 1)}
						}),
						layout.Flexed(1, func(gtx C) D {
							return layout.UniformInset(dp(4)).Layout(gtx, func(gtx C) D {
								if len(st.items) == 0 {
									empty := st.spec.Empty
									if empty == "" {
										empty = "Nothing found"
									}
									return layout.UniformInset(dp(6)).Layout(gtx, func(gtx C) D { return s.Label(gtx, empty, "--fg-muted") })
								}
								if st.list.Position.First > st.sel || st.list.Position.First+st.list.Position.Count <= st.sel {
									st.list.ScrollTo(st.sel)
								}
								return material.List(s.Mat, &st.list).Layout(gtx, len(st.items), func(gtx C, i int) D {
									return s.pickRow(gtx, st, i)
								})
							})
						}),
					)
				})
			})
			// The card takes the clicks between its rows.
			area := clip.Rect{Max: rec.Dims.Size}.Push(gtx.Ops)
			BlockPointer(gtx, &st.items)
			area.Pop()
			rec.Call.Add(gtx.Ops)
			return rec.Dims
		})
	})
}

func (s *Shell) pickRow(gtx C, st *pickerState, i int) D {
	it := st.items[i]
	if st.clicks[i].Hovered() {
		st.sel = i
	}
	return st.clicks[i].Layout(gtx, func(gtx C) D {
		r := Record(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			var top unit.Dp
			if it.Separated {
				top = 5
			}
			d := layout.Inset{Top: dp(4) + top, Bottom: dp(4), Left: dp(10), Right: dp(10)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return s.highlighted(gtx, it.Label, it.Positions) }),
					layout.Rigid(func(gtx C) D {
						if it.Detail == "" {
							return D{}
						}
						return layout.Inset{Left: dp(10)}.Layout(gtx, func(gtx C) D { return s.Caption(gtx, it.Detail, "--fg-muted") })
					}),
					layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
					layout.Rigid(func(gtx C) D {
						if it.Keys == "" {
							return D{}
						}
						return layout.Inset{Left: dp(10)}.Layout(gtx, func(gtx C) D { return s.Caption(gtx, s.FormatKeys(it.Keys), "--fg-muted") })
					}),
				)
			})
			if it.Separated {
				y := gtx.Dp(top) / 2
				Fill(gtx, s.Color("--border"), image.Rect(0, y, d.Size.X, y+1))
			}
			return d
		})
		if i == st.sel {
			FillRRect(gtx, s.Color("--bg-active"), image.Rectangle{Min: image.Pt(0, 0), Max: r.Dims.Size}, gtx.Dp(6))
		}
		r.Call.Add(gtx.Ops)
		return r.Dims
	})
}

// highlighted draws text with the runes at positions in bold.
func (s *Shell) highlighted(gtx C, t string, positions []int) D {
	if len(positions) == 0 {
		return s.Label(gtx, t, "--fg")
	}
	bold := map[int]bool{}
	for _, p := range positions {
		bold[p] = true
	}
	var children []layout.FlexChild
	runes := []rune(t)
	for i := 0; i < len(runes); {
		j := i
		for j < len(runes) && bold[j] == bold[i] {
			j++
		}
		part, b := string(runes[i:j]), bold[i]
		children = append(children, layout.Rigid(func(gtx C) D {
			l := material.Body2(s.Mat, part)
			l.Color = s.Color("--fg")
			l.MaxLines = 1
			if b {
				l.Font.Weight = 700
			}
			return l.Layout(gtx)
		}))
		i = j
	}
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, children...)
}
