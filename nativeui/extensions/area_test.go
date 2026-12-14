package extensions

import (
	"image"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"flint/internal/extensions/catalog"
	"flint/internal/extensions/host"
	"flint/internal/extensions/manifest"
	"flint/internal/extensions/sources"
	"flint/internal/feature"
	fext "flint/internal/features/extensions"
	isettings "flint/internal/settings"
	"flint/nativeui/editor"
	"flint/nativeui/extviews"
	"flint/nativeui/files"
	nsettings "flint/nativeui/settings"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
	"flint/nativeui/terminals"
)

// The rest of Backend on the fake (extensions_test.go has the first part).

func (f *fakeBackend) record(call string) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}

func (f *fakeBackend) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeBackend) Rescan() []host.Info { f.record("Rescan"); return f.List() }
func (f *fakeBackend) Uninstall(id string) (bool, error) {
	f.record("Uninstall " + id)
	return true, nil
}
func (f *fakeBackend) Restart(id string) error { f.record("Restart " + id); return nil }
func (f *fakeBackend) Log(id string) (string, error) {
	f.record("Log " + id)
	return "", nil
}
func (f *fakeBackend) Execute(id, command string, args json.RawMessage) error {
	f.record("Execute " + id + " " + command + " " + string(args))
	if command == "bad" {
		return errors.New("no such command")
	}
	return nil
}
func (f *fakeBackend) Catalog() (catalog.Listing, error) {
	f.record("Catalog")
	return catalog.Listing{Source: "repo", Entries: []catalog.Entry{{ID: "a.stats", Name: "Stats", Version: "1.3.0", Folder: "stats", Program: true}}}, nil
}
func (f *fakeBackend) RefreshCatalog() (catalog.Listing, error) {
	f.record("RefreshCatalog")
	return f.Catalog()
}
func (f *fakeBackend) InstallFromCatalog(folder string) (*host.Info, error) {
	f.record("InstallFromCatalog " + folder)
	return nil, nil
}
func (f *fakeBackend) Index() fext.IndexStatus {
	f.record("Index")
	return fext.IndexStatus{Configured: true}
}
func (f *fakeBackend) FetchIndex() (fext.IndexStatus, error) {
	f.record("FetchIndex")
	return fext.IndexStatus{Configured: true, Fetched: true, Entries: []fext.IndexEntry{{ID: "a.stats", Name: "Stats", Version: "2.0.0"}}}, nil
}
func (f *fakeBackend) InstallFromIndex(id string) (*host.Info, error) {
	f.record("InstallFromIndex " + id)
	return &host.Info{Name: "Stats", Version: "2.0.0"}, nil
}
func (f *fakeBackend) Sources() []fext.SourceStatus {
	f.record("Sources")
	return slices.Clone(f.srcs)
}
func (f *fakeBackend) SourceOrigins() map[string]string { return map[string]string{"a.stats": "Acme"} }
func (f *fakeBackend) RefreshSource(id string) (fext.SourceStatus, error) {
	f.record("RefreshSource " + id)
	if id == "bad" {
		return fext.SourceStatus{}, errors.New("unreachable")
	}
	return fext.SourceStatus{ID: id}, nil
}
func (f *fakeBackend) InstallFromSource(id, entry string) (*host.Info, error) {
	f.record("InstallFromSource " + id + " " + entry)
	return nil, nil
}
func (f *fakeBackend) ForgetSourceTrust(id string) error {
	f.record("ForgetSourceTrust " + id)
	return nil
}
func (f *fakeBackend) EditorInterest(path string) host.DocumentInterest {
	f.record("EditorInterest " + path)
	return host.DocumentInterest{Tracked: strings.HasSuffix(path, ".go"), Text: true}
}
func (f *fakeBackend) EditorOpened(path string, version int, text string, hasText bool) error {
	f.record(fmt.Sprintf("EditorOpened %s %d %q %v", path, version, text, hasText))
	return nil
}
func (f *fakeBackend) EditorChanged(path string, version int, text string, hasText bool) {
	f.record(fmt.Sprintf("EditorChanged %s %d %q %v", path, version, text, hasText))
}
func (f *fakeBackend) EditorClosed(path string) { f.record("EditorClosed " + path) }
func (f *fakeBackend) EditorAction(id string, req host.ActionRequest) (host.ActionResult, error) {
	f.record("EditorAction " + id + " " + req.Action)
	return host.ActionResult{Version: req.Version, Edits: []host.TextEdit{{Line: 1, Text: "x"}}}, nil
}
func (f *fakeBackend) PickFolder() (string, error) { f.record("PickFolder"); return "/picked", nil }
func (f *fakeBackend) UpdateSettings(change func(fext.Settings) fext.Settings) error {
	f.mu.Lock()
	f.saved = change(f.saved)
	f.mu.Unlock()
	f.record("UpdateSettings")
	return nil
}

