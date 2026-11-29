// Package extensions is the feature behind external extensions
// (docs/design/extensions.md, level 2): separate programs the user installs
// into <config>/extensions/<id>/, run by internal/extensions/host and drawn
// by Flint from data. This package is the level-1 module that hosts them: the
// "extensions" settings section, the bound API the frontend uses to show
// their contributions (frontend/src/features/extensions), their tools on
// Flint's MCP server, and the hooks that keep running extensions in step
// with settings and workspace folders.
package extensions

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/extensions/catalog"
	"flint/internal/extensions/host"
	"flint/internal/extensions/index"
	"flint/internal/feature"
	"flint/internal/lsp"
	"flint/internal/mcpserver"
	"flint/internal/settings"
	"flint/internal/shellenv"
)

// Module declares the feature (listed in package main's features.go).
var Module = feature.Module{
	ID:       "extensions",
	Settings: []settings.AnySection{Section},
	State:    []string{stateSources},
	New: func(h feature.Host) feature.Instance {
		langs := &languageSync{}
		hst := host.New(host.Options{
			Dir:     filepath.Join(h.ConfigDir(), "extensions"),
			App:     app{h: h, changed: func() { go langs.sync() }},
			Secrets: host.Keyring{},
			LanguageOf: func(path string) string {
				language, _, _ := lsp.LanguageOf(path)
				return language
			},

			RequireSandbox: func() bool { return Section.Get(h.Settings()).RequireSandbox },
		})
		langs.list = hst.List
		cat := catalog.New(catalog.Options{Dir: catalogDir(h), Before: shellenv.Wait})
		store := &indexStore{
			host:     hst,
			settings: func() Settings { return Section.Get(h.Settings()) },
			client:   &index.Client{Version: h.Version()},
			dir:      filepath.Join(h.ConfigDir(), "extension-index"),
		}
		srcs := &sourceSet{
			fh: h, host: hst, settings: func() Settings { return Section.Get(h.Settings()) },
			defCatalog: cat, defIndex: store, client: store.client, before: shellenv.Wait,
			reposDir: sourcesCacheDir(h), indexDir: filepath.Join(h.ConfigDir(), "extension-sources"),
		}
		store.gate = func(_ context.Context, e index.Entry) error { return srcs.checkOrigin("", e.ID) }
		lsp.SetOfferSource(newOfferSource(cat, store, hst).offers) // cached only: no request for a suggestion
		api := &API{host: hst, catalog: cat, fh: h, langs: langs, index: store, sources: srcs}
		if req, ok := RequestOf(os.Args[1:], ""); ok {
			api.pending = &req
		}
		return feature.Instance{
			Services: []application.Service{application.NewService(api)},
			AgentTools: func() []mcpserver.Tool {
				s := Section.Get(h.Settings())
				return hst.Tools(s.toolsOffered)
			},
			SettingsChanged: func(prev, next settings.Settings) {
				go srcs.changed(Section.Get(prev), Section.Get(next))
				go settingsChanged(hst, Section.Get(prev), Section.Get(next))
			},
			RootsChanged: func() { go hst.RootsChanged() },
			Close:        hst.Close,
		}
	},
}

// catalogDir is where the extensions repository is cloned: Flint's cache
// folder, else next to its config (never inside the extensions folder, which
// holds only installed ones).
func catalogDir(h feature.Host) string {
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "Flint", "extensions-repo")
	}
	return filepath.Join(h.ConfigDir(), "extensions-repo")
}

// sourcesCacheDir is where the clones of repository sources live, next to
// the default repository's.
func sourcesCacheDir(h feature.Host) string {
	if dir, err := os.UserCacheDir(); err == nil {
		return filepath.Join(dir, "Flint", "extension-sources")
	}
	return filepath.Join(h.ConfigDir(), "extension-sources-repos")
}

// settingsChanged tells the host about each extension whose settings or
// enabled state changed.
func settingsChanged(h *host.Host, prev, next Settings) {
	if prev.RequireSandbox != next.RequireSandbox {
		h.SandboxSettingChanged()
	}
	ids := map[string]bool{}
	for id := range prev.Values {
		ids[id] = true
	}
	for id := range next.Values {
		ids[id] = true
	}
	for id := range prev.Enabled {
		ids[id] = true
	}
	for id := range next.Enabled {
		ids[id] = true
	}
	for id := range ids {
		if string(prev.Values[id]) != string(next.Values[id]) || prev.enabled(id) != next.enabled(id) {
			h.SettingsChanged(id)
		}
	}
	if !maps.Equal(prev.Decorations, next.Decorations) {
		h.SetsChanged()
	}
}

// app is what the host sees of Flint; changed runs when the list or a state
// changed (host.EventChanged), besides telling the frontend.
type app struct {
	h       feature.Host
	changed func()
}

func (a app) Roots() []string          { return a.h.Roots() }
func (a app) Trusted(path string) bool { return a.h.Trusted(path) }
func (a app) Emit(event string, data ...any) {
	if event == host.EventChanged && a.changed != nil {
		a.changed()
	}
	a.h.Emit(event, data...)
}
func (a app) OpenURL(link string) error { return a.h.OpenURL(link) }
func (a app) Version() string           { return a.h.Version() }
func (a app) Enabled(id string) bool    { return Section.Get(a.h.Settings()).enabled(id) }
func (a app) SetEnabled(set string, def bool) bool {
	return Section.Get(a.h.Settings()).setEnabled(set, def)
}
func (a app) Settings(id string) json.RawMessage { return Section.Get(a.h.Settings()).Values[id] }
func (a app) Confirm(title, msg, ok string) bool { return a.h.Confirm(title, msg, ok) }
func (a app) Choose(title, msg string, buttons []string) string {
	return a.h.Choose(title, msg, buttons)
}
