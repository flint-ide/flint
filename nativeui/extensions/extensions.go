// Package extensions is the extensions area of Flint's native window
// (docs/design/native-ui.md). It ports frontend/src/features/extensions:
//
//   - each enabled extension's declarative panels as side panels with a
//     "Show …" command (model.ts, store.ts);
//   - its commands in the palette with their default shortcuts, unless
//     taken (model.ts extensionParts, shortcutConflict);
//   - its status items on the right of the status bar
//     (ExtensionStatusItem.tsx, extensions:status);
//   - its tab views in editor tabs (extensions:openTab, DeclarativeView.tsx),
//     with the answer's title, the form's unsaved dot and Save;
//   - its decoration sets: "Toggle … in Editors", the documents reported to
//     Go (documents.ts) and the decorations Go passes on, published on the
//     bus for the file editors (EditorDecorations);
//   - extensions:ask and extensions:openTerminal, as requests on the bus;
//   - the Extensions tab: Settings ▸ Extensions (ExtensionsSection.tsx,
//     IndexSection, CatalogSection, SourcesSection) and the extensions' own
//     settings pages (ExtensionSettingsPage.tsx);
//   - the commands of index.ts (Show Extensions, Install from Folder…,
//     Browse Extensions, Check for Extension Updates, Refresh Extension
//     Sources).
package extensions

import (
	"encoding/json"
	"strings"

	"flint/internal/extensions/catalog"
	"flint/internal/extensions/host"
	fext "flint/internal/features/extensions"
	isettings "flint/internal/settings"
	"flint/nativeui/extviews"
	"flint/nativeui/files"
	nsettings "flint/nativeui/settings"
	"flint/nativeui/shell"
)

// Backend is what the area calls: extensions.API's methods with their
// names, a view host per extension, the folder picker and the settings
// write. Every call is made off the UI goroutine.
type Backend interface {
	// List lists the extensions (and starts the onStartup ones the first
	// time); Rescan reads the extensions folder again first.
	List() []host.Info
	Rescan() []host.Info
	PendingInstall() fext.InstallRequest
	// Install installs a folder after the user confirmed it; nil, nil when
	// they declined. So do the other installs.
	Install(dir string) (*host.Info, error)
	// Uninstall asks, then removes; false when the user declined.
	Uninstall(id string) (bool, error)
	Restart(id string) error
	Log(id string) (string, error)
	// Execute runs one of an extension's commands; args is JSON or nil.
	Execute(id, command string, args json.RawMessage) error
	// ViewHost is the extviews.Host of one extension's views.
	ViewHost(extID string) extviews.Host

	// The extensions repository (catalog).
	Catalog() (catalog.Listing, error)
	RefreshCatalog() (catalog.Listing, error)
	InstallFromCatalog(folder string) (*host.Info, error)
	// The signed index.
	Index() fext.IndexStatus
	FetchIndex() (fext.IndexStatus, error)
	InstallFromIndex(id string) (*host.Info, error)
	// Sources.
	Sources() []fext.SourceStatus
	SourceOrigins() map[string]string
	RefreshSource(id string) (fext.SourceStatus, error)
	InstallFromSource(id, entry string) (*host.Info, error)
	ForgetSourceTrust(id string) error

	// Documents open in editors, for decoration sets (documents.ts).
	EditorInterest(path string) host.DocumentInterest
	EditorOpened(path string, version int, text string, hasText bool) error
	EditorChanged(path string, version int, text string, hasText bool)
	EditorClosed(path string)
	EditorAction(id string, req host.ActionRequest) (host.ActionResult, error)

	// PickFolder is the folder picker ("" when cancelled).
	PickFolder() (string, error)
	// ActiveFeatures are the features Go built (AppAPI.Features), for
	// Settings ▸ Extensions ▸ Built-in.
	ActiveFeatures() []string
	// UpdateSettings saves change(the "extensions" settings in use) the way
	// Settings does; the settings area follows through settings:changed.
	UpdateSettings(change func(fext.Settings) fext.Settings) error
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
	InstallRequest = fext.InstallRequest
	// Status is a status item's new text (extensions:status).
	Status = host.StatusEvent
	// OpenTab opens or shows a tab of a tab view (extensions:openTab).
	OpenTab = host.OpenTabEvent
	// Ask is a chat draft from an extension (extensions:ask).
	Ask = host.AskEvent
	// OpenTerminal opens a terminal tab (extensions:openTerminal).
	OpenTerminal = host.OpenTerminalEvent
	// DecorationsEvent is a set's decorations in one file
	// (extensions:decorations).
	DecorationsEvent = host.DecorationsEvent
	// DecorationsCleared removes decorations (extensions:decorationsCleared).
	DecorationsCleared = host.ClearDecorationsEvent
)