func (f *fakeBackend) ActiveFeatures() []string {
	f.record("ActiveFeatures")
	return []string{"todo", "database", "projects"}
}

func (f *fakeBackend) settings() fext.Settings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saved
}

// recHost records the view calls of tab views.
type recHost struct {
	nopHost
	b *fakeBackend
}

func (h recHost) ResolveView(_ context.Context, view, key string, data json.RawMessage, _ string) (extviews.View, error) {
	h.b.record("ResolveView " + view + " " + key + " " + string(data))
	return extviews.View{Kind: "table", Title: "Issue 7", Table: &extviews.Table{}}, nil
}

// frame lays w out once, as a window would.
func frame(w interface{ Layout(shell.C) shell.D }) {
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(1000, 700)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Now: time.Now()}
	w.Layout(gtx)
}

func start(t *testing.T, list ...host.Info) (*shell.Shell, *shelltest.Host, *fakeBackend, *Area) {
	t.Helper()
	s, h := shelltest.New(t, false)
	b := &fakeBackend{}
	b.set(list)
	var a *Area
	h.Do(func() {
		a = Install(s, b)
		a.Start()
	})
	h.Eventually(t, func() bool { return a.loaded })
	return s, h, b, a
}

func TestCommandsKeysAndConflicts(t *testing.T) {
	ext := host.Info{ID: "acme.x", Name: "Acme", Enabled: true, State: "stopped", Commands: []manifest.Command{
		{ID: "acme.x.go", Title: "Go", Keys: "Alt+Shift+9"},
		{ID: "acme.x.palette", Title: "Palette", Category: "Tools", Keys: "Mod+Shift+P"},
		{ID: "acme.x.odd", Title: "Odd", Keys: "Hyper+Q"},
	}}
	s, h, b, a := start(t, ext)
	h.Do(func() {
		go1, ok := s.Commands.Get("acme.x.go")
		if !ok || go1.Keys != "Alt+Shift+9" || go1.Category != "Acme" || go1.Keywords != "extension Acme" {
			t.Errorf("command %+v", go1)
		}
		p, _ := s.Commands.Get("acme.x.palette")
		if p.Keys != "" || p.Category != "Tools" {
			t.Errorf("a taken shortcut is kept: %+v", p)
		}
		c := a.Conflicts("acme.x")
		if len(c) != 2 || !strings.HasPrefix(c[0], "Palette: Mod+Shift+P is already ") || !strings.Contains(c[1], "is not a shortcut Flint understands") {
			t.Errorf("conflicts %q", c)
		}
		s.Commands.Run("acme.x.go")
	})
	h.Eventually(t, func() bool { return slices.Contains(b.called(), "Execute acme.x acme.x.go ") })

	// Turned off: the commands go.
	ext.Enabled = false
	b.set([]host.Info{ext})
	s.Bus.Publish(Changed{})
	h.Eventually(t, func() bool { _, ok := s.Commands.Get("acme.x.go"); return !ok })
}

