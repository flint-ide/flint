package settings

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gioui.org/layout"

	"flint/internal/lsp"
	iremote "flint/internal/remote"
	isettings "flint/internal/settings"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
	"flint/nativeui/widgets/controls"
)

// fakeTools is what the fake backend answers for Machines, AI in the
// Editor, Language Servers, Debugger and Windows.
type fakeTools struct {
	statuses   []iremote.MachineStatus
	issues     []isettings.MachineIssue
	listMsg    string
	checked    []isettings.Machine // the last list CheckMachineList got
	check      iremote.CheckResult
	hasKey     bool
	key        string
	languages  []lsp.LanguageInfo
	serverMsg  string
	custom     []isettings.CustomLanguageCheck
	debugRoot  string
	unconfined Unconfined
	allowErr   error
}

func (f *fakeBackend) MachineStatus() []iremote.MachineStatus {
	f.note("machine.status")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tools.statuses
}
func (f *fakeBackend) MachineIssues() []isettings.MachineIssue {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tools.issues
}
func (f *fakeBackend) CheckMachineList(list []isettings.Machine) string {
	f.note("machine.checkList")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tools.checked = list
	return f.tools.listMsg
}
func (f *fakeBackend) CheckMachine(id string) (iremote.CheckResult, error) {
	f.note("machine.check:" + id)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tools.check, nil
}
func (f *fakeBackend) InstallSteps() iremote.InstallInstructions {
	f.note("machine.install")
	return iremote.InstallInstructions{Notice: "n", ReleasesURL: "https://example.invalid/releases",
		Steps: []iremote.InstallStep{{Title: "Download", Command: "curl -LO x", Note: "note"}}}
}
func (f *fakeBackend) HasAPIKey() (bool, error) {
	f.note("key.has")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tools.hasKey, nil
}
func (f *fakeBackend) SetAPIKey(key string) error {
	f.note("key.set:" + key)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tools.key, f.tools.hasKey = key, key != ""
	return nil
}
func (f *fakeBackend) Languages() []lsp.LanguageInfo {
	f.note("languages")
	return f.tools.languages
}
func (f *fakeBackend) CheckLanguageServer(language string, l isettings.LanguageServerSettings) string {
	f.note("lsp.check:" + language + ":" + l.Command)
	return f.tools.serverMsg
}
func (f *fakeBackend) CheckCustomLanguageServers(list []isettings.CustomLanguageServer) []isettings.CustomLanguageCheck {
	f.note("custom.check")
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]isettings.CustomLanguageCheck, len(list))
	copy(out, f.tools.custom)
	return out
}
func (f *fakeBackend) DebugTools(root string) DebugTools {
	f.note("debug.tools:" + root)
	return DebugTools{Python: "/usr/bin/python3", JSDebugError: "js-debug-adapter is not on your PATH"}
}
func (f *fakeBackend) UnconfinedView() Unconfined {
	f.note("unconfined")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tools.unconfined
}
func (f *fakeBackend) AllowUnconfined(kind string, on bool) error {
	if on {
		f.note("allow:" + kind + ":on")
	} else {
		f.note("allow:" + kind + ":off")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tools.allowErr
}

// savedWith waits for a save whose settings pass ok.
func savedWith(t *testing.T, h interface {
	Eventually(testing.TB, func() bool)
}, b *fakeBackend, ok func(s isettings.Settings) bool) {
	t.Helper()
	h.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.saves) > 0 && ok(b.saves[len(b.saves)-1].s)
	})
}

func TestNavListsTheNewPages(t *testing.T) {
	_, h, a, _, _ := newArea(t, isettings.Default())
	h.Do(func() {
		got := a.Pages()
		for _, want := range []string{"machines", "editorAi", "lsp", "debugger"} {
			if !slices.Contains(got, want) {
				t.Errorf("%s missing from %v", want, got)
			}
		}
		if slices.Index(got, "terminal") > slices.Index(got, "machines") || slices.Index(got, "machines") > slices.Index(got, "accounts") {
			t.Errorf("Machines not between Terminal and Accounts: %v", got)
		}
		if slices.Contains(got, "windows") {
			t.Error("Windows listed although Go says it does not apply")
		}
	})
}

