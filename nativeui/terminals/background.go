package terminals

// Background terminals (store/backgroundTerminals.ts,
// components/layout/BackgroundTerminals.tsx): shells the background host
// keeps running while no window is open. Show Background Terminals lists
// the ones no tab shows; Attach opens one in a tab, End stops its shell.

import (
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
	"flint/nativeui/shell"
)

type bgList struct {
	attach, end map[string]*widget.Clickable
	done        widget.Clickable
	list        widget.List
}

// openIDs are the terminals' ids the tabs show.
func (a *Area) openIDs() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make([]string, 0, len(a.terms))
	for id := range a.terms {
		ids = append(ids, id)
	}
	return ids
}

// ShowBackground opens the Background Terminals list (asking the host
// again).
func (a *Area) ShowBackground() {
	if a.listClose != nil {
		return
	}
	a.list = &bgList{attach: map[string]*widget.Clickable{}, end: map[string]*widget.Clickable{}}
	a.list.list.Axis = layout.Vertical
	a.listClose = a.s.OpenModal(shell.Modal{Title: "Background Terminals", Content: a.layoutList,
		OnClose: func() { a.listClose, a.list = nil, nil }})
	a.fetchLive(nil)
}

// CloseBackground closes the list.
func (a *Area) CloseBackground() {
	if a.listClose != nil {
		a.listClose()
		a.listClose, a.list = nil, nil
	}
}

// AttachBackground opens a tab showing the host's terminal id.
func (a *Area) AttachBackground(id string) {
	a.Create(NewRequest{Cwd: a.s.ActiveRoot(), AttachID: id})
}

// EndBackground ends the host's terminal id (its shell is hung up).
func (a *Area) EndBackground(id string) {
	shell.Go(a.s, func() (struct{}, error) { a.b.Close(id); return struct{}{}, nil }, func(struct{}, error) { a.fetchLive(nil) })
}

func (a *Area) layoutList(gtx shell.C) shell.D {
	l := a.list
	s := a.s
	if l == nil {
		return shell.D{}
	}
	if l.done.Clicked(gtx) {
		a.CloseBackground()
		return shell.D{}
	}
	rows := Unclaimed(a.live.Terminals, a.openIDs())
	click := func(m map[string]*widget.Clickable, id string) *widget.Clickable {
		c := m[id]
		if c == nil {
			c = &widget.Clickable{}
			m[id] = c
		}
		return c
	}
	for _, t := range rows {
		if click(l.attach, t.ID).Clicked(gtx) {
			a.AttachBackground(t.ID)
		}
		if click(l.end, t.ID).Clicked(gtx) {
			a.EndBackground(t.ID)
		}
	}
	button := func(c *widget.Clickable, label string, primary bool) layout.Widget {
		return func(gtx shell.C) shell.D {
			b := material.Button(s.Mat, c, label)
			b.Background, b.Color = s.Color("--bg-hover"), s.Color("--fg")
			if primary {
				b.Background, b.Color = s.Color("--accent"), s.Color("--accent-fg")
			}
			b.Inset = layout.Inset{Top: 4, Bottom: 4, Left: 10, Right: 10}
			return hand.Over(gtx, b.Layout)
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx shell.C) shell.D {
			t := material.Body2(s.Mat, "These terminals kept running in the background after Flint closed, and no tab shows them. Attach opens one in a tab with its recent output; End stops its shell.")
			t.Color = s.Color("--fg-muted")
			return layout.Inset{Bottom: 10}.Layout(gtx, t.Layout)
		}),
		layout.Rigid(func(gtx shell.C) shell.D {
			if len(rows) == 0 {
				return s.Label(gtx, "Every background terminal is open in a tab.", "--fg-muted")
			}
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(320))
			return material.List(s.Mat, &l.list).Layout(gtx, len(rows), func(gtx shell.C, i int) shell.D {
				t := rows[i]
				dot := "--warn"
				if t.Running {
					dot = "--ok"
				}
				return layout.Inset{Top: 3, Bottom: 3}.Layout(gtx, func(gtx shell.C) shell.D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx shell.C) shell.D { return s.Label(gtx, "● ", dot) }),
						layout.Flexed(1, func(gtx shell.C) shell.D { return s.Label(gtx, BackgroundLabel(t, i), "--fg") }),
						layout.Rigid(button(click(l.attach, t.ID), "Attach", false)),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(button(click(l.end, t.ID), "End", false)),
					)
				})
			})
		}),
		layout.Rigid(func(gtx shell.C) shell.D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: 14}.Layout(gtx, func(gtx shell.C) shell.D {
				return layout.E.Layout(gtx, button(&l.done, "Done", true))
			})
		}),
	)
}
