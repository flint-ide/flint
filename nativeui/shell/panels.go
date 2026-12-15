package shell

import (
	"fmt"
	"image"
	"slices"
	"strconv"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
	"flint/nativeui/widgets/split"
)

// Side panels, ported from the web UI's panels/registry.ts and
// ActivityBar.tsx: each panel is a button on the activity bar (icon,
// tooltip with its shortcut, a badge count) and, when chosen, the sidebar's
// content; clicking the open panel's button hides the sidebar. Every panel
// gets a "Show <title>" command unless it says otherwise.

// PanelContent is a side panel's body. Optional: Activator (shown or
// hidden), Focuser (FocusPanel: ⇧⌘F focuses Search's input).
type PanelContent interface {
	Layout(gtx C) D
}

// PanelCommand overrides the generated palette entry; every field defaults
// from the panel ("view.<id>", "Show <title>", "View").
type PanelCommand struct {
	ID, Title, Category, Keywords, Keys string
}

// SidePanel is a panel of the activity bar.
type SidePanel struct {
	// ID is stable (stored as the open panel); unique.
	ID string
	// Title is the tooltip and, by default, the "Show …" command's title.
	Title string
	// Icon is an icon name (IconFor).
	Icon string
	// Order is the position on the activity bar, ascending; ties keep the
	// order of registration. Flint's own: files 10, agents 12, tasks 14,
	// search 20, git 30, usage 37, pulls 40, scratch 60; extensions 1000+.
	Order int
	// Content is the sidebar's body.
	Content PanelContent
	// When hides the button and the command while false.
	When func() bool
	// Badge is a count shown on the button (0: none), e.g. the agents that
	// need you. Called each frame.
	Badge func() int
	// ShortcutCommand is the command whose shortcut the tooltip shows
	// ("Search (⇧⌘F)").
	ShortcutCommand string
	// Command overrides the "Show …" command; NoCommand registers none.
	Command   *PanelCommand
	NoCommand bool
}

// FallbackPanel is shown when the stored panel id is unknown.
const FallbackPanel = "files"

type panelEntry struct {
	SidePanel
	seq   int
	click widget.Clickable
}

type panels struct {
	s       *Shell
	list    []*panelEntry
	seq     int
	active  string // the chosen panel's id
	visible bool
	shown   string // the panel told it is on screen
	sp      split.Split
	width   int // the sidebar's width in dp, the web UI's flint.sidebarWidth
}

func (p *panels) init(s *Shell) {
	p.s = s
	p.active = FallbackPanel
	p.visible = true
	p.width = 280
	p.sp = split.Split{Axis: layout.Horizontal, MinFirst: 180, MinSecond: 320}
}

// AddPanel adds a side panel and its "Show …" command; a duplicate id is an
// error. remove takes both away.
func (s *Shell) AddPanel(sp SidePanel) (remove func(), err error) {
	p := &s.panels
	if sp.ID == "" {
		return nil, fmt.Errorf("panel without an id")
	}
	if slices.ContainsFunc(p.list, func(e *panelEntry) bool { return e.ID == sp.ID }) {
		return nil, fmt.Errorf("duplicate panel id: %s", sp.ID)
	}
	p.seq++
	e := &panelEntry{SidePanel: sp, seq: p.seq}
	p.list = append(p.list, e)
	slices.SortStableFunc(p.list, func(a, b *panelEntry) int {
		if a.Order != b.Order {
			return a.Order - b.Order
		}
		return a.seq - b.seq
	})
	off := func() {}
	if !sp.NoCommand {
		c := PanelCommand{}
		if sp.Command != nil {
			c = *sp.Command
		}
		cmd := Command{ID: c.ID, Title: c.Title, Category: c.Category, Keywords: c.Keywords, Keys: c.Keys, When: sp.When,
			Run: func() { s.ShowPanel(sp.ID) }}
		if cmd.ID == "" {
			cmd.ID = "view." + sp.ID
		}
		if cmd.Title == "" {
			cmd.Title = "Show " + sp.Title
		}
		if cmd.Category == "" {
			cmd.Category = "View"
		}
		off = s.Commands.Register(cmd)
	}
	s.Invalidate()
	return func() {
		off()
		p.list = slices.DeleteFunc(p.list, func(x *panelEntry) bool { return x == e })
		if p.shown == sp.ID {
			p.shown = ""
			if act, ok := sp.Content.(Activator); ok {
				act.SetActive(false)
			}
		}
		s.Invalidate()
	}, nil
}

// ShowPanel opens a panel in the sidebar (setSidebar), showing the sidebar.
func (s *Shell) ShowPanel(id string) {
	s.panels.active, s.panels.visible = id, true
	s.Invalidate()
}

// FocusPanel shows a panel and gives its content the focus (focusPanel:
// ⇧⌘F, ⌘K).
func (s *Shell) FocusPanel(id string) {
	s.ShowPanel(id)
	if e := s.panels.find(id); e != nil {
		if f, ok := e.Content.(Focuser); ok {
			f.Focus()
		}
	}
}

// ToggleSidebar hides or shows the sidebar (⌘B).
func (s *Shell) ToggleSidebar() {
	s.panels.visible = !s.panels.visible
	s.Invalidate()
}