func TestEditorAiPage(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	g := &gioFrame{s: s}
	h.Do(func() { a.Open("editorAi"); g.frame() })
	h.Eventually(t, func() bool { return a.tools.keyStored != nil })
	h.Do(func() {
		a.chooseProvider("openai") // the default endpoint follows the provider
		a.update(func(s *isettings.Settings) { s.InlineEdit.ContextLines = 20 })
	})
	savedWith(t, h, b, func(s isettings.Settings) bool {
		return s.Completions.Provider == "openai" && s.Completions.Endpoint == "http://localhost:8080" && s.InlineEdit.ContextLines == 20
	})
	h.Do(func() {
		a.setCompletions(func(c *isettings.Completions) { c.Endpoint = "https://code.example.com" })
		a.chooseProvider("ollama") // a typed endpoint stays
		if a.cur.Completions.Endpoint != "https://code.example.com" {
			t.Errorf("endpoint %q", a.cur.Completions.Endpoint)
		}
		if msg := a.check(func(s *isettings.Settings) { s.Completions.Endpoint = "http://example.com" }); msg == "" {
			t.Error("plain http to another host passed")
		}
		g.frame() // the endpoint changed: asks for the key again
		a.saveAPIKey("sk-1")
	})
	h.Eventually(t, func() bool { return b.called("key.set:sk-1") && a.tools.keyStored != nil && *a.tools.keyStored })
	h.Do(func() { g.frame(); a.saveAPIKey("") })
	h.Eventually(t, func() bool { return b.called("key.set:") && !*a.tools.keyStored })
}

func TestLanguageServersPage(t *testing.T) {
	s0 := isettings.Default()
	s0.CustomLanguageServers = []isettings.CustomLanguageServer{{Language: "elixir", Extensions: []string{".ex"}, Command: "elixir-ls", Filenames: []string{}, Args: []string{}}}
	s, h, a, b, _ := newArea(t, s0)
	b.tools.languages = []lsp.LanguageInfo{{Language: "go", Label: "Go", Servers: []string{"gopls"}, Install: "go install golang.org/x/tools/gopls@latest"},
		{Language: "rust", Label: "Rust", Servers: []string{"rust-analyzer"}, NeedsTrust: true}}
	b.tools.custom = []isettings.CustomLanguageCheck{{Note: "elixir-ls is not on your PATH"}}
	g := &gioFrame{s: s}
	h.Do(func() { a.Open("lsp"); g.frame() })
	h.Eventually(t, func() bool { return len(a.tools.languages) == 2 && len(a.tools.checks) == 1 })
	h.Do(func() {
		g.frame()
		a.setLanguageServer("go", func(l *isettings.LanguageServerSettings) { l.Command = "/opt/gopls"; l.Args = []string{"-rpc.trace"} })
		a.setLanguageServer("rust", func(l *isettings.LanguageServerSettings) { l.Disabled = true })
	})
	savedWith(t, h, b, func(s isettings.Settings) bool {
		g, r := s.LanguageServers["go"], s.LanguageServers["rust"]
		return g.Command == "/opt/gopls" && slices.Equal(g.Args, []string{"-rpc.trace"}) && r.Disabled
	})
	h.Do(func() {
		g.frame() // not default: the details are open, with Reset
		if !*get[bool](a.view, "lsp.go.open") {
			t.Error("details closed for a changed server")
		}
		a.commitCustom(0, func(e *isettings.CustomLanguageServer) { e.Label = "Elixir" })
	})
	savedWith(t, h, b, func(s isettings.Settings) bool {
		return len(s.CustomLanguageServers) == 1 && s.CustomLanguageServers[0].Label == "Elixir"
	})
	h.Do(func() {
		a.tools.custom = customDraft{entry: isettings.CustomLanguageServer{Language: "zig", Command: "zls"}, extensions: ".zig\n\n.zon"}
		a.addCustom()
	})
	savedWith(t, h, b, func(s isettings.Settings) bool {
		return len(s.CustomLanguageServers) == 2 && s.CustomLanguageServers[1].Language == "zig" && slices.Equal(s.CustomLanguageServers[1].Extensions, []string{".zig", ".zon"})
	})
	h.Do(func() { g.frame(); a.removeCustom(0) })
	savedWith(t, h, b, func(s isettings.Settings) bool {
		return len(s.CustomLanguageServers) == 1 && s.CustomLanguageServers[0].Language == "zig"
	})
	// Go refuses an entry: nothing is added and the reason is shown.
	b.mu.Lock()
	b.tools.custom = []isettings.CustomLanguageCheck{{}, {Error: "bad command"}}
	b.mu.Unlock()
	h.Do(func() {
		a.tools.custom = customDraft{entry: isettings.CustomLanguageServer{Language: "x", Command: "-x"}}
		a.addCustom()
	})
	h.Eventually(t, func() bool { return a.tools.custom.err == "bad command" })
	h.Do(func() {
		if len(a.cur.CustomLanguageServers) != 1 {
			t.Error("a refused entry was added")
		}
		g.frame()
	})
}

