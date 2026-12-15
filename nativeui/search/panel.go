package search

import (
	"image"
	"image/color"
	"path/filepath"
	"slices"
	"strconv"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
	"flint/nativeui/shell"
	"flint/nativeui/theme"
	"flint/nativeui/widgets/controls"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

const rowHeight = 22 // dp, SearchPanel.tsx ROW_HEIGHT

// The query's option toggles, in the web UI's order.
const (
	tCase = iota
	tWord
	tRegex
	tFilters
	tReplace
	nToggles
)

// panel is the Search side panel (SearchPanel.tsx).
type panel struct {
	a   *Area
	kit *controls.Kit
	th  theme.Theme // the shell's, with Go Mono as the last monospace family

	query, replace, include, exclude controls.Input
	toggles                          [nToggles]widget.Clickable
	replaceAll, undo                 controls.Button
	scope                            controls.Badge

	showFilters bool
	focusReq    bool
	sync        bool

	list   widget.List
	seq    int // the search the row states below belong to
	clicks map[string]*widget.Clickable
	ticks  map[string]*controls.Checkbox
}

func newPanel(a *Area) *panel {
	p := &panel{a: a}
	p.kit = controls.NewKit(&p.th, a.s.UIShaper)
	p.refreshTheme()
	p.list.Axis = layout.Vertical
	p.resetRows()
	return p
}

// refreshTheme copies the shell's theme, adding Go Mono to the monospace
// families: the window maps no CSS family to a font yet, and without it
// the match lines would fall back to the proportional Go font.
func (p *panel) refreshTheme() {
	p.th = *p.a.s.Theme
	if !slices.Contains(p.th.MonoFont, "Go Mono") {
		p.th.MonoFont = append(slices.Clone(p.th.MonoFont), "Go Mono")
	}
}

func (p *panel) resetRows() {
	p.clicks = map[string]*widget.Clickable{}
	p.ticks = map[string]*controls.Checkbox{}
}

// syncFields puts the query's texts into the fields at the next frame
// (after a change that did not come from typing).
func (p *panel) syncFields() { p.sync = true }

// Focus gives the query field the focus with its text selected (⇧⌘F).
func (p *panel) Focus() {
	p.focusReq = true
	p.a.s.Invalidate()
}

func (p *panel) Layout(gtx C) D {
	a := p.a
	p.refreshTheme()
	if p.sync {
		p.sync = false
		for _, f := range []struct {
			in *controls.Input
			v  string
		}{{&p.query, a.params.Query}, {&p.replace, a.params.Replace}, {&p.include, a.params.Include}, {&p.exclude, a.params.Exclude}} {
			if f.in.Text() != f.v {
				f.in.SetText(f.v)
			}
		}
	}
	if p.focusReq {
		p.focusReq = false
		p.query.Focus(gtx)
		p.query.SelectAll()
	}
	p.update(gtx)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(p.header),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 10, Right: 10, Bottom: 8}.Layout(gtx, p.form)
		}),
		layout.Flexed(1, p.results),
	)
}

// update reacts to the clicks and keys of the last frame.
func (p *panel) update(gtx C) {
	a := p.a
	for i := range p.toggles {
		if !p.toggles[i].Clicked(gtx) {
			continue
		}
		switch i {
		case tCase:
			a.SetParams(func(q *Query) { q.CaseSensitive = !q.CaseSensitive })
		case tWord:
			a.SetParams(func(q *Query) { q.WholeWord = !q.WholeWord })
		case tRegex:
			a.SetParams(func(q *Query) { q.Regex = !q.Regex })
		case tFilters:
			p.showFilters = !p.showFilters
		case tReplace:
			a.SetParams(func(q *Query) { q.ReplaceOn = !q.ReplaceOn })
		}
	}
	if p.replaceAll.Clicked() {
		a.ReplaceAll()
	}
	if p.undo.Clicked() {
		a.UndoReplace()
	}
	if p.scope.Removed() {
		a.SetParams(func(q *Query) { q.Scope, q.Include = "", "" })
	}
	// Mod+Enter in the replace field replaces (asked before the field
	// lays out, so it is not the field's).
	if a.params.ReplaceOn && p.replace.Focused(gtx) {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameReturn, Required: key.ModShortcut},
				key.Filter{Name: key.NameEnter, Required: key.ModShortcut})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				a.ReplaceAll()
			}
		}
	}
}