func TestStatusItems(t *testing.T) {
	ext := host.Info{ID: "acme.x", Name: "Acme", Enabled: true, StatusItems: []host.StatusItemInfo{{ID: "acme.x.n", Text: "3 open"}}}
	s, h, b, a := start(t, ext)
	h.Do(func() {
		if got := a.StatusItem("acme.x", "acme.x.n").Text; got != "3 open" {
			t.Errorf("status from the list %q", got)
		}
	})
	s.Bus.Publish(Status{Extension: "acme.x", Item: host.StatusText{ID: "acme.x.n", Text: "4 open", Command: "acme.x.show", Severity: "error"}})
	h.Eventually(t, func() bool { return a.StatusItem("acme.x", "acme.x.n").Text == "4 open" })
	_ = b
}

func TestTabViews(t *testing.T) {
	ext := host.Info{ID: "acme.x", Name: "Acme", Enabled: true, TabViews: []manifest.TabView{{ID: "acme.x.issue", Title: "Issue", View: "table"}}}
	s, h, b, a := start(t, ext)
	b.host = func(string) extviews.Host { return recHost{b: b} }
	s.Bus.Publish(OpenTab{Extension: "acme.x", View: "acme.x.issue", Key: "7", Title: "#7", Data: json.RawMessage(`{"n":7}`)})
	id := ContribTabID("acme.x.issue", "7")
	h.Eventually(t, func() bool { return slices.Contains(a.TabViews(), id) })
	h.Do(func() {
		if s.ActiveTab() != id {
			t.Errorf("active %q", s.ActiveTab())
		}
	})
	// A frame resolves it with the tab's key and data; the answer's title goes to the tab.
	h.Eventually(t, func() bool {
		tab, _ := s.Tab(id)
		frame(tab.Content)
		return slices.Contains(b.called(), `ResolveView acme.x.issue 7 {"n":7}`) && tab.Title == "Issue 7"
	})
	// Opened again: the same tab.
	s.Bus.Publish(OpenTab{Extension: "acme.x", View: "acme.x.issue", Key: "7", Title: "#7"})
	h.Do(func() {})
	if got := a.TabViews(); len(got) != 1 {
		t.Fatalf("tabs %v", got)
	}
	// Turned off: not available; installed without the view: closed.
	off := ext
	off.Enabled = false
	b.set([]host.Info{off})
	s.Bus.Publish(Changed{})
	h.Eventually(t, func() bool { return a.tabs[id] != nil && a.tabs[id].panel == nil })
	ext.TabViews = nil
	b.set([]host.Info{ext})
	s.Bus.Publish(Changed{})
	h.Eventually(t, func() bool { return len(a.TabViews()) == 0 })
}

func TestAskAndTerminal(t *testing.T) {
	s, h, _, _ := start(t, host.Info{ID: "acme.x", Name: "Acme", Enabled: true})
	var asks []AskRequest
	var terms []terminals.NewRequest
	s.Bus.Publish(Ask{Extension: "acme.x", Prompt: "fix it"})
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Not in the native window yet (Acme: ask the agent)") })
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r AskRequest) { asks = append(asks, r) })
		shell.Subscribe(s.Bus, func(r terminals.NewRequest) { terms = append(terms, r) })
	})
	s.Bus.Publish(Ask{Extension: "acme.x", Prompt: "fix it", Attachments: []string{"/p/a.go"}})
	s.Bus.Publish(OpenTerminal{Extension: "acme.x", Cwd: "/p", Command: []string{"kubectl", "logs", "my pod"}, Env: map[string]string{"A": "1"}})
	h.Eventually(t, func() bool { return len(asks)+len(terms) == 2 })
	h.Do(func() {
		if want := (AskRequest{Extension: "acme.x", Name: "Acme", Prompt: "fix it", Attachments: []string{"/p/a.go"}}); !reflect.DeepEqual(asks[0], want) {
			t.Errorf("ask %+v", asks[0])
		}
		if want := (terminals.NewRequest{Cwd: "/p", Input: "kubectl logs 'my pod'", Env: map[string]string{"A": "1"}, Tag: "Acme"}); !reflect.DeepEqual(terms[0], want) {
			t.Errorf("terminal %+v", terms[0])
		}
	})
}

