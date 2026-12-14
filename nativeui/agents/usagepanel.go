package agents

import (
	"image"
	"strconv"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/internal/usage"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The Usage panel (components/usage/UsagePanel.tsx): totals, a daily chart,
// breakdowns by folder, task, agent and model, and the top chats, from
// usage.json (UsageAPI.Summary).

type usageStore struct {
	version int
	wait    debounce
}

func (u *usageStore) init() {}

type usagePanel struct {
	a      *Area
	filter usage.Query
	view   *UsageView
	err    string
	shown  bool
	seq    int // the latest request; older answers are dropped

	list   widget.List
	rng    controls.Segment
	export controls.IconButton
	clicks clicks
	tips   tips
	chips  map[string]*controls.Badge
}

func newUsagePanel(a *Area) *usagePanel {
	p := &usagePanel{a: a, filter: usage.Query{Days: 30}, clicks: clicks{}, tips: tips{}, chips: map[string]*controls.Badge{}}
	p.list.Axis = layout.Vertical
	p.rng.Value = "30"
	return p
}

// SetActive loads the summary when the panel is shown.
func (p *usagePanel) SetActive(active bool) {
	p.shown = active
	if active {
		p.reload()
	}
}

// reload asks for the summary of the current filter.
func (p *usagePanel) reload() {
	if !p.shown {
		return
	}
	p.seq++
	seq, q := p.seq, p.filter
	shell.Go(p.a.s, func() (UsageView, error) { return p.a.b.Summary(q), nil }, func(v UsageView, _ error) {
		if seq == p.seq {
			p.view, p.err = &v, ""
		}
	})
}

func (p *usagePanel) setFilter(q usage.Query) {
	p.filter = q
	p.reload()
}

func (p *usagePanel) taskName(id string) string {
	if p.view != nil && p.view.TaskTitles[id] != "" {
		return p.view.TaskTitles[id]
	}
	if len(id) > 7 {
		id = id[:7]
	}
	return "task " + id
}

func (p *usagePanel) Layout(gtx C) D {
	a := p.a
	var entries []layout.Widget
	if p.err != "" {
		entries = append(entries, func(gtx C) D { return a.wrapped(gtx, p.err, "--danger", 13) })
	}
	if p.view != nil {
		entries = append(entries, p.body()...)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return a.header(gtx, "Usage", func(gtx C) D {
				return row(gtx, 4,
					func(gtx C) D {
						d := p.rng.Layout(gtx, a.kit, controls.SegmentProps{Options: []controls.SegmentOption{{Value: "7", Label: "7d"}, {Value: "30", Label: "30d"}}})
						if p.rng.Changed() {
							q := p.filter
							q.Days, _ = strconv.Atoi(p.rng.Value)
							p.setFilter(q)
						}
						return d
					},
					func(gtx C) D {
						return p.tips.get("export").Layout(gtx, a.kit, controls.TooltipProps{Text: "Export the daily aggregates (with the current filter) as CSV", Below: true}, func(gtx C) D {
							d := p.export.Layout(gtx, a.kit, controls.IconButtonProps{Icon: "download", Variant: controls.Ghost, Size: controls.SM})
							if p.export.Clicked() {
								p.exportCSV()
								gtx.Execute(op.InvalidateCmd{})
							}
							return d
						})
					})
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			return material.List(a.s.Mat, &p.list).Layout(gtx, len(entries), func(gtx C, i int) D {
				return layout.Inset{Left: 12, Right: 12, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return entries[i](gtx)
				})
			})
		}))
}

func (p *usagePanel) exportCSV() {
	a, q := p.a, p.filter
	shell.Go(a.s, func() (string, error) { return a.b.ExportCSV(q) }, func(path string, err error) {
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
		case path != "":
			a.s.Toast("Saved "+path, shell.ToastInfo)
		}
	})
}

