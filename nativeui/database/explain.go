package database

import (
	"fmt"
	"image"
	"strings"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/database/db"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The EXPLAIN view (results/ExplainView.tsx): an expandable plan tree with
// self-time (or self-cost) bars for Postgres, an indented text plan for
// ClickHouse.

type explainView struct {
	a   *Area
	r   *db.ExplainResult
	sql string

	collapsed map[string]bool // plan paths
	details   map[string]bool // plan paths with their details shown
	textColl  map[int]bool
	clicks    map[string]*gesture.Click
	twisties  map[string]*gesture.Click

	copyBtn, expand, collapse controls.Button
	list                      widget.List
}

func newExplainView(a *Area, r *db.ExplainResult, sql string) *explainView {
	v := &explainView{a: a, r: r, sql: sql, collapsed: map[string]bool{}, details: map[string]bool{}, textColl: map[int]bool{},
		clicks: map[string]*gesture.Click{}, twisties: map[string]*gesture.Click{}}
	v.list.Axis = layout.Vertical
	return v
}

func (v *explainView) click(m map[string]*gesture.Click, key string) *gesture.Click {
	c := m[key]
	if c == nil {
		c = &gesture.Click{}
		m[key] = c
	}
	return c
}

func (v *explainView) Layout(gtx C) D {
	a := v.a
	k := a.kit
	if v.copyBtn.Clicked() {
		a.s.CopyText(v.r.Raw)
		if v.r.Plan != nil {
			a.s.Toast("Copied plan JSON", shell.ToastInfo)
		} else {
			a.s.Toast("Copied plan", shell.ToastInfo)
		}
	}
	if v.expand.Clicked() {
		v.collapsed = map[string]bool{}
	}
	if v.collapse.Clicked() && v.r.Plan != nil {
		v.collapsed = map[string]bool{}
		for _, p := range ParentPaths(v.r.Plan) {
			v.collapsed[p] = true
		}
	}
	copyLabel := "Copy"
	if v.r.Plan != nil {
		copyLabel = "Copy JSON"
	}
	factsColor := "--fg"
	if v.r.Warnings > 0 {
		factsColor = "--warn"
	}
	head := func(gtx C) D {
		return layout.Inset{Left: 8, Right: 6, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return k.Text(gtx, explainFacts(v.r), controls.TextStyle{Size: 12, Color: k.C(factsColor)})
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return k.Text(gtx, spaces.ReplaceAllString(v.sql, " "), controls.TextStyle{Size: 12, Mono: true, Color: k.C("--fg-muted")})
				}),
				layout.Rigid(func(gtx C) D {
					return v.copyBtn.Layout(gtx, k, controls.ButtonProps{Label: copyLabel, Variant: controls.Ghost, Size: controls.SM})
				}))
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(head),
		layout.Flexed(1, func(gtx C) D {
			if v.r.Plan != nil {
				return v.planTree(gtx)
			}
			return v.textPlan(gtx)
		}))
}

// Column widths of the plan table in dp (after the node column).
const (
	barW = 150
	numW = 80
)

