package controls

import (
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// SearchMode says whether a menu has a filter box.
type SearchMode uint8

const (
	// SearchAuto shows the filter box from AutoSearchAt items (the default).
	SearchAuto SearchMode = iota
	// SearchOn always shows it.
	SearchOn
	// SearchOff never does.
	SearchOff
)

// Align is where a popup's edge sits against its anchor.
type Align uint8

const (
	// AlignStart lines the popup's left edge up with the anchor's (the default).
	AlignStart Align = iota
	// AlignEnd lines the right edges up.
	AlignEnd
)

// MenuProps are what a Menu shows.
type MenuProps struct {
	Entries []Entry
	Search  SearchMode
	// Placeholder is the filter box's hint ("Filter…").
	Placeholder string
	// EmptyText is shown for an empty menu ("Nothing here"); "No matches"
	// shows when a filter leaves nothing.
	EmptyText string
	// MinWidth is the narrowest the popup gets (200 dp; the popup is as wide
	// as its longest row, up to 560 dp, and at least as wide as its anchor).
	MinWidth unit.Dp
	// MaxHeight limits the popup's height (420 dp, as Dropdown.tsx); it
	// scrolls beyond.
	MaxHeight unit.Dp
	Align     Align
	// CheckRight draws the check mark of the chosen row at the row's end with
	// no check column before the label: the look of the kit's Select list
	// instead of Flint's menu.
	CheckRight bool
}

// Menu is a popup list of entries: Flint's Dropdown menu and the kit's
// DropdownMenu. Keep it between frames and lay it out every frame, right
// after the widget it hangs from (same origin: the popup opens below that
// widget, or at a point with OpenAt for a context menu). It draws on top of
// the rest of the frame and closes on a click outside, Escape or Tab.
//
// Keys, as in Dropdown.tsx: Down and Up move the highlight over the
// selectable rows (they stop at the ends), Home and End jump (when there is
// no filter box), PageUp and PageDown move by 8, Enter chooses; typing
// selects by label start (when there is no filter box); with a filter box
// typing filters by label, hint and keywords. The highlight starts on the
// checked row. A mouse move highlights, a click chooses.
type Menu struct {
	open       bool
	at         *image.Point
	justOpened bool
	search     Input
	lastQuery  string
	cursor     int
	scroll     int
	reveal     bool
	ty         Typeahead
	returnTo   event.Tag
	restore    bool
	chosen     int
	hasChosen  bool
	pressedRow int
	scrimTag   bool
	listTag    bool
}

// Open opens the menu below the widget it is laid out after.
func (m *Menu) Open() { m.openWith(nil) }

// OpenAt opens the menu with its corner at p (in the coordinates the menu is laid out in).
func (m *Menu) OpenAt(p image.Point) { m.openWith(&p) }

func (m *Menu) openWith(at *image.Point) {
	if m.open {
		m.at = at
		return
	}
	m.open, m.at, m.justOpened = true, at, true
	m.cursor, m.scroll, m.lastQuery = -2, 0, ""
	m.search.SetText("")
	m.pressedRow = -1
	m.reveal = true
}

// Close closes the menu and returns the focus to the widget set with ReturnTo.
func (m *Menu) Close() {
	if m.open {
		m.open = false
		m.restore = true
	}
}

// Toggle opens a closed menu and closes an open one.
func (m *Menu) Toggle() {
	if m.open {
		m.Close()
	} else {
		m.Open()
	}
}

// IsOpen reports whether the menu is open.
func (m *Menu) IsOpen() bool { return m.open }

// ReturnTo sets the focus tag the keyboard focus goes back to when the menu closes.
func (m *Menu) ReturnTo(tag event.Tag) { m.returnTo = tag }

// Chosen returns the index in MenuProps.Entries of the entry chosen since the
// last call.
func (m *Menu) Chosen() (int, bool) {
	i, ok := m.chosen, m.hasChosen
	m.hasChosen = false
	return i, ok
}

// Row metrics in dp (.dd-item, .dd-section, .dd-separator, .dd-empty in style.css).
const (
	menuItemH  = 28
	menuSectH  = 25 // 8 + 3 padding and one 10 px line at 1.4
	menuSepH   = 9  // a 1 px line with 4 px margins
	menuEmptyH = 34
	menuPad    = 4
	menuNatMax = 60 // rows measured for the natural width
)

func (m *Menu) withSearch(p MenuProps) bool {
	switch p.Search {
	case SearchOn:
		return true
	case SearchOff:
		return false
	}
	return CountItems(p.Entries) >= AutoSearchAt
}

// Layout handles the menu's input and, while it is open, draws it on top of
// the frame. anchor is the size of the widget it hangs from (zero for a menu
// opened with OpenAt).
func (m *Menu) Layout(gtx C, k *Kit, anchor image.Point, p MenuProps) D {
	if !m.open {
		if m.restore {
			m.restore = false
			if m.returnTo != nil {
				gtx.Execute(key.FocusCmd{Tag: m.returnTo})
			}
		}
		return D{}
	}
	withSearch := m.withSearch(p)
	var focusTag event.Tag = m
	if withSearch {
		focusTag = &m.search.ed
	}
	if m.justOpened {
		m.justOpened = false
		gtx.Execute(key.FocusCmd{Tag: focusTag})
	}
	query := ""
	if withSearch {
		query = m.search.Text()
	}
	vis := FilterEntries(p.Entries, query)
	if query != m.lastQuery || m.cursor == -2 {
		m.lastQuery = query
		m.cursor = cursorStart(p.Entries, vis)
		m.reveal = true
	}
	m.cursor = min(m.cursor, len(vis)-1)
	m.handleKeys(gtx, p, vis, withSearch, focusTag)
	if !m.open {
		return D{}
	}

	// Geometry (px).
	rowH := func(e Entry) int {
		switch e.Kind {
		case EntrySeparator:
			return gtx.Dp(menuSepH)
		case EntrySection:
			return gtx.Dp(menuSectH)
		}
		return gtx.Dp(menuItemH)
	}
	tops := make([]int, len(vis)+1)
	for n, i := range vis {
		tops[n+1] = tops[n] + rowH(p.Entries[i])
	}
	contentH := tops[len(vis)]
	if len(vis) == 0 {
		contentH = gtx.Dp(menuEmptyH)
	}
	pad := gtx.Dp(menuPad)
	searchH := 0
	if withSearch {
		searchH = gtx.Dp(6) + gtx.Dp(SM.Height()) + gtx.Dp(2)
	}
	maxH := gtx.Dp(p.MaxHeight)
	if p.MaxHeight == 0 {
		maxH = gtx.Dp(420)
	}
	listH := min(contentH, max(maxH-searchH-2*pad, rowH(Entry{})))
	popupH := searchH + listH + 2*pad
	width := m.width(gtx, k, p, vis, anchor, withSearch)

	// Position.
	var pos image.Point
	if m.at != nil {
		pos = image.Pt(m.at.X, m.at.Y+gtx.Dp(2))
	} else {
		pos = image.Pt(0, anchor.Y+gtx.Dp(4))
		if p.Align == AlignEnd {
			pos.X = anchor.X - width
		}
	}

	// Scroll bookkeeping.
	maxScroll := max(contentH-listH, 0)
	if m.reveal && m.cursor >= 0 && m.cursor < len(vis) {
		top, bot := tops[m.cursor], tops[m.cursor+1]
		// Keep a heading above the first row in view.
		if m.cursor > 0 && p.Entries[vis[m.cursor-1]].Kind == EntrySection {
			top = tops[m.cursor-1]
		}
		if top < m.scroll {
			m.scroll = top
		} else if bot > m.scroll+listH {
			m.scroll = bot - listH
		}
		m.reveal = false
	}
	m.scroll = min(max(m.scroll, 0), maxScroll)

	// The scrim catches a click outside the popup (it is drawn under it).
	m.pointer(gtx, p, vis, tops, listH, searchH, pad, maxScroll)
	if !m.open {
		return D{}
	}
	overlay(gtx, image.Pt(0, 0), func(gtx C) D {
		defer op.Offset(image.Pt(-1<<15, -1<<15)).Push(gtx.Ops).Pop()
		defer clip.Rect(image.Rect(0, 0, 1<<16, 1<<16)).Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &m.scrimTag)
		return D{}
	})
	overlay(gtx, pos, func(gtx C) D {
		box := image.Rect(0, 0, width, popupH)
		rad := gtx.Dp(12)
		shadow(gtx, box, rad, 0.8)
		surface(gtx, box, rad, k.C("--bg-raised"), mix(k.C("--bg-raised"), k.C("--fg"), 0.12))
		func() { // the menu itself is the focus target when there is no filter box
			defer clip.Rect(box).Push(gtx.Ops).Pop()
			event.Op(gtx.Ops, m)
		}()
		if withSearch {
			st := op.Offset(image.Pt(gtx.Dp(6), gtx.Dp(6))).Push(gtx.Ops)
			g := gtx
			g.Constraints = gtxExact(width-2*gtx.Dp(6), gtx.Dp(SM.Height()))
			m.search.Layout(g, k, InputProps{Size: SM, Placeholder: orStr(p.Placeholder, "Filter…")})
			st.Pop()
		}
		list := image.Rect(0, searchH+pad, width, searchH+pad+listH)
		m.drawList(gtx, k, p, vis, tops, list, maxScroll)
		return D{Size: box.Size()}
	})
	return D{}
}

func orStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// width is the popup's width: its longest of the first menuNatMax rows, at
// least the anchor's and MinWidth, at most 560 dp.
func (m *Menu) width(gtx C, k *Kit, p MenuProps, vis []int, anchor image.Point, withSearch bool) int {
	minW := gtx.Dp(200)
	if p.MinWidth > 0 {
		minW = gtx.Dp(p.MinWidth)
	}
	if p.CheckRight {
		minW = gtx.Dp(128)
		if p.MinWidth > 0 {
			minW = gtx.Dp(p.MinWidth)
		}
	}
	w := max(minW, anchor.X)
	ts := TextStyle{Size: 13, Weight: font.Medium}
	hs := TextStyle{Size: 11}
	nat := 0
	for n, i := range vis {
		if n >= menuNatMax {
			break
		}
		e := p.Entries[i]
		if e.Kind != EntryItem {
			if e.Kind == EntrySection {
				nat = max(nat, k.TextWidth(gtx, strings.ToUpper(e.Label), TextStyle{Size: 10})+gtx.Dp(20))
			}
			continue
		}
		rw := k.TextWidth(gtx, e.Label, ts) + gtx.Dp(4+8)
		if !p.CheckRight {
			rw += gtx.Dp(12 + 8)
		} else {
			rw += gtx.Dp(32)
		}
		if e.Icon != "" {
			rw += gtx.Dp(16 + 8)
		}
		if e.Hint != "" {
			rw += gtx.Dp(16) + min(k.TextWidth(gtx, e.Hint, hs), gtx.Dp(260))
		}
		if e.Kbd != "" {
			rw += gtx.Dp(8) + k.TextWidth(gtx, e.Kbd, TextStyle{Size: 10}) + gtx.Dp(14)
		}
		nat = max(nat, rw+2*gtx.Dp(menuPad))
	}
	w = max(w, nat)
	w = min(w, gtx.Dp(560))
	if withSearch {
		w = max(w, gtx.Dp(200))
	}
	return w
}

