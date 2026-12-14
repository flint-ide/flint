package scratch

import (
	"image"
	"image/color"
	"path/filepath"
	"strings"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/internal/scratch"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

const rowHeight = 22 // dp (TreeRow)

// kindLabel is ScratchPanel.tsx KIND_LABEL.
var kindLabel = map[scratch.Kind]string{scratch.SQL: "SQL", scratch.Markdown: "MD", scratch.Text: "TXT"}

// panel is the Scratchpads side panel (ScratchPanel.tsx).
type panel struct {
	a    *Area
	plus controls.IconButton
	menu controls.Menu
	list widget.List

	rows     map[string]*rowState // by "f:<path>" / "s:<id>"
	renaming string               // the row being renamed
	rename   controls.Input
	focusRen bool // focus the rename field at the next frame
	hadFocus bool
}

type rowState struct {
	click widget.Clickable
	del   widget.Clickable
}

func newPanel(a *Area) *panel {
	p := &panel{a: a, rows: map[string]*rowState{}}
	p.list.Axis = layout.Vertical
	return p
}

func (p *panel) row(key string) *rowState {
	r := p.rows[key]
	if r == nil {
		r = &rowState{}
		p.rows[key] = r
	}
	return r
}

// Focus is FocusPanel's: the panel has no field to focus.
func (p *panel) Focus() {}

// menuEntries are the "+" picker's rows: a scratch file of any type, then
// the SQL console and notes (newScratchItems).
func (p *panel) menuEntries() []controls.Entry {
	a := p.a
	entries := []controls.Entry{controls.Section("Scratch file")}
	for _, t := range FileTypes {
		id := t.ID
		entries = append(entries, controls.Entry{Key: id, Label: t.Label, Hint: filepath.Ext(t.FileName), Keywords: t.Keywords,
			Icon: "file", OnSelect: func() { a.CreateFile(id) }})
	}
	return append(entries,
		controls.Section("Scratchpad"),
		controls.Entry{Key: "sql", Label: "SQL console", Kbd: a.s.FormatKeys("Mod+N"), Icon: "database", OnSelect: func() { a.Create("sql") }},
		controls.Entry{Key: "markdown", Label: "Markdown note", Icon: "document", OnSelect: func() { a.Create("markdown") }},
		controls.Entry{Key: "text", Label: "Text note", Icon: "document", OnSelect: func() { a.Create("text") }},
	)
}

func (p *panel) Layout(gtx C) D {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(p.header),
		layout.Flexed(1, p.body),
	)
}

func (p *panel) header(gtx C) D {
	a := p.a
	return layout.Inset{Left: 12, Right: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		h := gtx.Dp(32)
		gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.Y = 0
				return a.kit.Text(gtx, "SCRATCHES", controls.TextStyle{Size: 11, Weight: font.SemiBold, Color: a.s.Color("--fg-muted")})
			}),
			layout.Rigid(func(gtx C) D {
				if p.plus.Clicked() {
					p.menu.Toggle()
				}
				if p.plus.Hovered() {
					a.s.Tooltip("New scratch file (any type), SQL console or note")
				}
				d := p.plus.Layout(gtx, a.kit, controls.IconButtonProps{Icon: "plus", Variant: controls.Ghost, Size: controls.SM})
				p.menu.Layout(gtx, a.kit, d.Size, controls.MenuProps{Entries: p.menuEntries(), Search: controls.SearchOn,
					Placeholder: "Type: http, json, go…", MinWidth: 240, Align: controls.AlignEnd})
				return d
			}),
		)
	})
}

// row kinds of the list
type listRow struct {
	file *scratch.File
	pad  *scratch.Scratch
}

func (p *panel) body(gtx C) D {
	a := p.a
	if len(a.items) == 0 && len(a.files) == 0 {
		return layout.Inset{Left: 12, Right: 12, Top: 8}.Layout(gtx, func(gtx C) D {
			return a.kit.Text(gtx, "No scratches yet. ＋ creates a file of any type (an HTTP request, JSON, Go…); "+
				a.s.FormatKeys("Mod+N")+" an SQL console.", controls.TextStyle{Size: 12, Wrap: true, Color: a.s.Color("--fg-muted")})
		})
	}
	rows := make([]listRow, 0, len(a.files)+len(a.items))
	for i := range a.files {
		rows = append(rows, listRow{file: &a.files[i]})
	}
	for i := range a.items {
		rows = append(rows, listRow{pad: &a.items[i]})
	}
	return p.list.List.Layout(gtx, len(rows), func(gtx C, i int) D { return p.layoutRow(gtx, rows[i]) })
}