func (v *explainView) planTree(gtx C) D {
	a := v.a
	k := a.kit
	root := v.r.Plan
	rows := VisiblePlanRows(root, v.collapsed)
	byTime := timeMetric(root)
	total := PlanTotal(root, byTime)
	analyzed := root.Analyzed
	numCols := 2
	if analyzed {
		numCols = 5
	}
	cellStyle := func(text, colorVar string, w int, mono bool) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(unit.Dp(w)), gtx.Dp(unit.Dp(w))
			return layout.E.Layout(gtx, func(gtx C) D {
				return k.Text(gtx, text, controls.TextStyle{Size: 12, Mono: mono, Color: k.C(colorVar)})
			})
		})
	}
	cell := func(text, colorVar string, w int) layout.FlexChild { return cellStyle(text, colorVar, w, true) }
	// The header is in the UI font, as the web UI's <th>.
	head := func(text string, w int) layout.FlexChild { return cellStyle(text, "--fg-muted", w, false) }
	header := func(gtx C) D {
		metric := "self cost"
		if byTime {
			metric = "self time"
		}
		kids := []layout.FlexChild{
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return k.Text(gtx, "Node", controls.TextStyle{Size: 12, Color: k.C("--fg-muted")}) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D {
						return v.expand.Layout(gtx, k, controls.ButtonProps{Label: "Expand all", Variant: controls.Ghost, Size: controls.SM})
					}),
					layout.Rigid(func(gtx C) D {
						return v.collapse.Layout(gtx, k, controls.ButtonProps{Label: "Collapse all", Variant: controls.Ghost, Size: controls.SM})
					}))
			}),
			head(metric, barW),
			head("est. rows", numW),
		}
		if analyzed {
			kids = append(kids, head("actual rows", numW), head("time", numW))
		}
		kids = append(kids, head("cost", numW))
		if analyzed {
			kids = append(kids, head("buffers", numW+20))
		}
		_ = numCols
		return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...) })
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(header),
		layout.Flexed(1, func(gtx C) D {
			return material.List(a.s.Mat, &v.list).Layout(gtx, len(rows), func(gtx C, i int) D {
				r := rows[i]
				n := r.Node
				rc := v.click(v.clicks, r.Path)
				for {
					e, ok := rc.Update(gtx.Source)
					if !ok {
						break
					}
					if e.Kind == gesture.KindClick {
						v.details[r.Path] = !v.details[r.Path]
					}
				}
				tc := v.click(v.twisties, r.Path)
				for {
					e, ok := tc.Update(gtx.Source)
					if !ok {
						break
					}
					if e.Kind == gesture.KindClick && r.HasChildren {
						v.collapsed[r.Path] = !v.collapsed[r.Path]
					}
				}
				share := ShareOf(n, total, byTime)
				self := fmt.Sprintf("%.1f", n.SelfCost)
				if byTime {
					self = FormatMs(n.SelfMs)
				}
				pct := fmt.Sprintf("%.0f%%", share*100)
				if share < 0.1 {
					pct = fmt.Sprintf("%.1f%%", share*100)
				}
				labelColor := "--fg"
				if len(n.Warnings) > 0 {
					labelColor = "--warn"
				}
				if n.NeverExecuted {
					labelColor = "--fg-faint"
				}
				line := func(gtx C) D {
					kids := []layout.FlexChild{
						layout.Flexed(1, func(gtx C) D {
							return layout.Inset{Left: unit.Dp(16 * r.Depth)}.Layout(gtx, func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx C) D {
										d := func() D {
											if r.HasChildren {
												return twisty(gtx, a.s.Color("--fg-muted"), !v.collapsed[r.Path])
											}
											return k.Text(gtx, "·", controls.TextStyle{Size: 12, Color: k.C("--fg-faint")})
										}()
										sz := image.Pt(max(d.Size.X, gtx.Dp(16)), d.Size.Y)
										func() {
											defer clip.Rect(image.Rectangle{Max: sz}).Push(gtx.Ops).Pop()
											tc.Add(gtx.Ops)
											pointer.CursorPointer.Add(gtx.Ops)
										}()
										return D{Size: sz}
									}),
									layout.Rigid(func(gtx C) D {
										if len(n.Warnings) == 0 {
											return D{}
										}
										return k.Text(gtx, "⚠ ", controls.TextStyle{Size: 12, Color: k.C("--warn")})
									}),
									layout.Flexed(1, func(gtx C) D {
										t := NodeLabel(n)
										if n.NeverExecuted {
											t += " (never executed)"
										}
										return k.Text(gtx, t, controls.TextStyle{Size: 12, Color: k.C(labelColor)})
									}))
							})
						}),
						layout.Rigid(func(gtx C) D {
							w := gtx.Dp(barW)
							h := gtx.Dp(18)
							bw := int(float64(w) * share)
							if share > 0 {
								bw = max(bw, max(w/100, 1))
							}
							c := a.s.Color("--accent")
							c.A = 70
							shell.FillRRect(gtx, c, image.Rect(0, 2, bw, h-2), gtx.Dp(2))
							o := op.Offset(image.Pt(gtx.Dp(4), gtx.Dp(2))).Push(gtx.Ops)
							k.Text(gtx, self+" · "+pct, controls.TextStyle{Size: 11, Color: k.C("--fg")})
							o.Pop()
							return D{Size: image.Pt(w, h)}
						}),
						cell(CompactCount(n.PlanRows), "--fg", numW),
					}
					if analyzed {
						actual, tm := "", ""
						if n.Analyzed {
							actual = CompactCount(n.ActualRows)
							if n.ActualLoops > 1 {
								actual += " × " + CompactCount(n.ActualLoops)
							}
							tm = FormatMs(n.TotalMs)
						}
						kids = append(kids, cell(actual, "--fg", numW), cell(tm, "--fg", numW))
					}
					kids = append(kids, cell(CompactCount(float64(int64(n.TotalCost+0.5))), "--fg", numW))
					if analyzed {
						b := ""
						if n.Buffers != nil {
							b = CompactCount(float64(n.Buffers.SharedHit)) + " / " + CompactCount(float64(n.Buffers.SharedRead))
						}
						kids = append(kids, cell(b, "--fg", numW+20))
					}
					m := shell.Record(gtx, func(gtx C) D {
						return layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
						})
					})
					if rc.Hovered() {
						shell.Fill(gtx, a.s.Color("--bg-hover"), image.Rectangle{Max: m.Dims.Size})
					}
					m.Call.Add(gtx.Ops)
					func() {
						defer clip.Rect(image.Rectangle{Max: m.Dims.Size}).Push(gtx.Ops).Pop()
						defer pointer.PassOp{}.Push(gtx.Ops).Pop()
						rc.Add(gtx.Ops)
					}()
					return m.Dims
				}
				if !v.details[r.Path] {
					return line(gtx)
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(line),
					layout.Rigid(func(gtx C) D {
						var lines []layout.FlexChild
						for _, w := range n.Warnings {
							lines = append(lines, layout.Rigid(func(gtx C) D {
								return k.Text(gtx, "⚠ "+w, controls.TextStyle{Size: 12, Wrap: true, Color: k.C("--warn")})
							}))
						}
						for _, it := range planDetails(n) {
							lines = append(lines, layout.Rigid(func(gtx C) D {
								return layout.Flex{}.Layout(gtx,
									layout.Rigid(func(gtx C) D { return k.Text(gtx, it[0]+": ", controls.TextStyle{Size: 12, Color: k.C("--fg-muted")}) }),
									layout.Flexed(1, func(gtx C) D { return k.Text(gtx, it[1], controls.TextStyle{Size: 12, Mono: true, Wrap: true}) }))
							}))
						}
						return layout.Inset{Left: unit.Dp(16*r.Depth + 30), Right: 8, Bottom: 4}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
						})
					}))
			})
		}))
}

