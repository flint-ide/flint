package agents

import (
	"image"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The Agents panel (components/agents/AgentsPanel.tsx): every agent of the
// window, the ones that need you first; a click shows its chat.

type agentsPanel struct {
	a      *Area
	list   widget.List
	clicks clicks
	btns   buttons
	tips   tips
}

// SetActive follows the tasks while the panel is shown (followTasks).
func (p *agentsPanel) SetActive(active bool) { p.a.follow(active) }

func (p *agentsPanel) Layout(gtx C) D {
	a := p.a
	if p.clicks == nil {
		p.clicks, p.btns, p.tips = clicks{}, buttons{}, tips{}
		p.list.Axis = layout.Vertical
	}
	rows := a.Rows()
	attention := AttentionCount(rows)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return a.header(gtx, "Agents", func(gtx C) D {
				if attention == 0 {
					return D{}
				}
				var b controls.Badge
				return b.Layout(gtx, a.kit, controls.BadgeProps{Text: itoa(attention), Color: controls.BadgeOrange})
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			if len(rows) == 0 {
				return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
					return a.wrapped(gtx, "No agents yet. Start a chat or an agent task and it is listed here.", "--fg-muted", 13)
				})
			}
			return material.List(a.s.Mat, &p.list).Layout(gtx, len(rows), func(gtx C, i int) D {
				return p.layoutRow(gtx, rows[i])
			})
		}))
}

func (p *agentsPanel) layoutRow(gtx C, r Row) D {
	a := p.a
	cl := p.clicks.get(r.Key)
	for {
		click, ok := cl.Update(gtx)
		if !ok {
			break
		}
		// Mod-click peeks without leaving the tab.
		if r.SessionID != "" && click.Modifiers.Contain(key.ModShortcut) {
			a.Peek(r.SessionID)
		} else {
			a.FocusRow(r)
		}
	}
	look := string(r.State)
	if r.State == StateFinishedUnseen {
		look = "finished"
	}
	meta := r.Agent
	switch r.Kind {
	case RowTask:
		meta += " · task"
	case RowTerminal:
		meta += " · terminal"
	}
	if r.Hidden {
		meta += " · hidden"
	}
	id := r.SessionID
	d := layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return column(gtx, 2,
			func(gtx C) D {
				return a.clickable(gtx, cl, func(gtx C) D {
					return layout.UniformInset(4).Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return column(gtx, 3,
							func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										return a.stateBadge(gtx, p.tips.get(r.Key), look, r.State.Label(), StateHint(r.State, r.Kind, r.Blocked))
									}),
									layout.Rigid(layout.Spacer{Width: 6}.Layout),
									layout.Flexed(1, func(gtx C) D { return a.text(gtx, r.Title, "--fg", controls.TextStyle{}) }))
							},
							func(gtx C) D {
								return row(gtx, 8,
									func(gtx C) D { return a.muted(gtx, meta) },
									func(gtx C) D { return a.muted(gtx, r.Project) })
							})
					})
				})
			},
			func(gtx C) D {
				if id == "" {
					return D{}
				}
				return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D {
					return row(gtx, 4, func(gtx C) D {
						d, ok := a.btn(gtx, p.btns.get("peek:"+id), "Peek", controls.Ghost, false)
						if ok {
							a.Peek(id)
						}
						return d
					}, func(gtx C) D { return p.tabButton(gtx, r) })
				})
			})
	})
	shell.Fill(gtx, a.kit.C("--border"), image.Rect(0, d.Size.Y-1, d.Size.X, d.Size.Y))
	return d
}

// tabButton is Show tab or Hide until needed.
func (p *agentsPanel) tabButton(gtx C, r Row) D {
	a, id := p.a, r.SessionID
	if r.Hidden {
		d, ok := a.btn(gtx, p.btns.get("show:"+id), "Show tab", controls.Ghost, false)
		if ok {
			a.Unsettle(id)
		}
		return d
	}
	d, ok := a.btn(gtx, p.btns.get("hide:"+id), "Hide until needed", controls.Ghost, false)
	if ok {
		a.Settle(id)
	}
	return d
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}
