//go:build linux

package platform

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeNotifications is an org.freedesktop.Notifications server.
type fakeNotifications struct {
	caps []string

	mu    sync.Mutex
	next  uint32
	calls []notifyCall
}

type notifyCall struct {
	App      string
	Replaces uint32
	Summary  string
	Body     string
	Actions  []string
	Timeout  int32
}

func (f *fakeNotifications) GetCapabilities() ([]string, *dbus.Error) { return f.caps, nil }

func (f *fakeNotifications) Notify(app string, replaces uint32, icon, summary, body string, actions []string, hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, notifyCall{app, replaces, summary, body, actions, timeout})
	if replaces != 0 {
		return replaces, nil
	}
	f.next++
	return f.next, nil
}

func (f *fakeNotifications) lastCall(t *testing.T) notifyCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("no Notify call")
	}
	return f.calls[len(f.calls)-1]
}

func notifierOnFakeBus(t *testing.T, caps []string) (*fakeNotifications, *dbus.Conn, *dbusNotifier, chan Click) {
	t.Helper()
	addr := privateBus(t)
	server := connect(t, addr)
	fake := &fakeNotifications{caps: caps}
	own(t, server, fake, notifyPath, notifyService, notifyService)
	clicks := make(chan Click, 4)
	n, err := newDBusNotifier(connect(t, addr), NotifierOptions{AppName: "Flint", OnClick: func(c Click) { clicks <- c }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { n.close() })
	return fake, server, n, clicks
}

func waitClick(t *testing.T, clicks chan Click) (Click, bool) {
	t.Helper()
	select {
	case c := <-clicks:
		return c, true
	case <-time.After(500 * time.Millisecond):
		return Click{}, false
	}
}

func TestNotifierSendsAndReportsClick(t *testing.T) {
	fake, server, n, clicks := notifierOnFakeBus(t, []string{"body", "actions"})
	if !n.actions {
		t.Fatal("actions capability not seen")
	}
	if ok, err := n.authorized(); !ok || err != nil {
		t.Fatalf("authorized: %v %v", ok, err)
	}
	note := Notification{ID: "flint-1", Title: "Agent", Body: "needs you", Data: map[string]string{"tab": "t1"}}
	if err := n.send(note); err != nil {
		t.Fatal(err)
	}
	want := notifyCall{App: "Flint", Summary: "Agent", Body: "needs you", Actions: []string{"default", "Default"}, Timeout: -1}
	if got := fake.lastCall(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("Notify got %+v, want %+v", got, want)
	}

	// Another action, then the default one on an unknown id: no click.
	_ = server.Emit(notifyPath, notifyService+".ActionInvoked", uint32(99), "default")
	if c, ok := waitClick(t, clicks); ok {
		t.Fatalf("click for an unknown notification: %+v", c)
	}
	// With actions, a dismissal (closed, reason 2) is not a click.
	if err := n.send(Notification{ID: "flint-2", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	_ = server.Emit(notifyPath, notifyService+".NotificationClosed", uint32(2), uint32(2))
	if c, ok := waitClick(t, clicks); ok {
		t.Fatalf("dismissal read as a click: %+v", c)
	}

	_ = server.Emit(notifyPath, notifyService+".ActionInvoked", uint32(1), "default")
	c, ok := waitClick(t, clicks)
	if !ok {
		t.Fatal("no click")
	}
	if c.ID != "flint-1" || c.Data["tab"] != "t1" {
		t.Fatalf("click %+v", c)
	}
	// Once only.
	_ = server.Emit(notifyPath, notifyService+".ActionInvoked", uint32(1), "default")
	if _, ok := waitClick(t, clicks); ok {
		t.Fatal("second click for the same notification")
	}
}

// Without the actions capability, a click on the body closes the
// notification with reason 2.
func TestNotifierClickWithoutActions(t *testing.T) {
	_, server, n, clicks := notifierOnFakeBus(t, []string{"body"})
	if n.actions {
		t.Fatal("actions capability seen")
	}
	if err := n.send(Notification{ID: "a", Title: "x", Data: map[string]string{"tab": "z"}}); err != nil {
		t.Fatal(err)
	}
	// Expired (reason 1): no click.
	if err := n.send(Notification{ID: "b", Title: "y"}); err != nil {
		t.Fatal(err)
	}
	_ = server.Emit(notifyPath, notifyService+".NotificationClosed", uint32(2), uint32(1))
	if c, ok := waitClick(t, clicks); ok {
		t.Fatalf("expiry read as a click: %+v", c)
	}
	_ = server.Emit(notifyPath, notifyService+".NotificationClosed", uint32(1), uint32(2))
	c, ok := waitClick(t, clicks)
	if !ok || c.ID != "a" || c.Data["tab"] != "z" {
		t.Fatalf("click %+v %v", c, ok)
	}
}

// A notification sent again with the same ID replaces the shown one.
func TestNotifierReplacesSameID(t *testing.T) {
	fake, _, n, _ := notifierOnFakeBus(t, nil)
	if err := n.send(Notification{ID: "same", Title: "1"}); err != nil {
		t.Fatal(err)
	}
	if err := n.send(Notification{ID: "same", Title: "2"}); err != nil {
		t.Fatal(err)
	}
	if got := fake.lastCall(t); got.Replaces != 1 || got.Summary != "2" {
		t.Fatalf("second Notify %+v, want replaces 1", got)
	}
}

// No notification server on the bus: Send fails, which AlertsAPI reports.
func TestNotifierNoServer(t *testing.T) {
	addr := privateBus(t)
	n, err := newDBusNotifier(connect(t, addr), NotifierOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer n.close()
	if err := n.send(Notification{Title: "x"}); err == nil {
		t.Fatal("send without a server succeeded")
	}
}
