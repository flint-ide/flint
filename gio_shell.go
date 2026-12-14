//go:build gio && !headless

package main

import (
	"io"
	"runtime"
	"sort"
	"strings"
	"sync"

	"gioui.org/io/clipboard"
	"gioui.org/layout"

	"flint/nativeui/shell"
	"flint/nativeui/theme"
)

// The native window's content (docs/design/native-ui.md): the shell
// (nativeui/shell) with the areas (nativeui/<area>) installed into it. Each
// area has an adapter file here, gio_<area>.go, that registers it
// (registerGioArea) and the decoders of the events it takes (gioEvent), in
// its init; the area package itself knows nothing of package main. This file
// only builds the shell, installs the areas in order, makes the menu's items
// commands and answers the quit handshake.

// gioAreaEnv is what an area's adapter gets to install it.
type gioAreaEnv struct {
	host     *gioHost
	shell    *shell.Shell
	services []any // App.services: the bound APIs
}

// gioService is the bound API of type T among App.services; false when its
// module is off.
func gioService[T any](env *gioAreaEnv) (T, bool) {
	for _, s := range env.services {
		if v, ok := s.(T); ok {
			return v, true
		}
	}
	var zero T
	return zero, false
}

// gioArea is an area of the native window.
type gioArea struct {
	// name is unique ("files", "terminals", "git"…).
	name string
	// order: areas are installed in ascending order (their panels, commands
	// and "+" items are registered in that order).
	order int
	// install registers the area with the shell; the function it returns,
	// if not nil, runs once the first frame is drawn (the area's first
	// backend calls).
	install func(env *gioAreaEnv) (start func())
}

var (
	gioAreasMu sync.Mutex
	gioAreas   []gioArea
)

// registerGioArea adds an area; call it from an init. A name registered
// twice is a programming error: it panics.
func registerGioArea(a gioArea) {
	gioAreasMu.Lock()
	defer gioAreasMu.Unlock()
	for _, o := range gioAreas {
		if o.name == a.name {
			panic("gio: two areas named " + a.name)
		}
	}
	gioAreas = append(gioAreas, a)
}

// sortedGioAreas are the areas by order, then name.
func sortedGioAreas() []gioArea {
	gioAreasMu.Lock()
	defer gioAreasMu.Unlock()
	out := append([]gioArea(nil), gioAreas...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].order != out[j].order {
			return out[i].order < out[j].order
		}
		return out[i].name < out[j].name
	})
	return out
}

// gioBeforeClose is app:before-close: the quit handshake.
type gioBeforeClose struct{}

func init() { gioEventNoData(eventBeforeClose, gioBeforeClose{}) }

// gioShellHost is the shell's Host: the window's goroutine and frames.
type gioShellHost struct{ h *gioHost }

func (g gioShellHost) Post(f func()) { g.h.post(f) }
func (g gioShellHost) Invalidate()   { g.h.window.Invalidate() }

// gioUI is the window's content.
type gioUI struct {
	h      *gioHost
	s      *shell.Shell
	starts []func()

	focused bool // the window has the focus (runGioWindow)

	menuMu    sync.Mutex
	menuUnreg func()
}

// newGioUI builds the shell and installs every area.
func newGioUI(h *gioHost, services []any, dark bool) *gioUI {
	th := theme.Default(dark)
	// Font lookup by the theme's family names isn't done yet (nativeui
	// README): the UI uses the embedded Go font, editors and terminals Go Mono.
	th.UIFont = []string{"Go"}
	s := shell.New(shell.Options{Host: gioShellHost{h}, Theme: th, Mac: runtime.GOOS == "darwin", Dialogs: h.dialogs})
	u := &gioUI{h: h, s: s}
	env := &gioAreaEnv{host: h, shell: s, services: services}
	for _, a := range sortedGioAreas() {
		if start := a.install(env); start != nil {
			u.starts = append(u.starts, start)
		}
	}
	if appAPI, ok := gioService[*AppAPI](env); ok {
		shell.Subscribe(s.Bus, func(gioBeforeClose) {
			s.BeforeQuit(h.app.quitContext(), appAPI.Quit, appAPI.CancelQuit)
		})
	}
	u.setMenu(h.menuItems())
	h.setOnMenu(u.setMenu)
	h.ui.Store(s)
	return u
}

// setMenu makes the menu's items commands ("File › Open Folder…", category
// Menu), replacing the ones of the menu before. Safe from any goroutine.
func (u *gioUI) setMenu(items []menuItem) {
	var cmds []shell.Command
	for _, c := range menuCommands(items, u.h.ShowAbout, u.h.app.quitApp) {
		run := c.run
		cmds = append(cmds, shell.Command{ID: "menu:" + c.label, Title: c.label, Category: "Menu",
			// Menu actions call the backend: off the window's goroutine.
			Run: func() { go run() }})
	}
	u.menuMu.Lock()
	defer u.menuMu.Unlock()
	if u.menuUnreg != nil {
		u.menuUnreg()
	}
	u.menuUnreg = u.s.Commands.RegisterAll(cmds...)
	u.s.Invalidate()
}

// start runs the areas' first work, after the first frame.
func (u *gioUI) start() {
	for _, f := range u.starts {
		f()
	}
}

// layout draws a frame.
func (u *gioUI) layout(gtx layout.Context) {
	if text, ok := u.h.takeClip(); ok {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
	}
	u.s.Layout(gtx)
}
