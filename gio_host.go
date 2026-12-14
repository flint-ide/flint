//go:build gio && !headless

package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"gioui.org/app"
	"gioui.org/io/system"

	"flint/nativeui/shell"
)

// gioHost is the uiHost of the Gio build (`go build -tags gio`,
// docs/design/ui-host.md, "Gio host"): Flint's window drawn with Gio
// instead of a web view. It owns the questions (an in-window dialog), the
// menu's items (commands) and the work the backend's goroutines hand to the
// window's goroutine; the shell (nativeui/shell, set up in gio_shell.go)
// draws the content.
type gioHost struct {
	app    *App
	window *app.Window
	// ui is the window's shell, whose bus Emit publishes the events on;
	// events before it exists are dropped (none of the decoded ones come
	// before the window is up).
	ui      atomic.Pointer[shell.Shell]
	unknown unknownEvents
	dialogs *shell.Dialogs
	pickers gioPickers
	version string

	mu     sync.Mutex
	posts  []func() // state changes, run on the window's goroutine before a frame
	winOps []func() // window options and actions, run after a frame
	clip   *string  // text to put on the clipboard at the next frame
	menu   []menuItem
	onMenu func([]menuItem) // the window's: the menu changed
}

var _ uiHost = (*gioHost)(nil)

func newGioHost(a *App, w *app.Window, version string) *gioHost {
	h := &gioHost{app: a, window: w, version: version}
	h.dialogs = shell.NewDialogs(w.Invalidate)
	h.unknown.debug = os.Getenv("FLINT_GIO_DEBUG") != ""
	h.unknown.out = os.Stderr
	h.pickers.window = w
	return h
}

// post runs f on the window's goroutine before the next frame.
func (h *gioHost) post(f func()) {
	h.mu.Lock()
	h.posts = append(h.posts, f)
	h.mu.Unlock()
	h.window.Invalidate()
}

// winOp runs f on the window's goroutine after the current frame: window
// options and actions (title, raise, close). Gio's Window.Option and Perform
// wait for the platform's event loop; between frames they never wait for a
// frame of their own.
func (h *gioHost) winOp(f func()) {
	h.mu.Lock()
	h.winOps = append(h.winOps, f)
	h.mu.Unlock()
	h.window.Invalidate()
}

// takePosts and takeWinOps hand the queued work to the window's goroutine.
func (h *gioHost) takePosts() []func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.posts
	h.posts = nil
	return p
}

func (h *gioHost) takeWinOps() []func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.winOps
	h.winOps = nil
	return p
}

// takeClip returns the text to copy, if any.
func (h *gioHost) takeClip() (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clip == nil {
		return "", false
	}
	s := *h.clip
	h.clip = nil
	return s, true
}

// Emit decodes the event (decodeGioEvent) and publishes it on the shell's
// bus. The events no area takes are logged once per name when
// FLINT_GIO_DEBUG is set; a menu item's event says in a toast that it isn't
// in the native window yet.
func (h *gioHost) Emit(name string, data ...any) {
	s := h.ui.Load()
	if v, ok := decodeGioEvent(name, data); ok && s != nil && s.Bus.Publish(v) {
		return
	}
	h.unknown.note(name)
	if s != nil && isMenuEvent(name) {
		s.Toast(fmt.Sprintf("Not in the native window yet (%s): use the desktop app", name), shell.ToastWarning)
	}
}

// isMenuEvent: the native menu sent it (eventMenu* in menu.go).
func isMenuEvent(name string) bool {
	return strings.HasPrefix(name, "menu:")
}

// Ask shows a question with ok and Cancel (the default) in the window.
func (h *gioHost) Ask(ctx context.Context, title, message, ok string) bool {
	return h.dialogs.Ask(ctx, title, message, []string{ok}, "") == 0
}

// Choose shows a question with buttons and Cancel; "" for Cancel.
func (h *gioHost) Choose(ctx context.Context, title, message string, buttons []string) string {
	i := h.dialogs.Ask(ctx, title, message, slices.Clone(buttons), "")
	if i < 0 || i >= len(buttons) {
		return ""
	}
	return buttons[i]
}

func (h *gioHost) PickFolder(title string) (string, error) { return h.pickers.folder(title) }

func (h *gioHost) PickFile(title string, filters ...fileFilter) (string, error) {
	return h.pickers.file(title, filters)
}

func (h *gioHost) PickSaveFile(title, filename string) (string, error) {
	return h.pickers.saveFile(title, filename)
}

func (h *gioHost) SetTitle(title string) {
	h.winOp(func() { h.window.Option(app.Title(title)) })
}

// SetBackground: the Gio window paints the theme's own background from its
// first frame, so there is no colour to show before a page loads.
func (h *gioHost) SetBackground(rgba) {}

func (h *gioHost) Raise() {
	h.winOp(func() { h.window.Perform(system.ActionRaise) })
}

// CopyText puts text on the clipboard at the next frame (Gio's clipboard is
// written by a command executed in a frame).
func (h *gioHost) CopyText(text string) {
	h.mu.Lock()
	h.clip = &text
	h.mu.Unlock()
	h.window.Invalidate()
}

// errNoOpener: no command to open a link with on this system.
var errNoOpener = errors.New("opening links is not available in the native (Gio) window on this system yet")

// OpenURL opens an http(s) link in the default browser with the system's
// opener (`open` on macOS, `xdg-open` elsewhere), as Wails' browser package
// and internal/desktop do. Only http and https links are opened.
//
// TODO(gio): Windows (Wails uses rundll32's FileProtocolHandler there).
func (h *gioHost) OpenURL(link string) error {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("not an http(s) link: %q", link)
	}
	var name string
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		return errNoOpener
	default:
		name = "xdg-open"
	}
	cmd := exec.Command(name, u.String())
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// SetMenu keeps the menu's items for the command palette.
func (h *gioHost) SetMenu(items []menuItem) {
	h.mu.Lock()
	h.menu = items
	on := h.onMenu
	h.mu.Unlock()
	if on != nil {
		on(items)
	}
}

// setOnMenu sets what follows the menu's changes.
func (h *gioHost) setOnMenu(f func([]menuItem)) {
	h.mu.Lock()
	h.onMenu = f
	h.mu.Unlock()
}

// menuItems is the menu last installed.
func (h *gioHost) menuItems() []menuItem {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.menu
}

// ShowAbout shows Flint's version in a dialog.
func (h *gioHost) ShowAbout() {
	go h.dialogs.Ask(h.app.quitContext(), "About Flint",
		"Flint "+h.version+"\nNative window (Gio), a work in progress: docs/design/ui-host.md.", nil, "Close")
}

// Quit runs the quit handshake first, as Wails' ShouldQuit does: while the
// window answers app:before-close (it asks about unsaved files, then calls
// AppAPI.Quit, which calls Quit again), nothing closes. Once the handshake
// is done (or was asked moments ago), the window closes.
func (h *gioHost) Quit() {
	if h.app.beforeClose() {
		return
	}
	h.winOp(func() { h.window.Perform(system.ActionClose) })
}
