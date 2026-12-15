package shell

import (
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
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

// A dropdown (Dropdown.tsx's Menu): filterItems keeps the matching rows
// under their sections, drops separators; it starts on the checked item;
// typing in the filter box narrows it and Enter picks.
func TestDropdownFiltersAndPicks(t *testing.T) {
	items := []MenuItem{
		{Label: "Saved", Section: true},
		{Label: "server", Hint: "go ./cmd/server", Run: func() {}},
		{Label: "Detected", Section: true},
		{Label: "make up", Hint: "make up", Keywords: "make", Run: func() {}},
		{Label: "flint", Hint: "go .", Checked: true, Run: func() {}},
		{Separator: true},
		{Label: "Edit Configuration…", Run: func() {}},
	}
	var got []string
	for _, it := range filterMenu(items, " GO ") {
		got = append(got, it.Label)
	}
	if strings.Join(got, "|") != "Saved|server|Detected|flint" {
		t.Fatalf("filter go: %q", got)
	}
	if n := len(filterMenu(items, "")); n != len(items) {
		t.Fatalf("no query kept %d of %d", n, len(items))
	}

	s := New(Options{Theme: theme.Default(true)})
	picked := ""
	for i := range items {
		if items[i].Run != nil {
			l := items[i].Label
			items[i].Run = func() { picked = l }
		}
	}
	s.OpenDropdown(items, MenuOptions{Anchor: image.Rect(500, 6, 600, 34), MinWidth: 320, Filter: true})
	if s.menu.sel != 4 {
		t.Fatalf("starts on row %d, want the checked one (4)", s.menu.sel)
	}
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600))}
		s.Layout(gtx)
		r.Frame(ops)
	}
	frame()
	frame()
	r.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 0}, Text: "make"})
	frame()
	if got := s.MenuItems(); len(got) != 2 || got[1].Label != "make up" {
		t.Fatalf("filtered to %+v", got)
	}
	r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	frame()
	frame()
	if picked != "make up" || s.MenuOpen() {
		t.Fatalf("picked %q, open %v", picked, s.MenuOpen())
	}
}

// pulse follows @keyframes pulse: full at the start of each second, 0.3
// halfway through.
func TestPulse(t *testing.T) {
	base := time.Unix(100, 0)
	for _, c := range []struct {
		at   time.Duration
		want float32
	}{{0, 1}, {time.Second / 2, 0.3}, {time.Second, 1}} {
		if got := pulse(base.Add(c.at)); got < c.want-0.01 || got > c.want+0.01 {
			t.Errorf("pulse at %v = %v, want %v", c.at, got, c.want)
		}
	}
}

// A picker action without an icon is an empty slot: it keeps the columns
// and does nothing, the picker stays open.
func TestPickerEmptyActionSlot(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	ran := 0
	s.OpenPicker(Picker{Query: func(q string, reply func([]PickItem)) {
		reply([]PickItem{{Label: "main", Actions: []PickAction{{Icon: "terminal", KeepOpen: true, Run: func() { ran++ }}, {}}}})
	}})
	s.PickAction(0, 1)
	if !s.PickerOpen() || ran != 0 {
		t.Fatalf("the empty slot ran (%d) or closed the picker (open %v)", ran, s.PickerOpen())
	}
	s.PickAction(0, 0)
	if ran != 1 {
		t.Fatalf("the action ran %d times", ran)
	}
}
