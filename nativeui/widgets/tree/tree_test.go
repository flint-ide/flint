package tree

import (
	"image"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/internal/wtest"
)

func TestTreeInput(t *testing.T) {
	m, _ := sample()
	var activated []string
	tr := &Tree{Model: m, RowHeight: 20, OnActivate: func(n Node) { activated = append(activated, n.Name()) }}
	th := theme.Default(true)
	w := wtest.New(image.Pt(200, 100))
	frame := func() { w.Frame(func(gtx layout.Context) { tr.Layout(gtx, th, w.Shaper) }) }

	frame()
	frame()
	// Click the row "a" (rows are 20 px high): it opens and takes the focus.
	w.Press(50, 10, pointer.ButtonPrimary)
	w.Release(50, 10, pointer.ButtonPrimary)
	frame()
	check(t, m, "[a] .b .e f g")
	frame()
	if !w.Gtx.Focused(tr) {
		t.Error("a click didn't focus the tree")
	}

	// Keys while focused: Down twice, Enter on the file "e".
	press := func(n key.Name) {
		w.Router.Queue(key.Event{Name: n, State: key.Press})
		frame()
	}
	press(key.NameDownArrow)
	press(key.NameDownArrow)
	check(t, m, "a .b [.e] f g")
	press(key.NameReturn)
	if len(activated) != 1 || activated[0] != "e" {
		t.Errorf("activated = %v", activated)
	}
	press(key.NameEnd)
	press(key.NameHome)
	check(t, m, "[a] .b .e f g")
	press(key.NameLeftArrow)
	check(t, m, "[a] f g")

	// A click on the empty area below the rows changes nothing.
	w.Press(50, 90, pointer.ButtonPrimary)
	w.Release(50, 90, pointer.ButtonPrimary)
	frame()
	check(t, m, "[a] f g")
}

func TestTreeScrollsToSelection(t *testing.T) {
	var roots []Node
	for i := 0; i < 100; i++ {
		roots = append(roots, file(string(rune('a'+i%26))))
	}
	tr := &Tree{Model: NewModel(roots), RowHeight: 20}
	th := theme.Default(false)
	w := wtest.New(image.Pt(200, 100))
	frame := func() { w.Frame(func(gtx layout.Context) { tr.Layout(gtx, th, w.Shaper) }) }
	frame()
	w.Gtx.Execute(key.FocusCmd{Tag: tr})
	frame()
	for i := 0; i < 8; i++ {
		w.Router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
		frame()
	}
	if sel := tr.Model.Selected(); sel != 7 {
		t.Fatalf("selected %d", sel)
	}
	// 8th row (index 7) ends at y=160 > 100: scrolled so that it is the last visible row.
	if tr.scrollY != 60 {
		t.Errorf("scrollY = %d, want 60", tr.scrollY)
	}
	w.Router.Queue(key.Event{Name: key.NamePageDown, State: key.Press})
	frame()
	if sel := tr.Model.Selected(); sel != 12 { // 100 px / 20 px = 5 rows
		t.Errorf("after PageDown selected %d, want 12", sel)
	}
}