// handleKeys reads the keyboard input of the open menu.
func (m *Menu) handleKeys(gtx C, p MenuProps, vis []int, withSearch bool, focusTag event.Tag) {
	filters := []event.Filter{
		key.Filter{Focus: focusTag, Name: key.NameDownArrow},
		key.Filter{Focus: focusTag, Name: key.NameUpArrow},
		key.Filter{Focus: focusTag, Name: key.NamePageDown},
		key.Filter{Focus: focusTag, Name: key.NamePageUp},
		key.Filter{Focus: focusTag, Name: key.NameReturn, Optional: key.ModShortcut | key.ModAlt | key.ModShift},
		key.Filter{Focus: focusTag, Name: key.NameEnter, Optional: key.ModShortcut | key.ModAlt | key.ModShift},
		key.Filter{Focus: focusTag, Name: key.NameEscape},
		key.Filter{Focus: focusTag, Name: key.NameTab, Optional: key.ModShift},
	}
	if !withSearch {
		filters = append(filters,
			key.FocusFilter{Target: m},
			key.Filter{Focus: focusTag, Name: key.NameHome},
			key.Filter{Focus: focusTag, Name: key.NameEnd},
		)
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		switch e := ev.(type) {
		case key.EditEvent:
			if !withSearch {
				if c := m.ty.Type(p.Entries, vis, m.cursor, firstRune(e.Text), gtx.Now); c >= 0 {
					m.cursor, m.reveal = c, true
				}
			}
		case key.Event:
			if e.State != key.Press {
				continue
			}
			switch e.Name {
			case key.NameDownArrow:
				m.cursor, m.reveal = cursorMove(p.Entries, vis, m.cursor, 1), true
			case key.NameUpArrow:
				m.cursor, m.reveal = cursorMove(p.Entries, vis, m.cursor, -1), true
			case key.NamePageDown:
				m.cursor, m.reveal = cursorMove(p.Entries, vis, m.cursor, 8), true
			case key.NamePageUp:
				m.cursor, m.reveal = cursorMove(p.Entries, vis, m.cursor, -8), true
			case key.NameHome:
				m.cursor, m.reveal = cursorEdge(p.Entries, vis, false), true
			case key.NameEnd:
				m.cursor, m.reveal = cursorEdge(p.Entries, vis, true), true
			case key.NameReturn, key.NameEnter:
				m.choose(p, vis, m.cursor)
			case key.NameEscape, key.NameTab:
				m.Close()
			}
		}
		if !m.open {
			return
		}
	}
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

// choose picks the entry at position pos of vis: the menu closes and the
// entry's OnSelect runs.
func (m *Menu) choose(p MenuProps, vis []int, pos int) {
	if pos < 0 || pos >= len(vis) {
		return
	}
	e := p.Entries[vis[pos]]
	if !e.selectable() {
		return
	}
	m.chosen, m.hasChosen = vis[pos], true
	m.Close()
	if e.OnSelect != nil {
		e.OnSelect()
	}
}

// rowAt returns the position in vis of the row at y px from the top of the
// list's content (scrolled), or -1.
func rowAt(tops []int, y int) int {
	if y < 0 || len(tops) < 2 || y >= tops[len(tops)-1] {
		return -1
	}
	lo, hi := 0, len(tops)-2
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if tops[mid] <= y {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// pointer handles the scrim and the list's mouse input; the list's area is
// registered in drawList, these are the events it and the scrim got.
func (m *Menu) pointer(gtx C, p MenuProps, vis []int, tops []int, listH, searchH, pad, maxScroll int) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.scrimTag, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok {
			m.Close()
			return
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &m.listTag,
			Kinds:   pointer.Move | pointer.Press | pointer.Release | pointer.Leave | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20},
		})
		if !ok {
			return
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		row := rowAt(tops, int(e.Position.Y)+m.scroll)
		switch e.Kind {
		case pointer.Move:
			if row >= 0 && p.Entries[vis[row]].selectable() {
				m.cursor = row
			}
		case pointer.Press:
			m.pressedRow = row
		case pointer.Release:
			if row >= 0 && row == m.pressedRow {
				m.choose(p, vis, row)
				return
			}
			m.pressedRow = -1
		case pointer.Scroll:
			m.scroll = min(max(m.scroll+int(e.Scroll.Y), 0), maxScroll)
		}
	}
}

