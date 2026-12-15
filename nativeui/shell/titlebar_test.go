package shell

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/nativeui/theme"
)

// The title bar's icon-only items (TitleBar.tsx .tb-icon): 28 dp squares
// from the right end, Hidden ones left out, Disabled ones not clickable;
// with Drag the empty parts, and only they, move the window.
func TestTitleBarIconItemsAndDragAreas(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	var clicked []string
	disabled := true
	s.AddTitleItem(BarItem{ID: "a", Side: Right, Order: 1, Icon: "play",
		Disabled: func() bool { return disabled }, OnClick: func() { clicked = append(clicked, "a") }})
	s.AddTitleItem(BarItem{ID: "b", Side: Right, Order: 2, Icon: "stop", OnClick: func() { clicked = append(clicked, "b") }})
	s.AddTitleItem(BarItem{ID: "c", Side: Right, Order: 3, Icon: "terminal",
		Hidden: func() bool { return true }, OnClick: func() { clicked = append(clicked, "c") }})
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600))}
		s.Layout(gtx)
		r.Frame(ops)
	}
	click := func(x float32) {
		p := f32.Pt(x, 20)
		r.Queue(
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p},
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p},
		)
		frame()
		frame()
	}
	frame()
	// From the right: 6 dp of padding, b (28 dp, 2 dp gap), a; c is hidden.
	bX, aX := float32(800-6-2-14), float32(800-6-2-28-2-14)
	click(bX)
	click(aX)
	disabled = false
	frame()
	click(aX)
	if len(clicked) != 2 || clicked[0] != "b" || clicked[1] != "a" {
		t.Fatalf("clicked %v, want [b a] (a only once enabled, c hidden)", clicked)
	}
	if _, ok := r.ActionAt(f32.Pt(400, 20)); ok {
		t.Fatal("the title bar moves the window without Drag")
	}

	s.SetTitlebar(Titlebar{Height: 38, Inset: 80, Drag: true})
	frame()
	if s.titleH != 38 {
		t.Fatalf("title bar height %d, want 38", s.titleH)
	}
	for _, x := range []float32{40, 400} {
		if a, ok := r.ActionAt(f32.Pt(x, 20)); !ok || a != system.ActionMove {
			t.Fatalf("at x=%v: action %v %v, want ActionMove (the inset and the gap)", x, a, ok)
		}
	}
	if _, ok := r.ActionAt(f32.Pt(bX, 20)); ok {
		t.Fatal("a button moves the window")
	}
	if _, ok := r.ActionAt(f32.Pt(400, 100)); ok {
		t.Fatal("below the title bar moves the window")
	}
}
