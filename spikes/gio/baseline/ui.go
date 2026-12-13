package main

import (
	"image"
	"image/color"
	"os"
	"path/filepath"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"golang.org/x/exp/shiny/materialdesign/icons"
)

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

func fill(gtx layout.Context, c color.NRGBA, size image.Point) {
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// sized lays w out in a square of dp x dp.
func sized(gtx layout.Context, dp unit.Dp, w layout.Widget) layout.Dimensions {
	s := gtx.Dp(dp)
	gtx.Constraints = layout.Exact(image.Pt(s, s))
	return w(gtx)
}

type tab struct {
	title  string
	ed     widget.Editor
	sel    widget.Clickable
	closeB widget.Clickable
}

// UI is the shell: activity bar, sidebar with the tree, tab bar, editor, bottom panel, status bar.
type UI struct {
	th        *material.Theme
	tree      *Tree
	tabs      []*tab
	cur       int
	activity  [5]widget.Clickable
	actIcons  [5]*widget.Icon
	bottom    [3]widget.Clickable
	bottomSel int
}

func NewUI(th *material.Theme, root string, rowH unit.Dp) *UI {
	u := &UI{th: th}
	u.tree = NewTree(root, rowH, u.openFile)
	for i, d := range [][]byte{icons.FileFolder, icons.ActionSearch, icons.ActionList, icons.HardwareComputer, icons.ActionSettings} {
		u.actIcons[i], _ = widget.NewIcon(d)
	}
	t := &tab{title: "welcome"}
	t.ed.SetText("// Select a file in the tree.\n")
	u.tabs = append(u.tabs, t)
	return u
}

func (u *UI) openFile(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if len(b) > 200<<10 {
		b = b[:200<<10]
	}
	t := &tab{title: filepath.Base(path)}
	t.ed.SetText(string(b))
	u.tabs = append(u.tabs, t)
	u.cur = len(u.tabs) - 1
}

func (u *UI) Layout(gtx layout.Context) layout.Dimensions {
	fill(gtx, rgb(0x1e1e1e), gtx.Constraints.Max)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(u.activityBar),
				layout.Flexed(0.2, u.sidebar),
				layout.Flexed(0.8, u.editorSide),
			)
		}),
		layout.Rigid(u.statusBar),
	)
}

func (u *UI) activityBar(gtx layout.Context) layout.Dimensions {
	w := gtx.Dp(48)
	fill(gtx, rgb(0x333333), image.Pt(w, gtx.Constraints.Max.Y))
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
	btn := func(i int) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.activity[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = w
				return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return sized(gtx, 24, func(gtx layout.Context) layout.Dimensions {
						return u.actIcons[i].Layout(gtx, rgb(0xcccccc))
					})
				})
			})
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		btn(0), btn(1), btn(2), btn(3),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Max} }),
		btn(4),
	)
}

func (u *UI) sidebar(gtx layout.Context) layout.Dimensions {
	fill(gtx, rgb(0x252526), gtx.Constraints.Max)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(8).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Label(u.th, 11, "EXPLORER")
				l.Font.Weight = font.Bold
				l.Color = rgb(0xbbbbbb)
				return l.Layout(gtx)
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return u.tree.Layout(gtx, u.th) }),
	)
}

func (u *UI) editorSide(gtx layout.Context) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.tabBar),
		layout.Flexed(0.75, u.editor),
		layout.Flexed(0.25, u.bottomPanel),
	)
}

func (u *UI) tabBar(gtx layout.Context) layout.Dimensions {
	h := gtx.Dp(32)
	fill(gtx, rgb(0x252526), image.Pt(gtx.Constraints.Max.X, h))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	closeTab := -1
	var kids []layout.FlexChild
	for i, t := range u.tabs {
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if t.sel.Clicked(gtx) {
				u.cur = i
				gtx.Execute(op.InvalidateCmd{})
			}
			if t.closeB.Clicked(gtx) {
				closeTab = i
				gtx.Execute(op.InvalidateCmd{})
			}
			return layout.Stack{}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					if i == u.cur {
						fill(gtx, rgb(0x1e1e1e), gtx.Constraints.Min)
					}
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return t.sel.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Left: 12, Right: 6, Top: 7, Bottom: 7}.Layout(gtx, material.Label(u.th, 13, t.title).Layout)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return t.closeB.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Right: 8}.Layout(gtx, material.Label(u.th, 13, "×").Layout)
							})
						}),
					)
				}),
			)
		}))
	}
	d := layout.Flex{}.Layout(gtx, kids...)
	if closeTab >= 0 && len(u.tabs) > 1 {
		u.tabs = append(u.tabs[:closeTab], u.tabs[closeTab+1:]...)
		if u.cur >= len(u.tabs) {
			u.cur = len(u.tabs) - 1
		}
	}
	return d
}

func (u *UI) editor(gtx layout.Context) layout.Dimensions {
	if u.cur >= len(u.tabs) {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	fill(gtx, rgb(0x1e1e1e), gtx.Constraints.Max)
	return layout.UniformInset(6).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		e := material.Editor(u.th, &u.tabs[u.cur].ed, "")
		e.Font = font.Font{Typeface: "Go Mono"}
		e.TextSize = 13
		return e.Layout(gtx)
	})
}

func (u *UI) bottomPanel(gtx layout.Context) layout.Dimensions {
	fill(gtx, rgb(0x1e1e1e), gtx.Constraints.Max)
	names := [3]string{"Terminal", "Problems", "Output"}
	content := [3]string{"$ ", "No problems", ""}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var kids []layout.FlexChild
			for i := range names {
				kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if u.bottom[i].Clicked(gtx) {
						u.bottomSel = i
						gtx.Execute(op.InvalidateCmd{})
					}
					return u.bottom[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.UniformInset(8).Layout(gtx, material.Label(u.th, 13, names[i]).Layout)
					})
				}))
			}
			return layout.Flex{}.Layout(gtx, kids...)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(8).Layout(gtx, material.Label(u.th, 13, content[u.bottomSel]).Layout)
		}),
	)
}

func (u *UI) statusBar(gtx layout.Context) layout.Dimensions {
	h := gtx.Dp(24)
	fill(gtx, rgb(0x007acc), image.Pt(gtx.Constraints.Max.X, h))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	lbl := func(s string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 8, Right: 8, Top: 3}.Layout(gtx, material.Label(u.th, 12, s).Layout)
		})
	}
	return layout.Flex{}.Layout(gtx,
		lbl("main"),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
		}),
		lbl("Go"), lbl("UTF-8"), lbl("Ln 1, Col 1"),
	)
}
