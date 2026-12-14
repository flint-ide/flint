//go:build linux

package platform

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// The freedesktop notification service (Desktop Notifications
// Specification), as Wails v3.1.0 uses it in
// pkg/services/notifications/notifications_linux.go: Notify with a
// "default" action, GetCapabilities to learn whether the server has
// actions, and the ActionInvoked / NotificationClosed signals for clicks.
const (
	notifyService = "org.freedesktop.Notifications"
	notifyPath    = dbus.ObjectPath("/org/freedesktop/Notifications")
)

type dbusNotifier struct {
	conn    *dbus.Conn
	ownConn bool
	appName string
	onClick func(Click)
	// actions: the server has the "actions" capability, so a click comes as
	// ActionInvoked and a NotificationClosed with reason 2 is a dismissal;
	// without it, reason 2 is how a click on the body is reported (Wails
	// #6334).
	actions bool

	mu   sync.Mutex
	sent map[uint32]Notification // by the server's id
	ids  map[string]uint32       // Notification.ID → server id, for replaces_id

	signals   chan *dbus.Signal
	done      chan struct{}
	closeOnce sync.Once
}

func newNotifier(opts NotifierOptions) (notifierImpl, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("notifications: no D-Bus session: %w", err)
	}
	n, err := newDBusNotifier(conn, opts)
	if err != nil {
		conn.Close()
		return nil, err
	}
	n.ownConn = true
	return n, nil
}

func newDBusNotifier(conn *dbus.Conn, opts NotifierOptions) (*dbusNotifier, error) {
	n := &dbusNotifier{
		conn:    conn,
		appName: opts.AppName,
		onClick: opts.OnClick,
		sent:    map[uint32]Notification{},
		ids:     map[string]uint32{},
		signals: make(chan *dbus.Signal, 16),
		done:    make(chan struct{}),
	}
	// Bounded, as in Wails: a slow notification daemon must not hold up
	// the start; without an answer, clicks are read as without actions.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	var caps []string
	err := conn.Object(notifyService, notifyPath).CallWithContext(ctx, notifyService+".GetCapabilities", 0).Store(&caps)
	cancel()
	if err == nil {
		n.actions = slices.Contains(caps, "actions")
	}
	for _, member := range []string{"ActionInvoked", "NotificationClosed"} {
		if err := conn.AddMatchSignal(
			dbus.WithMatchObjectPath(notifyPath),
			dbus.WithMatchInterface(notifyService),
			dbus.WithMatchMember(member),
		); err != nil {
			return nil, fmt.Errorf("notifications: %w", err)
		}
	}
	conn.Signal(n.signals)
	go n.handleSignals()
	return n, nil
}

func (*dbusNotifier) authorized() (bool, error)           { return true, nil }
func (*dbusNotifier) requestAuthorization() (bool, error) { return true, nil }

func (n *dbusNotifier) send(note Notification) error {
	n.mu.Lock()
	replaces := n.ids[note.ID]
	n.mu.Unlock()
	hints := map[string]dbus.Variant{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var id uint32
	err := n.conn.Object(notifyService, notifyPath).CallWithContext(ctx, notifyService+".Notify", 0,
		n.appName, replaces, "", note.Title, note.Body,
		[]string{"default", "Default"}, hints, int32(-1),
	).Store(&id)
	if err != nil {
		return fmt.Errorf("notifications: %w", err)
	}
	n.mu.Lock()
	if replaces != 0 {
		delete(n.sent, replaces)
	}
	n.sent[id] = note
	if note.ID != "" {
		n.ids[note.ID] = id
	}
	n.mu.Unlock()
	return nil
}

func (n *dbusNotifier) close() error {
	var err error
	n.closeOnce.Do(func() {
		n.conn.RemoveSignal(n.signals)
		close(n.done)
		if n.ownConn {
			err = n.conn.Close()
		}
	})
	return err
}

func (n *dbusNotifier) handleSignals() {
	for {
		select {
		case <-n.done:
			return
		case sig, ok := <-n.signals:
			if !ok {
				return
			}
			n.handleSignal(sig)
		}
	}
}

func (n *dbusNotifier) handleSignal(sig *dbus.Signal) {
	if sig.Path != notifyPath || len(sig.Body) < 2 {
		return
	}
	id, ok := sig.Body[0].(uint32)
	if !ok {
		return
	}
	clicked := false
	switch sig.Name {
	case notifyService + ".ActionInvoked":
		action, _ := sig.Body[1].(string)
		clicked = action == "default"
	case notifyService + ".NotificationClosed":
		reason, _ := sig.Body[1].(uint32)
		clicked = reason == 2 && !n.actions
	default:
		return
	}
	n.mu.Lock()
	note, known := n.sent[id]
	if known {
		delete(n.sent, id)
		if n.ids[note.ID] == id {
			delete(n.ids, note.ID)
		}
	}
	n.mu.Unlock()
	if known && clicked && n.onClick != nil {
		n.onClick(Click{ID: note.ID, Data: note.Data})
	}
}

// SetBadge has nothing to set on Linux (Wails' dock service does nothing
// there either): ErrUnsupported.
func SetBadge(int) error { return ErrUnsupported }
