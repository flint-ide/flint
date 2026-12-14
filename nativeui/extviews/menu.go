package extviews

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/x/component"
)

// menuEntry is one line of a context menu: a label, optionally drawn as
// destructive and with a line before it (protocol.md, "actions": danger,
// separator).
type menuEntry struct {
	Label     string
	Separator bool
	Danger    bool
}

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
func (m *menu) layout(gtx C, l *Look, entries []menuEntry, choose func(i int)) D {
	if len(m.clicks) != len(entries) {
		m.clicks = make([]widget.Clickable, len(entries))
	}
	for i := range m.clicks {
		for m.clicks[i].Clicked(gtx) {
			m.area.Dismiss()
			choose(i)
		}
	}
	if len(entries) == 0 {
		return D{Size: gtx.Constraints.Min}
	}
	return m.area.Layout(gtx, func(gtx C) D {
		m.state.Options = m.state.Options[:0]
		for i, e := range entries {
			m.state.Options = append(m.state.Options, func(gtx C) D {
				return entryLayout(gtx, l, &m.clicks[i], e)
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

// entryLayout draws a menu line: a hairline above it for a separator, the
// danger colour for a destructive entry.
func entryLayout(gtx C, l *Look, click *widget.Clickable, e menuEntry) D {
	mi := component.MenuItem(l.Mat, click, e.Label)
	mi.Label.Color = l.C("--fg")
	if e.Danger {
		mi.Label.Color = l.C("--danger")
	}
	mi.HoverColor = l.C("--bg-hover")
	if !e.Separator {
		return mi.Layout(gtx)
	}
	// The line is as wide as the item below it, which is as wide as the menu.
	rec := op.Record(gtx.Ops)
	d := mi.Layout(gtx)
	call := rec.Stop()
	line := gtx.Dp(1)
	fill(gtx, l.C("--border"), image.Rect(0, 0, d.Size.X, line))
	defer op.Offset(image.Pt(0, line)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return D{Size: image.Pt(d.Size.X, d.Size.Y+line)}
}

func actionEntries(list []Action) []menuEntry {
	out := make([]menuEntry, len(list))
	for i, a := range list {
		out[i] = menuEntry{Label: a.Label, Separator: a.Separator && i > 0, Danger: a.Danger}
	}
	return out
}

func labelEntries(labels []string) []menuEntry {
	out := make([]menuEntry, len(labels))
	for i, s := range labels {
		out[i] = menuEntry{Label: s}
	}
	return out
}
