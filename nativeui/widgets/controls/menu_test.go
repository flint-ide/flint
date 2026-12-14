package controls

import (
	"fmt"
	"image"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// menuFixture is a button that opens a menu of entries.
type menuFixture struct {
	h       *harness
	btn     Button
	menu    Menu
	entries []Entry
	picked  []string
	props   MenuProps
	btnSize image.Point
}

func newMenuFixture(n int) *menuFixture {
	f := &menuFixture{h: newHarness(image.Pt(500, 600))}
	for i := 0; i < n; i++ {
		label := fmt.Sprintf("Item %d", i)
		f.entries = append(f.entries, Entry{Label: label, OnSelect: func() { f.picked = append(f.picked, label) }})
	}
	f.menu.ReturnTo(&f.btn)
	return f
}

func (f *menuFixture) frame() {
	f.h.frame(func(gtx C, k *Kit) {
		d := f.btn.Layout(gtx, k, ButtonProps{Label: "Open", Variant: Plain, Size: SM})
		f.btnSize = d.Size
		if f.btn.Clicked() {
			f.menu.Toggle()
		}
		p := f.props
		p.Entries = f.entries
		f.menu.Layout(gtx, k, d.Size, p)
	})
}

func (f *menuFixture) frames(n int) {
	for i := 0; i < n; i++ {
		f.frame()
	}
}

func (f *menuFixture) open() {
	f.frames(2)
	f.h.click(10, 10)
	f.frames(3)
}

func TestMenuKeyboard(t *testing.T) {
	f := newMenuFixture(5)
	f.entries[2].Disabled = true
	f.open()
	if !f.menu.IsOpen() {
		t.Fatal("click on the trigger didn't open the menu")
	}
	if !f.h.focused(&f.menu) {
		t.Error("the open menu should hold the keyboard focus")
	}
	// The highlight starts on the first row; Down skips the disabled row.
	f.h.key(key.NameDownArrow)
	f.frames(2)
	f.h.key(key.NameDownArrow)
	f.frames(2)
	if f.menu.cursor != 3 {
		t.Errorf("cursor = %d after two Downs, want 3 (row 2 is disabled)", f.menu.cursor)
	}
	// Up stops at the first row.
	for i := 0; i < 5; i++ {
		f.h.key(key.NameUpArrow)
		f.frames(2)
	}
	eq(t, "cursor at the top", f.menu.cursor, 0)
	f.h.key(key.NameEnd)
	f.frames(2)
	eq(t, "End", f.menu.cursor, 4)
	f.h.key(key.NameHome)
	f.frames(2)
	eq(t, "Home", f.menu.cursor, 0)
	f.h.key(key.NameDownArrow)
	f.frames(2)
	f.h.key(key.NameReturn)
	f.frames(3)
	if f.menu.IsOpen() {
		t.Error("Enter should close the menu")
	}
	if len(f.picked) != 1 || f.picked[0] != "Item 1" {
		t.Errorf("picked = %v", f.picked)
	}
	if i, ok := f.menu.Chosen(); !ok || i != 1 {
		t.Errorf("Chosen = %d, %v", i, ok)
	}
	if !f.h.focused(&f.btn) {
		t.Error("closing should return the focus to the trigger")
	}
}

func TestMenuEscapeTabAndOutsideClick(t *testing.T) {
	for _, how := range []string{"escape", "tab", "outside"} {
		f := newMenuFixture(3)
		f.open()
		switch how {
		case "escape":
			f.h.key(key.NameEscape)
		case "tab":
			f.h.key(key.NameTab)
		case "outside":
			f.h.click(450, 500)
		}
		f.frames(3)
		if f.menu.IsOpen() {
			t.Errorf("%s: still open", how)
		}
		if len(f.picked) != 0 {
			t.Errorf("%s: picked %v", how, f.picked)
		}
	}
}

func TestMenuClickAndHover(t *testing.T) {
	f := newMenuFixture(4)
	f.open()
	// The popup starts 4 dp under the trigger; rows are 28 dp high after 4 dp of padding.
	rowY := func(i int) int { return f.btnSize.Y + 4 + 4 + i*28 + 14 }
	f.h.Move(20, rowY(2))
	f.frames(2)
	eq(t, "hover moves the highlight", f.menu.cursor, 2)
	f.h.click(20, rowY(3))
	f.frames(3)
	if len(f.picked) != 1 || f.picked[0] != "Item 3" {
		t.Errorf("click picked %v", f.picked)
	}
	if f.menu.IsOpen() {
		t.Error("choosing by click should close the menu")
	}
}

func TestMenuSearchFilters(t *testing.T) {
	f := newMenuFixture(12) // 12 items: a filter box appears
	f.open()
	if !f.menu.withSearch(MenuProps{Entries: f.entries}) {
		t.Fatal("12 items should get a filter box")
	}
	if !f.h.focused(&f.menu.search.ed) {
		t.Fatal("the filter box should hold the focus")
	}
	f.h.typeText(&f.menu.search.ed, "item 1")
	f.frames(3)
	vis := FilterEntries(f.entries, f.menu.search.Text())
	if len(vis) != 3 { // Item 1, Item 10, Item 11
		t.Errorf("filter left %d entries", len(vis))
	}
	f.h.key(key.NameDownArrow)
	f.frames(2)
	f.h.key(key.NameReturn)
	f.frames(3)
	if len(f.picked) != 1 || f.picked[0] != "Item 10" {
		t.Errorf("picked %v, want Item 10 (the second match)", f.picked)
	}
}

func TestMenuTypeahead(t *testing.T) {
	f := newMenuFixture(0)
	for _, l := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
		f.entries = append(f.entries, Entry{Label: l})
	}
	f.open()
	f.h.Router.Queue(key.EditEvent{Text: "c"})
	f.frames(3)
	eq(t, "typeahead c", f.menu.cursor, 2)
	f.h.Router.Queue(key.EditEvent{Text: "x"}) // nothing starts with "cx": the highlight stays
	f.frames(3)
	eq(t, "no match", f.menu.cursor, 2)
}

