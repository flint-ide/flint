package extensions

import (
	"slices"
	"strings"

	"gioui.org/layout"

	"flint/internal/extensions/catalog"
	"flint/internal/extensions/host"
	"flint/internal/extensions/sources"
	fext "flint/internal/features/extensions"
	nsettings "flint/nativeui/settings"
	"flint/nativeui/shell"
)

// Settings ▸ Extensions (ExtensionsSection.tsx with BuiltinExtensions,
// IndexSection, CatalogSection and SourcesSection, and their stores) and
// the pages of the extensions' own settings (ExtensionSettingsPage.tsx):
// pages of the Settings tab, as in the web UI (nsettings.AddPage).

// MainOrder and ExtensionOrder place the pages among Settings' own
// (features/extensions/index.ts, model.ts EXTENSION_ORDER).
const (
	MainOrder      = 155
	ExtensionOrder = 1000
)

// MainPage is the Extensions page; an extension's settings page is
// "extension:<id>" (the web UI's settings page id).
const MainPage = "extensions"

type manager struct {
	a     *Area
	view  *manageView
	pages map[string]func() // the extensions' settings pages added, by page id
	// active are the features Go built (AppAPI.Features), for Built-in.
	active []string

	index struct {
		status  *fext.IndexStatus
		loading bool
		err     string
		busy    []string
	}
	catalog struct {
		listing *catalog.Listing
		loading bool
		err     string
		busy    []string
	}
	sources struct {
		list    []fext.SourceStatus
		origins map[string]string
		loading []string
		errs    map[string]string
		busy    []string
	}
	logs map[string]string // shown logs by extension
}

func newManager(a *Area) *manager {
	m := &manager{a: a, logs: map[string]string{}, pages: map[string]func(){}}
	m.sources.errs = map[string]string{}
	m.view = newManageView(m)
	nsettings.AddPage(a.s, nsettings.Page{ID: MainPage, Title: "Extensions", Order: MainOrder,
		Rows: m.view.mainPage, Shown: m.entered})
	return m
}

// syncPages adds a Settings page for each extension with settings and
// removes those of the others (model.ts settingsPages).
func (m *manager) syncPages() {
	want := map[string]bool{}
	for _, p := range m.view.pages() {
		want[p.id] = true
		id, label := p.id, p.label
		if remove, ok := m.pages[id]; ok {
			remove() // the title may have changed
		}
		m.pages[id] = nsettings.AddPage(m.a.s, nsettings.Page{ID: id, Title: label, Order: ExtensionOrder,
			Rows: func(*nsettings.Form) []layout.Widget {
				return m.view.settingsPage(strings.TrimPrefix(id, "extension:"))
			}})
	}
	for id, remove := range m.pages {
		if !want[id] {
			remove()
			delete(m.pages, id)
		}
	}
}

// open opens Settings at page ("" the Extensions page).
func (m *manager) open(page string) {
	if page == "" {
		page = MainPage
	}
	if !m.a.s.Bus.Publish(nsettings.OpenRequest{Page: page}) {
		m.a.s.Toast("Settings are not in this window", shell.ToastError)
	}
}

// OpenManager opens Settings at page ("" for Extensions, or
// "extension:<id>").
func (a *Area) OpenManager(page string) { a.mgr.open(page) }

// entered: the Extensions page is shown (its effects in the web UI).
func (m *manager) entered() {
	m.a.Load()
	m.loadIndex()
	m.loadCatalog(false)
	m.loadSources(nil)
	m.loadActive()
}

// ---- index (indexStore.ts) ----

func (m *manager) loadIndex() {
	shell.Go(m.a.s, func() (fext.IndexStatus, error) { return m.a.b.Index(), nil }, func(st fext.IndexStatus, _ error) {
		m.index.status = &st
		m.a.s.Invalidate()
	})
}

// fetchIndex downloads and verifies the index (a user action); done gets
// whether it worked.
func (m *manager) fetchIndex(done func(ok bool)) {
	if m.index.loading {
		return
	}
	m.index.loading = true
	shell.Go(m.a.s, m.a.b.FetchIndex, func(st fext.IndexStatus, err error) {
		m.index.loading = false
		if err != nil {
			m.index.err = err.Error()
		} else {
			m.index.status, m.index.err = &st, ""
		}
		m.a.s.Invalidate()
		if done != nil {
			done(err == nil)
		}
	})
}

// checkUpdates is "Check for Extension Updates".
func (m *manager) checkUpdates() {
	m.fetchIndex(func(ok bool) {
		if !ok {
			m.a.s.Toast("Extension updates not checked. "+sentence(m.index.err), shell.ToastError)
			return
		}
		ups := availableUpdates(m.index.status.Entries, m.a.list)
		m.a.s.Toast(updatesSummary(ups, m.a.name), shell.ToastInfo)
	})
}

func (m *manager) installFromIndex(id string) {
	if slices.Contains(m.index.busy, id) {
		return
	}
	m.index.busy = append(m.index.busy, id)
	m.a.install(func() (*host.Info, error) { return m.a.b.InstallFromIndex(id) }, "Not installed. ", func() {
		m.index.busy = slices.DeleteFunc(m.index.busy, func(b string) bool { return b == id })
		m.a.s.Invalidate()
	})
}

// ---- the repository (catalogStore.ts) ----

