// Package extensions is the extensions area of Flint's native window
// (docs/design/native-ui.md), as far as the native window had it: each
// enabled extension's declarative panels as side panels with a "Show …"
// command, their refresh, the extensions' toasts and installing the folder
// Flint was started with. It ports parts of frontend/src/features/
// extensions (model.ts, store.ts); tab views, status items, commands,
// settings pages and the Extensions panel are not here yet (the design
// doc's table).
package extensions

import (
	"strings"

	"flint/internal/extensions/host"
	"flint/internal/features/extensions"
	"flint/nativeui/extviews"
	"flint/nativeui/shell"
)

// Backend is what the area calls: extensions.API's methods, and a view host
// per extension (the calls a panel makes). Every call is made off the UI
// goroutine.
type Backend interface {
	// List lists the extensions (and starts the onStartup ones the first
	// time).
	List() []host.Info
	PendingInstall() extensions.InstallRequest
	// Install installs a folder after the user confirmed it; nil, nil when
	// they declined.
	Install(dir string) (*host.Info, error)
	// ViewHost is the extviews.Host of one extension's views.
	ViewHost(extID string) extviews.Host
}

// The events this area takes from the bus (the host decodes them).
type (
	// Changed: the extensions changed (extensions:changed).
	Changed struct{}
	// Refresh is an extension's view/refresh (extensions:refresh).
	Refresh = host.RefreshEvent
	// Message is an extension's window/showMessage (extensions:message).
	Message = host.MessageEvent
	// InstallRequest: a second `flint --install-extension <dir>`
	// (extensions:install-request).
	InstallRequest = extensions.InstallRequest
)

// Order is where extension panels start on the activity bar
// (features/extensions/model.ts EXTENSION_ORDER).
const Order = 1000

// Area is the extensions area.
type Area struct {
	s *shell.Shell
	b Backend

	seq, shown int // the last List asked for, and the last one shown
	panels     []*panel
	look       *extviews.Look
}

type panel struct {
	key    string // what identifies its spec
	spec   extviews.Spec
	view   *extviews.Panel
	remove func()
	unreg  func()
}

// Install registers the area's bus subscriptions. Call Start once the
// window is up.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, look: extviews.NewLook(s.Theme, s.UIShaper)}
	shell.Subscribe(s.Bus, func(Changed) { a.Load() })
	shell.Subscribe(s.Bus, func(e Refresh) {
		if e.Key != "" {
			return // a tab view's tab: tab views aren't in the native window yet
		}
		for _, p := range a.panels {
			if p.spec.Ext == e.Extension && p.spec.View == e.View {
				p.view.Refresh()
			}
		}
	})
	shell.Subscribe(s.Bus, func(e Message) {
		kind := shell.ToastInfo
		if e.Type == "error" {
			kind = shell.ToastError
		}
		s.Toast(e.Name+": "+e.Message, kind)
	})
	shell.Subscribe(s.Bus, a.installRequested)
	return a
}

// Start lists the extensions, then installs the folder this Flint was
// started to install (`flint --install-extension <dir>`), as the web UI's
// extensions store does.
func (a *Area) Start() {
	a.load(func() {
		shell.Go(a.s, func() (InstallRequest, error) { return a.b.PendingInstall(), nil },
			func(r InstallRequest, _ error) { a.installRequested(r) })
	})
}

// Load lists the extensions again and shows their panels; of lists asked
// for at the same time, the last one asked for wins.
func (a *Area) Load() { a.load(nil) }

func (a *Area) load(then func()) {
	a.seq++
	seq := a.seq
	shell.Go(a.s, func() ([]host.Info, error) { return a.b.List(), nil }, func(list []host.Info, _ error) {
		if seq >= a.shown {
			a.shown = seq
			a.setPanels(list)
		}
		if then != nil {
			then()
		}
	})
}

func specKey(s extviews.Spec) string {
	return s.Ext + "\x00" + s.View + "\x00" + s.Title + "\x00" + s.Kind + "\x00" + s.Key
}

// setPanels makes the activity bar show the enabled extensions' panels:
// panels whose spec didn't change keep their state.
func (a *Area) setPanels(list []host.Info) {
	type want struct {
		info host.Info
		spec extviews.Spec
		icon string
		ord  int
	}
	var wants []want
	for _, info := range list {
		if !info.Enabled {
			continue
		}
		for _, p := range info.Panels {
			icon := p.Icon
			if _, _, ok := extviews.IconFor(icon); !ok {
				icon = "puzzle"
			}
			wants = append(wants, want{info, extviews.Spec{Ext: info.ID, View: p.ID, Title: p.Title, Kind: p.View}, icon, Order + p.Order})
		}
	}
	keep := map[string]*panel{}
	for _, p := range a.panels {
		keep[p.key] = p
	}
	var next []*panel
	for _, w := range wants {
		k := specKey(w.spec) + "\x00" + w.icon + "\x00" + w.info.Name
		if p := keep[k]; p != nil {
			delete(keep, k)
			next = append(next, p)
			continue
		}
		p := &panel{key: k, spec: w.spec}
		p.view = extviews.NewPanel(a.b.ViewHost(w.spec.Ext), w.spec, extviews.Options{Invalidate: a.s.Invalidate})
		p.view.SetActive(false) // until its side panel is shown
		remove, err := a.s.AddPanel(shell.SidePanel{ID: w.spec.View, Title: w.spec.Title, Icon: w.icon, Order: w.ord,
			Content: panelContent{p.view, a.look}, ShortcutCommand: "view." + w.spec.View, NoCommand: true})
		if err != nil {
			a.s.Toast(w.info.Name+": "+err.Error(), shell.ToastError)
			p.view.Close()
			continue
		}
		p.remove = remove
		id := w.spec.View
		p.unreg = a.s.Commands.Register(shell.Command{ID: "view." + id, Title: "Show " + w.spec.Title,
			Category: w.info.Name, Keywords: "extension " + w.info.Name, Run: func() { a.s.ShowPanel(id) }})
		next = append(next, p)
	}
	for _, p := range a.panels {
		if keep[p.key] == p {
			p.unreg()
			p.remove()
			p.view.Close()
		}
	}
	a.panels = next
}

// Panels are the ids of the extension panels shown, in the order listed.
func (a *Area) Panels() []string {
	ids := make([]string, len(a.panels))
	for i, p := range a.panels {
		ids[i] = p.spec.View
	}
	return ids
}

// installRequested installs a folder asked for on the command line; the
// backend asks for the user's confirmation (store.ts installRequested).
func (a *Area) installRequested(req InstallRequest) {
	switch {
	case req.Error != "":
		a.s.Toast("Not installed: "+req.Error, shell.ToastError)
	case req.Dir != "":
		shell.Go(a.s, func() (*host.Info, error) { return a.b.Install(req.Dir) }, func(info *host.Info, err error) {
			switch {
			case err != nil:
				a.s.Toast("Not installed: "+err.Error(), shell.ToastError)
			case info != nil:
				a.s.Toast(strings.TrimSpace("Installed "+info.Name+" "+info.Version), shell.ToastInfo)
				a.Load()
			}
		})
	}
}

// panelContent draws an extension's panel in the sidebar and tells it when
// it is shown (view/visible).
type panelContent struct {
	p *extviews.Panel
	l *extviews.Look
}

func (c panelContent) Layout(gtx shell.C) shell.D { return c.p.Layout(gtx, c.l) }
func (c panelContent) SetActive(on bool)          { c.p.SetActive(on) }