func (p *usagePanel) body() []layout.Widget {
	a := p.a
	sum := p.view.Summary
	var out []layout.Widget
	if sum.Problem != "" {
		out = append(out, func(gtx C) D { return a.wrapped(gtx, sum.Problem, "--danger", 12) })
	}
	if p.filter.Project != "" || p.filter.Task != "" {
		out = append(out, func(gtx C) D {
			return row(gtx, 4,
				func(gtx C) D {
					if p.filter.Project == "" {
						return D{}
					}
					return p.chip(gtx, "project", ProjectName(p.filter.Project), func() {
						q := p.filter
						q.Project = ""
						p.setFilter(q)
					})
				},
				func(gtx C) D {
					if p.filter.Task == "" {
						return D{}
					}
					return p.chip(gtx, "task", p.taskName(p.filter.Task), func() {
						q := p.filter
						q.Task = ""
						p.setFilter(q)
					})
				})
		})
	}
	out = append(out, func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return p.tile(gtx, "Today", sum.Today) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, func(gtx C) D { return p.tile(gtx, "7 days", sum.Week) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, func(gtx C) D { return p.tile(gtx, "30 days", sum.Month) }))
	})
	out = append(out, p.chart(sum.Days))
	if sum.Estimated || sum.Unpriced || sum.CutTurns > 0 || sum.Month.Turns > 0 {
		note := CutTurnsNote(sum.CutTurns)
		if sum.Estimated {
			note += "~ marks costs estimated from list prices or your prices in Settings › Usage. "
		}
		if sum.CacheLeftOut {
			note += "Cached input is left out of estimates for models without a cached-input price. "
		}
		if sum.Unpriced {
			note += "Some agents (Codex) report no cost: their turns count as tokens only until you set a price. "
		}
		note += "ACP agents have no per-call figures: a turn of theirs counts only by its final total, so a stopped one is not counted."
		out = append(out, func(gtx C) D { return a.wrapped(gtx, note, "--fg-muted", 12) })
	}
	empty := sum.Month.Turns == 0
	for _, d := range sum.Days {
		if d.Totals.Turns != 0 {
			empty = false
		}
	}
	if empty {
		out = append(out, func(gtx C) D {
			return a.wrapped(gtx, "No agent usage recorded in this range. Turns of agent chats are counted here as they finish.", "--fg-muted", 13)
		})
	}
	out = append(out, p.breakdown("Folders", sum.Projects, ProjectName, func(k string) string { return k }, func(k string) {
		q := p.filter
		q.Project = k
		p.setFilter(q)
	})...)
	out = append(out, p.breakdown("Agent tasks", sum.Tasks, p.taskName, func(k string) string { return k }, func(k string) {
		q := p.filter
		q.Task = k
		p.setFilter(q)
	})...)
	out = append(out, p.breakdown("Agents", sum.Agents, func(k string) string { return k }, nil, nil)...)
	out = append(out, p.breakdown("Models", sum.Models, func(k string) string {
		if k == "" {
			return "unknown"
		}
		return k
	}, nil, nil)...)
	out = append(out, p.topChats(sum.Chats)...)
	out = append(out, func(gtx C) D {
		return a.wrapped(gtx, "Kept "+strconv.Itoa(sum.RetentionDays)+" days on this computer only (usage.json). Budgets and prices: Settings › Usage.", "--fg-muted", 12)
	})
	return out
}

func (p *usagePanel) chip(gtx C, key, text string, remove func()) D {
	b := p.chips[key]
	if b == nil {
		b = &controls.Badge{}
		p.chips[key] = b
	}
	if b.Removed() {
		remove()
	}
	return b.Layout(gtx, p.a.kit, controls.BadgeProps{Text: text, Removable: true})
}

// tile is a total: the money spent ("~" when partly estimated), else tokens.
func (p *usagePanel) tile(gtx C, label string, t usage.Totals) D {
	a := p.a
	spent := spentOf(t)
	est := t.EstimatedUSD > 0
	value, sub := FormatTokens(tokensOf(t)), "tokens"
	if spent > 0 {
		value = FormatCost(spent)
		sub = FormatTokens(tokensOf(t)) + " tokens"
		if est {
			value = "~" + value
			sub += " · est."
		}
	}
	return p.tips.get("tile:"+label).Layout(gtx, a.kit, controls.TooltipProps{Text: TotalsTooltip(t)}, func(gtx C) D {
		return box(gtx, a.kit.C("--bg-raised"), a.kit.C("--border"), 8, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return column(gtx, 2,
				func(gtx C) D { return a.muted(gtx, label) },
				func(gtx C) D { return a.text(gtx, value, "--fg", controls.TextStyle{Size: 16, Weight: font.SemiBold}) },
				func(gtx C) D { return a.text(gtx, sub, "--fg-muted", controls.TextStyle{Size: 11}) })
		})
	})
}

const chartHeight = 64

// chart is the daily bars; today is the last, in the accent colour.
func (p *usagePanel) chart(days []usage.DayTotals) layout.Widget {
	a := p.a
	cost := chartCost(days)
	values := make([]float64, len(days))
	top := 0.0
	for i, d := range days {
		values[i] = metricValue(d.Totals, cost)
		top = max(top, values[i])
	}
	heights := BarHeights(values)
	return func(gtx C) D {
		return column(gtx, 2,
			func(gtx C) D {
				w, h := gtx.Constraints.Max.X, gtx.Dp(chartHeight)
				n := max(1, len(days))
				bw := float64(w) / float64(n)
				for i := range days {
					bh := int(heights[i] / 100 * float64(h))
					x0 := int(float64(i)*bw + bw*0.15)
					x1 := int(float64(i)*bw + bw*0.85)
					col := a.kit.C("--fg-faint")
					if i == len(days)-1 {
						col = a.kit.C("--accent")
					}
					shell.Fill(gtx, col, image.Rect(x0, h-bh, max(x1, x0+1), h))
				}
				return D{Size: image.Pt(w, h)}
			},
			func(gtx C) D {
				first := ""
				if len(days) > 0 {
					first = ShortDay(days[0].Day)
				}
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.muted(gtx, first) }),
					layout.Flexed(1, func(gtx C) D {
						return layout.N.Layout(gtx, func(gtx C) D {
							return layout.Inset{Left: 6, Right: 6}.Layout(gtx, func(gtx C) D { return a.muted(gtx, "max "+metricLabel(top, cost)+"/day") })
						})
					}),
					layout.Rigid(func(gtx C) D { return a.muted(gtx, "today") }))
			})
	}
}

