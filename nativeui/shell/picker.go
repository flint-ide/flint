package shell

import (
	"image"
	"slices"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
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
	// Detail is muted text after the label (a category, a folder);
	// DetailPositions are its runes drawn bold (a matched path).
	Detail          string
	DetailPositions []int
	// Keys is a shortcut shown at the end (unformatted, "Mod+S").
	Keys string
	// Separated draws a line above the row (after the recently used).
	Separated bool
	// Selected makes this row the one selected when the rows arrive (the
	// current branch); the first such row wins, else the first row.
	Selected bool
	// Actions are buttons at the end of the row (delete a branch, remove a
	// worktree, open a terminal there).
	Actions []PickAction
	// Run runs on the UI goroutine once the picker closed.
	Run func()
}

// PickAction is a button of a picker row. One without Icon is an empty
// slot: it keeps the row's other buttons in the same columns as the rows
// around it (a worktree that can't be removed has no ×).
type PickAction struct {
	// Icon is an icon name (IconFor); Tooltip says what it does.
	Icon, Tooltip string
	// KeepOpen leaves the picker open: Run then usually ends with
	// Shell.RefreshPicker. Otherwise the picker closes first.
	KeepOpen bool
	// Run runs on the UI goroutine.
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
	spec    Picker
	keepSel bool // RefreshPicker: a synchronous reply keeps the selection
	query   widget.Editor
	last    string
	seq     int
	items   []PickItem
	sel     int
	list    widget.List
	clicks  []widget.Clickable
	acts    [][]widget.Clickable
	focus   bool
	// moveTag gets the pointer's moves over the card; moved says it moved
	// in this frame: only a move selects the row under the pointer (the
	// web's onMouseMove), not rows changing under a pointer at rest.
	moveTag bool
	moved   bool
	// reveal scrolls the selected row into view in the next frame: set
	// when the keys or new rows change the selection, so that the wheel
	// can scroll away from it.
	reveal bool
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

// RefreshPicker asks the open picker's Query again for the current query
// (after a row action changed what it lists); the selection stays on the
// same row index where it can.
func (s *Shell) RefreshPicker() {
	st := s.picker
	if st == nil {
		return
	}
	sel := st.sel
	st.focus = true
	st.keepSel = true
	s.ask(st, st.query.Text())
	if s.picker == st && st.keepSel && len(st.items) > 0 {
		st.sel = min(sel, len(st.items)-1)
	}
	st.keepSel = false
	s.Invalidate()
}

// PickerItems are the rows the open picker shows (tests).
func (s *Shell) PickerItems() []PickItem {
	if s.picker == nil {
		return nil
	}
	return slices.Clone(s.picker.items)
}

// PickerSelected is the open picker's selected row index (-1 without one).
func (s *Shell) PickerSelected() int {
	if s.picker == nil || len(s.picker.items) == 0 {
		return -1
	}
	return s.picker.sel
}

// SetPickerQuery types q into the open picker (tests, a prefilled query).
func (s *Shell) SetPickerQuery(q string) {
	if st := s.picker; st != nil {
		st.query.SetText(q)
		s.ask(st, q)
	}
}

// PickRow picks row i of the open picker as a click would (tests).
func (s *Shell) PickRow(i int) {
	if st := s.picker; st != nil {
		s.pick(st, i)
	}
}

// PickAction runs action j of row i of the open picker as a click would.
func (s *Shell) PickAction(i, j int) {
	if st := s.picker; st != nil {
		s.runAction(st, i, j)
	}
}

func (s *Shell) runAction(st *pickerState, i, j int) {
	if i < 0 || i >= len(st.items) || j < 0 || j >= len(st.items[i].Actions) {
		return
	}
	act := st.items[i].Actions[j]
	if act.Icon == "" {
		return
	}
	st.sel = i
	if !act.KeepOpen {
		s.picker = nil
	}
	if act.Run != nil {
		act.Run()
	}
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
		sel := 0
		for i, it := range items {
			if it.Selected {
				sel = i
				break
			}
		}
		if st.keepSel {
			sel = min(st.sel, max(len(items)-1, 0))
		}
		st.items, st.sel, st.reveal = items, sel, true
		s.Invalidate()
	})
}

func (st *pickerState) move(d int) {
	if len(st.items) == 0 {
		st.sel = 0
		return
	}
	st.sel = min(max(st.sel+d, 0), len(st.items)-1)
	st.reveal = true
}