// drawList draws the rows that show in list (popup coordinates).
func (m *Menu) drawList(gtx C, k *Kit, p MenuProps, vis, tops []int, list image.Rectangle, maxScroll int) {
	defer op.Offset(list.Min).Push(gtx.Ops).Pop()
	defer clip.Rect(image.Rectangle{Max: list.Size()}).Push(gtx.Ops).Pop()
	pointer.CursorDefault.Add(gtx.Ops)
	event.Op(gtx.Ops, &m.listTag)
	w, h := list.Dx(), list.Dy()
	if len(vis) == 0 {
		msg := orStr(p.EmptyText, "Nothing here")
		if strings.TrimSpace(m.search.Text()) != "" {
			msg = "No matches"
		}
		center(gtx, image.Pt(w, gtx.Dp(menuEmptyH)), func(gtx C) D {
			return k.Text(gtx, msg, TextStyle{Size: 13, Color: k.C("--fg-muted")})
		})
		return
	}
	first := max(rowAt(tops, m.scroll), 0)
	for n := first; n < len(vis); n++ {
		top := tops[n] - m.scroll
		if top >= h {
			break
		}
		e := p.Entries[vis[n]]
		st := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
		m.drawRow(gtx, k, p, e, image.Rect(0, 0, w, tops[n+1]-tops[n]), n == m.cursor)
		st.Pop()
	}
	// A thin scrollbar when the content is taller than the list.
	if maxScroll > 0 {
		total := tops[len(tops)-1]
		th := max(h*h/total, gtx.Dp(20))
		ty := (h - th) * m.scroll / maxScroll
		bw := gtx.Dp(4)
		fillRR(gtx, alpha(k.C("--fg-faint"), 0.7), image.Rect(w-bw-gtx.Dp(2), ty, w-gtx.Dp(2), ty+th), bw/2)
	}
}