func TestDocumentsAndDecorations(t *testing.T) {
	set := host.DecorationSetInfo{ID: "acme.x.lint", Title: "Lint", Default: true}
	ext := host.Info{ID: "acme.x", Name: "Acme", Enabled: true, DecorationSets: []host.DecorationSetInfo{set}}
	s, h, b, a := start(t, ext)
	var got []EditorDecorations
	var ed *editor.Editor
	h.Do(func() {
		shell.Subscribe(s.Bus, func(e EditorDecorations) { got = append(got, e) })
		ed = editor.New(editor.Config{Theme: s.Theme})
		ed.SetText("package a\n")
	})
	s.Bus.Publish(files.EditorOpened{Path: "/p/a.go", Editor: ed})
	s.Bus.Publish(files.EditorOpened{Path: "/p/b.txt", Editor: ed})
	h.Eventually(t, func() bool { return slices.Contains(b.called(), `EditorOpened /p/a.go 1 "package a\n" true`) })
	s.Bus.Publish(files.Edited{Path: "/p/a.go", Editor: ed})
	h.Eventually(t, func() bool { return slices.Contains(b.called(), `EditorChanged /p/a.go 2 "package a\n" true`) })

	d := host.Decoration{Kind: "diagnostic", Line: 1, EndLine: 1, To: -1, Severity: "error", Message: "bad"}
	s.Bus.Publish(DecorationsEvent{Extension: "acme.x", Set: "acme.x.lint", Path: "/p/a.go", Version: 1, Decorations: []host.Decoration{d}}) // stale
	s.Bus.Publish(DecorationsEvent{Extension: "other.y", Set: "acme.x.lint", Path: "/p/a.go", Decorations: []host.Decoration{d}})            // not its set
	s.Bus.Publish(DecorationsEvent{Extension: "acme.x", Set: "acme.x.lint", Path: "/p/a.go", Version: 2, Decorations: []host.Decoration{d}})
	h.Eventually(t, func() bool { return len(got) > 0 && len(got[len(got)-1].Sets) == 1 })
	h.Do(func() {
		if len(got) != 1 || got[0].Version != 2 || got[0].Sets[0].Decorations[0].Message != "bad" {
			t.Errorf("published %+v", got)
		}
	})
	// The set turned off: gone at once.
	h.Do(func() { a.toggleSet("acme.x.lint", true) })
	h.Eventually(t, func() bool {
		return b.settings().Decorations["acme.x.lint"] == false && len(b.settings().Decorations) == 1
	})
	st := isettings.Default()
	st = fext.Section.With(st, b.settings())
	s.Bus.Publish(nsettings.Changed{Settings: st})
	h.Eventually(t, func() bool { return len(got[len(got)-1].Sets) == 0 })
	s.Bus.Publish(DecorationsCleared{Extension: "acme.x"})

	// A quick fix: edits for the version asked.
	var edits []host.TextEdit
	s.Bus.Publish(QuickFixRequest{Extension: "acme.x", Action: host.DecorationAction{ID: "fix"}, Req: host.ActionRequest{Set: "acme.x.lint", Path: "/p/a.go", Version: 2},
		Done: func(e []host.TextEdit, _ error) { edits = e }})
	h.Eventually(t, func() bool { return len(edits) == 1 })
	s.Bus.Publish(files.EditorClosed{Path: "/p/a.go"})
	h.Eventually(t, func() bool { return slices.Contains(b.called(), "EditorClosed /p/a.go") })
	if slices.Contains(b.called(), "EditorClosed /p/b.txt") || slices.ContainsFunc(b.called(), func(c string) bool { return strings.HasPrefix(c, "EditorOpened /p/b.txt") }) {
		t.Error("a document nobody decorates was reported")
	}
}