// fieldsChanged reads what was typed into the fields.
func (p *panel) fieldsChanged() {
	a := p.a
	if p.query.Changed() {
		v := p.query.Text()
		a.SetParams(func(q *Query) { q.Query = v })
	}
	if _, ok := p.query.Submitted(); ok && len(a.roots) > 0 {
		a.Run()
	}
	if p.replace.Changed() {
		v := p.replace.Text()
		a.SetParams(func(q *Query) { q.Replace = v })
	}
	p.replace.Submitted()
	if p.include.Changed() {
		v := p.include.Text()
		a.SetParams(func(q *Query) { q.Include = v })
	}
	if p.exclude.Changed() {
		v := p.exclude.Text()
		a.SetParams(func(q *Query) { q.Exclude = v })
	}
}

func (p *panel) header(gtx C) D {
	h := gtx.Dp(32)
	return layout.Inset{Left: 12, Right: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
		return layout.W.Layout(gtx, func(gtx C) D {
			return p.kit.Text(gtx, "SEARCH", controls.TextStyle{Size: 11, Color: p.a.s.Color("--fg-muted")})
		})
	})
}

func (p *panel) form(gtx C) D {
	a := p.a
	var parts []layout.FlexChild
	gap := func() { parts = append(parts, layout.Rigid(layout.Spacer{Height: 6}.Layout)) }
	add := func(w layout.Widget) {
		if len(parts) > 0 {
			gap()
		}
		parts = append(parts, layout.Rigid(w))
	}
	placeholder := "Search in folder"
	if len(a.roots) > 1 {
		placeholder = "Search in workspace"
	}
	add(func(gtx C) D {
		return p.query.Layout(gtx, p.kit, controls.InputProps{Size: controls.SM, Placeholder: placeholder, Trailing: p.toggleRow})
	})
	if a.params.ReplaceOn {
		add(p.replaceRow)
	}
	if l := a.last; l != nil && l.Undoable {
		add(func(gtx C) D {
			unit := "files"
			if l.Files == 1 {
				unit = "file"
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return p.kit.Text(gtx, "Replaced "+strconv.Itoa(l.Replacements)+" in "+strconv.Itoa(l.Files)+" "+unit,
						controls.TextStyle{Size: 12, Color: a.s.Color("--fg-muted")})
				}),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx C) D {
					return p.undo.Layout(gtx, p.kit, controls.ButtonProps{Label: "Undo", Variant: controls.Ghost, Size: controls.SM})
				}),
			)
		})
	}
	if a.Scoped() {
		add(func(gtx C) D {
			label := filepath.Base(a.params.Scope)
			for i, r := range a.roots {
				if r == a.params.Scope {
					label = shell.RootLabels(a.roots)[i]
				}
			}
			d := p.scope.Layout(gtx, p.kit, controls.BadgeProps{Text: "in " + label, Style: controls.BadgeLightBorder, Removable: true})
			return d
		})
	}
	if p.showFilters {
		add(func(gtx C) D {
			return p.include.Layout(gtx, p.kit, controls.InputProps{Size: controls.SM, Placeholder: "include: *.go, src/**"})
		})
		add(func(gtx C) D {
			return p.exclude.Layout(gtx, p.kit, controls.InputProps{Size: controls.SM, Placeholder: "exclude: *_test.go, vendor/**"})
		})
	}
	add(func(gtx C) D {
		text, isErr := a.Status()
		gtx.Constraints.Min.Y = gtx.Dp(15)
		if text == "" {
			return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Constraints.Min.Y)}
		}
		c := a.s.Color("--fg-muted")
		if isErr {
			c = a.s.Color("--danger")
		}
		return p.kit.Text(gtx, text, controls.TextStyle{Size: 11, Color: c, Wrap: isErr})
	})
	d := layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	p.fieldsChanged()
	return d
}

func (p *panel) replaceRow(gtx C) D {
	a := p.a
	placeholder := "Replace"
	if a.params.Regex {
		placeholder = "Replace ($1, ${name} for groups)"
	}
	label := "Replace all"
	if a.replacing {
		label = "Replacing…"
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return p.replace.Layout(gtx, p.kit, controls.InputProps{Size: controls.SM, Placeholder: placeholder})
		}),
		layout.Rigid(layout.Spacer{Width: 4}.Layout),
		layout.Rigid(func(gtx C) D {
			if p.replaceAll.Hovered() {
				a.s.Tooltip("Replace every ticked match (" + a.s.FormatKeys("Mod+Enter") + ")")
			}
			return p.replaceAll.Layout(gtx, p.kit, controls.ButtonProps{Label: label, Variant: controls.Plain, Size: controls.SM,
				Disabled: a.replacing || a.running != "" || len(a.matches) == 0})
		}),
	)
}