// drawRow draws one entry in rect (popup list coordinates, the row's origin at 0,0).
func (m *Menu) drawRow(gtx C, k *Kit, p MenuProps, e Entry, r image.Rectangle, cursor bool) {
	pad := gtx.Dp(menuPad)
	switch e.Kind {
	case EntrySeparator:
		y := r.Dy() / 2
		fillRect(gtx, k.C("--border"), image.Rect(gtx.Dp(6)+pad, y, r.Dx()-gtx.Dp(6)-pad, y+max(gtx.Dp(1), 1)))
		return
	case EntrySection:
		// .dd-section: 10 px uppercase, 0.06em spacing, --fg-faint.
		st := op.Offset(image.Pt(pad+gtx.Dp(10), gtx.Dp(8))).Push(gtx.Ops)
		g := gtx
		g.Constraints.Max.X = r.Dx() - 2*pad - gtx.Dp(20)
		k.Text(g, strings.ToUpper(e.Label), TextStyle{Size: 10, Color: k.C("--fg-faint")})
		st.Pop()
		return
	}
	disabled := e.Disabled
	row := image.Rect(pad, 0, r.Dx()-pad, r.Dy())
	if cursor {
		fillRR(gtx, k.C("--bg"), row, gtx.Dp(8))
	}
	fg := k.C("--fg")
	if e.Danger {
		fg = k.C("--danger")
	}
	fg = dimIf(fg, disabled)
	if disabled {
		fg = alpha(k.C("--fg"), 0.45)
	}
	x := row.Min.X + gtx.Dp(4)
	mid := func(w, h int) int { return (r.Dy() - h) / 2 }
	if !p.CheckRight {
		if e.Checked {
			st := op.Offset(image.Pt(x, mid(0, gtx.Dp(12)))).Push(gtx.Ops)
			iconsLayout(gtx, "check", 12, k.C("--accent"), 2.4)
			st.Pop()
		}
		x += gtx.Dp(12 + 8)
	} else {
		x = row.Min.X + gtx.Dp(8)
	}
	if e.Icon != "" {
		st := op.Offset(image.Pt(x, mid(0, gtx.Dp(16)))).Push(gtx.Ops)
		k.Icon(gtx, e.Icon, 16, fg)
		st.Pop()
		x += gtx.Dp(16 + 8)
	}
	// Right side first, to know how much room the label has.
	right := row.Max.X - gtx.Dp(8)
	if p.CheckRight {
		right = row.Max.X - gtx.Dp(8)
		if e.Checked {
			st := op.Offset(image.Pt(right-gtx.Dp(16), mid(0, gtx.Dp(16)))).Push(gtx.Ops)
			k.Icon(gtx, "check", 16, k.C("--fg"))
			st.Pop()
		}
		right -= gtx.Dp(24)
	}
	if e.Kbd != "" {
		rec := op.Record(gtx.Ops)
		d := k.Kbd(gtx, e.Kbd, KbdProps{Small: true})
		call := rec.Stop()
		right -= d.Size.X
		st := op.Offset(image.Pt(right, (r.Dy()-d.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		right -= gtx.Dp(8)
	}
	if e.Hint != "" {
		g := gtx
		g.Constraints = layoutMax(min(gtx.Dp(260), max(right-x-gtx.Dp(16+40), 0)), r.Dy())
		rec := op.Record(gtx.Ops)
		d := k.Text(g, e.Hint, TextStyle{Size: 11, Color: dimIf(k.C("--fg-faint"), disabled)})
		call := rec.Stop()
		right -= d.Size.X
		st := op.Offset(image.Pt(right, (r.Dy()-d.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		st.Pop()
		right -= gtx.Dp(16)
	}
	g := gtx
	g.Constraints = layoutMax(max(right-x, 0), r.Dy())
	rec := op.Record(gtx.Ops)
	wgt := font.Medium
	d := k.Text(g, e.Label, TextStyle{Size: 13, Weight: wgt, Color: fg})
	call := rec.Stop()
	st := op.Offset(image.Pt(x, (r.Dy()-d.Size.Y)/2)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	st.Pop()
}
