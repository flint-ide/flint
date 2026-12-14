//go:build gio && !headless

package main

import (
	"context"
	"encoding/json"
	"errors"

	"flint/internal/extensions/catalog"
	"flint/internal/extensions/host"
	"flint/internal/features/extensions"
	"flint/internal/settings"
	nativeext "flint/nativeui/extensions"
	"flint/nativeui/extviews"
)

// The extensions area (nativeui/extensions): panels, tab views, commands,
// status items, decorations and the Settings ▸ Extensions pages, on extensions.API.

func init() {
	registerGioArea(gioArea{name: "extensions", order: 1000, install: func(env *gioAreaEnv) func() {
		api, ok := gioService[*extensions.API](env)
		if !ok {
			return nil // the extensions module is off
		}
		g := gioExtensions{api: api}
		g.ws, _ = gioService[*WorkspaceAPI](env)
		g.st, _ = gioService[*SettingsAPI](env)
		g.app, _ = gioService[*AppAPI](env)
		a := nativeext.Install(env.shell, g)
		return a.Start
	}})
	gioEventNoData(host.EventChanged, nativeext.Changed{})
	gioEvent(host.EventRefresh, func(e host.RefreshEvent) any { return e })
	gioEvent(host.EventMessage, func(e host.MessageEvent) any { return e })
	gioEvent(extensions.EventInstallRequest, func(e extensions.InstallRequest) any { return e })
	gioEvent(host.EventStatus, func(e host.StatusEvent) any { return e })
	gioEvent(host.EventOpenTab, func(e host.OpenTabEvent) any { return e })
	gioEvent(host.EventAsk, func(e host.AskEvent) any { return e })
	gioEvent(host.EventOpenTerminal, func(e host.OpenTerminalEvent) any { return e })
	gioEvent(host.EventDecorations, func(e host.DecorationsEvent) any { return e })
	gioEvent(host.EventDecorationsCleared, func(e host.ClearDecorationsEvent) any { return e })
}

// gioExtensions is the area's Backend on extensions.API, with the folder
// picker (WorkspaceAPI) and settings writes (the App's updateSettings, as
// SettingsAPI's own writes outside the Settings tab do).
type gioExtensions struct {
	api *extensions.API
	ws  *WorkspaceAPI
	st  *SettingsAPI
	app *AppAPI // the features Go built (Settings ▸ Extensions ▸ Built-in)
}

// ActiveFeatures is AppAPI.Features (none without AppAPI).
func (g gioExtensions) ActiveFeatures() []string {
	if g.app == nil {
		return nil
	}
	return g.app.Features()
}

func (g gioExtensions) List() []host.Info                         { return g.api.List() }
func (g gioExtensions) Rescan() []host.Info                       { return g.api.Rescan() }
func (g gioExtensions) PendingInstall() extensions.InstallRequest { return g.api.PendingInstall() }
func (g gioExtensions) Install(dir string) (*host.Info, error)    { return g.api.Install(dir) }
func (g gioExtensions) Uninstall(id string) (bool, error)         { return g.api.Uninstall(id) }
func (g gioExtensions) Restart(id string) error                   { return g.api.Restart(id) }
func (g gioExtensions) Log(id string) (string, error)             { return g.api.Log(id) }
func (g gioExtensions) Execute(id, command string, args json.RawMessage) error {
	return g.api.Execute(id, command, args)
}
func (g gioExtensions) ViewHost(id string) extviews.Host         { return extHost{g.api, id} }
func (g gioExtensions) Catalog() (catalog.Listing, error)        { return g.api.Catalog() }
func (g gioExtensions) RefreshCatalog() (catalog.Listing, error) { return g.api.RefreshCatalog() }
func (g gioExtensions) InstallFromCatalog(folder string) (*host.Info, error) {
	return g.api.InstallFromCatalog(folder)
}
func (g gioExtensions) Index() extensions.IndexStatus               { return g.api.Index() }
func (g gioExtensions) FetchIndex() (extensions.IndexStatus, error) { return g.api.FetchIndex() }
func (g gioExtensions) InstallFromIndex(id string) (*host.Info, error) {
	return g.api.InstallFromIndex(id)
}
func (g gioExtensions) Sources() []extensions.SourceStatus { return g.api.Sources() }
func (g gioExtensions) SourceOrigins() map[string]string   { return g.api.SourceOrigins() }
func (g gioExtensions) RefreshSource(id string) (extensions.SourceStatus, error) {
	return g.api.RefreshSource(id)
}
func (g gioExtensions) InstallFromSource(id, entry string) (*host.Info, error) {
	return g.api.InstallFromSource(id, entry)
}
func (g gioExtensions) ForgetSourceTrust(id string) error { return g.api.ForgetSourceTrust(id) }
func (g gioExtensions) EditorInterest(path string) host.DocumentInterest {
	return g.api.EditorInterest(path)
}
func (g gioExtensions) EditorOpened(path string, version int, text string, hasText bool) error {
	return g.api.EditorOpened(path, version, text, hasText)
}
func (g gioExtensions) EditorChanged(path string, version int, text string, hasText bool) {
	g.api.EditorChanged(path, version, text, hasText)
}
func (g gioExtensions) EditorClosed(path string) { g.api.EditorClosed(path) }
func (g gioExtensions) EditorAction(id string, req host.ActionRequest) (host.ActionResult, error) {
	return g.api.EditorAction(id, req)
}

var errNoWorkspace = errors.New("the workspace module is off")

func (g gioExtensions) PickFolder() (string, error) {
	if g.ws == nil {
		return "", errNoWorkspace
	}
	return g.ws.PickFolder()
}

var errNoSettings = errors.New("settings are not available")

func (g gioExtensions) UpdateSettings(change func(extensions.Settings) extensions.Settings) error {
	if g.st == nil {
		return errNoSettings
	}
	_, err := g.st.app.updateSettings(func(s settings.Settings) settings.Settings {
		return extensions.Section.With(s, change(extensions.Section.Get(s)))
	})
	return err
}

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
// web UI has none either: tab views are tables, forms and charts).
var errTabTree = errors.New("a tab view has no tree")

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