// toggleRow is the query field's addon: match case, whole word, regular
// expression, file filters, replace.
func (p *panel) toggleRow(gtx C) D {
	a := p.a
	q := a.params
	// The web UI's "⋯" and "⇄" are not in the Go fonts: drawn as icons.
	specs := [nToggles]struct {
		on               bool
		label, icon, tip string
	}{
		{q.CaseSensitive, "Aa", "", "Match case"},
		{q.WholeWord, "W", "", "Whole word"},
		{q.Regex, ".*", "", "Regular expression"},
		{p.showFilters, "", "more", "File filters"},
		{q.ReplaceOn, "", "updown", withKeys("Replace", a.s.FormatKeys("Mod+Shift+R"))},
	}
	children := make([]layout.FlexChild, 0, nToggles)
	for i := range specs {
		sp := specs[i]
		children = append(children, layout.Rigid(func(gtx C) D {
			return p.toggle(gtx, &p.toggles[i], sp.on, sp.label, sp.icon, sp.tip)
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func (p *panel) toggle(gtx C, c *widget.Clickable, on bool, label, icon, tip string) D {
	s := p.a.s
	if c.Hovered() {
		s.Tooltip(tip)
	}
	return hand.Layout(gtx, c, func(gtx C) D {
		fg := s.Color("--fg-faint")
		if on {
			fg = s.Color("--accent")
		}
		r := shell.Record(gtx, func(gtx C) D {
			return layout.Inset{Left: 5, Right: 5, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
				if icon != "" {
					return p.kit.Icon(gtx, icon, 12, fg)
				}
				return p.kit.Text(gtx, label, controls.TextStyle{Size: 11, Mono: true, Color: fg})
			})
		})
		if on {
			box := image.Rectangle{Max: r.Dims.Size}
			shell.FillRRect(gtx, s.Color("--accent-dim"), box, gtx.Dp(3))
		}
		r.Call.Add(gtx.Ops)
		return r.Dims
	})
}

// results is the list of files and their matches.
func (p *panel) results(gtx C) D {
	a := p.a
	if p.seq != a.seq {
		p.seq = a.seq
		p.resetRows()
		p.list.Position = layout.Position{}
	}
	rows := a.visibleRows()
	return material.List(a.s.Mat, &p.list).Layout(gtx, len(rows), func(gtx C, i int) D {
		return p.row(gtx, rows[i])
	})
}

func (p *panel) clickable(id string) *widget.Clickable {
	c := p.clicks[id]
	if c == nil {
		c = new(widget.Clickable)
		p.clicks[id] = c
	}
	return c
}

func (p *panel) tick(id string) *controls.Checkbox {
	c := p.ticks[id]
	if c == nil {
		c = new(controls.Checkbox)
		p.ticks[id] = c
	}
	return c
}

func (p *panel) row(gtx C, r row) D {
	a := p.a
	h := gtx.Dp(rowHeight)
	w := gtx.Constraints.Max.X
	size := image.Pt(w, h)
	replacing := a.params.ReplaceOn

	var id, tickKey string
	if r.file {
		id, tickKey = "f:"+r.path, r.key
	} else {
		m := a.matches[r.match]
		id, tickKey = "m:"+strconv.Itoa(r.match), MatchKey(m)
	}
	click := p.clickable(id)
	if click.Clicked(gtx) {
		if r.file {
			a.ToggleFile(r.path)
		} else {
			a.Open(a.matches[r.match])
		}
	}
	if r.file && click.Hovered() {
		a.s.Tooltip(r.path)
	}

	x := gtx.Dp(8)
	if !r.file {
		x += gtx.Dp(18) // depth 1
	}
	tickX := -1

	click.Layout(gtx, func(gtx C) D {
		if click.Hovered() {
			shell.Fill(gtx, a.s.Color("--bg-hover"), image.Rectangle{Max: size})
		}
		if r.file {
			icon := "chevronDown"
			if a.collapsed[r.path] {
				icon = "chevronRight"
			}
			p.at(gtx, x, h, func(gtx C) D { return p.kit.Icon(gtx, icon, 14, a.s.Color("--fg-muted")) })
			x += gtx.Dp(18)
			if replacing {
				tickX = x
				x += gtx.Dp(22)
			}
			p.at(gtx, x, h, func(gtx C) D { return p.kit.Icon(gtx, "file", 14, a.s.Color("--fg-muted")) })
			x += gtx.Dp(20)
			// The count badge at the end, then the name and the folder.
			badge := shell.Record(gtx, func(gtx C) D {
				var b controls.Badge
				return b.Layout(gtx, p.kit, controls.BadgeProps{Text: strconv.Itoa(r.count)})
			})
			end := w - gtx.Dp(8) - badge.Dims.Size.X
			st := op.Offset(image.Pt(end, (h-badge.Dims.Size.Y)/2)).Push(gtx.Ops)
			badge.Call.Add(gtx.Ops)
			st.Pop()
			name := filepath.Base(r.path)
			nw := p.textAt(gtx, x, h, end-gtx.Dp(6)-x, name, controls.TextStyle{Size: 13})
			x += nw + gtx.Dp(6)
			if hint := dirOf(filepath.ToSlash(shell.DisplayPath(a.roots, r.path))); hint != "" && x < end-gtx.Dp(6) {
				p.textAt(gtx, x, h, end-gtx.Dp(6)-x, hint, controls.TextStyle{Size: 12, Color: a.s.Color("--fg-muted")})
			}
			return D{Size: size}
		}
		m := a.matches[r.match]
		if replacing {
			tickX = x
			x += gtx.Dp(22)
		}
		excluded := replacing && (a.excluded[MatchKey(m)] || a.excluded[FileKey(m)])
		mono := controls.TextStyle{Size: 12, Mono: true, Color: a.s.Color("--fg-faint")}
		lw := gtx.Dp(32)
		num := strconv.Itoa(m.Line)
		nw := min(p.kit.TextWidth(gtx, num, mono), lw)
		p.textAt(gtx, x+lw-nw, h, nw, num, mono)
		x += lw + gtx.Dp(6)
		p.spans(gtx, x, h, w-x-gtx.Dp(8), matchSpans(m, replacing), excluded)
		return D{Size: size}
	})
	if tickX >= 0 {
		cb := p.tick(tickKey)
		cb.Checked = !a.excluded[tickKey]
		p.at(gtx, tickX, h, func(gtx C) D { return cb.Layout(gtx, p.kit, controls.CheckboxProps{}) })
		if cb.Changed() {
			a.ToggleExcluded(tickKey)
		}
	}
	return D{Size: size}
}

// at lays w out at x, centred in a row h high.
func (p *panel) at(gtx C, x, h int, w layout.Widget) D {
	r := shell.Record(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return w(gtx)
	})
	st := op.Offset(image.Pt(x, (h-r.Dims.Size.Y)/2)).Push(gtx.Ops)
	r.Call.Add(gtx.Ops)
	st.Pop()
	return r.Dims
}

// textAt draws one line of text at x, at most maxW wide, and returns its
// width.
func (p *panel) textAt(gtx C, x, h, maxW int, t string, st controls.TextStyle) int {
	if maxW <= 0 {
		return 0
	}
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(maxW, h)}
	return p.at(g, x, h, func(gtx C) D { return p.kit.Text(gtx, t, st) }).Size.X
}

// spans draws a matched line's pieces from x, at most maxW wide: matches
// on the search-match colour, replaced text struck out on the deletion
// colour and followed by the new text on the insertion colour.
func (p *panel) spans(gtx C, x, h, maxW int, parts []span, excluded bool) {
	s := p.a.s
	fade := func(c color.NRGBA) color.NRGBA {
		if excluded {
			c.A = uint8(float32(c.A) * 0.45)
		}
		return c
	}
	end := x + maxW
	for _, sp := range parts {
		if x >= end {
			return
		}
		fg, bg := s.Color("--fg-muted"), color.NRGBA{}
		switch sp.kind {
		case spanMark:
			fg, bg = s.Color("--fg"), s.Color("--search-match")
		case spanDel:
			bg = s.Color("--diff-del-text")
		case spanIns:
			fg, bg = s.Color("--fg"), s.Color("--diff-ins-text")
		}
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(end-x, h)}
		r := shell.Record(g, func(gtx C) D {
			return p.kit.Text(gtx, sp.text, controls.TextStyle{Size: 12, Mono: true, Color: fade(fg)})
		})
		y := (h - r.Dims.Size.Y) / 2
		box := image.Rect(x, y, x+r.Dims.Size.X, y+r.Dims.Size.Y)
		if bg != (color.NRGBA{}) {
			shell.FillRRect(gtx, fade(bg), box, gtx.Dp(2))
		}
		st := op.Offset(box.Min).Push(gtx.Ops)
		r.Call.Add(gtx.Ops)
		st.Pop()
		if sp.kind == spanDel {
			mid := box.Min.Y + box.Dy()/2
			shell.Fill(gtx, fade(s.Color("--fg-muted")), image.Rect(box.Min.X, mid, box.Max.X, mid+max(1, gtx.Dp(1))))
		}
		x = box.Max.X
	}
}