// breakdown is a table of groups with a share bar; onPick filters by one.
func (p *usagePanel) breakdown(title string, groups []usage.Group, name, hint func(string) string, onPick func(string)) []layout.Widget {
	a := p.a
	if len(groups) == 0 {
		return nil
	}
	cost := false
	for _, g := range groups {
		if spentOf(g.Totals) > 0 {
			cost = true
		}
	}
	values := make([]float64, len(groups))
	for i, g := range groups {
		values[i] = metricValue(g.Totals, cost)
	}
	widths := BarHeights(values)
	out := []layout.Widget{func(gtx C) D {
		return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return a.text(gtx, title, "--fg", controls.TextStyle{Size: 12, Weight: font.SemiBold}) })
	}}
	for i, g := range groups {
		label := CostLabel(g.Totals)
		if label == "" {
			label = FormatTokens(tokensOf(g.Totals)) + " tok"
		}
		tip := TotalsTooltip(g.Totals)
		if hint != nil {
			tip = hint(g.Key) + "\n" + tip
		}
		if onPick != nil {
			tip += "\nClick to filter"
		}
		cl := p.clicks.get(title + "\x00" + g.Key)
		width := widths[i]
		out = append(out, func(gtx C) D {
			if onPick != nil && cl.Clicked(gtx) {
				onPick(g.Key)
			}
			cell := func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return column(gtx, 2,
					func(gtx C) D {
						return spread(gtx, func(gtx C) D { return a.text(gtx, name(g.Key), "--fg", controls.TextStyle{Size: 12}) },
							func(gtx C) D { return a.text(gtx, label, "--fg-muted", controls.TextStyle{Size: 12}) })
					},
					func(gtx C) D {
						w := gtx.Constraints.Max.X
						h := gtx.Dp(3)
						shell.Fill(gtx, a.kit.C("--bg-hover"), image.Rect(0, 0, w, h))
						shell.Fill(gtx, a.kit.C("--accent"), image.Rect(0, 0, int(float64(w)*width/100), h))
						return D{Size: image.Pt(w, h)}
					})
			}
			return p.tips.get("g:"+title+g.Key).Layout(gtx, a.kit, controls.TooltipProps{Text: tip}, func(gtx C) D {
				if onPick == nil {
					return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, cell)
				}
				return a.clickable(gtx, cl, func(gtx C) D { return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, cell) })
			})
		})
	}
	return out
}

// topChats are the chats that used most in the range; an open one shows on
// a click.
func (p *usagePanel) topChats(chats []usage.Chat) []layout.Widget {
	a := p.a
	if len(chats) == 0 {
		return nil
	}
	out := []layout.Widget{func(gtx C) D {
		return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
			return a.text(gtx, "Top chats in this range", "--fg", controls.TextStyle{Size: 12, Weight: font.SemiBold})
		})
	}}
	for _, c := range chats {
		label := c.Label
		if label == "" {
			label = c.Agent + " chat"
		}
		cl := p.clicks.get("chat\x00" + c.ID)
		out = append(out, func(gtx C) D {
			open := a.chats[a.lid(c.ID)] != nil
			if open && cl.Clicked(gtx) {
				a.s.ActivateTab(ChatTabID(a.lid(c.ID)))
			}
			tip := label + "\n" + c.Agent
			if c.Model != "" {
				tip += " · " + c.Model
			}
			tip += " · " + ProjectName(c.Project)
			if c.Task != "" {
				tip += " · " + p.taskName(c.Task)
			}
			tip += "\n" + TotalsTooltip(c.Totals)
			if open {
				tip += "\nClick to show the chat"
			}
			cell := func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D { return a.text(gtx, label, "--fg", controls.TextStyle{Size: 12}) }),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx C) D { return a.text(gtx, TotalsLabel(c.Totals), "--fg-muted", controls.TextStyle{Size: 12}) }))
				})
			}
			return p.tips.get("c:"+c.ID).Layout(gtx, a.kit, controls.TooltipProps{Text: tip}, func(gtx C) D {
				if !open {
					return cell(gtx)
				}
				return a.clickable(gtx, cl, cell)
			})
		})
	}
	return out
}
