package split

import (
	"image"
	"testing"

	"gioui.org/io/pointer"
	"gioui.org/layout"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/internal/wtest"
)

func TestSplitDrag(t *testing.T) {
	for _, axis := range []layout.Axis{layout.Horizontal, layout.Vertical} {
		s := &Split{Axis: axis, Ratio: 0.5, MinFirst: 50, MinSecond: 50, Handle: 5}
		th := theme.Default(true)
		w := wtest.New(image.Pt(405, 405))
		var firstSize image.Point
		frame := func() {
			w.Frame(func(gtx layout.Context) {
				s.Layout(gtx, th,
					func(gtx layout.Context) layout.Dimensions {
						firstSize = gtx.Constraints.Max
						return layout.Dimensions{Size: gtx.Constraints.Max}
					},
					func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: gtx.Constraints.Max} })
			})
		}
		at := func(main int) (int, int) { // a point on the handle: main axis, middle of the cross axis
			p := axis.Convert(image.Pt(main, 200))
			return p.X, p.Y
		}
		frame()
		frame()
		if got := axis.Convert(firstSize).X; got != 200 {
			t.Fatalf("%v: first pane = %d, want 200", axis, got)
		}
		x, y := at(202) // the handle spans 200..205
		w.Press(x, y, pointer.ButtonPrimary)
		frame()
		x, y = at(262) // +60
		w.Drag(x, y)
		frame()
		frame()
		if got := axis.Convert(firstSize).X; got != 260 {
			t.Errorf("%v: after dragging 60 px the first pane is %d, want 260", axis, got)
		}
		x, y = at(-500) // far past the minimum
		w.Drag(x, y)
		frame()
		frame()
		if got := axis.Convert(firstSize).X; got != 50 {
			t.Errorf("%v: past the minimum the first pane is %d, want 50", axis, got)
		}
		w.Release(x, y, pointer.ButtonPrimary)
		frame()
	}
}
