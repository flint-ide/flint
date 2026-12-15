//go:build darwin && !headless && cgo

package main

import (
	"math"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/unit"

	"flint/nativeui/platform"
	"flint/nativeui/shell"
)

// macTitlebar puts the content under a transparent title bar: the
// traffic lights sit on Flint's own bar (TitleBar.tsx), whose empty parts
// move the window.
//
// Gio's Configure (every app.Window.Option, e.g. the backend's SetTitle)
// puts the system's title bar back, so apply runs again after each batch
// of window operations. It runs the AppKit calls through Window.Run, on
// the thread of the native event loop, as Option does.
type macTitlebar struct {
	view    uintptr
	applied bool
}

func (t *macTitlebar) event(e event.Event) {
	if v, ok := e.(app.AppKitViewEvent); ok {
		t.view, t.applied = v.View, false
	}
}

// apply sets the unified title bar up when it isn't (or Option may have
// undone it: again) and gives the shell its height and inset.
func (t *macTitlebar) apply(w *app.Window, s *shell.Shell, again bool) {
	if t.view == 0 || (t.applied && !again) {
		return
	}
	var m platform.Titlebar
	var err error
	w.Run(func() {
		if err = platform.UnifiedTitlebar(t.view); err == nil {
			m = platform.TitlebarMetrics(t.view)
		}
	})
	if err != nil {
		return // no NSWindow yet: the next round
	}
	first := !t.applied
	t.applied = true
	if !first {
		return
	}
	// TitleBar.tsx's useTitlebarMetrics: three buttons 6 pt apart, then
	// 14 pt of room; 80 when AppKit reports nothing. The bar stays 40 pt
	// (the web UI's default) unless AppKit's own title bar is taller.
	tb := shell.Titlebar{Height: 40, Inset: 80, Drag: true}
	if m.Height > 40 {
		tb.Height = unit.Dp(math.Round(m.Height))
	}
	if m.ButtonWidth > 0 {
		tb.Inset = unit.Dp(math.Round(m.ButtonsLeft + 3*m.ButtonWidth + 2*6 + 14))
	}
	s.SetTitlebar(tb)
}
