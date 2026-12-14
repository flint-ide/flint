//go:build !headless

package main

import (
	"errors"
	"strconv"
	"sync"
	"sync/atomic"

	"flint/nativeui/platform"
)

// eventNotificationOpen asks the window to show the tab a clicked
// notification was about.
const eventNotificationOpen = "notification:open"

// AlertsAPI of the window (docs/design/ui-host.md, "Gio host"): desktop
// notifications and the Dock badge (Wails' notification and dock services
// before the cut-over), done with nativeui/platform: org.freedesktop.Notifications over D-Bus on Linux,
// UNUserNotificationCenter and the Dock badge on macOS (from the app's
// bundle only, as with Wails). Windows has neither here (platform says
// why): Status reports it as unavailable.
type AlertsAPI struct {
	app *App
	// os sends and authorizes notifications: the platform's notifier, a
	// fake in tests. Started on first use (startOnce).
	os        alertsOS
	startOnce sync.Once
	// startErr is why the notifier could not start (no D-Bus session, no
	// app bundle); nil when it did.
	startErr atomic.Pointer[error]
	status   notifyStatus
	seq      atomic.Uint64
	// badge sets the Dock badge (platform.SetBadge; tests replace it).
	badge func(count int) error
}

// alertsOS is the part of platform.Notifier AlertsAPI uses.
type alertsOS interface {
	Authorized() (bool, error)
	RequestAuthorization() (bool, error)
	Send(platform.Notification) error
	Close() error
}

func newAlertsAPI(app *App) *AlertsAPI {
	s := &AlertsAPI{app: app, badge: platform.SetBadge}
	s.status.logf = app.logf
	app.alerts = s
	return s
}

// start connects to the system's notification service once; an error only
// turns notifications off (as ServiceStartup's in api_alerts.go).
func (s *AlertsAPI) start() {
	s.startOnce.Do(func() {
		if s.os != nil {
			return // a test's fake
		}
		n, err := platform.NewNotifier(platform.NotifierOptions{AppName: "Flint", OnClick: s.opened})
		if err != nil {
			s.startErr.Store(&err)
			s.status.failed(err)
			return
		}
		s.os = n
	})
}

// close disconnects (at shutdown).
func (s *AlertsAPI) close() {
	if s.os != nil {
		_ = s.os.Close()
	}
}

// Notify shows a notification; clicking it brings Flint forward on tab.
func (s *AlertsAPI) Notify(title, body, tab string) error {
	return s.status.record(s.send(title, body, tab))
}

func (s *AlertsAPI) send(title, body, tab string) error {
	s.start()
	if err := s.startErr.Load(); err != nil {
		return *err
	}
	if err := s.authorize(); err != nil {
		return err
	}
	return s.os.Send(platform.Notification{
		ID:    "flint-" + strconv.FormatUint(s.seq.Add(1), 10),
		Title: notificationText(title),
		Body:  notificationText(body),
		Data:  map[string]string{"tab": tab},
	})
}

// authorize checks the OS permission, asking when the user has not decided.
func (s *AlertsAPI) authorize() error {
	ok, err := s.os.Authorized()
	if err == nil && !ok {
		ok, err = s.os.RequestAuthorization()
	}
	if err != nil {
		return err
	}
	if !ok {
		return errNotAllowed
	}
	return nil
}

// Status tells Settings ▸ Agents whether notifications can be delivered.
func (s *AlertsAPI) Status() NotificationStatus {
	s.start()
	if err := s.startErr.Load(); err != nil {
		return NotificationStatus{State: notifyUnavailable, Detail: gioUnavailableDetail(*err)}
	}
	ok, err := s.os.Authorized()
	switch {
	case err != nil:
		return NotificationStatus{State: notifyUnavailable, Detail: gioUnavailableDetail(err)}
	case !ok:
		return NotificationStatus{State: notifyDenied, Detail: deniedDetail()}
	}
	return s.status.view()
}

// gioUnavailableDetail is unavailableDetail, and on Windows that this
// window has no notifications there.
func gioUnavailableDetail(err error) string {
	if errors.Is(err, platform.ErrUnsupported) {
		return "Not available in the native (Gio) window on this system: " + err.Error()
	}
	return unavailableDetail(err)
}

// InFront says whether Flint is the app in front of the user (attention.go).
func (s *AlertsAPI) InFront() FrontEvent { return s.app.attn.Front() }

// Test sends a test notification.
func (s *AlertsAPI) Test() error { return s.Notify("Flint", testNotificationBody, "") }

// SetBadge shows count on the Dock icon (0 removes it); nothing elsewhere.
func (s *AlertsAPI) SetBadge(count int) error {
	err := s.badge(max(count, 0))
	if errors.Is(err, platform.ErrUnsupported) {
		return nil // Linux and Windows have no badge, as with Wails
	}
	return err
}

// opened: the user clicked a notification.
func (s *AlertsAPI) opened(c platform.Click) {
	s.app.raiseWindow()
	s.app.emit(eventNotificationOpen, c.Data["tab"])
}
