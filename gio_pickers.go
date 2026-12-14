//go:build gio && !headless

package main

import (
	"errors"
	"runtime"
	"strings"
	"sync"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/x/explorer"

	"flint/nativeui/platform"
)

// The Gio host's pickers: folders through gioui.org/x/explorer (v0.10.3),
// whose ChooseFolder returns the path on Linux (the XDG desktop portal),
// macOS and Windows; files to open and to save through nativeui/platform's
// Pickers, which return paths (explorer's ChooseFile has none on macOS, and
// its CreateFile creates the file before returning, which the backend's
// PickSaveFile callers don't expect). The explorer has no title parameter:
// the system's folder dialog shows its own.

// errPickerUnavailable: this picker isn't available on this system in the Gio
// window.
var errPickerUnavailable = errors.New("this file dialog is not available in the native (Gio) window yet")

type gioPickers struct {
	window *app.Window

	once sync.Once
	exp  *explorer.Explorer
	os   platform.Pickers
}

// explorer is made once, for the main window (explorer.NewExplorer: one per
// window).
func (p *gioPickers) explorer() *explorer.Explorer {
	p.once.Do(func() { p.exp = explorer.NewExplorer(p.window) })
	return p.exp
}

// listen passes the window's events to the explorer (it needs the native
// window's handle: X11ViewEvent and the like), and the handle to the
// platform pickers as their parent (a sheet on macOS, the portal's
// "x11:<id>" on X11, the owner HWND on Windows).
func (p *gioPickers) listen(e event.Event) {
	p.explorer().ListenEvents(e)
	if h, ok := gioViewHandle(e); ok {
		p.os.SetParent(h)
	}
}

// pickerSupported: explorer's ChooseFolder and ChooseFile are implemented on
// these systems (explorer_linux.go, explorer_macos.go, explorer_windows.go).
func pickerSupported(goos string) bool {
	return goos == "linux" || goos == "darwin" || goos == "windows"
}

func (p *gioPickers) folder(string) (string, error) {
	if !pickerSupported(runtime.GOOS) {
		return "", errPickerUnavailable
	}
	path, err := p.explorer().ChooseFolder()
	if errors.Is(err, explorer.ErrUserDecline) {
		return "", nil
	}
	return path, err
}

func (p *gioPickers) file(title string, filters []fileFilter) (string, error) {
	fs := make([]platform.FileFilter, 0, len(filters))
	for _, f := range filters {
		fs = append(fs, platform.FileFilter{DisplayName: f.DisplayName, Pattern: f.Pattern})
	}
	return gioPickerErr(p.os.PickFile(title, fs...))
}

func (p *gioPickers) saveFile(title, filename string) (string, error) {
	return gioPickerErr(p.os.PickSaveFile(title, filename))
}

// gioPickerErr says what a system without the dialog lacks.
func gioPickerErr(path string, err error) (string, error) {
	if errors.Is(err, platform.ErrUnsupported) {
		return "", errPickerUnavailable
	}
	return path, err
}

// filterExtensions (no longer used by the pickers: platform.Pickers takes
// the patterns as they are; kept for gio_host_test.go) turns the filters' patterns ("*.png;*.jpg") into the
// extensions explorer takes (".png", ".jpg"). A pattern that isn't "*.ext"
// ("*", "Makefile") can't be expressed that way, so then no filter is used
// at all rather than one that hides files the caller allows.
func filterExtensions(filters []fileFilter) []string {
	var exts []string
	for _, f := range filters {
		for _, pat := range strings.Split(f.Pattern, ";") {
			pat = strings.TrimSpace(pat)
			ext, ok := strings.CutPrefix(pat, "*")
			if !ok || !strings.HasPrefix(ext, ".") || len(ext) < 2 || strings.ContainsAny(ext[1:], "*?[/.") {
				return nil
			}
			exts = append(exts, ext)
		}
	}
	return exts
}
