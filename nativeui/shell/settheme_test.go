package shell

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"flint/nativeui/theme"
)

func TestSetThemeChangesTheSharedThemeInPlace(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	held := s.Theme // what areas keep (editors, kits, terminals)
	light := theme.Default(false)
	light.Vars["--accent"] = color.NRGBA{R: 1, G: 2, B: 3, A: 255}
	s.SetTheme(light)
	if s.Theme != held || held.Dark || held.Color("--accent") != (color.NRGBA{R: 1, G: 2, B: 3, A: 255}) {
		t.Fatalf("theme not replaced in place: %+v", held.Color("--accent"))
	}
	if s.Mat.Palette.ContrastBg != light.Vars["--accent"] || s.Mat.Palette.Bg != light.Vars["--bg-editor"] {
		t.Fatal("material palette not updated")
	}
	s.SetTheme(nil) // ignored
	if s.Theme != held {
		t.Fatal("nil theme replaced the theme")
	}
}

func TestKeyCaptureStopsTheDispatcher(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	ran := 0
	s.Commands.Register(Command{ID: "x.test", Title: "Test", Keys: "Ctrl+K", Run: func() { ran++ }})
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600))}
		s.Layout(gtx)
		r.Frame(ops)
	}
	press := func() {
		r.Queue(key.Event{Name: "K", Modifiers: key.ModCtrl, State: key.Press})
		frame()
	}
	frame()
	press()
	if ran != 1 {
		t.Fatalf("shortcut ran %d times, want 1", ran)
	}
	s.SetKeyCapture(true)
	if !s.KeyCapture() {
		t.Fatal("KeyCapture() = false")
	}
	frame()
	press()
	if ran != 1 {
		t.Fatal("a shortcut ran while keys were captured")
	}
	s.SetKeyCapture(false)
	frame()
	press()
	if ran != 2 {
		t.Fatalf("shortcut ran %d times after the capture ended, want 2", ran)
	}
}

// focusContent is a tab content that holds the focus while focused says.
type focusContent struct {
	focused  bool
	focusAsk int
}

func (f *focusContent) Layout(gtx C) D { return D{Size: gtx.Constraints.Max} }
func (f *focusContent) Focus()         { f.focusAsk++ }
func (f *focusContent) Focused() bool  { return f.focused }

func TestOverlaysGiveTheFocusBackAndPromptKeys(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	if _, err := s.RegisterTabKind(TabKind{ID: "k"}); err != nil {
		t.Fatal(err)
	}
	c := &focusContent{}
	s.OpenTab(Tab{ID: "t", Kind: "k", Content: c})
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
	asked := c.focusAsk // activating the tab focused it
	c.focused = true

	var got string
	s.Prompt(PromptOptions{Value: "main.go", SelectFrom: 0, SelectTo: 4, Done: func(v string, ok bool) {
		if ok {
			got = v
		}
	}})
	frame()
	c.focused = false // the prompt took it
	frame()
	if a, b := s.prompt.ed.Selection(); min(a, b) != 0 || max(a, b) != 4 {
		t.Fatalf("selection %d..%d, want the stem 0..4", a, b)
	}
	r.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 4}, Text: "util"})
	frame()
	r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	frame()
	if got != "util.go" || s.PromptOpen() {
		t.Fatalf("answer %q, open %v", got, s.PromptOpen())
	}
	for range 3 {
		frame()
	}
	if c.focusAsk != asked+1 {
		t.Fatalf("focus asked %d times after the prompt, want once", c.focusAsk-asked)
	}

	closed := false
	s.OpenModal(Modal{Title: "M", OnClose: func() { closed = true }})
	frame()
	r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame()
	if !closed || s.ModalOpen() {
		t.Fatal("Escape didn't close the modal")
	}
}

// Menu items: the check column shows when an item is checkable, and RunMods
// gets the modifiers of the pick (⌥-Enter and ⌥-click), Run none.
func TestMenuChecksAndPickModifiers(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600))}
		s.Layout(gtx)
		r.Frame(ops)
	}
	var got []key.Modifiers
	plain := 0
	items := func() []MenuItem {
		return []MenuItem{
			{Label: "Send", RunMods: func(m key.Modifiers) { got = append(got, m) }},
			{Label: "Plain", Checked: true, Run: func() { plain++ }},
		}
	}
	s.OpenMenuAt(items(), image.Pt(10, 10))
	frame()
	frame()
	if !s.menu.checks {
		t.Fatal("a checked item should show the check column")
	}
	r.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModAlt, State: key.Press})
	frame()
	if len(got) != 1 || got[0] != key.ModAlt || s.MenuOpen() {
		t.Fatalf("⌥-Enter: got %v, open %v", got, s.MenuOpen())
	}

	s.OpenMenuAt(items(), image.Pt(10, 10))
	frame()
	frame()
	// The first row: 4 px card inset + 4 px row inset, at (10, 10).
	at := f32.Pt(40, 22)
	r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at, Modifiers: key.ModAlt},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at, Modifiers: key.ModAlt},
	)
	frame()
	if len(got) != 2 || got[1] != key.ModAlt {
		t.Fatalf("⌥-click: got %v", got)
	}

	s.OpenMenuAt([]MenuItem{{Label: "a", Run: func() {}}}, image.Pt(10, 10))
	frame()
	if s.menu.checks {
		t.Fatal("no checkable item: no check column")
	}
	r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	frame()
	s.OpenMenuAt(items()[1:], image.Pt(10, 10))
	frame()
	r.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModAlt, State: key.Press})
	frame()
	if plain != 1 {
		t.Fatalf("Run ran %d times", plain)
	}
}

