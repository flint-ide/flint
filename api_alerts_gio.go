//go:build gio && !headless && !server

package main

import "errors"

// AlertsAPI of the Gio window (docs/design/ui-host.md, "Gio host"): the
// desktop build's notifications and Dock badge are Wails services
// (api_alerts.go), which this build doesn't link.
//
// TODO(gio): desktop notifications and the Dock badge without Wails
// (org.freedesktop.Notifications over D-Bus on Linux, UserNotifications on
// macOS).
type AlertsAPI struct{ app *App }

func newAlertsAPI(app *App) *AlertsAPI {
	s := &AlertsAPI{app: app}
	app.alerts = s
	return s
}

// InFront says whether Flint is the app in front of the user (attention.go).
func (s *AlertsAPI) InFront() FrontEvent { return s.app.attn.Front() }

// errGioNotifications: the native window shows no notifications yet.
var errGioNotifications = errors.New("notifications are not available in the native (Gio) window yet")

func (*AlertsAPI) Notify(string, string, string) error { return errGioNotifications }

func (*AlertsAPI) SetBadge(int) error { return nil }

// Status says that this build cannot show notifications.
func (*AlertsAPI) Status() NotificationStatus {
	return NotificationStatus{
		State:  notifyUnavailable,
		Detail: "Not available in this build: the native (Gio) window can't show desktop notifications or a badge yet; the desktop app can.",
	}
}

// Test fails: there is nothing to show the notification with.
func (*AlertsAPI) Test() error { return errGioNotifications }
