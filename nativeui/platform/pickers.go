package platform

import (
	"path/filepath"
	"strings"
	"sync/atomic"
)

// FileFilter is one entry of a file picker's type menu, as Flint's
// fileFilter (and Wails' application.FileFilter).
type FileFilter struct {
	DisplayName string // "Images (*.png, *.jpg)"
	Pattern     string // semicolon-separated globs: "*.png;*.jpg"
}

// Pickers shows the system's file dialogs and returns paths, which
// gioui.org/x/explorer v0.10.3 can't for these two: its ChooseFile returns
// no path on macOS, and CreateFile creates the file before returning.
//
//   - Linux: the XDG desktop portal's FileChooser (OpenFile, SaveFile) over
//     D-Bus, as explorer_linux.go does (Wails used GTK's file chooser).
//   - macOS: NSOpenPanel / NSSavePanel, as Wails v3.1.0's dialogs_darwin.go.
//   - Windows: GetOpenFileNameW / GetSaveFileNameW from comdlg32, as
//     explorer_windows.go (Wails used IFileOpenDialog through go-ole, which
//     is not in nativeui's graph).
//
// Cancel returns "" and no error. The methods block until the dialog
// closes; never call them from the window's event loop (nor, on macOS, the
// main thread): from a goroutine of their own, as the bound APIs run.
type Pickers struct {
	parent atomic.Uintptr
}

// SetParent sets the window the dialogs belong to: on macOS the NSView of
// app.AppKitViewEvent (a sheet on its window), on Windows the HWND of
// app.Win32ViewEvent, on X11 the Window of app.X11ViewEvent (the portal's
// "x11:<id>" parent). 0 (and Wayland) means no parent.
func (p *Pickers) SetParent(handle uintptr) { p.parent.Store(handle) }

// PickFile asks for an existing file; title is the dialog's title (the
// message on macOS, whose panels have no title).
func (p *Pickers) PickFile(title string, filters ...FileFilter) (string, error) {
	return pickFile(p.parent.Load(), title, filters)
}

// PickSaveFile asks where to save; filename is the name suggested (a path
// also sets the folder shown). The file is not created; the system asks
// before an existing file is chosen.
func (p *Pickers) PickSaveFile(title, filename string) (string, error) {
	dir, name := splitSuggested(filename)
	return pickSaveFile(p.parent.Load(), title, dir, name)
}

func splitSuggested(filename string) (dir, name string) {
	if filename == "" {
		return "", ""
	}
	if filepath.IsAbs(filename) {
		return filepath.Dir(filename), filepath.Base(filename)
	}
	return "", filepath.Base(filename)
}

// filterExtensions turns the filters' patterns ("*.png;*.jpg") into
// extensions without the dot ("png", "jpg"), as Wails' macOS dialog does.
// A pattern that isn't "*.ext" ("*", "Makefile") can't be expressed that
// way, so then no filter is used at all rather than one that hides files
// the caller allows (as Flint's gio_pickers.go filterExtensions).
func filterExtensions(filters []FileFilter) []string {
	var exts []string
	for _, f := range filters {
		for _, pat := range strings.Split(f.Pattern, ";") {
			pat = strings.TrimSpace(pat)
			ext, ok := strings.CutPrefix(pat, "*.")
			if !ok || ext == "" || strings.ContainsAny(ext, "*?[]/\\.") {
				return nil
			}
			exts = append(exts, ext)
		}
	}
	return exts
}