// AskRequest is what extensions:ask asks of the agent chat: the web UI's
// askAgent({prompt, attachments}) — add Prompt to the draft of the chat of
// the project, attach the files and show the chat. The agents area serves
// it; while none does, a toast says it is not in the native window yet.
type AskRequest struct {
	// Extension is the extension's id, Name its name.
	Extension, Name string
	Prompt          string
	// Attachments are files in the workspace (Go checked them).
	Attachments []string
}

// Order is where extension contributions start (model.ts EXTENSION_ORDER).
const Order = 1000

// Area is the extensions area.
type Area struct {
	s *shell.Shell
	b Backend

	seq, shown int // the last List asked for, and the last one shown
	list       []host.Info
	loaded     bool
	panels     []*panel
	look       *extviews.Look

	settings fext.Settings // the "extensions" settings in use

	contrib   map[string]*contribution // by extension id
	conflicts map[string][]string      // default shortcuts left out, by extension
	status    map[string]map[string]host.StatusText

	tabs  map[string]*viewTab // open tab views by tab id
	docs  *documents
	drawn map[string]*drawnDoc // what the editors show of the decorations, by path (decorations.go)
	mgr   *manager
}

// Install registers the area's commands, tab kinds and bus subscriptions.
// Call Start once the window is up.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, look: extviews.NewLook(s.Theme, s.UIShaper),
		contrib: map[string]*contribution{}, conflicts: map[string][]string{},
		status: map[string]map[string]host.StatusText{}, tabs: map[string]*viewTab{}, drawn: map[string]*drawnDoc{}}
	a.docs = newDocuments(a)
	a.mgr = newManager(a)
	a.registerTabKinds()
	a.registerCommands()
	shell.Subscribe(s.Bus, func(Changed) { a.Load() })
	shell.Subscribe(s.Bus, a.refresh)
	shell.Subscribe(s.Bus, func(e Message) {
		kind := shell.ToastInfo
		if e.Type == "error" {
			kind = shell.ToastError
		}
		s.Toast(e.Name+": "+e.Message, kind)
	})
	shell.Subscribe(s.Bus, a.installRequested)
	shell.Subscribe(s.Bus, a.setStatus)
	shell.Subscribe(s.Bus, a.openTab)
	shell.Subscribe(s.Bus, a.ask)
	shell.Subscribe(s.Bus, a.openTerminal)
	shell.Subscribe(s.Bus, func(e nsettings.Changed) { a.settingsChanged(e.Settings) })
	shell.Subscribe(s.Bus, func(e files.EditorOpened) { a.docs.opened(e.Path, e.Editor) })
	shell.Subscribe(s.Bus, func(e files.Edited) { a.docs.changed(e.Path) })
	shell.Subscribe(s.Bus, func(e files.EditorClosed) { a.docs.closed(e.Path) })
	shell.Subscribe(s.Bus, a.docs.publish)
	shell.Subscribe(s.Bus, a.docs.clear)
	shell.Subscribe(s.Bus, a.docs.quickFix)
	shell.Subscribe(s.Bus, a.drawDecorations)
	// lsp publishes it on the UI goroutine and reads the answer right away.
	shell.SubscribeDirect(s.Bus, a.lspQuickFixes)
	shell.Subscribe(s.Bus, a.execute)
	a.publishSession()
	return a
}