func TestDebuggerPage(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	g := &gioFrame{s: s}
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/work/app"}, Trusted: map[string]bool{"/work/app": true}})
		a.Open("debugger")
		g.frame()
	})
	h.Eventually(t, func() bool { return b.called("debug.tools:/work/app") && a.tools.debug.Python != "" })
	h.Do(func() {
		if got := toolStatus(a.tools.debug.JSDebug, a.tools.debug.JSDebugError); got != "Not found: js-debug-adapter is not on your PATH" {
			t.Errorf("status %q", got)
		}
		a.setDebug(func(d *isettings.Debug) { d.Python = "~/venv/bin/python" })
		if a.check(func(s *isettings.Settings) { s.Debug.Node = "-node" }) == "" {
			t.Error("a path starting with - passed")
		}
	})
	savedWith(t, h, b, func(s isettings.Settings) bool { return s.Debug.Python == "~/venv/bin/python" })
	h.Do(func() { g.frame() }) // the value changed: looked up again
	h.Eventually(t, func() bool { return a.tools.debugFor.Python == "~/venv/bin/python" })
	h.Do(func() { a.openURL(jsDebugReleases) })
	h.Eventually(t, func() bool { return b.called("url:" + jsDebugReleases) })
}

func TestWindowsPage(t *testing.T) {
	s, h := newShellAndBackend(t)
	b := h.b
	b.tools.unconfined = Unconfined{Applies: true, Kinds: []UnconfinedKind{
		{Kind: "agents", On: true, Confirmed: true, Warning: "w", Overridden: []string{"agentSandbox is on"}},
		{Kind: "scriptSteps", On: true},
		{Kind: "extensions"},
	}}
	a := h.install()
	g := &gioFrame{s: s}
	h.Eventually(t, func() bool { return a.unconfined != nil && a.loaded })
	h.Do(func() {
		got := a.Pages()
		if i := slices.Index(got, "windows"); i < 0 || got[i-1] != "keymap" || got[i+1] != "import" {
			t.Errorf("Windows not listed at 150: %v", got)
		}
		a.Open("windows")
		g.frame()
		if switchState(a.unconfined.Kinds[1]) != "unconfirmed" || stateText("off") != "Off: refused until you allow it" {
			t.Error("states")
		}
		a.allowUnconfined("extensions", true)
	})
	h.Eventually(t, func() bool { return b.called("allow:extensions:on") })
	b.mu.Lock()
	b.tools.allowErr = errors.New("cancelled")
	b.mu.Unlock()
	h.Do(func() { a.allowUnconfined("agents", false) })
	h.Eventually(t, func() bool { return a.tools.unconfErr == "cancelled" })
	h.Do(func() { g.frame() })
}