func TestManagerAndSettings(t *testing.T) {
	ext := host.Info{ID: "a.stats", Name: "Stats", Version: "1.0.0", Enabled: true, State: "running",
		Settings: &manifest.Schema{Properties: []manifest.Property{{Key: "site", Type: "string", Default: ""}}}}
	s, h := shelltest.New(t, false)
	sa, sb := settingstest.Install(t, s, h, isettings.Default())
	b := &fakeBackend{}
	b.set([]host.Info{ext})
	var a *Area
	h.Do(func() { a = Install(s, b); a.Start() })
	h.Eventually(t, func() bool { return a.loaded })
	h.Do(func() { s.Commands.Run("extensions.show") })
	h.Eventually(t, func() bool {
		c := b.called()
		return slices.Contains(c, "Catalog") && slices.Contains(c, "Index") && slices.Contains(c, "Sources") && slices.Contains(c, "ActiveFeatures")
	})
	var r input.Router
	h.Do(func() {
		// Settings ▸ Extensions at 155 (after Windows' 150, before Import),
		// and the extension's own page at 1000.
		got := sa.Pages()
		if i := slices.Index(got, MainPage); i < 0 || got[i+1] != "import" || got[len(got)-1] != "extension:a.stats" {
			t.Errorf("pages %v", got)
		}
		if s.ActiveTab() != nsettings.TabID {
			t.Errorf("tab %q", s.ActiveTab())
		}
		settingstest.Frame(s, &r)
		settingstest.Frame(s, &r)
		pages := a.mgr.view.pages()
		if len(pages) != 1 || pages[0] != (navPage{"extension:a.stats", "Stats"}) {
			t.Errorf("pages %v", pages)
		}
		// Built-in: Workflows is not built (switched off before the start).
		f := sa.PageForm(MainPage)
		setFeature(f, "database", false)
		setFeature(f, "workflows", true)
	})
	sb.Saved(t, h, func(st isettings.Settings) bool {
		e := feature.Section.Get(st).Enabled
		on, set := e["workflows"]
		return e["database"] == false && len(e) == 1 && !set && !on
	})
	h.Do(func() {
		settingstest.Frame(s, &r)
		setFeature(sa.PageForm(MainPage), "database", true)
	})
	sb.Saved(t, h, func(st isettings.Settings) bool { return len(feature.Section.Get(st).Enabled) == 0 })
	h.Do(func() {
		a.mgr.setFlag(false, "a.stats", false)
		a.mgr.setValue("a.stats", "site", "acme.dev")
		a.mgr.addSource(sources.Source{Repo: "acme/ext"})
	})
	h.Eventually(t, func() bool {
		st := b.settings()
		return st.Enabled["a.stats"] == false && string(st.Values["a.stats"]) == `{"site":"acme.dev"}` && len(st.Sources) == 1
	})
	// Check for Extension Updates: the index has 2.0.0.
	h.Do(func() { s.Commands.Run("extensions.checkUpdates") })
	h.Eventually(t, func() bool {
		return slices.Contains(s.Toasts(), "An update is available in Settings ▸ Extensions: Stats 2.0.0.")
	})
	// Refresh Extension Sources with none.
	h.Do(func() { s.Commands.Run("extensions.refreshSources") })
	h.Eventually(t, func() bool {
		return slices.Contains(s.Toasts(), "No extension sources: add one in Settings ▸ Extensions.")
	})
	b.mu.Lock()
	b.srcs = []fext.SourceStatus{{ID: "ok"}, {ID: "bad"}}
	b.mu.Unlock()
	h.Do(func() { s.Commands.Run("extensions.refreshSources") })
	h.Eventually(t, func() bool {
		return slices.Contains(s.Toasts(), "Some extension sources could not be refreshed. See Settings ▸ Extensions.")
	})
	// Install from Folder…: the picker, then Install.
	h.Do(func() { s.Commands.Run("extensions.install") })
	h.Eventually(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return slices.Contains(b.installed, "/picked") })
	h.Do(func() { a.uninstall("a.stats"); a.mgr.forgetTrust("ok"); a.mgr.installFromIndex("a.stats") })
	h.Eventually(t, func() bool {
		c := b.called()
		return slices.Contains(c, "Uninstall a.stats") && slices.Contains(c, "ForgetSourceTrust ok") && slices.Contains(c, "InstallFromIndex a.stats")
	})
	// Every page draws.
	h.Do(func() {
		settingstest.Frame(s, &r)
		a.OpenManager("extension:a.stats")
	})
	h.Do(func() {
		settingstest.Frame(s, &r)
		if sa.PageForm("extension:a.stats") == nil {
			t.Error("no page for the extension's settings")
		}
		// The extension went: so did its page.
		a.setList(nil)
		if slices.Contains(sa.Pages(), "extension:a.stats") {
			t.Error("page of a removed extension")
		}
		settingstest.Frame(s, &r)
	})
}

