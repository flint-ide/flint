package todo

import (
	"fmt"
	"image"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"

	itodo "flint/internal/todo"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// panel is the TODO side panel (TodoPanel.tsx).
type panel struct {
	a         *Area
	u         *cards.UI
	rescan    controls.IconButton
	rescanTip controls.Tooltip
	filter    controls.Input
	tagBtn    cards.Pool[controls.Button]
	sections  cards.Pool[widget.Clickable]
	rows      cards.Pool[widget.Clickable]
	tips      cards.Pool[controls.Tooltip]
	collapsed map[string]bool
	list      widget.List
}

func newPanel(a *Area) *panel {
	p := &panel{a: a, u: cards.New(a.s), tagBtn: cards.Pool[controls.Button]{}, sections: cards.Pool[widget.Clickable]{},
		rows: cards.Pool[widget.Clickable]{}, tips: cards.Pool[controls.Tooltip]{}, collapsed: map[string]bool{}}
	p.list.Axis = layout.Vertical
	return p
}

// SetActive is the panel being shown or hidden (shell.Activator).
func (p *panel) SetActive(on bool) { p.a.setShown(on) }

// tagColor is the colour of a tag (.todo-tag: TODO accent, FIXME/BUG
// danger, HACK/XXX warn).
func tagColor(tag string) string {
	switch tag {
	case "FIXME", "BUG":
		return "--danger"
	case "HACK", "XXX":
		return "--warn"
	}
	return "--accent"
}

func (p *panel) Layout(gtx C) D {
	a, u := p.a, p.u
	if p.rescan.Clicked() && !a.scanning {
		a.Scan()
	}
	if p.filter.Changed() {
		a.SetQuery(p.filter.Text())
	}
	files := a.Files()
	counts := CountTags(a.items)
	shown := 0
	for _, f := range files {
		shown += len(f.Items)
	}
	roots := a.s.Workspace().Roots

	var rows []layout.Widget
	if a.err == "" && !a.scanning && len(a.items) == 0 {
		rows = append(rows, func(gtx C) D { return u.Placeholder(gtx, "No TODO, FIXME, HACK, XXX or BUG notes.", "") })
	}
	for _, f := range files {
		open := !p.collapsed[f.Key]
		hint := strings.TrimSuffix(shell.DisplayPath(roots, f.Key), "/"+basename(f.Path))
		if hint == shell.DisplayPath(roots, f.Key) {
			hint = ""
		}
		rows = append(rows, func(gtx C) D {
			d, clicked := u.Section(gtx, p.sections.Get(f.Key), basename(f.Path), hint, strconv.Itoa(len(f.Items)), open)
			if clicked {
				p.collapsed[f.Key] = open
			}
			return d
		})
		if !open {
			continue
		}
		for _, it := range f.Items {
			rows = append(rows, func(gtx C) D { return p.item(gtx, f, it) })
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.Header(gtx, "TODO", func(gtx C) D {
				return u.Tip(gtx, &p.rescanTip, "Rescan", func(gtx C) D {
					return p.rescan.Layout(gtx, u.K, controls.IconButtonProps{Icon: "refresh", Variant: controls.Ghost, Size: controls.SM, Disabled: a.scanning})
				})
			})
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 10, Right: 10, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return cards.Column(gtx, 4,
					func(gtx C) D {
						return p.filter.Layout(gtx, u.K, controls.InputProps{Size: controls.SM, Placeholder: "Filter notes"})
					},
					func(gtx C) D { return p.tagButtons(gtx, counts) },
					func(gtx C) D { return p.status(gtx, shown, len(files), roots) })
			})
		}),
		layout.Flexed(1, func(gtx C) D {
			return material(gtx, &p.list, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
		}))
}

// tagButtons are the tag filters with their counts (only tags present).
func (p *panel) tagButtons(gtx C, counts map[string]int) D {
	var ws []layout.Widget
	for _, t := range Tags {
		if counts[t] == 0 {
			continue
		}
		b := p.tagBtn.Get(t)
		if b.Clicked() {
			p.a.ToggleTag(t)
		}
		v := controls.Ghost
		if p.a.tags[t] {
			v = controls.Plain
		}
		ws = append(ws, func(gtx C) D {
			return b.Layout(gtx, p.u.K, controls.ButtonProps{Label: fmt.Sprintf("%s %d", t, counts[t]), Variant: v, Size: controls.SM})
		})
	}
	return cards.Wrap(gtx, 4, ws...)
}

func (p *panel) status(gtx C, shown, files int, roots []string) D {
	a, u := p.a, p.u
	var line, color string
	switch {
	case a.err != "":
		line, color = a.err, "--danger"
	case a.scanning && len(a.items) == 0:
		line, color = "Scanning…", "--fg-muted"
	default:
		line, color = fmt.Sprintf("%d in %d files", shown, files), "--fg-muted"
		if a.truncated {
			line += " (truncated)"
		}
	}
	w := []layout.Widget{func(gtx C) D { return u.Text(gtx, line, color, 12) }}
	if n := len(a.skipped); n > 0 {
		word := "folders"
		if n == 1 {
			word = "folder"
		}
		ds := make([]string, n)
		for i, d := range a.skipped {
			ds[i] = shell.DisplayPath(roots, d)
		}
		hint := "Dependency folders left out (more in Settings → TODO List):\n" + strings.Join(ds, "\n")
		w = append(w, func(gtx C) D {
			return u.Tip(gtx, p.tips.Get("skipped"), hint, func(gtx C) D {
				return u.Text(gtx, fmt.Sprintf(" · %d dependency %s skipped", n, word), "--fg-muted", 12)
			})
		})
	}
	return cards.Row(gtx, 0, w...)
}

func (p *panel) item(gtx C, f File, it itodo.Item) D {
	u := p.u
	key := f.Key + ":" + strconv.Itoa(it.Line) + ":" + strconv.Itoa(it.Column)
	c := p.rows.Get(key)
	if c.Clicked(gtx) {
		p.a.Open(it)
	}
	tip := it.Tag
	if it.Owner != "" {
		tip += "(" + it.Owner + ")"
	}
	tip += ": " + it.Text
	text := it.Text
	if text == "" {
		text = "—"
	}
	return u.Tip(gtx, p.tips.Get(key), tip, func(gtx C) D {
		return u.Clickable(gtx, c, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Left: 24, Right: 10, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Dp(28)
						return u.Text(gtx, strconv.Itoa(it.Line), "--fg-faint", 11)
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
							m := shell.Record(gtx, func(gtx C) D {
								return layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx C) D {
									return u.K.Text(gtx, it.Tag, controls.TextStyle{Size: 10, Weight: font.SemiBold, Mono: true, Color: u.K.C(tagColor(it.Tag))})
								})
							})
							shell.FillRRect(gtx, u.K.C("--bg-hover"), image.Rectangle{Max: m.Dims.Size}, gtx.Dp(3))
							m.Call.Add(gtx.Ops)
							return m.Dims
						})
					}),
					layout.Rigid(func(gtx C) D {
						if it.Owner == "" {
							return D{}
						}
						return u.Text(gtx, "("+it.Owner+") ", "--fg-muted", 12)
					}),
					layout.Flexed(1, func(gtx C) D { return u.Text(gtx, text, "", 12) }))
			})
		})
	})
}

// material lays out a scrolling list of n rows.
func material(gtx C, l *widget.List, n int, row layout.ListElement) D {
	return l.List.Layout(gtx, n, row)
}