func TestMachinesPage(t *testing.T) {
	s0 := isettings.Default()
	s0.Machines = []isettings.Machine{{ID: "box", Target: "me@box", Command: "flint"}}
	s, h, a, b, _ := newArea(t, s0)
	b.tools.statuses = []iremote.MachineStatus{{ID: "box", State: "connected"}}
	b.tools.issues = []isettings.MachineIssue{{Index: 1, Reason: "bad target"}}
	b.tools.check = iremote.CheckResult{Status: iremote.CheckNotFound, Message: "flint not found"}
	g := &gioFrame{s: s}
	var asked []string
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r MachineWorkspaceRequest) { asked = append(asked, r.Machine) })
		a.Open("machines")
		g.frame()
	})
	h.Eventually(t, func() bool { return len(a.tools.machines) == 1 && len(a.tools.issues) == 1 })
	h.Do(func() {
		g.frame()
		a.s.Bus.Publish(iremote.MachineStatus{ID: "box", State: "failed"})
	})
	h.Do(func() {
		if a.tools.machines[0].State != "failed" {
			t.Error("machine:status not followed")
		}
		a.commitMachine(0, func(m *isettings.Machine) { m.Name = "Build box"; m.Port = 2222 })
	})
	savedWith(t, h, b, func(s isettings.Settings) bool {
		return len(s.Machines) == 1 && s.Machines[0].Name == "Build box" && s.Machines[0].Port == 2222
	})
	h.Eventually(t, func() bool { return strings.Count(strings.Join(b.callsCopy(), ","), "machine.status") >= 2 })
	h.Do(func() { a.checkMachine("box") })
	h.Eventually(t, func() bool { p := a.tools.probes["box"]; return p != nil && p.result != nil && a.tools.install != nil })
	h.Do(func() {
		g.frame() // the install steps
		a.tools.draft = isettings.Machine{Target: "me@build.example.com", Name: "Build Box"}
		a.addMachine()
	})
	savedWith(t, h, b, func(s isettings.Settings) bool {
		return len(s.Machines) == 2 && s.Machines[1].ID == "build-box" && s.Machines[1].Command == "flint" && s.Machines[1].Target == "me@build.example.com"
	})
	h.Do(func() {
		if a.tools.draft != (isettings.Machine{}) {
			t.Error("the form was not cleared")
		}
		if got := suggestMachineID("Build Box", a.cur.Machines); got != "build-box-2" {
			t.Errorf("suggested %q", got)
		}
		s.Bus.Publish(MachineWorkspaceRequest{Machine: "box"})
	})
	h.Do(func() {
		if !slices.Equal(asked, []string{"box"}) {
			t.Errorf("workspace requests %v", asked)
		}
		a.removeMachine(0)
	})
	savedWith(t, h, b, func(s isettings.Settings) bool { return len(s.Machines) == 1 && s.Machines[0].ID == "build-box" })
	// Go refuses the list: nothing is added.
	b.mu.Lock()
	b.tools.listMsg = `machines: id "build-box" is used twice`
	b.mu.Unlock()
	h.Do(func() { a.tools.draft = isettings.Machine{Target: "x", ID: "build-box"}; a.addMachine() })
	h.Eventually(t, func() bool { return a.tools.draftErr != "" })
	h.Do(func() {
		if len(a.cur.Machines) != 1 {
			t.Error("a refused machine was added")
		}
	})
}

func (f *fakeBackend) callsCopy() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// A page another area adds: listed by order, opened by OpenRequest, drawn
// with Form, writing through the settings' save; gone once removed.
func TestContributedPages(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	g := &gioFrame{s: s}
	shown := 0
	var remove func()
	h.Do(func() {
		remove = AddPage(s, Page{ID: "todo", Title: "TODO List", Order: 130, Shown: func() { shown++ },
			Rows: func(f *Form) []layout.Widget {
				return []layout.Widget{
					f.H2("TODO List"),
					f.Row("Auto save", "hint", f.Switch("x", f.Settings().AutoSave, false, func(on bool) {
						f.Update(func(s *isettings.Settings) { s.AutoSave = on })
					})),
					f.Row("Size", "", f.Number("n", 1, 0, 9, 1, "", false, func(float64) {})),
					f.Row("Text", "", f.Text("t", "", "", func(string) string { return "" }, func(string) {})),
					f.Row("Lines", "", f.Lines("l", "", "", true, func(string) (func(), string) { return nil, "" })),
					f.Row("Pick", "", f.Select("s", "a", []controls.Option{{Value: "a", Label: "A"}}, false, func(string) {})),
					f.Row("Box", "", f.Checkbox("c", true, false, func(bool) {})),
					f.Actions(f.Button("b", "Go", controls.Plain, false, func() {})),
					f.Note("note"), f.H3("h3"), f.Muted("m"), f.Error("e"), f.Stack(f.Muted("a"), f.Muted("b")),
				}
			}})
		got := a.Pages()
		if i := slices.Index(got, "todo"); i < 0 || got[i-1] != "ci" || got[i+1] != "keymap" {
			t.Errorf("TODO List not between CI and Keymap: %v", got)
		}
		s.Bus.Publish(OpenRequest{Page: "todo"})
	})
	h.Do(func() {
		if a.view.Page() != "todo" || shown != 1 || s.ActiveTab() != TabID {
			t.Fatalf("page %q shown %d", a.view.Page(), shown)
		}
		g.frame()
		g.frame()
		if a.view.Form("todo") == nil {
			t.Fatal("no form")
		}
		a.view.Form("todo").Update(func(s *isettings.Settings) { s.AutoSave = true })
	})
	savedWith(t, h, b, func(s isettings.Settings) bool { return s.AutoSave })
	h.Do(func() {
		// A later page with the same id replaces it until removed.
		r2 := AddPage(s, Page{ID: "todo", Title: "TODO 2", Order: 130})
		if a.view.contributedPage("todo").Title != "TODO 2" {
			t.Error("the latest page does not win")
		}
		r2()
		if a.view.contributedPage("todo").Title != "TODO List" {
			t.Error("removing the second did not bring the first back")
		}
		remove()
		if slices.Contains(a.Pages(), "todo") {
			t.Error("removed page still listed")
		}
		g.frame() // the shown page went: draws nothing, no panic
		a.view.show("appearance")
		s.Bus.Publish(OpenRequest{Page: "todo"})
	})
	h.Do(func() {
		if a.view.Page() != "appearance" {
			t.Error("a removed page was opened")
		}
	})
}