// Start lists the extensions, then installs the folder this Flint was
// started to install (`flint --install-extension <dir>`), as the web UI's
// extensions store does.
func (a *Area) Start() {
	a.load(false, func() {
		shell.Go(a.s, func() (InstallRequest, error) { return a.b.PendingInstall(), nil },
			func(r InstallRequest, _ error) { a.installRequested(r) })
	})
}

// Load lists the extensions again and updates their contributions; of
// lists asked for at the same time, the last one asked for wins.
func (a *Area) Load() { a.load(false, nil) }

func (a *Area) load(rescan bool, then func()) {
	a.seq++
	seq := a.seq
	shell.Go(a.s, func() ([]host.Info, error) {
		if rescan {
			return a.b.Rescan(), nil
		}
		return a.b.List(), nil
	}, func(list []host.Info, _ error) {
		if seq >= a.shown {
			a.shown = seq
			a.setList(list)
		}
		if then != nil {
			then()
		}
	})
}

// List is the extensions as last listed.
func (a *Area) List() []host.Info { return a.list }

func (a *Area) info(id string) (host.Info, bool) {
	for _, i := range a.list {
		if i.ID == id {
			return i, true
		}
	}
	return host.Info{}, false
}

func (a *Area) name(id string) string {
	if i, ok := a.info(id); ok && i.Name != "" {
		return i.Name
	}
	return id
}

// setList takes a new list: status texts, contributions, panels, tabs and
// the documents reported (store.ts loadExtensions).
func (a *Area) setList(list []host.Info) {
	a.list, a.loaded = list, true
	a.status = map[string]map[string]host.StatusText{}
	for _, i := range list {
		m := map[string]host.StatusText{}
		for _, st := range i.StatusItems {
			m[st.ID] = host.StatusText{ID: st.ID, Text: st.Text, Tooltip: st.Tooltip, Command: st.Command, Severity: st.Severity}
		}
		a.status[i.ID] = m
	}
	a.syncContributions(list)
	a.mgr.syncPages()
	a.setPanels(list)
	a.syncTabs()
	a.docs.resync()
	a.docs.republish()
	a.s.Invalidate()
}

func (a *Area) settingsChanged(s isettings.Settings) {
	a.settings = fext.Section.Get(s)
	a.docs.republish() // a set turned off disappears at once
	a.s.Invalidate()
}

// updateSettings saves a change of the "extensions" settings.
func (a *Area) updateSettings(change func(fext.Settings) fext.Settings) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.UpdateSettings(change) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast("Settings not saved: "+err.Error(), shell.ToastError)
		}
	})
}

// setStatus is extensions:status: a status item's new text.
func (a *Area) setStatus(e Status) {
	m := a.status[e.Extension]
	if m == nil {
		m = map[string]host.StatusText{}
		a.status[e.Extension] = m
	}
	m[e.Item.ID] = e.Item
	a.s.Invalidate()
}

// refresh is extensions:refresh: with a key one tab of a tab view; without,
// the panel and every tab of the view.
func (a *Area) refresh(e Refresh) {
	if e.Key == "" {
		for _, p := range a.panels {
			if p.spec.Ext == e.Extension && p.spec.View == e.View {
				p.view.Refresh()
			}
		}
	}
	for _, t := range a.tabs {
		if t.ext == e.Extension && t.view == e.View && (e.Key == "" || t.key == e.Key) && t.panel != nil {
			t.panel.Refresh()
		}
	}
}

// ask is extensions:ask: a chat draft, handed to the agents area.
func (a *Area) ask(e Ask) {
	if !a.s.Bus.Publish(AskRequest{Extension: e.Extension, Name: a.name(e.Extension), Prompt: e.Prompt, Attachments: e.Attachments}) {
		a.s.Toast("Not in the native window yet ("+a.name(e.Extension)+": ask the agent)", shell.ToastInfo)
	}
}

