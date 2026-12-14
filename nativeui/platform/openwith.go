package platform

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// OpenedFile is the local path of an app.URLEvent's URL when it is a file
// (Finder's Open With, a document double-clicked while Flint runs).
//
// gioui.org v0.10.3 on macOS: GioAppDelegate implements
// application:openURLs: (app/os_macos.m), which AppKit calls for every URL
// the app is asked to open, files included as file:// URLs, instead of
// application:openFiles:; gio_onOpenURI turns each into an app.URLEvent,
// delivered only to a program that runs app.Events instead of app.Main.
// At launch they arrive the same way (Wails' ApplicationOpenedWithFile
// covered both). On Windows and Linux a document reaches the program as a
// command-line argument (and, while Flint runs, through ClaimInstance).
func OpenedFile(u *url.URL) (string, bool) {
	if u == nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.Path == "" {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" {
		// file:///C:/x → C:\x
		p = filepath.FromSlash(strings.TrimPrefix(p, "/"))
	}
	if !filepath.IsAbs(p) {
		return "", false
	}
	return filepath.Clean(p), true
}