// Pages added before the settings area is installed are listed too.
func TestPageAddedBeforeInstall(t *testing.T) {
	s, h := newShellAndBackend(t)
	h.Do(func() { AddPage(s, Page{ID: "early", Title: "Early", Order: 1}) })
	a := h.install()
	h.Do(func() {
		if got := a.Pages(); got[0] != "early" {
			t.Errorf("%v", got)
		}
	})
}

// areaHost installs the area on a shell after the test set the backend up.
type areaHost struct {
	*shelltest.Host
	s *shell.Shell
	b *fakeBackend
}

func newShellAndBackend(t *testing.T) (*shell.Shell, *areaHost) {
	t.Helper()
	s, h := shelltest.New(t, false)
	return s, &areaHost{Host: h, s: s, b: &fakeBackend{view: View{Settings: isettings.Default(), Revision: "r1"}, finish: make(chan error, 1)}}
}

func (h *areaHost) install() *Area {
	var a *Area
	h.Do(func() { a = Install(h.s, h.b); a.Start() })
	return a
}

// Sections another area adds to the Agents page: drawn between the page's
// own sections by order, shown with the page, replaced by id, removable.
func TestAgentsPageSections(t *testing.T) {
	s, h, a, _, _ := newArea(t, isettings.Default())
	g := &gioFrame{s: s}
	var drawn []string
	shown := 0
	add := func(id string, order int) func() {
		return AddSection(s, Section{Page: "agents", ID: id, Order: order, Shown: func() { shown++ },
			Rows: func(f *Form) []layout.Widget { drawn = append(drawn, id); return []layout.Widget{f.H3(id)} }})
	}
	h.Do(func() {
		add("prompts", AgentsOrderPrompts)
		rm := add("defined", AgentsOrderDefined)
		got := sections(s, "agents")
		if len(got) != 2 || got[0].ID != "defined" || got[1].ID != "prompts" {
			t.Fatalf("sections not by order: %v", got)
		}
		s.Bus.Publish(OpenRequest{Page: "agents"})
		_ = rm
	})
	h.Do(func() {
		if shown != 2 {
			t.Errorf("shown %d, want 2", shown)
		}
		drawn = nil
		g.frame()
		if !slices.Equal(drawn, []string{"defined", "prompts"}) {
			t.Errorf("drawn %v", drawn)
		}
		rows := a.view.agentsPage()
		n := len(rows)
		r2 := AddSection(s, Section{Page: "agents", ID: "defined", Order: AgentsOrderDefined})
		if got := len(a.view.agentsPage()); got != n-1 {
			t.Errorf("a later section with the same id doesn't replace it: %d rows, want %d", got, n-1)
		}
		r2()
		if a.SectionForm("agents", "defined") == nil || a.SectionForm("agents", "nope") != nil {
			t.Error("SectionForm")
		}
		if AddSection(s, Section{Page: "other", ID: "x"}); len(sections(s, "agents")) != 2 {
			t.Error("a section of another page is listed")
		}
	})
}