// ActivePanel is the chosen panel's id and whether the sidebar is shown.
func (s *Shell) ActivePanel() (id string, visible bool) {
	if e := s.panels.current(); e != nil {
		return e.ID, s.panels.visible
	}
	return "", s.panels.visible
}

// Panels are the registered panels' ids in activity bar order.
func (s *Shell) Panels() []string {
	var out []string
	for _, e := range s.panels.list {
		out = append(out, e.ID)
	}
	return out
}

func (p *panels) find(id string) *panelEntry {
	for _, e := range p.list {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// current is the panel for the chosen id, else the fallback, else the
// first (resolvePanel).
func (p *panels) current() *panelEntry {
	if e := p.find(p.active); e != nil && available(e.When) {
		return e
	}
	if e := p.find(FallbackPanel); e != nil {
		return e
	}
	if len(p.list) > 0 {
		return p.list[0]
	}
	return nil
}

func available(when func() bool) (ok bool) {
	if when == nil {
		return true
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return when()
}

// tooltip is the title with its command's shortcut (panelTooltip).
func (p *panels) tooltip(e *panelEntry) string {
	if e.ShortcutCommand != "" {
		if k := p.s.KeyHint(e.ShortcutCommand); k != "" {
			return e.Title + " (" + k + ")"
		}
	}
	return e.Title
}

// split lays out the sidebar beside the rest, the sidebar 180 dp or more
// (the web UI: 180 to 600 px, 280 by default).
func (p *panels) split(gtx C, sidebar, rest layout.Widget) D {
	total := gtx.Constraints.Max.X
	if p.sp.Ratio == 0 && total > 0 {
		p.sp.Ratio = float32(gtx.Dp(dp(float32(p.width)))) / float32(total)
	}
	return p.sp.Layout(gtx, p.s.Theme, sidebar, rest)
}

func (p *panels) layoutSidebar(gtx C, e *panelEntry) D {
	s := p.s
	FillMax(gtx, s.Color("--bg-sidebar"))
	if p.shown != e.ID {
		if old := p.find(p.shown); old != nil {
			if act, ok := old.Content.(Activator); ok {
				act.SetActive(false)
			}
		}
		p.shown = e.ID
		if act, ok := e.Content.(Activator); ok {
			act.SetActive(true)
		}
	}
	if e.Content == nil {
		return D{Size: gtx.Constraints.Max}
	}
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	return e.Content.Layout(gtx)
}

// layoutActivityBar draws the panel buttons, 44 dp wide (ActivityBar.tsx).
func (p *panels) layoutActivityBar(gtx C) D {
	s := p.s
	w := gtx.Dp(44)
	h := gtx.Constraints.Max.Y
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	Fill(gtx, s.Color("--bg-sidebar"), image.Rect(0, 0, w, h))
	Fill(gtx, s.Color("--border"), image.Rect(w-1, 0, w, h))
	cur := p.current()
	y := gtx.Dp(8)
	btn := gtx.Dp(32)
	for _, e := range p.list {
		if !available(e.When) {
			continue
		}
		active := p.visible && cur == e
		if e.click.Clicked(gtx) {
			if active {
				s.ToggleSidebar()
			} else {
				s.ShowPanel(e.ID)
			}
			active = p.visible && p.current() == e
		}
		if e.click.Hovered() {
			s.Tooltip(p.tooltip(e))
		}
		x := (w - 1 - btn) / 2
		st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		bg := gtx
		bg.Constraints = layout.Exact(image.Pt(btn, btn))
		hand.Layout(bg, &e.click, func(gtx C) D {
			r := image.Rectangle{Max: image.Pt(btn, btn)}
			if active || e.click.Hovered() {
				rr := gtx.Dp(6)
				FillRRect(gtx, s.Color("--bg-hover"), r, rr)
			}
			col := "--fg-faint"
			if active || e.click.Hovered() {
				col = "--fg"
			}
			in := (btn - gtx.Dp(20)) / 2
			o := op.Offset(image.Pt(in, in)).Push(gtx.Ops)
			s.DrawIcon(gtx, e.Icon, 20, col)
			o.Pop()
			if e.Badge != nil {
				if n := e.Badge(); n > 0 {
					p.badge(gtx, n, btn)
				}
			}
			return D{Size: r.Max}
		})
		st.Pop()
		y += btn + gtx.Dp(4)
	}
	return D{Size: image.Pt(w, h)}
}

// badge draws a count in the button's top right corner (BadgeCounter, max 99).
func (p *panels) badge(gtx C, n, btn int) {
	s := p.s
	label := strconv.Itoa(n)
	if n > 99 {
		label = "99+"
	}
	m := Record(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		l := material.Label(s.Mat, s.Mat.TextSize*0.75, label)
		l.Color = s.Color("--accent-fg")
		l.Alignment = text.Middle
		return layout.Inset{Left: dp(4), Right: dp(4)}.Layout(gtx, l.Layout)
	})
	sz := m.Dims.Size
	sz.X = max(sz.X, sz.Y)
	at := image.Pt(btn-sz.X, 0)
	defer op.Offset(at).Push(gtx.Ops).Pop()
	FillRRect(gtx, s.Color("--accent"), image.Rectangle{Max: sz}, sz.Y/2)
	off := op.Offset(image.Pt((sz.X-m.Dims.Size.X)/2, 0)).Push(gtx.Ops)
	m.Call.Add(gtx.Ops)
	off.Pop()
}
