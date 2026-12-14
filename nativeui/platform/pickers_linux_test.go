//go:build linux

package platform

import (
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

// fakePortal is an org.freedesktop.portal.FileChooser that answers every
// request with uris (none: cancelled).
type fakePortal struct {
	conn *dbus.Conn
	uris []string

	mu     sync.Mutex
	method string
	parent string
	title  string
	opts   map[string]dbus.Variant
}

func (f *fakePortal) answer(method string, sender dbus.Sender, parent, title string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.mu.Lock()
	f.method, f.parent, f.title, f.opts = method, parent, title, opts
	f.mu.Unlock()
	token, _ := opts["handle_token"].Value().(string)
	path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" +
		strings.TrimPrefix(strings.ReplaceAll(string(sender), ".", "_"), ":") + "/" + token)
	code := uint32(0)
	if len(f.uris) == 0 {
		code = 1
	}
	go f.conn.Emit(path, "org.freedesktop.portal.Request.Response", code,
		map[string]dbus.Variant{"uris": dbus.MakeVariant(f.uris)})
	return path, nil
}

func (f *fakePortal) OpenFile(sender dbus.Sender, parent, title string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return f.answer("OpenFile", sender, parent, title, opts)
}

func (f *fakePortal) SaveFile(sender dbus.Sender, parent, title string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	return f.answer("SaveFile", sender, parent, title, opts)
}

// call is the last request, read under the lock (the handler runs on the
// server connection's goroutine).
func (f *fakePortal) call() (method, parent, title string, opts map[string]dbus.Variant) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.method, f.parent, f.title, f.opts
}

func portalOnFakeBus(t *testing.T, uris []string) *fakePortal {
	t.Helper()
	addr := privateBus(t)
	server := connect(t, addr)
	fake := &fakePortal{conn: server, uris: uris}
	own(t, server, fake, portalPath, fileChooser, portalService)
	old := sessionBus
	sessionBus = func() (*dbus.Conn, error) { return dbus.Connect(addr) }
	t.Cleanup(func() { sessionBus = old })
	return fake
}

func TestPickSaveFilePortal(t *testing.T) {
	fake := portalOnFakeBus(t, []string{"file:///home/u/out%20put.csv"})
	var p Pickers
	p.SetParent(0x2a)
	path, err := p.PickSaveFile("Export Results", "/home/u/results.csv")
	if err != nil {
		t.Fatal(err)
	}
	if path != "/home/u/out put.csv" {
		t.Fatalf("path %q", path)
	}
	method, parent, title, opts := fake.call()
	if method != "SaveFile" || parent != "x11:2a" || title != "Export Results" {
		t.Fatalf("call %s %q %q", method, parent, title)
	}
	if name, _ := opts["current_name"].Value().(string); name != "results.csv" {
		t.Fatalf("current_name %q", name)
	}
}

func TestPickFilePortalWithFilter(t *testing.T) {
	fake := portalOnFakeBus(t, []string{"file:///tmp/a.png"})
	var p Pickers
	path, err := p.PickFile("Choose an Image", FileFilter{DisplayName: "Images", Pattern: "*.png;*.zzq"})
	if err != nil {
		t.Fatal(err)
	}
	method, parent, _, opts := fake.call()
	if path != "/tmp/a.png" || method != "OpenFile" || parent != "" {
		t.Fatalf("path %q, call %s %q", path, method, parent)
	}
	if multi, _ := opts["multiple"].Value().(bool); multi {
		t.Fatal("multiple selection asked for")
	}
	// png has a MIME type; the made-up extension stays a glob.
	got := opts["filters"].String()
	if !strings.Contains(got, "image/png") || !strings.Contains(got, "*.zzq") {
		t.Fatalf("filters %s", got)
	}
}

func TestPickFilePortalCancel(t *testing.T) {
	portalOnFakeBus(t, nil)
	var p Pickers
	path, err := p.PickFile("x")
	if err != nil || path != "" {
		t.Fatalf("cancel: %q %v", path, err)
	}
}

func TestPickFilePortalNoPortal(t *testing.T) {
	addr := privateBus(t)
	old := sessionBus
	sessionBus = func() (*dbus.Conn, error) { return dbus.Connect(addr) }
	defer func() { sessionBus = old }()
	var p Pickers
	if _, err := p.PickFile("x"); err == nil {
		t.Fatal("no error without a portal")
	}
}

func TestPortalFilterSignature(t *testing.T) {
	if sig := portalFilter([]string{"png", "zzq"}).Signature().String(); sig != "a(sa(us))" {
		t.Fatalf("filters signature %s", sig)
	}
}
