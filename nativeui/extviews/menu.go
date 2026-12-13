package extviews

import (
	"image"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/x/component"
)

// menu is a context menu (x/component ContextArea and Menu) whose entries are
// labels; choosing one calls the callback with its index.
type menu struct {
	area   component.ContextArea
	state  component.MenuState
	clicks []widget.Clickable
}

// layout runs the context area over whatever was laid out before it in a
// layout.Stack (the area fills the stack). The menu opens on a secondary
// click unless the area's Activation is changed.
func (m *menu) layout(gtx C, l *Look, labels []string, choose func(i int)) D {
	if len(m.clicks) != len(labels) {
		m.clicks = make([]widget.Clickable, len(labels))
	}
	for i := range m.clicks {
		for m.clicks[i].Clicked(gtx) {
			m.area.Dismiss()
			choose(i)
		}
	}
	if len(labels) == 0 {
		return D{Size: gtx.Constraints.Min}
	}
	return m.area.Layout(gtx, func(gtx C) D {
		m.state.Options = m.state.Options[:0]
		for i, label := range labels {
			m.state.Options = append(m.state.Options, func(gtx C) D {
				mi := component.MenuItem(l.Mat, &m.clicks[i], label)
				mi.Label.Color = l.C("--fg")
				mi.HoverColor = l.C("--bg-hover")
				return mi.Layout(gtx)
			})
		}
		gtx.Constraints.Min = image.Point{} // the area hands over the whole row: a menu is as wide as its items
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(280))
		ms := component.Menu(l.Mat, &m.state)
		ms.Inset = layout.Inset{Top: 4, Bottom: 4}
		ms.SurfaceStyle.ShadowStyle = component.ShadowStyle{}
		ms.SurfaceStyle.Fill = l.C("--bg-raised")
		return ms.Layout(gtx)
	})
}

func actionLabels(list []Action) []string {
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = a.Label
	}
	return out
}
