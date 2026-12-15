// Package shell is the frame of Flint's native window (docs/design/
// native-ui.md): the title bar, the activity bar with its side panels, the
// editor area whose tabs every area opens (files, terminals, chats, diffs…),
// the status bar, and the overlays (command palette and other pickers,
// context menus, dialogs, toasts). Areas (nativeui/<area>) plug into its
// registries; it knows nothing of Flint's backend. It ports the web UI's
// shell: frontend/src/App.tsx, components/layout/*, lib/commands.ts,
// panels/registry.ts, store/editor.ts and components/CommandPalette.tsx.
//
// Everything here is used on the UI goroutine (the window's), except where
// a doc comment says it is safe from any goroutine: Post, Invalidate, Go's
// work, Toast, CopyText, Bus.Publish, Commands.Register, Dialogs.Ask.
package shell

import (
	"image"
	"io"
	"strings"
	"sync"
	"time"

	giofont "gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"flint/nativeui/editor"
	"flint/nativeui/theme"
)

// Host is what the shell needs from the window it is drawn in.
type Host interface {
	// Post runs f on the UI goroutine before the next frame, in the order
	// of the calls; safe from any goroutine.
	Post(f func())
	// Invalidate asks for a frame; safe from any goroutine.
	Invalidate()
}

// Options configure a Shell.
type Options struct {
	Host  Host
	Theme *theme.Theme
	// Mac selects macOS conventions: Mod is ⌘, shortcuts shown as glyphs.
	Mac bool
	// Dialogs is the question queue to draw; nil makes one.
	Dialogs *Dialogs
}

// Shell is the window's frame. Make it with New.
type Shell struct {
	host Host
	Mac  bool

	// Theme is the palette; Mat a Gio material theme made from it (stock
	// widgets, text sizes).
	Theme *theme.Theme
	Mat   *material.Theme
	// UIShaper shapes UI text; MonoShaper editors' and terminals' text
	// (Go Mono, MonoFace), whose glyphs Glyphs caches. One per window.
	UIShaper, MonoShaper *text.Shaper
	MonoFace             giofont.FontFace
	Glyphs               *editor.GlyphCache

	// Bus carries the backend's events to the areas.
	Bus *Bus
	// Commands is the command registry (palette, shortcuts).
	Commands *Commands
	// Dialogs are the modal questions.
	Dialogs *Dialogs

	panels  panels
	tabs    tabArea
	status  bar
	title   bar
	toasts  toasts
	menu    contextMenu
	picker  *pickerState
	palette paletteState
	welcome Welcome
	tip     tooltip
	prompt  *promptState
	modals  []*modalState
	ws      Workspace

	// Where the workbench was drawn last frame (TabContentOrigin).
	titleH, workbenchX, workbenchW int

	overlays overlayState

	pointerTag int
	pointer    image.Point // the last pointer position, window coordinates
	// pointerOut: the pointer left the window. cursorKick: draw one frame
	// with the arrow over the window (macOS, kickCursor).
	pointerOut bool
	cursorKick bool
	kickTag    int
	keyCapture bool // SetKeyCapture: no shortcuts are dispatched
	titlebar   Titlebar
	barAnchor  image.Rectangle // BarAnchor
	fullscreen bool            // WindowFullscreen

	mu   sync.Mutex
	clip *string
}

// New makes the shell and registers its own commands (the palette, tabs,
// the sidebar).
func New(o Options) *Shell {
	s := &Shell{host: o.Host, Mac: o.Mac, Theme: o.Theme}
	s.UIShaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	s.MonoFace = editor.GoMono()
	s.MonoShaper = text.NewShaper(text.WithCollection(append(gofont.Collection(), s.MonoFace)))
	s.Glyphs = editor.NewGlyphCache(s.MonoFace, 0)
	s.Mat = material.NewTheme()
	s.Mat.Shaper = s.UIShaper
	s.matFromTheme()
	s.Bus = NewBus(s.Post)
	s.Commands = NewCommands(o.Mac)
	s.Dialogs = o.Dialogs
	if s.Dialogs == nil {
		s.Dialogs = NewDialogs(s.Invalidate)
	}
	s.tabs.init(s)
	s.panels.init(s)
	s.registerOwnCommands()
	Subscribe(s.Bus, func(e WindowFullscreen) {
		s.fullscreen = e.Fullscreen
		s.Invalidate()
	})
	if o.Mac {
		Subscribe(s.Bus, func(e WindowFocus) {
			if e.Focused {
				s.cursorKick = true
				s.Invalidate()
			}
		})
	}
	return s
}

