package hand

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
)

func TestLayoutShowsTheHandOverTheButtonOnly(t *testing.T) {
	var r input.Router
	var c, o widget.Clickable
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Constraints: layout.Exact(image.Pt(400, 300))}
		gtx.Constraints.Min = image.Point{}
		Layout(gtx, &c, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: image.Pt(100, 40)} })
		op.Offset(image.Pt(0, 100)).Add(gtx.Ops)
		Over(gtx, func(gtx layout.Context) layout.Dimensions {
			return o.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: image.Pt(100, 40)} })
		})
		r.Frame(ops)
	}
	frame()
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(50, 20)})
	frame()
	if got := r.Cursor(); got != pointer.CursorPointer {
		t.Fatalf("over the button: cursor %v, want the hand", got)
	}
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(50, 120)})
	frame()
	if got := r.Cursor(); got != pointer.CursorPointer {
		t.Fatalf("over a button in Over: cursor %v, want the hand", got)
	}
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(300, 200)})
	frame()
	if got := r.Cursor(); got != pointer.CursorDefault {
		t.Fatalf("beside the button: cursor %v, want the arrow", got)
	}
}