func (v *explainView) textPlan(gtx C) D {
	a := v.a
	k := a.kit
	lines := v.r.Lines
	if len(lines) == 0 {
		return placeholder(gtx, a, "Empty plan.", "--fg-muted")
	}
	parents := TextParents(lines)
	visible := VisibleTextLines(lines, v.textColl)
	return material.List(a.s.Mat, &v.list).Layout(gtx, len(visible), func(gtx C, j int) D {
		i := visible[j]
		key := "t" + itoa(i)
		tc := v.click(v.twisties, key)
		for {
			e, ok := tc.Update(gtx.Source)
			if !ok {
				break
			}
			if e.Kind == gesture.KindClick && parents[i] {
				v.textColl[i] = !v.textColl[i]
			}
		}
		return layout.Inset{Left: unit.Dp(8 + 16*lines[i].Depth), Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					var d D
					if parents[i] {
						d = twisty(gtx, a.s.Color("--fg-muted"), !v.textColl[i])
					} else {
						d = k.Text(gtx, "·", controls.TextStyle{Size: 12, Color: k.C("--fg-faint")})
					}
					sz := image.Pt(max(d.Size.X, gtx.Dp(16)), d.Size.Y)
					defer clip.Rect(image.Rectangle{Max: sz}).Push(gtx.Ops).Pop()
					tc.Add(gtx.Ops)
					return D{Size: sz}
				}),
				layout.Flexed(1, func(gtx C) D {
					return k.Text(gtx, strings.TrimRight(lines[i].Text, " "), controls.TextStyle{Size: 12, Mono: true})
				}))
		})
	})
}