func TestMenuSearchOffForLongList(t *testing.T) {
	f := newMenuFixture(12)
	f.props.Search = SearchOff
	f.open()
	if f.menu.withSearch(f.props) {
		t.Error("SearchOff ignored")
	}
}

func TestMenuScrollKeepsHighlightVisible(t *testing.T) {
	f := newMenuFixture(60)
	f.props.Search = SearchOff
	f.props.MaxHeight = 200
	f.open()
	f.h.key(key.NameEnd)
	f.frames(3)
	if f.menu.scroll == 0 {
		t.Error("End should scroll the list down")
	}
	f.h.key(key.NameHome)
	f.frames(3)
	eq(t, "Home scrolls back", f.menu.scroll, 0)
	// The wheel scrolls too.
	f.h.Router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: floatPt(30, float32(f.btnSize.Y+40)), Scroll: floatPt(0, 60)})
	f.frames(3)
	if f.menu.scroll != 60 {
		t.Errorf("wheel: scroll = %d", f.menu.scroll)
	}
}

func TestRowAt(t *testing.T) {
	tops := []int{0, 28, 53, 81, 109}
	for y, want := range map[int]int{-1: -1, 0: 0, 27: 0, 28: 1, 52: 1, 53: 2, 108: 3, 109: -1} {
		if got := rowAt(tops, y); got != want {
			t.Errorf("rowAt(%d) = %d, want %d", y, got, want)
		}
	}
	if rowAt(nil, 0) != -1 || rowAt([]int{0}, 0) != -1 {
		t.Error("empty list")
	}
}

func TestContextMenuOpensAtPointer(t *testing.T) {
	h := newHarness(image.Pt(400, 300))
	var cm ContextMenu
	picked := ""
	p := MenuProps{Entries: []Entry{
		Item("Copy", func() { picked = "Copy" }),
		Separator(),
		{Label: "Delete", Danger: true, OnSelect: func() { picked = "Delete" }},
	}}
	f := func(gtx C, k *Kit) {
		cm.Layout(gtx, k, p, func(gtx C) D { return D{Size: image.Pt(400, 300)} })
	}
	h.frames(2, f)
	// A primary click doesn't open it.
	h.click(100, 100)
	h.frames(2, f)
	if cm.IsOpen() {
		t.Fatal("primary click opened the context menu")
	}
	h.Press(100, 100, pointer.ButtonSecondary)
	h.Release(100, 100, pointer.ButtonSecondary)
	h.frames(3, f)
	if !cm.IsOpen() {
		t.Fatal("right click didn't open the context menu")
	}
	if cm.at == nil || *cm.at != image.Pt(100, 100) {
		t.Errorf("opened at %v", cm.at)
	}
	h.key(key.NameDownArrow)
	h.frames(2, f)
	h.key(key.NameReturn)
	h.frames(3, f)
	eq(t, "picked", picked, "Delete")
}
