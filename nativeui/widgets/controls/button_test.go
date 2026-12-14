package controls

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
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

// A click that opens a dialog with a field: the owner reads Clicked before
// the layout, so the activation shows in the next frame. The button asks for
// that frame itself, so the field has the focus before the next key arrives
// (it used to wait for that key, which then went to the button).
func TestButtonActivationAsksForTheNextFrame(t *testing.T) {
	h := newHarness(image.Pt(300, 200))
	var b Button
	var in Input
	open, focusAsked := false, false
	f := func(gtx C, k *Kit) {
		if b.Clicked() {
			open = true
		}
		b.Layout(gtx, k, ButtonProps{Label: "New", Size: SM})
		if open {
			if !focusAsked {
				focusAsked = true
				in.Focus(gtx)
			}
			layoutAt(gtx, image.Pt(0, 100), func(gtx C) { in.Layout(gtx, k, InputProps{}) })
		}
	}
	h.frames(2, f)
	if _, wake := h.Router.WakeupTime(); wake {
		t.Fatal("idle window asks for frames")
	}
	h.click(10, 10)
	h.frame(f) // the click is read here
	if open {
		t.Fatal("test assumption: the activation shows in the next frame")
	}
	// The window runs frames while the router asks for them, and only those.
	for range 5 {
		if _, wake := h.Router.WakeupTime(); !wake {
			break
		}
		h.frame(f)
	}
	if !open || !h.focused(in.Tag()) {
		t.Fatalf("after the click's frames: open %v, field focused %v", open, h.focused(in.Tag()))
	}
	h.typeText(&in.ed, "q")
	h.frames(2, f)
	eq(t, "first key", in.Text(), "q")
}

// ClickedWith gives the modifiers of each activation (⌥-click sends an agent
// request right away); a Tooltip wraps the button without taking its clicks.
func TestButtonClickModifiersAndTooltip(t *testing.T) {
	altClick := func(h *harness, x, y int, m key.Modifiers) {
		at := f32.Pt(float32(x), float32(y))
		h.Router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at, Modifiers: m},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at, Modifiers: m},
		)
	}
	h := newHarness(image.Pt(300, 100))
	var b Button
	var got []key.Modifiers
	f := func(gtx C, k *Kit) {
		for {
			m, ok := b.ClickedWith()
			if !ok {
				break
			}
			got = append(got, m)
		}
		b.Layout(gtx, k, ButtonProps{Label: "Fix", Size: SM, Tooltip: TooltipProps{Text: "⌥-click sends it"}})
	}
	h.frames(2, f)
	altClick(h, 10, 10, key.ModAlt)
	h.frames(2, f)
	altClick(h, 10, 10, 0)
	h.frames(2, f)
	if len(got) != 2 || got[0] != key.ModAlt || got[1] != 0 {
		t.Fatalf("modifiers %v, want [Alt 0]", got)
	}
	if !b.tip.inside {
		t.Error("the tooltip should see the pointer resting on the button")
	}

	h = newHarness(image.Pt(300, 100))
	var ib IconButton
	var mods []key.Modifiers
	g := func(gtx C, k *Kit) {
		if m, ok := ib.ClickedWith(); ok {
			mods = append(mods, m)
		}
		layoutAt(gtx, image.Pt(150, 0), func(gtx C) {
			ib.Layout(gtx, k, IconButtonProps{Icon: "plus", Size: SM, Tooltip: TooltipProps{Text: "Add"}})
		})
	}
	h.frames(2, g)
	altClick(h, 160, 10, key.ModAlt)
	h.frames(2, g)
	if len(mods) != 1 || mods[0] != key.ModAlt || !ib.tip.inside {
		t.Fatalf("icon button: modifiers %v, tip sees the pointer %v", mods, ib.tip.inside)
	}
}