// ExecuteRequest runs one of an extension's commands (an inline
// decoration's command, for the file editors).
type ExecuteRequest struct {
	Extension string
	Command   host.CommandRef
}

func (a *Area) execute(r ExecuteRequest) { a.run(r.Extension, r.Command.ID, r.Command.Args) }

// run runs an extension's command; an error is a toast.
func (a *Area) run(ext, command string, args json.RawMessage) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Execute(ext, command, args) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// installRequested installs a folder asked for on the command line; the
// backend asks for the user's confirmation (store.ts installRequested).
func (a *Area) installRequested(req InstallRequest) {
	switch {
	case req.Error != "":
		a.s.Toast("Not installed: "+req.Error, shell.ToastError)
	case req.Dir != "":
		a.install(func() (*host.Info, error) { return a.b.Install(req.Dir) }, "Not installed: ", nil)
	}
}

// install runs one of the installs (each confirms natively) and says how it
// went; done runs afterwards either way.
func (a *Area) install(do func() (*host.Info, error), failed string, done func()) {
	shell.Go(a.s, do, func(info *host.Info, err error) {
		switch {
		case err != nil:
			a.s.Toast(failed+errText(failed, err), shell.ToastError)
		case info != nil:
			a.s.Toast(strings.TrimSpace("Installed "+info.Name+" "+info.Version), shell.ToastInfo)
			a.Load()
		}
		if done != nil {
			done()
		}
	})
}

// errText: "Not installed: x" keeps Go's text, "Not installed. X." makes it
// a sentence (the web UI's two spellings).
func errText(prefix string, err error) string {
	if strings.HasSuffix(prefix, ". ") {
		return sentence(err.Error())
	}
	return err.Error()
}

// InstallFromFolder is "Install Extension from Folder…": the folder picker,
// then Go's confirmation.
func (a *Area) InstallFromFolder() {
	shell.Go(a.s, a.b.PickFolder, func(dir string, err error) {
		switch {
		case err != nil:
			a.s.Toast("Not installed: "+err.Error(), shell.ToastError)
		case dir != "":
			a.install(func() (*host.Info, error) { return a.b.Install(dir) }, "Not installed: ", nil)
		}
	})
}

// uninstall asks (natively) and removes an extension.
func (a *Area) uninstall(id string) {
	shell.Go(a.s, func() (bool, error) { return a.b.Uninstall(id) }, func(ok bool, err error) {
		switch {
		case err != nil:
			a.s.Toast("Not uninstalled: "+err.Error(), shell.ToastError)
		case ok:
			a.Load()
		}
	})
}

func (a *Area) restart(id string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Restart(id) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.Load()
	})
}

// ---- side panels ----

type panel struct {
	key    string // what identifies its spec
	spec   extviews.Spec
	view   *extviews.Panel
	remove func()
	unreg  func()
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
		if !contributes(info) {
			continue
		}
		for _, p := range info.Panels {
			wants = append(wants, want{info, extviews.Spec{Ext: info.ID, View: p.ID, Title: p.Title, Kind: p.View}, iconOr(p.Icon), Order + p.Order})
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

// iconOr is the icon when Flint has it, else the puzzle piece.
func iconOr(icon string) string {
	if _, _, ok := extviews.IconFor(icon); ok {
		return icon
	}
	return "puzzle"
}

// Panels are the ids of the extension panels shown, in the order listed.
func (a *Area) Panels() []string {
	ids := make([]string, len(a.panels))
	for i, p := range a.panels {
		ids[i] = p.spec.View
	}
	return ids
}

// panelContent draws an extension's panel in the sidebar and tells it when
// it is shown (view/visible).
type panelContent struct {
	p *extviews.Panel
	l *extviews.Look
}

func (c panelContent) Layout(gtx shell.C) shell.D { return c.p.Layout(gtx, c.l) }
func (c panelContent) SetActive(on bool)          { c.p.SetActive(on) }

// StatusItem is a status item's text now (tests and the bar).
func (a *Area) StatusItem(ext, item string) host.StatusText { return a.status[ext][item] }
