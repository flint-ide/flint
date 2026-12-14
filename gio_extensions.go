//go:build gio && !headless

package main

import (
	"context"
	"encoding/json"
	"errors"

	"flint/internal/extensions/host"
	"flint/internal/features/extensions"
	nativeext "flint/nativeui/extensions"
	"flint/nativeui/extviews"
)

// The extensions area (nativeui/extensions): the extensions' declarative
// panels as side panels, on extensions.API.

func init() {
	registerGioArea(gioArea{name: "extensions", order: 1000, install: func(env *gioAreaEnv) func() {
		api, ok := gioService[*extensions.API](env)
		if !ok {
			return nil // the extensions module is off
		}
		a := nativeext.Install(env.shell, gioExtensions{api})
		return a.Start
	}})
	gioEventNoData(host.EventChanged, nativeext.Changed{})
	gioEvent(host.EventRefresh, func(e host.RefreshEvent) any { return e })
	gioEvent(host.EventMessage, func(e host.MessageEvent) any { return e })
	gioEvent(extensions.EventInstallRequest, func(e extensions.InstallRequest) any { return e })
}

// gioExtensions is the area's Backend on extensions.API.
type gioExtensions struct{ api *extensions.API }

func (g gioExtensions) List() []host.Info                         { return g.api.List() }
func (g gioExtensions) PendingInstall() extensions.InstallRequest { return g.api.PendingInstall() }
func (g gioExtensions) Install(dir string) (*host.Info, error)    { return g.api.Install(dir) }
func (g gioExtensions) ViewHost(id string) extviews.Host          { return extHost{g.api, id} }

var _ nativeext.Backend = gioExtensions{}

// extHost adapts the extensions module's bound API (the calls the web
// frontend makes) to extviews.Host for one extension. The API runs every
// call with Flint's own context, so ctx is not passed on: an answer that
// arrives after the panel gave up on it is dropped by the panel.
type extHost struct {
	api *extensions.API
	id  string
}

// errTabTree: expanding a tree node of a tab view has no bound call (the
// web UI has none either); tab views aren't in the native window.
var errTabTree = errors.New("tab views are not in the native window yet")

func (e extHost) ResolveView(_ context.Context, view, key string, data json.RawMessage, parent string) (extviews.View, error) {
	switch {
	case parent == "":
		return e.api.ResolveView(e.id, view, key, data)
	case key == "":
		return e.api.Resolve(e.id, view, parent)
	}
	return extviews.View{}, errTabTree
}

func (e extHost) ViewAction(_ context.Context, view, key, item, action string) error {
	return e.api.ViewAction(e.id, view, key, item, action)
}

func (e extHost) ViewControl(_ context.Context, view, key, control, value string) error {
	return e.api.ViewControl(e.id, view, key, control, value)
}

func (e extHost) Execute(_ context.Context, command string, args json.RawMessage) error {
	return e.api.Execute(e.id, command, args)
}

func (e extHost) SubmitForm(_ context.Context, view, key string, values map[string]any) (extviews.FormResult, error) {
	raw, err := json.Marshal(values)
	if err != nil {
		return extviews.FormResult{}, err
	}
	return e.api.SubmitForm(e.id, view, key, raw)
}

func (e extHost) SetViewVisible(view, key string, visible bool) error {
	return e.api.SetViewVisible(e.id, view, key, visible)
}

var _ extviews.Host = extHost{}
