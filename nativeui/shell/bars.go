package shell

import (
	"image"
	"slices"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
)

// The status bar (StatusBar.tsx) and the title bar (TitleBar.tsx) hold
// items areas add: text (with an icon), a tooltip, a click. The status bar
// starts with the active tab's location on the left; the title bar is the
// row of widgets at the top of the window (folder, branch, run, quick
// actions), the window's own title is the backend's (SetTitle).

// Side is where an item sits on its bar.
type Side uint8

const (
	// Left items follow the bar's start, by Order.
	Left Side = iota
	// Right items sit at the bar's end, by Order.
	Right
)

// BarItem is an item of the status bar or the title bar.
type BarItem struct {
	// ID identifies it (unique per bar by convention, "<area>.<item>").
	ID    string
	Side  Side
	Order int
	// Text is called each frame; "" hides the item. Keep it cheap.
	Text func() string
	// Icon is an optional icon name drawn before the text.
	Icon string
	// Color is the text's theme variable; "" for the bar's default.
	Color func() string
	// Tooltip, if set, is shown on hover.
	Tooltip func() string
	// OnClick, if set, makes the item a button.
	OnClick func()
}

type barEntry struct {
	BarItem
	seq   int
	click widget.Clickable
}

type bar struct {
	items []*barEntry
	seq   int
}

func (b *bar) add(s *Shell, it BarItem) func() {
	b.seq++
	e := &barEntry{BarItem: it, seq: b.seq}
	b.items = append(b.items, e)
	slices.SortStableFunc(b.items, func(x, y *barEntry) int {
		if x.Order != y.Order {
			return x.Order - y.Order
		}
		return x.seq - y.seq
	})
	s.Invalidate()
	return func() {
		b.items = slices.DeleteFunc(b.items, func(x *barEntry) bool { return x == e })
		s.Invalidate()
	}
}

// AddStatusItem adds an item to the status bar; remove takes it away.
func (s *Shell) AddStatusItem(it BarItem) (remove func()) { return s.status.add(s, it) }

// AddTitleItem adds an item to the title bar; remove takes it away.
func (s *Shell) AddTitleItem(it BarItem) (remove func()) { return s.title.add(s, it) }

// layoutItems lays out a bar's items of one side.
func (s *Shell) layoutItems(gtx C, b *bar, side Side, defaultColor string, height int) []layout.FlexChild {
	var out []layout.FlexChild
	for _, e := range b.items {
		if e.Side != side || e.Text == nil {
			continue
		}
		text := e.Text()
		if text == "" {
			continue
		}
		out = append(out, layout.Rigid(func(gtx C) D { return s.layoutBarItem(gtx, e, text, defaultColor, height) }))
	}
	return out
}

func (s *Shell) layoutBarItem(gtx C, e *barEntry, text, defaultColor string, height int) D {
	if e.OnClick != nil && e.click.Clicked(gtx) {
		e.OnClick()
	}
	if e.Tooltip != nil && e.click.Hovered() {
		s.Tooltip(e.Tooltip())
	}
	col := defaultColor
	if e.Color != nil {
		if c := e.Color(); c != "" {
			col = c
		}
	}
	content := func(gtx C) D {
		m := Record(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return layout.Inset{Left: dp(8), Right: dp(8)}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if e.Icon == "" {
							return D{}
						}
						return layout.Inset{Right: dp(4)}.Layout(gtx, func(gtx C) D { return s.DrawIcon(gtx, e.Icon, 14, col) })
					}),
					layout.Rigid(func(gtx C) D {
						l := material.Body2(s.Mat, text)
						l.TextSize = s.Mat.TextSize * 0.92
						l.Color = s.Color(col)
						l.MaxLines = 1
						return l.Layout(gtx)
					}))
			})
		})
		sz := image.Pt(m.Dims.Size.X, height)
		if e.OnClick != nil && e.click.Hovered() {
			Fill(gtx, s.Color("--bg-hover"), image.Rectangle{Max: sz})
		}
		o := op.Offset(image.Pt(0, (height-m.Dims.Size.Y)/2)).Push(gtx.Ops)
		m.Call.Add(gtx.Ops)
		o.Pop()
		return D{Size: sz}
	}
	if e.OnClick == nil && e.Tooltip == nil {
		return content(gtx)
	}
	if e.OnClick != nil {
		return hand.Layout(gtx, &e.click, content)
	}
	return e.click.Layout(gtx, content)
}

// layoutStatusBar: the active tab's location, then the items.
func (s *Shell) layoutStatusBar(gtx C) D {
	h := gtx.Dp(24)
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	Fill(gtx, s.Color("--bg-sidebar"), image.Rect(0, 0, w, h))
	Fill(gtx, s.Color("--border"), image.Rect(0, 0, w, 1))
	location := ""
	if t := s.tabs.tabs[s.ActiveTab()]; t != nil {
		location = t.Status
		if location == "" {
			location = t.Title
		}
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			gtx.Constraints.Max.X = w / 2
			return layout.Inset{Left: dp(8), Right: dp(8), Top: dp(3)}.Layout(gtx, func(gtx C) D {
				l := material.Body2(s.Mat, location)
				l.TextSize = s.Mat.TextSize * 0.92
				l.Color = s.Color("--fg-muted")
				l.MaxLines = 1
				return l.Layout(gtx)
			})
		}),
	}
	children = append(children, s.layoutItems(gtx, &s.status, Left, "--fg-muted", h)...)
	children = append(children, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, h)} }))
	children = append(children, s.layoutItems(gtx, &s.status, Right, "--fg-muted", h)...)
	layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	return D{Size: image.Pt(w, h)}
}

// layoutTitleBar: the title bar's items, 40 dp high (TitleBar.tsx).
func (s *Shell) layoutTitleBar(gtx C) D {
	h := gtx.Dp(40)
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	Fill(gtx, s.Color("--bg-sidebar"), image.Rect(0, 0, w, h))
	Fill(gtx, s.Color("--border"), image.Rect(0, h-1, w, h))
	children := []layout.FlexChild{layout.Rigid(layout.Spacer{Width: dp(8)}.Layout)}
	children = append(children, s.layoutItems(gtx, &s.title, Left, "--fg", h-1)...)
	children = append(children, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, h)} }))
	children = append(children, s.layoutItems(gtx, &s.title, Right, "--fg-muted", h-1)...)
	children = append(children, layout.Rigid(layout.Spacer{Width: dp(8)}.Layout))
	layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
	return D{Size: image.Pt(w, h)}
}