// matFromTheme sets the material theme's palette and text size from Theme.
func (s *Shell) matFromTheme() {
	s.Mat.Palette = material.Palette{
		Bg: s.Color("--bg-editor"), Fg: s.Color("--fg"),
		ContrastBg: s.Color("--accent"), ContrastFg: s.Color("--accent-fg"),
	}
	s.Mat.TextSize = unit.Sp(13)
	if s.Theme.UISize > 0 {
		s.Mat.TextSize = unit.Sp(s.Theme.UISize)
	}
}

// SetTheme makes t the window's palette (Settings ▸ Appearance). The
// values are copied into the *theme.Theme the shell was made with, so every
// widget holding s.Theme draws the next frame with them; Mat follows.
func (s *Shell) SetTheme(t *theme.Theme) {
	if t == nil {
		return
	}
	*s.Theme = *t
	s.matFromTheme()
	s.Invalidate()
}

// SetKeyCapture turns the shortcut dispatcher off (on) or back on: while it
// is off every key goes to the focused widget, as while the keymap editor
// records a shortcut (lib/commands.ts setKeyCapture).
func (s *Shell) SetKeyCapture(on bool) {
	s.keyCapture = on
	s.Invalidate()
}

// KeyCapture reports whether SetKeyCapture turned the dispatcher off.
func (s *Shell) KeyCapture() bool { return s.keyCapture }

// Post runs f on the UI goroutine before the next frame; safe from any
// goroutine. Without a host (tests) f runs at once.
func (s *Shell) Post(f func()) {
	if s.host == nil {
		f()
		return
	}
	s.host.Post(f)
}

// Invalidate asks for a frame; safe from any goroutine.
func (s *Shell) Invalidate() {
	if s.host != nil {
		s.host.Invalidate()
	}
}

// Go runs work on a goroutine of its own, off the frame loop (backend calls
// block), then done with its result on the UI goroutine, and asks for a
// frame. Every call into the backend from UI code goes through Go (or a
// goroutine that ends in Post).
func Go[T any](s *Shell, work func() (T, error), done func(T, error)) {
	go func() {
		v, err := work()
		s.Post(func() {
			if done != nil {
				done(v, err)
			}
		})
		s.Invalidate()
	}()
}

// CopyText puts text on the clipboard at the next frame; safe from any
// goroutine.
func (s *Shell) CopyText(t string) {
	s.mu.Lock()
	s.clip = &t
	s.mu.Unlock()
	s.Invalidate()
}

func (s *Shell) takeClip() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clip == nil {
		return "", false
	}
	t := *s.clip
	s.clip = nil
	return t, true
}

// FormatKeys shows a shortcut for this platform ("⇧⌘P", "Ctrl+Shift+P").
func (s *Shell) FormatKeys(keys string) string { return FormatKeys(keys, s.Mac) }

// KeyHint is a command's shortcut as shown, "" when it has none.
func (s *Shell) KeyHint(id string) string {
	cmd, ok := s.Commands.Get(id)
	if !ok {
		return ""
	}
	if k := s.Commands.ShownKeys(cmd); k != "" {
		return s.FormatKeys(k)
	}
	return ""
}