func (m *manager) loadCatalog(refresh bool) {
	if m.catalog.loading {
		return
	}
	m.catalog.loading = true
	shell.Go(m.a.s, func() (catalog.Listing, error) {
		if refresh {
			return m.a.b.RefreshCatalog()
		}
		return m.a.b.Catalog()
	}, func(l catalog.Listing, err error) {
		m.catalog.loading = false
		if err != nil {
			m.catalog.err = err.Error()
		} else {
			m.catalog.listing, m.catalog.err = &l, ""
		}
		m.a.s.Invalidate()
	})
}

func (m *manager) installFromCatalog(folder string) {
	if slices.Contains(m.catalog.busy, folder) {
		return
	}
	m.catalog.busy = append(m.catalog.busy, folder)
	m.a.install(func() (*host.Info, error) { return m.a.b.InstallFromCatalog(folder) }, "Not installed. ", func() {
		m.catalog.busy = slices.DeleteFunc(m.catalog.busy, func(b string) bool { return b == folder })
		m.a.s.Invalidate()
	})
}

// ---- sources (sourcesStore.ts) ----

func (m *manager) loadSources(then func()) {
	type both struct {
		list    []fext.SourceStatus
		origins map[string]string
	}
	shell.Go(m.a.s, func() (both, error) { return both{m.a.b.Sources(), m.a.b.SourceOrigins()}, nil }, func(r both, _ error) {
		m.sources.list, m.sources.origins = r.list, r.origins
		m.a.s.Invalidate()
		if then != nil {
			then()
		}
	})
}

// refreshSource clones or downloads one source (a user action).
func (m *manager) refreshSource(id string, done func(ok bool)) {
	if slices.Contains(m.sources.loading, id) {
		if done != nil {
			done(false)
		}
		return
	}
	m.sources.loading = append(m.sources.loading, id)
	shell.Go(m.a.s, func() (fext.SourceStatus, error) { return m.a.b.RefreshSource(id) }, func(_ fext.SourceStatus, err error) {
		m.sources.errs[id] = ""
		if err != nil {
			m.sources.errs[id] = err.Error()
		}
		m.sources.loading = slices.DeleteFunc(m.sources.loading, func(l string) bool { return l == id })
		m.loadSources(func() {
			if done != nil {
				done(err == nil)
			}
		})
	})
}

// refreshAllSources is "Refresh Extension Sources".
func (m *manager) refreshAllSources() {
	m.loadSources(func() {
		if len(m.sources.list) == 0 {
			m.a.s.Toast("No extension sources: add one in Settings ▸ Extensions.", shell.ToastInfo)
			return
		}
		left, all := len(m.sources.list), true
		for _, src := range m.sources.list {
			m.refreshSource(src.ID, func(ok bool) {
				all = all && ok
				if left--; left > 0 {
					return
				}
				if all {
					m.a.s.Toast("Extension sources refreshed", shell.ToastInfo)
				} else {
					m.a.s.Toast("Some extension sources could not be refreshed. See Settings ▸ Extensions.", shell.ToastError)
				}
			})
		}
	})
}

func (m *manager) installFromSource(id, key string) {
	token := id + "\n" + key
	if slices.Contains(m.sources.busy, token) {
		return
	}
	m.sources.busy = append(m.sources.busy, token)
	m.a.install(func() (*host.Info, error) { return m.a.b.InstallFromSource(id, key) }, "Not installed. ", func() {
		m.sources.busy = slices.DeleteFunc(m.sources.busy, func(b string) bool { return b == token })
		m.loadSources(nil)
	})
}

func (m *manager) forgetTrust(id string) {
	shell.Go(m.a.s, func() (struct{}, error) { return struct{}{}, m.a.b.ForgetSourceTrust(id) }, func(_ struct{}, err error) {
		if err != nil {
			m.a.s.Toast("Couldn't forget the trust. "+sentence(err.Error()), shell.ToastError)
		}
		m.loadSources(nil)
	})
}

func (m *manager) removeSource(id string) {
	m.a.updateSettings(func(s fext.Settings) fext.Settings {
		s.Sources = slices.DeleteFunc(slices.Clone(s.Sources), func(x sources.Source) bool { return x.ID() == id })
		return s
	})
}

func (m *manager) addSource(src sources.Source) {
	m.a.updateSettings(func(s fext.Settings) fext.Settings {
		s.Sources = append(slices.Clone(s.Sources), src)
		return s
	})
}

// ---- the installed extensions ----

func (m *manager) showLog(id string) {
	shell.Go(m.a.s, func() (string, error) { return m.a.b.Log(id) }, func(text string, err error) {
		switch {
		case err != nil:
			text = err.Error()
		case text == "":
			text = "(empty)"
		}
		m.logs[id] = text
		m.a.s.Invalidate()
	})
}

func (m *manager) setFlag(agentTools bool, id string, on bool) {
	m.a.updateSettings(func(s fext.Settings) fext.Settings {
		if agentTools {
			s.AgentTools = withFlag(s.AgentTools, id, on)
		} else {
			s.Enabled = withFlag(s.Enabled, id, on)
		}
		return s
	})
}

func (m *manager) setDecorationSet(set string, on, byDefault bool) {
	m.a.updateSettings(func(s fext.Settings) fext.Settings {
		s.Decorations = withDecorationSet(s.Decorations, set, on, byDefault)
		return s
	})
}

func (m *manager) setValue(id, key string, value any) {
	m.a.updateSettings(func(s fext.Settings) fext.Settings {
		next, err := withValue(s, id, key, value)
		if err != nil {
			return s
		}
		return next
	})
}
