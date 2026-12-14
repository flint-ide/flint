package controls

import (
	"image"
	"testing"

	"gioui.org/io/key"
)

func f64(v float64) *float64 { return &v }

func TestStepNumber(t *testing.T) {
	cases := []struct {
		in   string
		dir  int
		step float64
		min  *float64
		max  *float64
		want string
	}{
		{"", 1, 0, nil, nil, "1"},
		{"5", -1, 0, nil, nil, "4"},
		{"abc", 1, 0, nil, nil, "1"},
		{"0.1", 1, 0.2, nil, nil, "0.3"}, // no float noise
		{"9", 1, 5, nil, f64(10), "10"},  // clamped
		{"1", -1, 5, f64(0), nil, "0"},
		{"2.50", 1, 1, nil, nil, "3.5"},
		{"-1", 1, 1, nil, nil, "0"},
		{"1e2", 1, 1, nil, nil, "101"},
		{"12", 1, 0, f64(20), f64(30), "20"}, // below min jumps to min
	}
	for _, c := range cases {
		if got := StepNumber(c.in, c.dir, c.step, c.min, c.max); got != c.want {
			t.Errorf("StepNumber(%q, %d, %v) = %q, want %q", c.in, c.dir, c.step, got, c.want)
		}
	}
}

func TestInputTypingSubmitCancel(t *testing.T) {
	h := newHarness(image.Pt(300, 100))
	var in Input
	f := func(gtx C, k *Kit) { in.Layout(gtx, k, InputProps{Placeholder: "name", Size: SM}) }
	h.frames(2, f)
	h.click(20, 16)
	h.frames(2, f)
	if !in.Focused(h.Gtx) {
		t.Fatal("click didn't focus the input")
	}
	h.typeText(&in.ed, "hello")
	h.frames(2, f)
	eq(t, "text", in.Text(), "hello")
	if !in.Changed() {
		t.Error("Changed not reported")
	}
	if in.Changed() {
		t.Error("Changed reported twice")
	}
	h.key(key.NameReturn)
	h.frames(2, f)
	if s, ok := in.Submitted(); !ok || s != "hello" {
		t.Errorf("Submitted = %q, %v", s, ok)
	}
	h.key(key.NameEscape)
	h.frames(2, f)
	if !in.Cancelled() {
		t.Error("Escape not reported")
	}
	if in.Cancelled() {
		t.Error("Cancelled reported twice")
	}
}

func TestInputDisabledAndReadOnly(t *testing.T) {
	h := newHarness(image.Pt(300, 100))
	var in Input
	in.SetText("x")
	for _, p := range []InputProps{{Disabled: true}, {ReadOnly: true}} {
		f := func(gtx C, k *Kit) { in.Layout(gtx, k, p) }
		h.frames(2, f)
		h.click(20, 16)
		h.frames(2, f)
		if p.Disabled && in.Focused(h.Gtx) {
			t.Error("a disabled input took the focus")
		}
		h.typeText(&in.ed, "abc")
		h.frames(2, f)
		eq(t, "text", in.Text(), "x")
	}
}

func TestInputNumber(t *testing.T) {
	h := newHarness(image.Pt(300, 100))
	var in Input
	p := InputProps{Kind: InputNumber, Min: f64(0), Max: f64(3)}
	f := func(gtx C, k *Kit) { in.Layout(gtx, k, p) }
	h.frames(2, f)
	h.click(20, 16)
	h.frames(2, f)
	h.typeText(&in.ed, "1x2")
	h.frames(2, f)
	eq(t, "filtered", in.Text(), "12")
	h.key(key.NameUpArrow)
	h.frames(2, f)
	eq(t, "up clamps to max", in.Text(), "3")
	h.key(key.NameDownArrow)
	h.frames(2, f)
	eq(t, "down", in.Text(), "2")
}

func TestInputPasswordMaskAndReveal(t *testing.T) {
	h := newHarness(image.Pt(300, 100))
	var in Input
	p := InputProps{Kind: InputPassword}
	var d D
	f := func(gtx C, k *Kit) { d = in.Layout(gtx, k, p) }
	h.frames(2, f)
	eq(t, "mask", in.ed.Mask, '•')
	// The eye button sits at the right end of the field, 12 dp padding in.
	h.click(d.Size.X-12-10, d.Size.Y/2)
	h.frames(3, f)
	if !in.Revealed() || in.ed.Mask != 0 {
		t.Errorf("reveal button didn't unmask: revealed=%v mask=%q", in.Revealed(), in.ed.Mask)
	}
}

func TestInputLabelsAndHeights(t *testing.T) {
	h := newHarness(image.Pt(300, 200))
	var in Input
	var d D
	h.frame(func(gtx C, k *Kit) { d = in.Layout(gtx, k, InputProps{Size: SM}) })
	eq(t, "sm", d.Size.Y, 32)
	h.frame(func(gtx C, k *Kit) { d = in.Layout(gtx, k, InputProps{Size: MD}) })
	eq(t, "md", d.Size.Y, 36)
	h.frame(func(gtx C, k *Kit) { d = in.Layout(gtx, k, InputProps{Size: LG}) })
	eq(t, "lg", d.Size.Y, 40)
	h.frame(func(gtx C, k *Kit) { d = in.Layout(gtx, k, InputProps{Size: SM, Label: "Name", Error: "required"}) })
	if d.Size.Y <= 32+14 {
		t.Errorf("label and error should add height, got %d", d.Size.Y)
	}
}

func TestTextAreaSubmitOnMod(t *testing.T) {
	h := newHarness(image.Pt(300, 200))
	var ta TextArea
	p := TextAreaProps{SubmitOnMod: true}
	f := func(gtx C, k *Kit) { ta.Layout(gtx, k, p) }
	h.frames(2, f)
	h.click(20, 20)
	h.frames(2, f)
	h.typeText(&ta.ed, "a")
	h.frames(2, f)
	h.key(key.NameReturn)
	h.frames(2, f)
	eq(t, "enter inserts a newline", ta.Text(), "a\n")
	if _, ok := ta.Submitted(); ok {
		t.Error("plain Enter must not submit")
	}
	h.key(key.NameReturn, key.ModCtrl)
	h.frames(2, f)
	if s, ok := ta.Submitted(); !ok || s != "a\n" {
		t.Errorf("Ctrl+Enter: %q %v", s, ok)
	}
}

func TestInputSelectAll(t *testing.T) {
	var in Input
	in.SetText("héllo")
	if a, b := in.Selection(); a != 5 || b != 5 {
		t.Fatalf("after SetText selection = %d..%d, want the caret at the end", a, b)
	}
	in.SelectAll()
	if a, b := in.Selection(); a != 0 || b != 5 {
		t.Fatalf("SelectAll selection = %d..%d, want 0..5", a, b)
	}
}
