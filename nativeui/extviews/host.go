package extviews

import (
	"context"
	"encoding/json"
)

// Host is what a rendered view calls back into: the extension it belongs to.
// Every method is one of the messages Flint sends an extension
// (site/extensions/protocol.md, "Flint → extension"); an adapter binds the
// extension's id and wraps internal/extensions/host.Host, whose methods
// ResolveView, ViewAction, ViewControl (toolbar.go), SetViewVisible and SubmitForm take the id first
// (richviews.go) and Execute is the command/execute call (the web UI calls it
// as API.Execute). Methods may block (view/resolve 5 s, form/submit 30 s;
// protocol.md, "Timeouts"): the widgets call them from goroutines, never from
// Layout, and cancel ctx when a newer call replaces the answer.
type Host interface {
	// ResolveView is view/resolve: the content of a panel (key "") or of a
	// tab view's tab (key, and the tab's saved data); parent expands a tree
	// node.
	ResolveView(ctx context.Context, view, key string, data json.RawMessage, parent string) (View, error)
	// ViewAction is view/action: the choice of an action of a tree or list
	// item or table row (item is its id), or of a message's button (item "").
	ViewAction(ctx context.Context, view, key, item, action string) error
	// ViewControl is view/action with a value: the new value of a toolbar
	// select, choice or text control (item is ""). The host checks it against
	// the toolbar it last drew (host.Host.ViewControl, API.ViewControl), so a
	// refused value never reaches the extension. When it returns nil the
	// panel resolves the view again: the extension doesn't send view/refresh
	// for it (protocol.md, "Toolbar").
	ViewControl(ctx context.Context, view, key, control, value string) error
	// Execute is command/execute: runs one of the extension's commands.
	Execute(ctx context.Context, command string, args json.RawMessage) error
	// SubmitForm is form/submit with the form's values by field id.
	SubmitForm(ctx context.Context, view, key string, values map[string]any) (FormResult, error)
	// SetViewVisible is view/visible: the panel or tab was shown or hidden.
	SetViewVisible(view, key string, visible bool) error
}
