package split

import (
	"image"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"flint/nativeui/theme"
	"flint/nativeui/widgets/internal/draw"
)

// Split lays out two panes separated by a draggable handle. Keep it between
// frames: it holds the ratio and the drag state.
type Split struct {
	// Axis is layout.Horizontal for panes side by side (the first on the
	// left) and layout.Vertical for panes stacked (the first on top).
	Axis layout.Axis
	// Ratio is the first pane's share (0..1) of the space beside the handle;
	// the drag changes it. Zero is taken as 0.5 until the first drag; to
	// start with a pane collapsed to its minimum, set a tiny positive value.
	Ratio float32
	// MinFirst and MinSecond are the smallest sizes of the panes along the
	// axis. They default to 0.
	MinFirst, MinSecond unit.Dp
	// Handle is the thickness of the handle; it defaults to 5 dp.
	Handle unit.Dp

	drag gesture.Drag
	grab float32 // pointer position along the axis at the last drag event
}

// Layout lays out first and second in the incoming maximum constraints (it
// fills them), the handle painted with the theme's border colour and, while
// dragged, its accent.
func (s *Split) Layout(gtx layout.Context, th *theme.Theme, first, second layout.Widget) layout.Dimensions {
	if s.Ratio == 0 {
		s.Ratio = 0.5
	}
	handleDp := s.Handle
	if handleDp == 0 {
		handleDp = 5
	}
	handle := gtx.Dp(handleDp)
	minF, minS := gtx.Dp(s.MinFirst), gtx.Dp(s.MinSecond)
	size := gtx.Constraints.Max
	total := s.Axis.Convert(size).X

	// Apply the drag: the pointer position is relative to the handle, which
	// moves with the drag, so the delta from the press point is the movement
	// still to apply since the last frame.
	var last float32
	var moved bool
	for {
		e, ok := s.drag.Update(gtx.Metric, gtx.Source, gesture.Axis(s.Axis))
		if !ok {
			break
		}
		p := s.Axis.Convert(image.Pt(int(e.Position.X), int(e.Position.Y))).X
		switch e.Kind {
		case pointer.Press:
			s.grab = float32(p)
		case pointer.Drag:
			last, moved = float32(p), true
		}
	}
	if moved {
		s.Ratio = Dragged(s.Ratio, int(last-s.grab), total, handle, minF, minS)
	}

	firstPx := FirstSize(s.Ratio, total, handle, minF, minS)
	secondPx := max(total-handle-firstPx, 0)
	cross := s.Axis.Convert(size).Y
	at := func(main int) image.Point { return s.Axis.Convert(image.Pt(main, 0)) }
	sz := func(main int) image.Point { return s.Axis.Convert(image.Pt(main, cross)) }

	pane := func(off, n int, w layout.Widget) {
		defer op.Offset(at(off)).Push(gtx.Ops).Pop()
		defer clip.Rect{Max: sz(n)}.Push(gtx.Ops).Pop()
		g := gtx
		g.Constraints = layout.Exact(sz(n))
		w(g)
	}
	pane(0, firstPx, first)
	pane(firstPx+handle, secondPx, second)

	// The handle.
	func() {
		defer op.Offset(at(firstPx)).Push(gtx.Ops).Pop()
		area := image.Rectangle{Max: sz(handle)}
		c := th.Color("--border")
		if s.drag.Dragging() || s.drag.Pressed() {
			c = th.Color("--accent")
		}
		draw.Fill(gtx, c, area)
		defer clip.Rect(area).Push(gtx.Ops).Pop()
		if s.Axis == layout.Horizontal {
			pointer.CursorColResize.Add(gtx.Ops)
		} else {
			pointer.CursorRowResize.Add(gtx.Ops)
		}
		s.drag.Add(gtx.Ops)
	}()
	return layout.Dimensions{Size: size}
}
