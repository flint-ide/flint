//go:build gio && !headless

package main

import (
	"fmt"
	"io"
	"sync"

	"flint/internal/extensions/host"
	"flint/internal/features/extensions"
	"flint/internal/terminal"
)

// The backend's events in the Gio window (docs/design/ui-host.md, "Gio
// host"). App.emit hands every event to gioHost.Emit with the same names and
// payloads the web frontend gets; routeEvent passes the ones the native
// window understands to it, decoded, and reports the others as not handled.

// gioSink is what the native window does with the backend's events. Emit
// calls it from the backend's goroutines: an implementation must not block
// (the terminal's output is written to its screen model, which is safe for
// concurrent use; the rest is queued for the window's goroutine).
type gioSink interface {
	termOutput(id string, data []byte)            // term:data
	termExited(id string, code int)               // term:exit
	termTitle(id string, info terminal.Info)      // term:title
	filesChanged(paths []string)                  // fs:changed
	rootRescan(root string)                       // fs:rescan
	notice(text string)                           // fs:warning, extensions:message, menu items not ported
	extensionsChanged()                           // extensions:changed
	extensionRefresh(ext, view, key string)       // extensions:refresh
	openFile(path string, line int)               // extensions:openFile
	installRequest(req extensions.InstallRequest) // extensions:install-request
	openFolder(path string)                       // menu:open-folder (File ▸ Open Recent ▸ a folder)
	openRecent()                                  // menu:open-recent (File ▸ Open Folder…)
	addFolder()                                   // menu:add-project (File ▸ Add Folder to Workspace…)
	beforeClose()                                 // app:before-close (the quit handshake)
}

// routeEvent hands one event to the window and reports whether the window
// understands it. A known name with a payload of an unexpected type is not
// handled either (and is never a panic).
func routeEvent(s gioSink, name string, data []any) bool {
	switch name {
	case eventTermData:
		if d, ok := payload[TermData](data); ok {
			s.termOutput(d.ID, d.Data)
			return true
		}
	case eventTermExit:
		if d, ok := payload[TermExit](data); ok {
			s.termExited(d.ID, d.Code)
			return true
		}
	case eventTermTitle:
		if d, ok := payload[TermTitle](data); ok {
			s.termTitle(d.ID, d.Info)
			return true
		}
	case eventFSChanged:
		if d, ok := payload[[]string](data); ok {
			s.filesChanged(d)
			return true
		}
	case eventFSRescan:
		if d, ok := payload[string](data); ok {
			s.rootRescan(d)
			return true
		}
	case eventFSWarning:
		if d, ok := payload[string](data); ok {
			s.notice(d)
			return true
		}
	case host.EventChanged:
		s.extensionsChanged()
		return true
	case host.EventRefresh:
		if d, ok := payload[host.RefreshEvent](data); ok {
			s.extensionRefresh(d.Extension, d.View, d.Key)
			return true
		}
	case host.EventMessage:
		if d, ok := payload[host.MessageEvent](data); ok {
			s.notice(d.Name + ": " + d.Message)
			return true
		}
	case host.EventOpenFile:
		if d, ok := payload[host.OpenFileEvent](data); ok {
			s.openFile(d.Path, d.Line)
			return true
		}
	case extensions.EventInstallRequest:
		if d, ok := payload[extensions.InstallRequest](data); ok {
			s.installRequest(d)
			return true
		}
	case eventMenuOpenFolder:
		if d, ok := payload[string](data); ok {
			s.openFolder(d)
			return true
		}
	case eventMenuOpenRecent:
		s.openRecent()
		return true
	case eventMenuAddProject:
		s.addFolder()
		return true
	case eventBeforeClose:
		s.beforeClose()
		return true
	}
	return false
}

// payload is an event's first value as a T (a value or a pointer to one).
func payload[T any](data []any) (T, bool) {
	var zero T
	if len(data) == 0 {
		return zero, false
	}
	switch v := data[0].(type) {
	case T:
		return v, true
	case *T:
		if v != nil {
			return *v, true
		}
	}
	return zero, false
}

// unknownEvents remembers the events the window didn't handle, so each name
// is logged once, and only when debug is on.
type unknownEvents struct {
	debug bool
	out   io.Writer

	mu   sync.Mutex
	seen map[string]bool
}

// note records name and logs it the first time; it reports whether it was
// the first time.
func (u *unknownEvents) note(name string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.seen[name] {
		return false
	}
	if u.seen == nil {
		u.seen = map[string]bool{}
	}
	u.seen[name] = true
	if u.debug && u.out != nil {
		fmt.Fprintf(u.out, "flint (gio): event %q is not handled by the native window\n", name)
	}
	return true
}