func TestModel(t *testing.T) {
	if compareVersions("1.10.0", "1.9") != 1 || compareVersions("v2.0.0-rc1", "2.0.0") != 0 || compareVersions("1", "1.0.1") != -1 {
		t.Error("compareVersions")
	}
	if sentence("no key") != "No key." || sentence("Done!") != "Done!" || sentence("") != "" {
		t.Error("sentence")
	}
	have := map[string]string{"a.b": "1.0.0"}
	if st, v := rowStatus("a.b", "1.1.0", "", have); st != Update || v != "1.0.0" {
		t.Error("update")
	}
	if st, _ := rowStatus("a.c", "1", "", have); st != Available {
		t.Error("available")
	}
	if st, _ := rowStatus("a.b", "1", "broken", have); st != Broken {
		t.Error("broken")
	}
	if formatSize(812) != "812 B" || formatSize(14*1024) != "14 KB" || formatSize(3355443) != "3.2 MB" || formatSize(0) != "" {
		t.Error("formatSize")
	}
	if shellCommand([]string{"echo", "it's", "a-b"}) != `echo 'it'\''s' a-b` {
		t.Error(shellCommand([]string{"echo", "it's", "a-b"}))
	}
	if _, why := sourceFromForm(sourceForm{address: "acme/ext.git"}, nil); why != "" {
		t.Error(why)
	}
	if _, why := sourceFromForm(sourceForm{}, nil); why != "Enter a GitHub repository, owner/repo." {
		t.Error(why)
	}
	if _, why := sourceFromForm(sourceForm{address: "acme/ext"}, []sources.Source{{Repo: "acme/ext"}}); why != "This source is already in the list." {
		t.Error(why)
	}
	if m := withFlag(withFlag(nil, "a.b", false), "a.b", true); m != nil {
		t.Errorf("withFlag %v", m)
	}
	if m := withDecorationSet(nil, "a.b.c", false, true); !reflect.DeepEqual(m, map[string]bool{"a.b.c": false}) {
		t.Errorf("withDecorationSet %v", m)
	}
	p := &manifest.Property{Key: "n", Type: "integer", Minimum: new(float64)}
	if checkValue(p, -1.0) == "" || checkValue(p, 2.0) != "" {
		t.Error("checkValue")
	}
	if !reflect.DeepEqual(linesToList(" a\n\n b \n"), []string{"a", "b"}) {
		t.Error("linesToList")
	}
	if got := updatesSummary(map[string]string{}, nil); got != "Every installed extension is up to date with the extension index." {
		t.Error(got)
	}
}