// registerOwnCommands: the shell's commands of appCommands.ts.
func (s *Shell) registerOwnCommands() {
	s.Commands.RegisterAll(
		Command{ID: "app.commandPalette", Title: "Find Action…", Category: "General", Keywords: "command palette", Run: s.OpenCommandPalette},
		Command{ID: "nav.back", Title: "Back", Category: "Navigate", Keywords: "previous history", Run: func() { s.tabs.navigate(-1) }},
		Command{ID: "nav.forward", Title: "Forward", Category: "Navigate", Keywords: "next history", Run: func() { s.tabs.navigate(1) }},
		Command{ID: "nav.nextTab", Title: "Next Tab", Category: "Navigate", Keywords: "switch cycle window terminal editor", Run: func() { s.tabs.cycle(1) }},
		Command{ID: "nav.previousTab", Title: "Previous Tab", Category: "Navigate", Keywords: "switch cycle window terminal editor", Run: func() { s.tabs.cycle(-1) }},
		Command{ID: "editor.closeTab", Title: "Close Tab", Category: "Editor", Run: func() {
			if id := s.ActiveTab(); id != "" {
				s.RequestCloseTab(id)
			}
		}},
		// The native editor has no Save key of its own (CodeMirror's Mod+S
		// in the web UI), so Save is dispatched here: Keys, not HintKeys.
		Command{ID: "editor.save", Title: "Save", Category: "Editor", Keys: "Mod+S", IgnoredIn: ScopeTerminal,
			When: func() bool { _, ok := s.activeContent().(Saver); return ok }, Run: s.SaveActive},
		Command{ID: "view.toggleSidebar", Title: "Toggle Sidebar", Category: "View", Keywords: "panel hide show", Run: s.ToggleSidebar},
	)
}

// Layout draws a frame: the whole window.
func (s *Shell) Layout(gtx C) D {
	if t, ok := s.takeClip(); ok {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(t))})
	}
	s.tip.begin()
	dlg := s.Dialogs.current()
	s.overlays.frame(s)
	dispatched := !s.keysHeld()
	if dispatched {
		s.dispatchKeys(gtx)
	}
	size := gtx.Constraints.Max
	FillMax(gtx, s.Color("--bg"))
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			d := s.layoutTitleBar(gtx)
			s.titleH = d.Size.Y
			return d
		}),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					d := s.panels.layoutActivityBar(gtx)
					s.workbenchX = d.Size.X
					return d
				}),
				layout.Flexed(1, func(gtx C) D {
					s.workbenchW = gtx.Constraints.Max.X
					return s.layoutWorkbench(gtx)
				}),
			)
		}),
		layout.Rigid(s.layoutStatusBar),
	)
	s.trackPointer(gtx, size)
	// Overlays, bottom to top: an area's modals, a picker, a prompt, a
	// context menu (opened from any of them), toasts, the tooltip, and the
	// modal question.
	s.layoutModals(gtx)
	if s.picker != nil {
		s.layoutPicker(gtx)
	}
	if s.prompt != nil {
		s.layoutPrompt(gtx)
	}
	if s.menu.open {
		s.menu.layout(gtx, s)
	}
	s.toasts.layout(gtx, s)
	s.tip.layout(gtx, s)
	if dlg != nil {
		s.Dialogs.layout(gtx, s, dlg)
	}
	if !dispatched {
		s.lateKeys(gtx)
	}
	s.kickCursor(gtx, size)
	return D{Size: size}
}

// kickCursor makes macOS show the cursor the window asks for again, after
// the window got the focus back or the pointer came back into it. AppKit
// shows the arrow over other windows and the title bar, and Gio sets the
// cursor only when the one it computes changes (gioui.org/app window.go
// and os_darwin.go windowSetCursor; its gio_onFocus re-set is skipped for
// that reason), so the editor's I-beam or a button's hand didn't come
// back. One frame over the whole window with CursorAllScroll, which Gio
// draws as the arrow on macOS (os_macos.m gio_setCursor), changes the
// computed cursor and back, and Gio sets it again; pointer events pass
// through.
func (s *Shell) kickCursor(gtx C, size image.Point) {
	if !s.cursorKick {
		return
	}
	s.cursorKick = false
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	pointer.CursorAllScroll.Add(gtx.Ops)
	event.Op(gtx.Ops, &s.kickTag)
	pass.Pop()
	area.Pop()
	gtx.Execute(op.InvalidateCmd{})
}

// keysHeld says an overlay or a key capture has the keyboard: no shortcut
// runs.
func (s *Shell) keysHeld() bool {
	return s.Dialogs.current() != nil || s.picker != nil || s.menu.open || s.keyCapture || s.prompt != nil || len(s.modals) != 0
}