func (p *panel) layoutRow(gtx C, r listRow) D {
	a := p.a
	var key, label, tip, tabID string
	if r.file != nil {
		key, label, tabID = "f:"+r.file.Path, r.file.Name, files.TabID(r.file.Path)
		tip = r.file.Path + "\nDouble-click to rename"
	} else {
		key, label, tabID = "s:"+r.pad.ID, r.pad.Name, TabID(r.pad.ID)
		tip = "Double-click to rename"
	}
	st := p.row(key)
	editing := p.renaming == key

	// Clicks: one opens, two rename.
	for {
		c, ok := st.click.Update(gtx)
		if !ok {
			break
		}
		if editing {
			continue
		}
		if c.NumClicks >= 2 {
			p.startRename(key, label)
			editing = true
			continue
		}
		if r.file != nil {
			a.s.Bus.Publish(files.OpenFileRequest{Path: r.file.Path})
		} else {
			a.Open(*r.pad)
		}
	}
	if st.del.Clicked(gtx) {
		if r.file != nil {
			a.DeleteFile(*r.file)
		} else {
			a.Remove(*r.pad)
		}
	}

	h := gtx.Dp(rowHeight)
	if editing {
		h = gtx.Dp(controls.SM.Height())
	}
	w := gtx.Constraints.Max.X
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	hovered := st.click.Hovered() || st.del.Hovered()
	st.click.Layout(gtx, func(gtx C) D {
		switch {
		case a.s.ActiveTab() == tabID:
			shell.Fill(gtx, a.s.Color("--bg-active"), image.Rect(0, 0, w, h))
		case hovered:
			shell.Fill(gtx, a.s.Color("--bg-hover"), image.Rect(0, 0, w, h))
		}
		if st.click.Hovered() && !editing {
			a.s.Tooltip(tip)
			pointer.CursorPointer.Add(gtx.Ops)
		}
		right := unit.Dp(4)
		if hovered && !editing {
			right = 4 + rowHeight
		}
		return layout.Inset{Left: 12, Right: right}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
			return layout.W.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return p.rowContent(gtx, r, label, editing)
			})
		})
	})
	// The delete button sits on top of the row's end while it is hovered,
	// outside the row's click area.
	if hovered && !editing {
		side := gtx.Dp(rowHeight)
		off := op.Offset(image.Pt(w-gtx.Dp(4)-side, 0)).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(side, side))
		st.del.Layout(g, func(gtx C) D {
			if st.del.Hovered() {
				a.s.Tooltip("Delete")
				pointer.CursorPointer.Add(gtx.Ops)
			}
			return layout.Center.Layout(gtx, func(gtx C) D { return a.s.DrawIcon(gtx, "close", 14, "--fg-muted") })
		})
		off.Pop()
	}
	return D{Size: image.Pt(w, h)}
}

// rowContent is a row's icon or kind badge and its name (or the rename
// field).
func (p *panel) rowContent(gtx C, r listRow, label string, editing bool) D {
	a := p.a
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if r.file != nil {
				return a.s.DrawIcon(gtx, "file", 14, "--fg-muted")
			}
			return p.kindBadge(gtx, r.pad.Kind)
		}),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min.X = 0
			if editing {
				return p.layoutRename(gtx, r)
			}
			return a.kit.Text(gtx, label, controls.TextStyle{Size: 13, Color: a.s.Color("--fg")})
		}),
	)
}

// kindBadge is the .kind-badge of a scratchpad. The web UI's
// --badge-blue/purple-* colours aren't theme variables: SQL uses --info,
// Markdown --accent, text --fg-muted on --bg-active.
func (p *panel) kindBadge(gtx C, kind scratch.Kind) D {
	a := p.a
	text := kindLabel[kind]
	if text == "" {
		text = string(kind)
	}
	fg, bg := a.s.Color("--fg-muted"), a.s.Color("--bg-active")
	switch kind {
	case scratch.SQL:
		fg = a.s.Color("--info")
		bg = withAlpha(fg, 0x33)
	case scratch.Markdown:
		fg = a.s.Color("--accent")
		bg = withAlpha(fg, 0x33)
	}
	m := shell.Record(gtx, func(gtx C) D {
		return layout.Inset{Left: 4, Right: 4, Top: 1, Bottom: 1}.Layout(gtx, func(gtx C) D {
			return a.kit.Text(gtx, text, controls.TextStyle{Size: 9, Weight: font.Bold, Color: fg})
		})
	})
	shell.FillRRect(gtx, bg, image.Rectangle{Max: m.Dims.Size}, gtx.Dp(3))
	m.Call.Add(gtx.Ops)
	return m.Dims
}

func withAlpha(c color.NRGBA, a uint8) color.NRGBA { c.A = a; return c }

func (p *panel) startRename(key, name string) {
	p.renaming = key
	p.rename.SetText(name)
	p.focusRen = true
	p.hadFocus = false
	p.a.s.Invalidate()
}

// layoutRename is the row's inline name field: Enter or leaving it renames,
// Escape cancels.
func (p *panel) layoutRename(gtx C, r listRow) D {
	if p.focusRen {
		p.focusRen = false
		p.rename.Focus(gtx)
		p.rename.SelectAll()
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	d := layout.Center.Layout(gtx, func(gtx C) D {
		return p.rename.Layout(gtx, p.a.kit, controls.InputProps{Size: controls.SM})
	})
	cancelled := p.rename.Cancelled()
	_, submitted := p.rename.Submitted()
	focused := p.rename.Focused(gtx)
	blurred := p.hadFocus && !focused
	p.hadFocus = p.hadFocus || focused
	switch {
	case cancelled:
		p.renaming = ""
	case submitted || blurred:
		p.renaming = ""
		p.commitRename(r, p.rename.Text())
	}
	if p.renaming == "" {
		gtx.Execute(op.InvalidateCmd{})
	}
	return d
}

func (p *panel) commitRename(r listRow, value string) {
	v := strings.TrimSpace(value)
	if v == "" {
		return
	}
	if r.file != nil {
		if v != r.file.Name {
			p.a.RenameFile(r.file.Path, value)
		}
		return
	}
	if value != r.pad.Name {
		p.a.Rename(r.pad.ID, value)
	}
}
