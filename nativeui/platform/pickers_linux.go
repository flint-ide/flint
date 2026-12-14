//go:build linux

package platform

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"mime"
	"net/url"
	"strings"

	"github.com/godbus/dbus/v5"
)

// The XDG desktop portal's FileChooser, called as gioui.org/x v0.10.3's
// explorer/explorer_linux.go does (withDesktopPortal, selectPaths,
// exportFile, makeFilter): subscribe to the Response signal on the
// predicted request path first, call OpenFile or SaveFile, follow the path
// the portal answers if it differs, read "uris" from the response. Only
// the options explorer uses are sent (handle_token, filters, current_name).
// Unlike exportFile, SaveFile's answer is returned, not created.
const (
	portalService = "org.freedesktop.portal.Desktop"
	portalPath    = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	fileChooser   = "org.freedesktop.portal.FileChooser"
)

// sessionBus connects for one dialog; tests replace it.
var sessionBus = func() (*dbus.Conn, error) { return dbus.ConnectSessionBus() }

func portalParent(handle uintptr) string {
	if handle == 0 {
		return ""
	}
	return fmt.Sprintf("x11:%x", handle)
}

func pickFile(parent uintptr, title string, filters []FileFilter) (string, error) {
	opts := map[string]dbus.Variant{
		"multiple":  dbus.MakeVariant(false),
		"directory": dbus.MakeVariant(false),
	}
	if exts := filterExtensions(filters); len(exts) > 0 {
		opts["filters"] = portalFilter(exts)
	}
	if title == "" {
		title = "Open File"
	}
	return portalChoose("OpenFile", portalParent(parent), title, opts)
}

func pickSaveFile(parent uintptr, title, _ string, name string) (string, error) {
	opts := map[string]dbus.Variant{}
	if name != "" {
		opts["current_name"] = dbus.MakeVariant(name)
	}
	if title == "" {
		title = "Save File"
	}
	return portalChoose("SaveFile", portalParent(parent), title, opts)
}

// portalChoose runs one FileChooser method and returns the first path
// chosen, "" when the user cancelled.
func portalChoose(method, parent, title string, opts map[string]dbus.Variant) (string, error) {
	conn, err := sessionBus()
	if err != nil {
		return "", fmt.Errorf("file dialog: no D-Bus session: %w", err)
	}
	defer conn.Close()
	names := conn.Names()
	if len(names) == 0 {
		return "", fmt.Errorf("file dialog: no D-Bus name")
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", err
	}
	handle := "flint" + hex.EncodeToString(token[:])
	sender := strings.TrimPrefix(strings.ReplaceAll(names[0], ".", "_"), ":")
	expected := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + handle)
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(expected)); err != nil {
		return "", fmt.Errorf("file dialog: %w", err)
	}
	signals := make(chan *dbus.Signal, 4)
	conn.Signal(signals)
	opts["handle_token"] = dbus.MakeVariant(handle)

	var request dbus.ObjectPath
	if err := conn.Object(portalService, portalPath).Call(fileChooser+"."+method, 0, parent, title, opts).Store(&request); err != nil {
		return "", fmt.Errorf("file dialog: %s: %w", method, err)
	}
	if request != expected {
		if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(request)); err != nil {
			return "", fmt.Errorf("file dialog: %w", err)
		}
	}
	for sig := range signals {
		if sig.Path != request || sig.Name != "org.freedesktop.portal.Request.Response" {
			continue
		}
		uris := urisOf(sig)
		if len(uris) == 0 {
			return "", nil // cancelled
		}
		u, err := url.Parse(uris[0])
		if err != nil {
			return "", fmt.Errorf("file dialog: %q: %w", uris[0], err)
		}
		if u.Scheme != "file" {
			return "", fmt.Errorf("file dialog: not a local file: %s", uris[0])
		}
		return u.Path, nil
	}
	return "", fmt.Errorf("file dialog: the D-Bus connection closed")
}

// urisOf reads the "uris" result of a Response(u response, a{sv} results).
func urisOf(sig *dbus.Signal) []string {
	for _, b := range sig.Body {
		m, ok := b.(map[string]dbus.Variant)
		if !ok {
			continue
		}
		uris, _ := m["uris"].Value().([]string)
		return uris
	}
	return nil
}

// portalFilter is explorer's makeFilter: one filter of MIME types (kind 1)
// or, for an extension without one, globs (kind 0), as a(sa(us)).
func portalFilter(exts []string) dbus.Variant {
	type pattern struct {
		Kind uint32
		Name string
	}
	pats := make([]pattern, len(exts))
	for i, ext := range exts {
		if mt := mime.TypeByExtension("." + ext); mt != "" {
			pats[i] = pattern{1, mt}
		} else {
			pats[i] = pattern{0, "*." + ext}
		}
	}
	filter := []struct {
		Name  string
		Value []pattern
	}{{"Files", pats}}
	return dbus.MakeVariantWithSignature(filter, dbus.ParseSignatureMust("a(sa(us))"))
}