// lateKeys asks for the shortcuts after the overlays, in a frame that began
// with one open, so that the router keeps a shortcut pressed right after the
// overlay closes (it drops a key that no handler asked for in the last
// frame). If the overlay closed in this frame the shortcuts run; if one is
// still open, those the overlay did not take are dropped, as before.
func (s *Shell) lateKeys(gtx C) {
	if !s.keysHeld() {
		s.dispatchKeys(gtx)
		return
	}
	filters := s.Commands.KeyFilters(s.focusScope())
	if len(filters) == 0 {
		return
	}
	for {
		if _, ok := gtx.Event(filters...); !ok {
			return
		}
	}
}

// layoutWorkbench: the sidebar (when shown) and the editor area.
func (s *Shell) layoutWorkbench(gtx C) D {
	p := s.panels.current()
	if p == nil || !s.panels.visible {
		return s.tabs.layout(gtx)
	}
	return s.panels.split(gtx, func(gtx C) D { return s.panels.layoutSidebar(gtx, p) }, s.tabs.layout)
}

// dispatchKeys runs the commands of the shortcuts pressed since the last
// frame; asked for first, so no widget sees them (after the overlays when
// a frame began with one open: lateKeys).
func (s *Shell) dispatchKeys(gtx C) {
	scope := s.focusScope()
	filters := s.Commands.KeyFilters(scope)
	if len(filters) == 0 {
		return
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		if cmd, ok := s.Commands.ForKey(e, scope); ok && cmd.Run != nil {
			cmd.Run()
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

// focusScope is where the focus is: the active tab's content says.
func (s *Shell) focusScope() Scope {
	if fs, ok := s.activeContent().(FocusScoper); ok {
		return fs.FocusScope()
	}
	return 0
}

// trackPointer follows the pointer over the window (pass-through, so the
// widgets under it still get every event): context menus and tooltips open
// where it is.
func (s *Shell) trackPointer(gtx C, size image.Point) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.pointerTag, Kinds: pointer.Move | pointer.Press | pointer.Drag | pointer.Release | pointer.Enter | pointer.Leave})
		if !ok {
			break
		}
		if pe, ok := ev.(pointer.Event); ok {
			switch pe.Kind {
			case pointer.Leave:
				s.pointerOut = true
				continue
			case pointer.Enter:
				if s.pointerOut && s.Mac {
					s.cursorKick = true
					s.Invalidate()
				}
				s.pointerOut = false
			}
			s.pointer = pe.Position.Round()
		}
	}
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, &s.pointerTag)
	pass.Pop()
	area.Pop()
}

// tooltip is the hover text shown near the pointer after a moment.
type tooltip struct {
	text, shown string
	since       time.Time
	set         bool
}

const tooltipDelay = 600 * time.Millisecond

func (t *tooltip) begin() { t.set = false }

// Tooltip shows text near the pointer while the widget being laid out is
// hovered (call it each frame while it is).
func (s *Shell) Tooltip(text string) {
	if text == "" {
		return
	}
	s.tip.set = true
	if s.tip.text != text {
		s.tip.text, s.tip.since = text, time.Now()
	}
}

func (t *tooltip) layout(gtx C, s *Shell) {
	if !t.set {
		t.text = ""
		return
	}
	if wait := time.Until(t.since.Add(tooltipDelay)); wait > 0 {
		gtx.Execute(op.InvalidateCmd{At: t.since.Add(tooltipDelay)})
		return
	}
	m := Record(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return Card(gtx, s.Color("--bg-raised"), s.Color("--border"), func(gtx C) D {
			return layout.UniformInset(dp(6)).Layout(gtx, func(gtx C) D {
				l := material.Caption(s.Mat, t.text)
				l.Color = s.Color("--fg")
				return l.Layout(gtx)
			})
		})
	})
	at := s.pointer.Add(image.Pt(gtx.Dp(12), gtx.Dp(16)))
	max := gtx.Constraints.Max
	if at.X+m.Dims.Size.X > max.X {
		at.X = max.X - m.Dims.Size.X
	}
	if at.Y+m.Dims.Size.Y > max.Y {
		at.Y = s.pointer.Y - m.Dims.Size.Y - gtx.Dp(8)
	}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	m.Call.Add(gtx.Ops)
}
