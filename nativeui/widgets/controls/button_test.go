package controls

import (
	"image"
	"testing"

	"gioui.org/io/key"
)

func TestButtonClickAndKeys(t *testing.T) {
	h := newHarness(image.Pt(300, 100))
	var a, b Button
	n := map[string]int{}
	f := func(gtx C, k *Kit) {
		if a.Clicked() {
			n["a"]++
		}
		if b.Clicked() {
			n["b"]++
		}
		d := a.Layout(gtx, k, ButtonProps{Label: "One", Size: SM})
		off := d.Size.X + 10
		_ = off
		// second button to the right: use an offset via a fresh gtx origin
		layoutAt(gtx, image.Pt(100, 0), func(gtx C) { b.Layout(gtx, k, ButtonProps{Label: "Two", Variant: Plain, Size: SM}) })
	}
	h.frames(2, f)
	h.click(10, 10)
	h.frames(2, f)
	eq(t, "clicks a", n["a"], 1)
	if !h.focused(&a) {
		t.Error("a click should focus the button")
	}
	if a.press.ringVisible() {
		t.Error("focus by click must not show the ring")
	}
	// Space activates on release; Enter on press.
	h.keyDown(key.NameSpace)
	h.frames(2, f)
	eq(t, "after space down", n["a"], 1)
	h.keyUp(key.NameSpace)
	h.frames(2, f)
	eq(t, "after space up", n["a"], 2)
	h.keyDown(key.NameReturn)
	h.frames(2, f)
	eq(t, "after enter", n["a"], 3)
	// Tab moves to the next button, and it shows the ring.
	h.Router.MoveFocus(key.FocusForward)
	h.frames(2, f)
	if !h.focused(&b) {
		t.Fatal("Tab didn't reach the second button")
	}
	if !b.press.ringVisible() {
		t.Error("keyboard focus should show the ring")
	}
	h.keyDown(key.NameReturn)
	h.frames(2, f)
	eq(t, "b clicks", n["b"], 1)
}

func TestButtonDisabledAndPendingIgnoreInput(t *testing.T) {
	h := newHarness(image.Pt(200, 60))
	var b Button
	clicks := 0
	for _, p := range []ButtonProps{{Label: "x", Disabled: true}, {Label: "x", Pending: true}} {
		f := func(gtx C, k *Kit) {
			if b.Clicked() {
				clicks++
			}
			b.Layout(gtx, k, p)
		}
		h.frames(2, f)
		h.click(10, 10)
		h.frames(2, f)
		h.key(key.NameReturn)
		h.frames(2, f)
	}
	eq(t, "clicks", clicks, 0)
}

func TestButtonSizes(t *testing.T) {
	h := newHarness(image.Pt(400, 100))
	var b Button
	for _, c := range []struct {
		s Size
		h int
	}{{SM, 32}, {MD, 36}, {LG, 40}} {
		var d D
		h.frame(func(gtx C, k *Kit) { d = b.Layout(gtx, k, ButtonProps{Label: "Save", Size: c.s}) })
		eq(t, "height", d.Size.Y, c.h)
	}
	var d D
	h.frame(func(gtx C, k *Kit) { d = b.Layout(gtx, k, ButtonProps{Label: "Save", Block: true}) })
	eq(t, "block width", d.Size.X, 400)
	var ib IconButton
	h.frame(func(gtx C, k *Kit) { d = ib.Layout(gtx, k, IconButtonProps{Icon: "plus", Size: SM}) })
	eq(t, "icon button", d.Size, image.Pt(32, 32))
}