// A shortcut pressed right after Escape closed a picker runs, also when it
// reached the router before the frame that closed the picker; one pressed
// while the picker is open doesn't run, then or later.
func TestShortcutRightAfterAPickerCloses(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	ran := 0
	s.Commands.Register(Command{ID: "x.test", Title: "Test", Keys: "Ctrl+K", Run: func() { ran++ }})
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600))}
		s.Layout(gtx)
		r.Frame(ops)
	}
	open := func() {
		s.OpenPicker(Picker{Query: func(_ string, reply func([]PickItem)) { reply([]PickItem{{Label: "a"}}) }})
		frame()
		frame()
	}
	ctrlK := key.Event{Name: "K", Modifiers: key.ModCtrl, State: key.Press}
	esc := key.Event{Name: key.NameEscape, State: key.Press}

	open()
	r.Queue(ctrlK)
	frame()
	frame()
	if ran != 0 || !s.PickerOpen() {
		t.Fatalf("with the picker open: ran %d, open %v", ran, s.PickerOpen())
	}

	// Escape and the shortcut in one batch, before a frame.
	r.Queue(esc, ctrlK)
	frame()
	frame()
	if s.PickerOpen() || ran != 1 {
		t.Fatalf("Escape then the shortcut in one batch: open %v, ran %d", s.PickerOpen(), ran)
	}

	// The shortcut after the frame that closed the picker.
	open()
	r.Queue(esc)
	frame()
	r.Queue(ctrlK)
	frame()
	if s.PickerOpen() || ran != 2 {
		t.Fatalf("the shortcut a frame after Escape: open %v, ran %d", s.PickerOpen(), ran)
	}
}

// Only a pointer move selects the picker row under it: a pointer at rest
// doesn't take the selection back from the arrow keys, nor from rows that
// changed under it as the query was typed.
func TestPickerRowFollowsPointerMovesOnly(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600))}
		s.Layout(gtx)
		r.Frame(ops)
	}
	rows := make([]PickItem, 30)
	for i := range rows {
		rows[i].Label = "row"
	}
	s.OpenPicker(Picker{Query: func(_ string, reply func([]PickItem)) { reply(rows) }})
	frame()
	frame()
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(400, 250)})
	frame()
	under := s.PickerSelected()
	if under == 0 {
		t.Fatal("moving the pointer over a row didn't select it")
	}
	r.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	frame()
	frame()
	if got := s.PickerSelected(); got != under+1 {
		t.Fatalf("after Down with the pointer at rest: selected %d, want %d", got, under+1)
	}
	s.RefreshPicker() // the rows change under the pointer
	frame()
	frame()
	if got := s.PickerSelected(); got == under {
		t.Fatal("rows changing under a pointer at rest selected the row under it")
	}
}

// The wheel scrolls a picker's list away from the selection, and it stays
// there; a key that moves the selection brings it back into view, whole.
func TestPickerWheelScrollsAwayFromTheSelection(t *testing.T) {
	s := New(Options{Theme: theme.Default(true)})
	var r input.Router
	ops := new(op.Ops)
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600))}
		s.Layout(gtx)
		r.Frame(ops)
	}
	rows := make([]PickItem, 200)
	for i := range rows {
		rows[i].Label = "row"
	}
	s.OpenPicker(Picker{Query: func(_ string, reply func([]PickItem)) { reply(rows) }})
	frame()
	frame()
	r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(400, 250), Scroll: f32.Pt(0, 400)})
	frame()
	frame()
	first := s.picker.list.Position.First
	if first == 0 {
		t.Fatal("the wheel didn't scroll the list")
	}
	frame()
	if got := s.picker.list.Position.First; got != first || s.PickerSelected() != 0 {
		t.Fatalf("the list went back: first %d → %d, selected %d", first, got, s.PickerSelected())
	}
	r.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
	frame()
	frame()
	if p := s.picker.list.Position; p.First != 1 || p.Offset != 0 {
		t.Fatalf("Down didn't bring the selection back into view: %+v", p)
	}
}

// On macOS the window asks for its cursor again after it got the focus
// back: one frame computes the arrow (CursorAllScroll), the next the
// cursor under the pointer.
func TestCursorIsAskedForAgainOnMac(t *testing.T) {
	s := New(Options{Theme: theme.Default(true), Mac: true})
	var r input.Router
	ops := new(op.Ops)
	var tag int
	frame := func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(800, 600))}
		// An area under the shell with the I-beam, as an editor's.
		area := clip.Rect{Max: image.Pt(800, 600)}.Push(ops)
		pointer.CursorText.Add(ops)
		event.Op(ops, &tag)
		area.Pop()
		s.Layout(gtx)
		r.Frame(ops)
	}
	frame()
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(400, 300)})
	frame()
	if c := r.Cursor(); c != pointer.CursorText {
		t.Fatalf("cursor %v, want the I-beam", c)
	}
	s.Bus.Publish(WindowFocus{Focused: true})
	frame()
	if c := r.Cursor(); c != pointer.CursorAllScroll {
		t.Fatalf("after the focus came back: cursor %v, want the one-frame arrow", c)
	}
	frame()
	if c := r.Cursor(); c != pointer.CursorText {
		t.Fatalf("a frame later: cursor %v, want the I-beam again", c)
	}
}
