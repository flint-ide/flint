package controls

import (
	"image"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// Option is one choice of a Select (SelectOption in selectModel.ts).
type Option struct {
	Value, Label string
	// Hint is dimmed text after the label; Icon an icon name before it.
	Hint, Icon string
	Disabled   bool
	// Group is a heading the option is listed under; options of one group
	// must be next to each other.
	Group string
}

// SelectProps are what a Select shows (SelectProps in Select.tsx).
type SelectProps struct {
	Options []Option
	// Placeholder is shown for a value no option has ("Select…").
	Placeholder string
	// Label is a prefix in the trigger, e.g. "limit".
	Label string
	// Search says whether the popup has a filter box; by default it has one
	// from 9 rows. A select with a filter box or group headings opens
	// Flint's menu look, the others the kit's list look.
	Search SearchMode
	// Size is the trigger height: SM 32 dp with 12 px text and 6 dp padding
	// (.flint-select[data-size=sm]), MD 36 dp with 13 px text and 8 dp padding.
	Size Size
	// Block stretches the trigger to the available width (forms); by default
	// it is as wide as its value.
	Block    bool
	Disabled bool
	// Invalid gives the trigger the error look.
	Invalid bool
	// AllowEmpty adds a first option for the empty value, labelled EmptyLabel
	// (allowEmpty in Select.tsx: "— none —").
	AllowEmpty bool
	EmptyLabel string
	Align      Align
}

// Select is Flint's Select (components/ui/Select.tsx on the kit's
// SelectTrigger): a trigger showing the chosen option that opens a popup menu.
// Keep it between frames: Value holds the chosen option's Value and Changed
// reports a change. The trigger is a Tab stop; Enter, Space, ArrowDown and
// ArrowUp open the popup; in the popup the keys of Menu apply (arrows, typing,
// Enter, Escape).
type Select struct {
	// Value is the Value of the chosen option ("" for none).
	Value string

	trigger press
	menu    Menu
	changed bool
	hover   bool
}

// Changed reports whether the user chose another option since the last call.
func (s *Select) Changed() bool {
	r := s.changed
	s.changed = false
	return r
}

// Open opens the popup.
func (s *Select) Open() { s.menu.Open() }

// IsOpen reports whether the popup is open.
func (s *Select) IsOpen() bool { return s.menu.IsOpen() }

// Focus gives the trigger the keyboard focus.
func (s *Select) Focus(gtx C) { focus(gtx, s) }

// withGroupHeadings builds the menu entries of options: a section heading
// where an option's group starts (withGroupHeadings in selectModel.ts).
func (s *Select) entries(p SelectProps) []Entry {
	out := make([]Entry, 0, len(p.Options)+2)
	if p.AllowEmpty {
		out = append(out, Entry{Key: "", Label: p.EmptyLabel, Checked: s.Value == ""})
	}
	for i, o := range p.Options {
		if o.Group != "" && (i == 0 || p.Options[i-1].Group != o.Group) {
			out = append(out, Section(o.Group))
		}
		out = append(out, Entry{Key: o.Value, Label: o.Label, Hint: o.Hint, Icon: o.Icon, Disabled: o.Disabled, Checked: o.Value == s.Value})
	}
	return out
}

// OpensAsMenu says whether a select with these options opens Flint's menu
// (with a filter box or group headings) instead of the kit's plain list
// (opensAsMenu in selectModel.ts).
func OpensAsMenu(options []Option, search SearchMode, rows int) bool {
	switch search {
	case SearchOn:
		return true
	case SearchAuto:
		if rows >= AutoSearchAt {
			return true
		}
	}
	for _, o := range options {
		if o.Group != "" {
			return true
		}
	}
	return false
}

// Layout draws the trigger at the current origin and, while open, the popup.
func (s *Select) Layout(gtx C, k *Kit, p SelectProps) D {
	enabled := !p.Disabled
	s.trigger.update(gtx, s, enabled)
	if enabled {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: s, Name: key.NameDownArrow}, key.Filter{Focus: s, Name: key.NameUpArrow})
			if !ok {
				break
			}
			if ke, ok := ev.(key.Event); ok && ke.State == key.Press && !s.menu.IsOpen() {
				s.menu.Open()
			}
		}
		if s.trigger.clicked() {
			s.menu.Toggle()
		}
	} else if s.menu.IsOpen() {
		s.menu.Close()
	}

	rows := len(p.Options)
	if p.AllowEmpty {
		rows++
	}
	asMenu := OpensAsMenu(p.Options, p.Search, rows)
	small := p.Size == SM
	h := gtx.Dp(p.Size.Height())
	padX, size := gtx.Dp(8), unit.Sp(13)
	if small {
		padX, size = gtx.Dp(6), 12
	}
	gap := gtx.Dp(6)

	// What the trigger shows.
	var cur *Option
	for i := range p.Options {
		if p.Options[i].Value == s.Value {
			cur = &p.Options[i]
		}
	}
	text, textC := orStr(p.Placeholder, "Select…"), k.C("--fg-muted")
	icon := ""
	switch {
	case cur != nil:
		text, textC, icon = cur.Label, k.C("--fg"), cur.Icon
	case s.Value == "" && p.AllowEmpty:
		text, textC = p.EmptyLabel, k.C("--fg")
	}
	textC = dimIf(textC, p.Disabled)
	labelC := dimIf(k.C("--fg-faint"), p.Disabled)

	chev := gtx.Dp(16)
	ts := TextStyle{Size: size, Color: textC}
	lw, tw, iw := 0, k.TextWidth(gtx, text, ts), 0
	if p.Label != "" {
		lw = k.TextWidth(gtx, p.Label, TextStyle{Size: size}) + gap
	}
	if icon != "" {
		iw = gtx.Dp(16) + gap
	}
	w := 2*padX + lw + iw + tw + gap + chev
	if p.Block {
		w = gtx.Constraints.Max.X
	}
	w = max(min(w, gtx.Constraints.Max.X), gtx.Constraints.Min.X)
	box := image.Rect(0, 0, w, h)
	rad := gtx.Dp(radiusMD)

	open := s.menu.IsOpen()
	border := k.C("--border")
	switch {
	case p.Invalid:
		border = k.C("--danger")
	case open:
		border = k.C("--accent")
	case s.trigger.hovered() && enabled:
		border = k.C("--fg-muted")
	}
	if s.trigger.ringVisible() {
		k.focusHalo(gtx, box, rad, p.Invalid)
		border = k.C("--accent")
	}
	surface(gtx, box, rad, dimIf(k.C("--bg-raised"), p.Disabled), dimIf(border, p.Disabled))

	x := padX
	if p.Label != "" {
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		center(gtx, image.Pt(lw-gap, h), func(gtx C) D { return k.Text(gtx, p.Label, TextStyle{Size: size, Color: labelC}) })
		st.Pop()
		x += lw
	}
	if icon != "" {
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		center(gtx, image.Pt(gtx.Dp(16), h), func(gtx C) D { return k.Icon(gtx, icon, 16, textC) })
		st.Pop()
		x += iw
	}
	avail := max(w-padX-chev-gap-x, 0)
	st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
	center(gtx, image.Pt(min(tw, avail), h), func(gtx C) D {
		gtx.Constraints.Max.X = avail
		return k.Text(gtx, text, ts)
	})
	st.Pop()
	st = op.Offset(image.Pt(w-padX-chev, 0)).Push(gtx.Ops)
	center(gtx, image.Pt(chev, h), func(gtx C) D { return k.Icon(gtx, "chevronDown", 16, dimIf(k.C("--fg-muted"), p.Disabled)) })
	st.Pop()
	s.trigger.add(gtx, s, box, enabled)

	// The popup.
	s.menu.ReturnTo(s)
	mp := MenuProps{
		Entries:     s.entries(p),
		Search:      p.Search,
		Placeholder: "Filter…",
		Align:       p.Align,
		MinWidth:    unit.Dp(128),
		CheckRight:  !asMenu,
	}
	if !asMenu {
		mp.Search = SearchOff
	} else if p.Search == SearchAuto && rows < AutoSearchAt {
		mp.Search = SearchOff // groups without a long list: a menu look, no filter box
	}
	s.menu.Layout(gtx, k, box.Size(), mp)
	if i, ok := s.menu.Chosen(); ok {
		if v := mp.Entries[i].Key; v != s.Value {
			s.Value, s.changed = v, true
		}
	}
	return D{Size: box.Size()}
}

// ContextMenu opens a menu at the pointer on a secondary (right) click over a
// widget: the kit's ContextMenu / frontend's openContextMenu. Keep it between
// frames. The menu is Menu's, so the same keys and filter apply; Open and
// OpenAt are there to open it from code (a keyboard shortcut, a long press).
type ContextMenu struct {
	Menu
	area bool
}

// Layout lays w out and handles the secondary click over it.
func (c *ContextMenu) Layout(gtx C, k *Kit, p MenuProps, w layout.Widget) D {
	d := w(gtx)
	func() {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		defer clip.Rect(image.Rectangle{Max: d.Size}).Push(gtx.Ops).Pop()
		eventOp(gtx, &c.area)
	}()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &c.area, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			c.OpenAt(image.Pt(int(e.Position.X), int(e.Position.Y)))
		}
	}
	c.Menu.Layout(gtx, k, image.Point{}, p)
	return d
}