// revealSel scrolls the list so that the selected row is whole in view,
// as the first row when it is above, as the last when it is below.
func (st *pickerState) revealSel() {
	p := &st.list.Position
	whole := p.Count
	if p.Offset > 0 {
		whole--
	}
	if p.OffsetLast < 0 {
		whole--
	}
	whole = max(whole, 1)
	firstWhole := p.First
	if p.Offset > 0 {
		firstWhole++
	}
	switch {
	case st.sel < firstWhole:
		st.list.ScrollTo(st.sel)
	case p.Count > 0 && st.sel >= firstWhole+whole:
		st.list.ScrollTo(st.sel - whole + 1)
	}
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
	if len(st.acts) < len(st.items) {
		st.acts = make([][]widget.Clickable, len(st.items))
	}
	for i := range st.items {
		if n := len(st.items[i].Actions); len(st.acts[i]) != n {
			st.acts[i] = make([]widget.Clickable, n)
		}
		for j := range st.acts[i] {
			if st.acts[i][j].Clicked(gtx) {
				s.runAction(st, i, j)
				return
			}
		}
		if st.clicks[i].Clicked(gtx) {
			s.pick(st, i)
			return
		}
	}
	if Scrim(gtx, st) {
		s.picker = nil
		return
	}
	st.moved = false
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &st.moveTag, Kinds: pointer.Move}); !ok {
			break
		}
		st.moved = true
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
								if st.reveal {
									st.reveal = false
									st.revealSel()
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
			area = clip.Rect{Max: rec.Dims.Size}.Push(gtx.Ops)
			pass := pointer.PassOp{}.Push(gtx.Ops)
			event.Op(gtx.Ops, &st.moveTag)
			pass.Pop()
			area.Pop()
			return rec.Dims
		})
	})
}

func (s *Shell) pickRow(gtx C, st *pickerState, i int) D {
	it := st.items[i]
	if st.moved && st.clicks[i].Hovered() {
		st.sel = i
	}
	right := dp(10) + unit.Dp(24*len(it.Actions))
	d := st.clicks[i].Layout(gtx, func(gtx C) D {
		r := Record(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			var top unit.Dp
			if it.Separated {
				top = 5
			}
			d := layout.Inset{Top: dp(4) + top, Bottom: dp(4), Left: dp(10), Right: right}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return s.highlighted(gtx, it.Label, it.Positions) }),
					layout.Rigid(func(gtx C) D {
						if it.Detail == "" {
							return D{}
						}
						return layout.Inset{Left: dp(10)}.Layout(gtx, func(gtx C) D {
							return s.highlightedIn(gtx, it.Detail, it.DetailPositions, "--fg-muted", true)
						})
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
	// The buttons go over the row's own click area, so they get their clicks.
	if len(it.Actions) > 0 {
		g := gtx
		g.Constraints.Min = image.Point{}
		a := Record(g, func(gtx C) D { return s.pickActions(gtx, st, i) })
		at := image.Pt(d.Size.X-gtx.Dp(8)-a.Dims.Size.X, (d.Size.Y-a.Dims.Size.Y)/2)
		if it.Separated {
			at.Y += gtx.Dp(5) / 2
		}
		st2 := op.Offset(at).Push(gtx.Ops)
		a.Call.Add(gtx.Ops)
		st2.Pop()
	}
	return d
}

// pickActions draws a row's action buttons.
func (s *Shell) pickActions(gtx C, st *pickerState, i int) D {
	it := st.items[i]
	if len(it.Actions) == 0 || i >= len(st.acts) || len(st.acts[i]) != len(it.Actions) {
		return D{}
	}
	var children []layout.FlexChild
	for j, act := range it.Actions {
		c := &st.acts[i][j]
		children = append(children, layout.Rigid(func(gtx C) D {
			if act.Icon == "" {
				return D{Size: image.Pt(gtx.Dp(24), gtx.Dp(20))}
			}
			if c.Hovered() && act.Tooltip != "" {
				s.Tooltip(act.Tooltip)
			}
			return layout.Inset{Left: dp(4)}.Layout(gtx, func(gtx C) D {
				return hand.Layout(gtx, c, func(gtx C) D {
					sz := image.Pt(gtx.Dp(20), gtx.Dp(20))
					if c.Hovered() {
						FillRRect(gtx, s.Color("--bg-hover"), image.Rectangle{Max: sz}, gtx.Dp(4))
					}
					defer op.Offset(image.Pt(gtx.Dp(3), gtx.Dp(3))).Push(gtx.Ops).Pop()
					s.DrawIcon(gtx, act.Icon, 14, "--fg-muted")
					return D{Size: sz}
				})
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// highlighted draws text with the runes at positions in bold.
func (s *Shell) highlighted(gtx C, t string, positions []int) D {
	return s.highlightedIn(gtx, t, positions, "--fg", false)
}

// highlightedIn draws text in a theme colour, the runes at positions bold;
// small draws it at the caption size.
func (s *Shell) highlightedIn(gtx C, t string, positions []int, colorVar string, small bool) D {
	if len(positions) == 0 {
		if small {
			return s.Caption(gtx, t, colorVar)
		}
		return s.Label(gtx, t, colorVar)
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
			if small {
				l = material.Caption(s.Mat, part)
			}
			l.Color = s.Color(colorVar)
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
