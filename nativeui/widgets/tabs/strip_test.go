package tabs

import (
	"image"
	"testing"

	"gioui.org/io/pointer"
	"gioui.org/layout"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/internal/wtest"
)

func setup(s *State) (*Strip, *wtest.Window, func()) {
	st := &Strip{State: s}
	th := theme.Default(true)
	w := wtest.New(image.Pt(400, 32))
	frame := func() { w.Frame(func(gtx layout.Context) { st.Layout(gtx, th, w.Shaper) }) }
	frame()
	frame()
	return st, w, frame
}

func click(w *wtest.Window, frame func(), x int, b pointer.Buttons) {
	w.Press(x, 16, b)
	w.Release(x, 16, b)
	frame()
	frame()
}

func TestStripActivateAndMiddleClose(t *testing.T) {
	s := state("a", "b", "c")
	_, w, frame := setup(s)
	click(w, frame, 5, pointer.ButtonPrimary)
	check(t, s, "[a] b c")
	click(w, frame, 5, pointer.ButtonTertiary) // middle click on the first tab
	check(t, s, "[b] c")
}

func TestStripOnClose(t *testing.T) {
	s := state("a", "b")
	st, w, frame := setup(s)
	var asked []int
	st.OnClose = func(i int) { asked = append(asked, i) }
	click(w, frame, 5, pointer.ButtonTertiary)
	check(t, s, "a [b]") // the handler decides: nothing closed
	if len(asked) != 1 || asked[0] != 0 {
		t.Errorf("OnClose calls = %v", asked)
	}
}

func TestStripCloseButton(t *testing.T) {
	s := state("a")
	_, w, frame := setup(s)
	// The single tab is active, so its close button is shown: find it by scanning.
	hit := -1
	for x := 0; x < 80 && hit < 0; x++ {
		click(w, frame, x, pointer.ButtonPrimary)
		if s.Len() == 0 {
			hit = x
		}
	}
	// Text "a" at 12 px + ~8 px wide, then an 8 px gap and a 16 px box: about x 28..44.
	if hit < 24 || hit > 48 {
		t.Errorf("close button hit at x=%d, want about 28..44", hit)
	}
}

func TestStripManyTabsNoPanic(t *testing.T) {
	s := &State{}
	for i := 0; i < 200; i++ {
		s.Open(Tab{ID: string(rune('A' + i)), Title: "a rather long file name.go", Dirty: i%2 == 0})
	}
	_, w, frame := setup(s)
	s.Activate(0)
	frame()
	s.Activate(150)
	frame()
	frame()
	w.Move(10, 10)
	frame()
	for i := 199; i >= 0; i-- {
		s.Close(i)
		frame()
	}
}
