package shell

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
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
