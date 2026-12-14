package platform

import "errors"

// ErrUnsupported is returned by what this system (or this build) doesn't
// offer. It is errors.ErrUnsupported, so errors.Is works with either.
var ErrUnsupported = errors.ErrUnsupported

// Notification is one desktop notification.
type Notification struct {
	// ID identifies it; sending another with the same ID replaces it where
	// the system allows (D-Bus replaces_id, the macOS request identifier).
	ID    string
	Title string
	Body  string
	// Data comes back in the Click when the user clicks it (Flint: the
	// editor tab to show).
	Data map[string]string
}

// Click is a click on a notification's body (its default action).
type Click struct {
	ID   string
	Data map[string]string
}

// NotifierOptions configures NewNotifier.
type NotifierOptions struct {
	// AppName is the sending application's name (D-Bus app_name).
	AppName string
	// OnClick is called, on a goroutine of the notifier's, when the user
	// clicks a notification this notifier sent. May be nil.
	OnClick func(Click)
}

// Notifier sends desktop notifications: org.freedesktop.Notifications over
// D-Bus on Linux, UNUserNotificationCenter on macOS (only for an app run
// from its bundle, as with Wails). Windows: not available (Wails used WinRT
// toasts through git.sr.ht/~jackmordaunt/go-toast, which is not in
// nativeui's module graph), NewNotifier returns ErrUnsupported.
//
// The methods mirror what Flint's AlertsAPI used of Wails' notification
// service: Authorized and RequestAuthorization (always true on Linux, as
// there), Send and the click callback.
type Notifier struct {
	impl notifierImpl
}

type notifierImpl interface {
	authorized() (bool, error)
	requestAuthorization() (bool, error)
	send(Notification) error
	close() error
}

// NewNotifier connects to the system's notification service. An error
// means notifications can't be shown at all (no D-Bus session, no app
// bundle on macOS, Windows): the caller turns the feature off and reports
// the error, as AlertsAPI did with ServiceStartup's error.
func NewNotifier(opts NotifierOptions) (*Notifier, error) {
	impl, err := newNotifier(opts)
	if err != nil {
		return nil, err
	}
	return &Notifier{impl: impl}, nil
}

// Authorized reports whether the user allows notifications (macOS asks;
// elsewhere it is always true).
func (n *Notifier) Authorized() (bool, error) { return n.impl.authorized() }

// RequestAuthorization asks the user for permission when they haven't
// decided yet (macOS), and reports whether notifications are allowed.
func (n *Notifier) RequestAuthorization() (bool, error) { return n.impl.requestAuthorization() }

// Send shows a notification.
func (n *Notifier) Send(note Notification) error { return n.impl.send(note) }

// Close disconnects; clicks stop arriving.
func (n *Notifier) Close() error { return n.impl.close() }
