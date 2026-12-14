//go:build gio && !headless

package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/x/explorer"
)

// The Gio host's pickers, through gioui.org/x/explorer (v0.10.3), which
// shows the system's own dialogs: the XDG desktop portal over D-Bus on Linux,
// NSOpenPanel on macOS, the common dialogs on Windows.
//
//   - Folders: Explorer.ChooseFolder, which returns the path, on Linux, macOS
//     and Windows.
//   - Files: Explorer.ChooseFile returns an open file, not a path. On Linux
//     and Windows it is an *os.File (os.Open of the path chosen), whose Name
//     is the path; on macOS it is explorer's own type, so PickFile fails
//     there for now.
//   - Saving: Explorer.CreateFile creates (truncates) the file the user
//     chose before returning, which the backend's PickSaveFile callers don't
//     expect, so PickSaveFile isn't offered.
//
// The explorer has no title parameter: the system's dialog shows its own.

// errPickerUnavailable: this picker isn't available on this system in the Gio
// window.
var errPickerUnavailable = errors.New("this file dialog is not available in the native (Gio) window yet")

type gioPickers struct {
	window *app.Window

	once sync.Once
	exp  *explorer.Explorer
}

// explorer is made once, for the main window (explorer.NewExplorer: one per
// window).
func (p *gioPickers) explorer() *explorer.Explorer {
	p.once.Do(func() { p.exp = explorer.NewExplorer(p.window) })
	return p.exp
}

// listen passes the window's events to the explorer (it needs the native
// window's handle: X11ViewEvent and the like).
func (p *gioPickers) listen(e event.Event) { p.explorer().ListenEvents(e) }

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

func (p *gioPickers) file(_ string, filters []fileFilter) (string, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		// TODO(gio): macOS returns explorer's own file type, without a path.
		return "", errPickerUnavailable
	}
	rc, err := p.explorer().ChooseFile(filterExtensions(filters)...)
	if errors.Is(err, explorer.ErrUserDecline) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer rc.Close()
	f, ok := rc.(*os.File)
	if !ok {
		return "", fmt.Errorf("the file dialog returned no path (%T)", rc)
	}
	return f.Name(), nil
}

// saveFile: see above. TODO(gio): a save dialog that only returns the path.
func (p *gioPickers) saveFile(string, string) (string, error) {
	return "", errPickerUnavailable
}

// filterExtensions turns the filters' patterns ("*.png;*.jpg") into the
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
