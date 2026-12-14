package settings

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"

	"flint/internal/lsp"
	iremote "flint/internal/remote"
	isettings "flint/internal/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Machines, AI in the Editor, Language Servers, Debugger and Windows
// (MachinesSection.tsx, EditorAiSection.tsx, LanguageServersSection.tsx with
// CustomLanguageServersSection.tsx, DebuggerSection.tsx, WindowsSection.tsx).

// DebugTools is main's DebugTools: the debuggers' programs Flint would use
// now, or why none was found.
type DebugTools struct {
	Python, PythonError   string
	JSDebug, JSDebugError string
	Node, NodeError       string
}

// Unconfined is main's UnconfinedView: Settings ▸ Windows.
type Unconfined struct {
	// Applies: this is Windows, where the page is listed.
	Applies bool
	Kinds   []UnconfinedKind
	Error   string
}

// UnconfinedKind is main's UnconfinedKindView: one switch.
type UnconfinedKind struct {
	Kind          string
	On, Confirmed bool
	Warning       string
	Overridden    []string
}

// MachineWorkspaceRequest asks the remote area to connect to a machine and
// show its folders (openMachineWorkspace, the Machines page's "Open Remote
// Workspace…"). The remote area imports this package, so the type is here.
type MachineWorkspaceRequest struct{ Machine string }

// toolState is what these pages loaded from the backend.
type toolState struct {
	machines   []iremote.MachineStatus
	issues     []isettings.MachineIssue
	probes     map[string]*machineProbe
	install    *iremote.InstallInstructions
	draft      isettings.Machine
	draftErr   string
	languages  []lsp.LanguageInfo
	customKey  string // the list the checks are for
	checks     []isettings.CustomLanguageCheck
	customErr  string
	custom     customDraft
	keyStored  *bool
	keyFor     string // the endpoint keyStored was asked for
	debug      DebugTools
	debugFor   isettings.Debug
	debugAsked bool
	unconfErr  string
	windowsFor isettings.Windows
}

type machineProbe struct {
	busy   bool
	result *iremote.CheckResult
	err    string
}

type customDraft struct {
	entry                       isettings.CustomLanguageServer
	extensions, filenames, args string
	err                         string
}

// ---- Machines (MachinesSection.tsx) ----

// loadMachines is refreshMachines: the statuses and the dropped entries.
func (a *Area) loadMachines() {
	type out struct {
		st     []iremote.MachineStatus
		issues []isettings.MachineIssue
	}
	shell.Go(a.s, func() (out, error) { return out{a.b.MachineStatus(), a.b.MachineIssues()}, nil }, func(o out, _ error) {
		a.tools.machines, a.tools.issues = o.st, o.issues
		a.s.Invalidate()
	})
}

// machineStatus follows a machine's connection (machine:status).
func (a *Area) machineStatus(st iremote.MachineStatus) {
	i := slices.IndexFunc(a.tools.machines, func(m iremote.MachineStatus) bool { return m.ID == st.ID })
	if i < 0 {
		a.tools.machines = append(a.tools.machines, st)
	} else {
		a.tools.machines[i] = st
	}
	a.s.Invalidate()
}

// saveMachinesNow is saveNow: save at once (Go reads the machines when it
// saves), then refresh what the page shows of them.
func (a *Area) saveMachinesNow() {
	a.Flush()
	a.enqueue(func(done func()) { a.loadMachines(); done() })
}

// commitMachine changes the machine at index and saves at once.
func (a *Area) commitMachine(index int, change func(m *isettings.Machine)) {
	if index >= 0 && index < len(a.cur.Machines) {
		delete(a.tools.probes, a.cur.Machines[index].ID)
	}
	a.update(func(s *isettings.Settings) { s.Machines = withMachine(s.Machines, index, change) })
	a.saveMachinesNow()
}

// removeMachine removes the machine at index and saves at once.
func (a *Area) removeMachine(index int) {
	a.update(func(s *isettings.Settings) {
		if index >= 0 && index < len(s.Machines) {
			s.Machines = slices.Delete(slices.Clone(s.Machines), index, index+1)
		}
	})
	a.saveMachinesNow()
}

func machineLabel(m isettings.Machine) string {
	if m.Name != "" {
		return m.Name
	}
	return m.ID
}

var nonIDChars = regexp.MustCompile(`[^a-z0-9]+`)

// suggestMachineID derives an id from a name or target that no machine in
// list has (suggestMachineId).
func suggestMachineID(source string, list []isettings.Machine) string {
	base := strings.Trim(nonIDChars.ReplaceAllString(strings.ToLower(source), "-"), "-")
	if len(base) > 28 {
		base = base[:28]
	}
	if base == "" {
		base = "machine"
	}
	taken := func(id string) bool {
		return slices.ContainsFunc(list, func(m isettings.Machine) bool { return m.ID == id })
	}
	if !taken(base) {
		return base
	}
	for n := 2; ; n++ {
		if id := base + "-" + strconv.Itoa(n); !taken(id) {
			return id
		}
	}
}

func withMachine(list []isettings.Machine, i int, change func(m *isettings.Machine)) []isettings.Machine {
	out := slices.Clone(list)
	if i >= 0 && i < len(out) {
		change(&out[i])
	}
	return out
}

func (a *Area) checkMachine(id string) {
	p := a.probe(id)
	p.busy, p.result, p.err = true, nil, ""
	a.Flush() // Check takes the machine's id: Go runs what it has saved
	a.enqueue(func(done func()) {
		done()
		shell.Go(a.s, func() (iremote.CheckResult, error) { return a.b.CheckMachine(id) }, func(r iremote.CheckResult, err error) {
			p.busy = false
			if err != nil {
				p.err = err.Error()
				return
			}
			p.result = &r
			if r.Status == iremote.CheckNotFound || r.Status == iremote.CheckIncompatible {
				a.loadInstallSteps()
			}
		})
	})
}

func (a *Area) probe(id string) *machineProbe {
	if a.tools.probes == nil {
		a.tools.probes = map[string]*machineProbe{}
	}
	p := a.tools.probes[id]
	if p == nil {
		p = &machineProbe{}
		a.tools.probes[id] = p
	}
	return p
}

func (a *Area) loadInstallSteps() {
	shell.Go(a.s, func() (iremote.InstallInstructions, error) { return a.b.InstallSteps(), nil }, func(i iremote.InstallInstructions, _ error) {
		a.tools.install = &i
	})
}

// addMachine is AddMachine's add: the draft completed, checked by Go with
// the list, then added and saved.
func (a *Area) addMachine() {
	d := a.tools.draft
	list := a.cur.Machines
	m := isettings.Machine{ID: strings.TrimSpace(d.ID), Name: strings.TrimSpace(d.Name), Target: strings.TrimSpace(d.Target), Port: d.Port, Command: strings.TrimSpace(d.Command)}
	if m.ID == "" {
		src := d.Name
		if src == "" {
			src = d.Target
		}
		m.ID = suggestMachineID(src, list)
	}
	if m.Command == "" {
		m.Command = isettings.DefaultMachineCmd
	}
	next := append(slices.Clone(list), m)
	shell.Go(a.s, func() (string, error) { return a.b.CheckMachineList(next), nil }, func(reason string, _ error) {
		a.tools.draftErr = reason
		if reason != "" {
			return
		}
		a.update(func(s *isettings.Settings) { s.Machines = append(slices.Clone(s.Machines), m) })
		a.saveMachinesNow()
		a.tools.draft = isettings.Machine{}
		for _, k := range []string{"id", "name", "target", "command"} {
			get[controls.Input](a.view, "machine.add."+k).SetText("")
		}
	})
}

func (v *view) machinesPage() []layout.Widget {
	a := v.a
	out := []layout.Widget{
		v.h2("Machines"),
		v.note(`Terminals can run on another computer over your own ssh: key-based login only (ssh runs in BatchMode, so it never asks for a password), using your ssh configuration, agent and known hosts. Flint stores no credential and installs nothing there. Open one with "New Terminal on Machine…". Closing a tab ends its shell; closing Flint leaves it running on the machine. Files, the editor, git and search stay on this computer. "Open Remote Workspace…" (the button below, or the command palette) drives Flint's headless daemon on a machine: its workflow runs, agent tasks and agent chats, with gates approved in this window. Start the daemon there with flint daemon --allow-desktop --trust <folder>; files, search, git and language servers there are not in this window yet.`),
	}
	if len(a.tools.issues) > 0 {
		lines := []layout.Widget{v.errorText("Left out of settings.json:")}
		for _, i := range a.tools.issues {
			id := i.ID
			if id == "" {
				id = fmt.Sprintf("entry %d", i.Index+1)
			}
			lines = append(lines, v.errorText("• "+id+": "+i.Reason))
		}
		lines = append(lines, v.errorText("Saving settings removes these entries; fix them in settings.json to keep them."))
		out = append(out, func(gtx C) D {
			return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D { return vbox(gtx, lines...) })
		})
	}
	list := a.cur.Machines
	for i, m := range list {
		out = append(out, v.machineRows(i, m, list)...)
	}
	if len(list) < isettings.MaxMachines {
		out = append(out, v.addMachineRows(list)...)
	}
	return out
}

func (v *view) machineRows(index int, m isettings.Machine, list []isettings.Machine) []layout.Widget {
	a := v.a
	state := "not connected"
	for _, st := range a.tools.machines {
		if st.ID == m.ID && st.State != "" && st.State != iremote.State("idle") {
			state = string(st.State)
		}
	}
	field := func(key string, set func(m *isettings.Machine, s string)) (func(string) string, func(string)) {
		return func(s string) string {
				return a.b.CheckMachineList(withMachine(list, index, func(m *isettings.Machine) { set(m, s) }))
			}, func(s string) {
				a.commitMachine(index, func(m *isettings.Machine) { set(m, s) })
			}
	}
	id := "machine." + strconv.Itoa(index) + "."
	idCheck, idCommit := field("id", func(m *isettings.Machine, s string) { m.ID = s })
	nameCheck, nameCommit := field("name", func(m *isettings.Machine, s string) { m.Name = s })
	targetCheck, targetCommit := field("target", func(m *isettings.Machine, s string) { m.Target = s })
	cmdCheck, cmdCommit := field("command", func(m *isettings.Machine, s string) { m.Command = s })
	label := machineLabel(m)
	p := a.tools.probes[m.ID]
	status := func(gtx C) D {
		switch {
		case p == nil:
			return D{}
		case p.busy:
			return v.muted("Asking the machine…")(gtx)
		case p.err != "":
			return v.errorText(p.err)(gtx)
		case p.result != nil && p.result.Status == iremote.CheckOK:
			return v.muted(p.result.Message)(gtx)
		case p.result != nil:
			return v.errorText(p.result.Message)(gtx)
		}
		return D{}
	}
	out := []layout.Widget{
		v.h3(label + " · " + state),
		v.row("Id", "Names the machine in tabs. Lowercase letters, digits and dashes.", v.checked(id+"id", m.ID, "", false, idCheck, idCommit)),
		v.row("Name", "Shown in tabs and menus; empty shows the id.", v.checked(id+"name", m.Name, m.ID, false, nameCheck, nameCommit)),
		v.row("Target", "host, user@host or an alias from ~/.ssh/config.", v.checked(id+"target", m.Target, "", false, targetCheck, targetCommit)),
		v.row("Port", "0 leaves it to ssh (its configuration, else 22).",
			v.number(id+"port", float64(m.Port), 0, 65535, 1, "", false, func(n float64) {
				a.commitMachine(index, func(m *isettings.Machine) { m.Port = int(n + 0.5) })
			})),
		v.row("Command", "Flint on the machine: a name or a path, never with arguments (default "+isettings.DefaultMachineCmd+").",
			v.checked(id+"command", m.Command, "", false, cmdCheck, cmdCommit)),
		v.actions(
			v.button(id+"check", "Check", controls.Plain, p != nil && p.busy, func() { a.checkMachine(m.ID) }),
			v.button(id+"workspace", "Open Remote Workspace…", controls.Plain, false, func() {
				if !a.s.Bus.Publish(MachineWorkspaceRequest{Machine: m.ID}) {
					a.s.Toast("Remote workspaces are not available in this window", shell.ToastError)
				}
			}),
			v.button(id+"remove", "Remove "+label, controls.Plain, false, func() { a.removeMachine(index) }),
			status,
		),
	}
	if p != nil && p.result != nil && (p.result.Status == iremote.CheckNotFound || p.result.Status == iremote.CheckIncompatible) && a.tools.install != nil {
		out = append(out, v.installSteps(*a.tools.install))
	}
	return out
}

// installSteps is InstallSteps: copyable steps; Flint runs none of them.
func (v *view) installSteps(in iremote.InstallInstructions) layout.Widget {
	ws := []layout.Widget{
		func(gtx C) D {
			return v.k.Text(gtx, "Install Flint's headless host on the machine", controls.TextStyle{Size: 12, Weight: font.SemiBold})
		},
		v.muted(in.Notice),
	}
	for i, st := range in.Steps {
		ws = append(ws, func(gtx C) D {
			return v.k.Text(gtx, strconv.Itoa(i+1)+". "+st.Title, controls.TextStyle{Size: 12, Wrap: true})
		})
		if st.Command != "" {
			cmd := st.Command
			ws = append(ws, func(gtx C) D {
				return v.hbox(gtx,
					func(gtx C) D { return v.k.Text(gtx, cmd, controls.TextStyle{Size: 12, Mono: true, Wrap: true}) },
					v.button("machine.install.copy."+strconv.Itoa(i), "Copy", controls.Plain, false, func() {
						v.a.s.CopyText(cmd)
						v.a.s.Toast("Copied", shell.ToastInfo)
					}))
			})
		}
		if st.Note != "" {
			ws = append(ws, v.muted(st.Note))
		}
	}
	ws = append(ws, v.muted("Flint does not run these steps. Releases page: "+in.ReleasesURL))
	return func(gtx C) D {
		return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D { return vbox(gtx, ws...) })
	}
}

func (v *view) addMachineRows(list []isettings.Machine) []layout.Widget {
	a := v.a
	d := &a.tools.draft
	input := func(key, placeholder string, value *string) layout.Widget {
		return width(420, func(gtx C) D {
			in := get[controls.Input](v, "machine.add."+key)
			dd := in.Layout(gtx, v.k, controls.InputProps{Size: controls.SM, Mono: true, Placeholder: placeholder})
			if in.Changed() {
				*value = in.Text()
			}
			return dd
		})
	}
	src := d.Name
	if src == "" {
		src = d.Target
	}
	return []layout.Widget{
		v.h3("Add a machine"),
		v.row("Target", "host, user@host or an alias from ~/.ssh/config. ssh must log in with a key.", input("target", "me@build.example.com", &d.Target)),
		v.row("Name", "Optional; shown in tabs.", input("name", "Build box", &d.Name)),
		v.row("Port", "0 leaves it to ssh.", v.number("machine.add.port", float64(d.Port), 0, 65535, 1, "", false, func(n float64) { d.Port = int(n + 0.5) })),
		v.row("Command", "Flint on the machine; default "+isettings.DefaultMachineCmd+".", input("command", isettings.DefaultMachineCmd, &d.Command)),
		v.row("Id", "Optional; derived from the name or target.", input("id", suggestMachineID(src, list), &d.ID)),
		v.actions(
			v.button("machine.add", "Add Machine", controls.Plain, strings.TrimSpace(d.Target) == "", a.addMachine),
			func(gtx C) D {
				if a.tools.draftErr == "" {
					return D{}
				}
				return v.errorText(a.tools.draftErr)(gtx)
			}),
	}
}

// ---- AI in the Editor (EditorAiSection.tsx) ----

// providerEndpoints are PROVIDER_ENDPOINTS.
var providerEndpoints = map[string]string{"ollama": "http://localhost:11434", "openai": "http://localhost:8080"}

// loadAPIKey asks whether a key is stored for the endpoint (ApiKeyRow).
func (a *Area) loadAPIKey() {
	endpoint := a.cur.Completions.Endpoint
	a.tools.keyFor = endpoint
	shell.Go(a.s, a.b.HasAPIKey, func(has bool, err error) {
		if endpoint != a.cur.Completions.Endpoint {
			return
		}
		has = has && err == nil
		a.tools.keyStored = &has
	})
}

// saveAPIKey stores key ("" removes it) in the keyring.
func (a *Area) saveAPIKey(key string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.SetAPIKey(key) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast("API key not saved: "+err.Error(), shell.ToastError)
			return
		}
		stored := strings.TrimSpace(key) != ""
		a.tools.keyStored = &stored
		get[controls.Input](a.view, "ai.key").SetText("")
	})
}

func (a *Area) setCompletions(f func(c *isettings.Completions)) {
	a.update(func(s *isettings.Settings) { f(&s.Completions) })
}

// chooseProvider switches the provider, and the endpoint with it while it is
// the old provider's default.
func (a *Area) chooseProvider(p string) {
	a.setCompletions(func(c *isettings.Completions) {
		if c.Endpoint == providerEndpoints[c.Provider] {
			c.Endpoint = providerEndpoints[p]
		}
		c.Provider = p
	})
}

func (v *view) editorAiPage() []layout.Widget {
	a := v.a
	c, ie := a.cur.Completions, a.cur.InlineEdit
	def := isettings.Default()
	if a.tools.keyFor != c.Endpoint {
		a.loadAPIKey() // useEffect on endpoint
	}
	set := a.setCompletions
	isDefault := func() bool { x := c; x.Enabled = false; return x == def.Completions }()
	stored := a.tools.keyStored != nil && *a.tools.keyStored
	keyHint := "Only if the endpoint needs one. Stored in the " + keyringName() + " for this endpoint only."
	placeholder := "none"
	if stored {
		keyHint = "A key for this endpoint is stored in the " + keyringName() + " and sent to it as a bearer token."
		placeholder = "••••••••"
	}
	key := get[controls.Input](v, "ai.key")
	return []layout.Widget{
		v.h2("AI in the Editor"),
		v.h3("Edit with Agent (" + v.a.s.FormatKeys("Mod+I") + ")"),
		v.row("Context lines", "Lines above and below the selection the default agent sees with your instruction. Secrets in them are redacted.",
			v.number("ai.inline.context", float64(ie.ContextLines), 0, isettings.MaxInlineEditContextLines, 1, "", false, func(n float64) {
				a.update(func(s *isettings.Settings) { s.InlineEdit.ContextLines = int(n + 0.5) })
			})),
		v.actions(v.button("ai.inline.reset", "Reset to Default", controls.Plain, ie == def.InlineEdit, func() {
			a.update(func(s *isettings.Settings) { s.InlineEdit = isettings.Default().InlineEdit })
		})),
		v.h3("Inline completions"),
		v.switchRow("ai.enabled", "Suggest code as I type", "Ghost text from a code model after a typing pause; Tab accepts, Esc dismisses. Off by default: it sends the code around the cursor to the endpoint.",
			c.Enabled, func(on bool) { set(func(c *isettings.Completions) { c.Enabled = on }) }),
		v.row("Provider", "", v.selectField("ai.provider", c.Provider, []controls.Option{
			{Value: "ollama", Label: "Ollama"},
			{Value: "openai", Label: "OpenAI-compatible (/v1/completions)"},
		}, false, a.chooseProvider)),
		v.row("Endpoint", "Base URL of the server. Plain http only for localhost; anything else needs https, and secrets in the code are redacted before it is sent.",
			v.text("ai.endpoint", c.Endpoint, "", func(s string) string {
				return a.check(func(st *isettings.Settings) { st.Completions.Endpoint = strings.TrimSpace(s) })
			}, func(s string) { set(func(c *isettings.Completions) { c.Endpoint = strings.TrimSpace(s) }) })),
		v.row("Model", "A fill-in-the-middle code model, e.g. qwen2.5-coder:1.5b-base (ollama pull qwen2.5-coder:1.5b-base).",
			v.text("ai.model", c.Model, "", func(s string) string {
				return a.check(func(st *isettings.Settings) { st.Completions.Model = strings.TrimSpace(s) })
			}, func(s string) { set(func(c *isettings.Completions) { c.Model = strings.TrimSpace(s) }) })),
		v.row("Typing pause", "", v.number("ai.debounce", float64(c.DebounceMs), isettings.MinCompletionDebounceMs, isettings.MaxCompletionDebounceMs, 50, "ms", false,
			func(n float64) { set(func(c *isettings.Completions) { c.DebounceMs = int(n + 0.5) }) })),
		v.row("Longest suggestion", "", v.number("ai.tokens", float64(c.MaxTokens), isettings.MinCompletionTokens, isettings.MaxCompletionTokens, 8, "tokens", false,
			func(n float64) { set(func(c *isettings.Completions) { c.MaxTokens = int(n + 0.5) }) })),
		v.row("Context lines", "Lines above and below the cursor sent with each request.",
			v.number("ai.context", float64(c.ContextLines), isettings.MinCompletionContextLines, isettings.MaxCompletionContextLines, 10, "", false,
				func(n float64) { set(func(c *isettings.Completions) { c.ContextLines = int(n + 0.5) }) })),
		v.row("API key", keyHint,
			width(260, func(gtx C) D {
				d := key.Layout(gtx, v.k, controls.InputProps{Kind: controls.InputPassword, Size: controls.SM, Placeholder: placeholder})
				if _, ok := key.Submitted(); ok && strings.TrimSpace(key.Text()) != "" {
					a.saveAPIKey(key.Text())
				}
				return d
			}),
			v.button("ai.key.save", "Save", controls.Plain, strings.TrimSpace(key.Text()) == "", func() { a.saveAPIKey(key.Text()) }),
			func(gtx C) D {
				if !stored {
					return D{}
				}
				return v.button("ai.key.remove", "Remove", controls.Plain, false, func() { a.saveAPIKey("") })(gtx)
			}),
		v.actions(v.button("ai.reset", "Reset to Defaults", controls.Plain, isDefault, func() {
			set(func(c *isettings.Completions) { on := c.Enabled; *c = isettings.Default().Completions; c.Enabled = on })
		})),
	}
}

// ---- Language Servers (LanguageServersSection.tsx, CustomLanguageServersSection.tsx) ----

func (a *Area) loadLanguages() {
	shell.Go(a.s, func() ([]lsp.LanguageInfo, error) { return a.b.Languages(), nil }, func(l []lsp.LanguageInfo, _ error) {
		a.tools.languages = l
	})
	a.tools.customKey = "\x00" // check the custom list again
}

// checkCustom asks Go to check the custom list when it changed (the
// effect on list).
func (a *Area) checkCustom() {
	list := slices.Clone(a.cur.CustomLanguageServers)
	b, _ := json.Marshal(list)
	if string(b) == a.tools.customKey {
		return
	}
	a.tools.customKey = string(b)
	key := a.tools.customKey
	shell.Go(a.s, func() ([]isettings.CustomLanguageCheck, error) { return a.b.CheckCustomLanguageServers(list), nil },
		func(c []isettings.CustomLanguageCheck, _ error) {
			if key == a.tools.customKey {
				a.tools.checks = c
			}
		})
}

func parseLines2(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// setLanguageServer changes one language's server settings (withServer).
func (a *Area) setLanguageServer(lang string, change func(l *isettings.LanguageServerSettings)) {
	a.update(func(s *isettings.Settings) {
		m := make(map[string]isettings.LanguageServerSettings, len(s.LanguageServers)+1)
		for k, x := range s.LanguageServers {
			m[k] = x
		}
		l := m[lang]
		if l.Args == nil {
			l.Args = []string{}
		}
		change(&l)
		m[lang] = l
		s.LanguageServers = m
	})
}

func isDefaultServer(l isettings.LanguageServerSettings) bool {
	return !l.Disabled && l.Command == "" && len(l.Args) == 0
}

func (v *view) lspPage() []layout.Widget {
	a := v.a
	out := []layout.Widget{
		v.h2("Language Servers"),
		v.note("A change restarts that language's servers. Servers that run the folder's code (rust-analyzer, the Python servers) and servers Flint doesn't know start only in trusted folders; extra arguments are ignored in Restricted Mode."),
	}
	for _, l := range a.tools.languages {
		out = append(out, v.serverRows(l)...)
	}
	return append(out, v.customServerRows()...)
}

func (v *view) serverRows(info lsp.LanguageInfo) []layout.Widget {
	a := v.a
	lang := info.Language
	server := a.cur.LanguageServers[lang]
	label := info.Label
	if label == "" {
		label = lang
	}
	commit := func(change func(l *isettings.LanguageServerSettings)) { a.setLanguageServer(lang, change) }
	check := func(change func(l *isettings.LanguageServerSettings)) string {
		l := server
		l.Args = slices.Clone(l.Args)
		change(&l)
		return a.b.CheckLanguageServer(lang, l)
	}
	enabledHint := ""
	if info.NeedsTrust {
		enabledHint = "Runs the folder's code: starts only in trusted folders."
	}
	id := "lsp." + lang + "."
	// The details are open while the server isn't the default (<details open>).
	open := get[bool](v, id+"open")
	if !isDefaultServer(server) {
		*open = true
	}
	out := []layout.Widget{
		v.h3(label),
		v.switchRow(id+"enabled", "Enabled", enabledHint, !server.Disabled, func(on bool) {
			commit(func(l *isettings.LanguageServerSettings) { l.Disabled = !on })
		}),
		v.disclosure(id+"details", "Server and arguments", open),
	}
	if !*open {
		return out
	}
	out = append(out,
		v.row("Server", "Empty tries "+strings.Join(info.Servers, ", ")+" in this order. Install: "+info.Install,
			v.checked(id+"command", server.Command, "Automatic", false,
				func(s string) string { return check(func(l *isettings.LanguageServerSettings) { l.Command = s }) },
				func(s string) { commit(func(l *isettings.LanguageServerSettings) { l.Command = s }) })),
		v.row("Extra arguments", "One per line, after the server's own (--stdio…).",
			v.checked(id+"args", strings.Join(server.Args, "\n"), "", true,
				func(s string) string {
					return check(func(l *isettings.LanguageServerSettings) { l.Args = parseLines2(s) })
				},
				func(s string) { commit(func(l *isettings.LanguageServerSettings) { l.Args = parseLines2(s) }) })),
	)
	if !isDefaultServer(server) {
		out = append(out, v.actions(v.button(id+"reset", "Reset "+label+" to Defaults", controls.Plain, false, func() {
			commit(func(l *isettings.LanguageServerSettings) { *l = isettings.LanguageServerSettings{Args: []string{}} })
		})))
	}
	return out
}

// disclosure is a <summary>: a click shows or hides what follows.
func (v *view) disclosure(id, label string, open *bool) layout.Widget {
	return func(gtx C) D {
		b := get[controls.Button](v, id)
		icon := "chevronRight"
		if *open {
			icon = "chevronDown"
		}
		gtx.Constraints.Min.X = 0
		d := layout.Inset{Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
			return b.Layout(gtx, v.k, controls.ButtonProps{Label: label, Icon: icon, Variant: controls.Ghost, Size: controls.SM})
		})
		if b.Clicked() {
			*open = !*open
			v.a.s.Invalidate()
		}
		return d
	}
}

func (v *view) customServerRows() []layout.Widget {
	a := v.a
	a.checkCustom()
	list := a.cur.CustomLanguageServers
	out := []layout.Widget{
		v.h3("Custom language servers"),
		v.note("Any language server that talks over stdin and stdout: name the language, its file types and the command. Flint's own languages above always win for their file types, and a custom server wins over one from an extension. Custom servers start only in trusted folders."),
	}
	for i, e := range list {
		out = append(out, v.customEntryRows(i, e, list)...)
	}
	if len(list) < isettings.MaxCustomLanguageServers {
		out = append(out, v.addCustomRows(list)...)
	}
	return out
}

func withEntry(list []isettings.CustomLanguageServer, i int, change func(e *isettings.CustomLanguageServer)) []isettings.CustomLanguageServer {
	out := slices.Clone(list)
	if i >= 0 && i < len(out) {
		change(&out[i])
	}
	return out
}

func (v *view) customEntryRows(index int, e isettings.CustomLanguageServer, list []isettings.CustomLanguageServer) []layout.Widget {
	a := v.a
	verdict := func(change func(e *isettings.CustomLanguageServer)) string {
		c := a.b.CheckCustomLanguageServers(withEntry(list, index, change))
		if index < len(c) {
			return c[index].Error
		}
		return ""
	}
	commit := func(change func(e *isettings.CustomLanguageServer)) { a.commitCustom(index, change) }
	field := func(key, value, placeholder string, multiline bool, set func(e *isettings.CustomLanguageServer, s string)) layout.Widget {
		return v.checked("custom."+strconv.Itoa(index)+"."+key, value, placeholder, multiline,
			func(s string) string { return verdict(func(e *isettings.CustomLanguageServer) { set(e, s) }) },
			func(s string) { commit(func(e *isettings.CustomLanguageServer) { set(e, s) }) })
	}
	name := e.Label
	if name == "" {
		name = e.Language
	}
	var check isettings.CustomLanguageCheck
	if index < len(a.tools.checks) {
		check = a.tools.checks[index]
	}
	out := []layout.Widget{
		func(gtx C) D {
			return layout.Inset{Top: 16, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return v.k.Text(gtx, name, controls.TextStyle{Size: 12.5, Weight: font.SemiBold})
			})
		},
		v.row("Language", "An id: lowercase letters, digits and dashes.", field("language", e.Language, "", false, func(e *isettings.CustomLanguageServer, s string) { e.Language = s })),
		v.row("Name", "Shown in messages; empty uses the id.", field("label", e.Label, e.Language, false, func(e *isettings.CustomLanguageServer, s string) { e.Label = s })),
		v.row("Extensions", "One per line, with the dot (.ex).", field("extensions", strings.Join(e.Extensions, "\n"), "", true, func(e *isettings.CustomLanguageServer, s string) { e.Extensions = parseLines2(s) })),
		v.row("File names", "One per line, exact names (mix.lock).", field("filenames", strings.Join(e.Filenames, "\n"), "", true, func(e *isettings.CustomLanguageServer, s string) { e.Filenames = parseLines2(s) })),
		v.row("Command", "A command on your login shell's PATH or an absolute path.", field("command", e.Command, "", false, func(e *isettings.CustomLanguageServer, s string) { e.Command = s })),
		v.row("Arguments", "One per line (--stdio).", field("args", strings.Join(e.Args, "\n"), "", true, func(e *isettings.CustomLanguageServer, s string) { e.Args = parseLines2(s) })),
	}
	if check.Error != "" {
		out = append(out, v.errorText(check.Error))
	}
	if check.Note != "" {
		out = append(out, v.note(check.Note))
	}
	return append(out, v.actions(v.button("custom."+strconv.Itoa(index)+".remove", "Remove "+name, controls.Plain, false, func() { a.removeCustom(index) })))
}

// commitCustom changes the custom entry at index and saves at once.
func (a *Area) commitCustom(index int, change func(e *isettings.CustomLanguageServer)) {
	a.update(func(s *isettings.Settings) {
		s.CustomLanguageServers = withEntry(s.CustomLanguageServers, index, change)
	})
	a.Flush()
}

// removeCustom removes the custom entry at index and saves at once.
func (a *Area) removeCustom(index int) {
	a.update(func(s *isettings.Settings) {
		if index >= 0 && index < len(s.CustomLanguageServers) {
			s.CustomLanguageServers = slices.Delete(slices.Clone(s.CustomLanguageServers), index, index+1)
		}
	})
	a.Flush()
}

// addCustom is AddEntry's add: the draft, checked by Go with the list, then
// added and saved.
func (a *Area) addCustom() {
	v, d, list := a.view, &a.tools.custom, a.cur.CustomLanguageServers
	e := d.entry
	e.Language, e.Label, e.Command = strings.TrimSpace(e.Language), strings.TrimSpace(e.Label), strings.TrimSpace(e.Command)
	e.Extensions, e.Filenames, e.Args = parseLines2(d.extensions), parseLines2(d.filenames), parseLines2(d.args)
	next := append(slices.Clone(list), e)
	shell.Go(a.s, func() (string, error) {
		c := a.b.CheckCustomLanguageServers(next)
		if len(c) == len(next) {
			return c[len(next)-1].Error, nil
		}
		return "", nil
	}, func(reason string, _ error) {
		d.err = reason
		if reason != "" {
			return
		}
		a.update(func(s *isettings.Settings) {
			s.CustomLanguageServers = append(slices.Clone(s.CustomLanguageServers), e)
		})
		a.Flush()
		*d = customDraft{}
		for _, k := range []string{"language", "label", "command"} {
			get[controls.Input](v, "custom.add."+k).SetText("")
		}
		for _, k := range []string{"extensions", "filenames", "args"} {
			get[controls.TextArea](v, "custom.add."+k).SetText("")
		}
	})
}

func (v *view) addCustomRows(list []isettings.CustomLanguageServer) []layout.Widget {
	a := v.a
	d := &a.tools.custom
	input := func(key, placeholder string, value *string) layout.Widget {
		return width(420, func(gtx C) D {
			in := get[controls.Input](v, "custom.add."+key)
			dd := in.Layout(gtx, v.k, controls.InputProps{Size: controls.SM, Mono: true, Placeholder: placeholder})
			if in.Changed() {
				*value = in.Text()
			}
			return dd
		})
	}
	area := func(key, placeholder string, value *string) layout.Widget {
		return width(420, func(gtx C) D {
			ta := get[controls.TextArea](v, "custom.add."+key)
			dd := ta.Layout(gtx, v.k, controls.TextAreaProps{Size: controls.SM, Mono: true, Placeholder: placeholder})
			if ta.Changed() {
				*value = ta.Text()
			}
			return dd
		})
	}
	add := a.addCustom
	return []layout.Widget{
		func(gtx C) D {
			return layout.Inset{Top: 16, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return v.k.Text(gtx, "Add a language server", controls.TextStyle{Size: 12.5, Weight: font.SemiBold})
			})
		},
		v.row("Language", "An id: lowercase letters, digits and dashes.", input("language", "elixir", &d.entry.Language)),
		v.row("Name", "Optional.", input("label", "Elixir", &d.entry.Label)),
		v.row("Extensions", "One per line, with the dot.", area("extensions", ".ex\n.exs", &d.extensions)),
		v.row("File names", "Optional; one per line.", area("filenames", "mix.lock", &d.filenames)),
		v.row("Command", "A command on your login shell's PATH or an absolute path.", input("command", "elixir-ls", &d.entry.Command)),
		v.row("Arguments", "Optional; one per line.", area("args", "--stdio", &d.args)),
		v.actions(
			v.button("custom.add", "Add Language Server", controls.Plain, strings.TrimSpace(d.entry.Language) == "" || strings.TrimSpace(d.entry.Command) == "", add),
			func(gtx C) D {
				if d.err == "" {
					return D{}
				}
				return v.errorText(d.err)(gtx)
			}),
	}
}

// ---- Debugger (DebuggerSection.tsx) ----

// jsDebugReleases is JS_DEBUG_RELEASES.
const jsDebugReleases = "https://github.com/microsoft/vscode-js-debug/releases"

// loadDebugTools looks the programs up for the active folder (nothing runs).
func (a *Area) loadDebugTools() {
	d := a.cur.Debug
	a.tools.debugFor, a.tools.debugAsked = d, true
	root := a.s.ActiveRoot()
	shell.Go(a.s, func() (DebugTools, error) { return a.b.DebugTools(root), nil }, func(t DebugTools, _ error) {
		if a.tools.debugFor == d {
			a.tools.debug = t
		}
	})
}

// toolStatus is toolStatus in debugSettings.ts.
func toolStatus(found, err string) string {
	if found != "" {
		return "Using " + found
	}
	if err != "" {
		return "Not found: " + err
	}
	return "Not found"
}

func (a *Area) setDebug(change func(d *isettings.Debug)) {
	a.update(func(s *isettings.Settings) { change(&s.Debug) })
}

func (v *view) debuggerPage() []layout.Widget {
	a := v.a
	d := a.cur.Debug
	if !a.tools.debugAsked || a.tools.debugFor != d {
		a.loadDebugTools() // the effect on d.python, d.jsDebug, d.node
	}
	f := a.tools.debug
	set := a.setDebug
	valid := func(s string) string {
		if isettings.CheckToolPath(s) != nil {
			return "A name on your PATH, an absolute path or a path under ~/"
		}
		return ""
	}
	return []layout.Widget{
		v.h2("Debugger"),
		v.note("Go debugs with Delve (dlv). Python debugs with debugpy, run by the interpreter below; JavaScript and TypeScript debug with js-debug. Flint downloads neither. Python and Node debugging start only in trusted folders. Each value is a name on your PATH, an absolute path or a path under ~/."),
		v.row("Python interpreter", "Empty: the folder's .venv or venv, then python3 on your PATH. debugpy must be installed for it (python -m pip install debugpy). "+toolStatus(f.Python, f.PythonError),
			v.text("debug.python", d.Python, "", valid, func(s string) { set(func(d *isettings.Debug) { d.Python = strings.TrimSpace(s) }) })),
		v.row("js-debug", "The path of js-debug/src/dapDebugServer.js from a js-debug-dap release, or Mason's js-debug-adapter. Empty: js-debug-adapter on your PATH, then Mason's install. "+toolStatus(f.JSDebug, f.JSDebugError),
			v.text("debug.jsDebug", d.JSDebug, "", valid, func(s string) { set(func(d *isettings.Debug) { d.JSDebug = strings.TrimSpace(s) }) })),
		v.row("", "js-debug-dap-<version>.tar.gz from the vscode-js-debug releases page.",
			v.button("debug.get", "Get js-debug…", controls.Plain, false, func() { a.openURL(jsDebugReleases) })),
		v.row("Node", "Runs js-debug and the program. Empty: node on your PATH. "+toolStatus(f.Node, f.NodeError),
			v.text("debug.node", d.Node, "", valid, func(s string) { set(func(d *isettings.Debug) { d.Node = strings.TrimSpace(s) }) })),
	}
}

// ---- Windows (WindowsSection.tsx, lib/windowsUnconfined.ts) ----

// loadUnconfined asks Go for the switches (and whether the page is listed).
func (a *Area) loadUnconfined() {
	shell.Go(a.s, func() (Unconfined, error) { return a.b.UnconfinedView(), nil }, func(u Unconfined, _ error) {
		a.unconfined = &u
		a.s.Invalidate()
	})
}

// allowUnconfined calls Go, which asks the user to confirm turning on.
func (a *Area) allowUnconfined(kind string, on bool) {
	a.tools.unconfErr = ""
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.AllowUnconfined(kind, on) }, func(_ struct{}, err error) {
		if err != nil {
			a.tools.unconfErr = err.Error()
		}
		a.loadUnconfined()
	})
}

// unconfinedText is KIND_TEXT.
var unconfinedText = map[string][2]string{
	"agents":      {"Agents", "Agent chats, agent tasks, Delegate, reviewers and defined agents, custom ACP agents, headless agents (commit messages, inline edits, PR review) and the agent and review steps of workflows."},
	"scriptSteps": {"Workflow script steps", "Script steps that macOS and Linux run in the sandbox. Flint still asks once per checkout before they run without one."},
	"extensions":  {"Extension programs", "The processes of extensions that have a program. Themes, grammars, snippets and other declarative extensions load either way."},
}

func kindTitle(kind string) string {
	if t, ok := unconfinedText[kind]; ok {
		return t[0]
	}
	return kind
}

// switchState is "off", "on" or "unconfirmed".
func switchState(k UnconfinedKind) string {
	switch {
	case !k.On:
		return "off"
	case k.Confirmed:
		return "on"
	}
	return "unconfirmed"
}

func stateText(state string) string {
	switch state {
	case "on":
		return "On: runs without a sandbox"
	case "unconfirmed":
		return "On in settings.json, not confirmed: it does nothing until you confirm it. The switch clears it"
	}
	return "Off: refused until you allow it"
}

func (v *view) windowsPage() []layout.Widget {
	a := v.a
	u := a.unconfined
	if a.tools.windowsFor != a.cur.Windows {
		a.tools.windowsFor = a.cur.Windows // the effect on settings.windows
		a.loadUnconfined()
	}
	out := []layout.Widget{
		v.h2("Windows"),
		v.h3("Run without a sandbox"),
		v.note("Flint has no sandbox for Windows yet. Until it has, agents, workflow script steps and extension programs run only if you allow it here, and then with all your rights. Turning a switch on asks you to confirm. Whatever you allow can also change Flint's settings, including turning on the other switches, without asking."),
	}
	for _, k := range u.Kinds {
		state := switchState(k)
		ws := []layout.Widget{
			v.toggle("windows."+k.Kind, state == "on", false, func(bool) { a.allowUnconfined(k.Kind, state == "off") }),
		}
		if state == "off" {
			ws = append(ws, v.muted(stateText(state)))
		} else {
			ws = append(ws, v.errorText(stateText(state)))
		}
		if state == "unconfirmed" {
			ws = append(ws, v.button("windows."+k.Kind+".confirm", "Confirm…", controls.Plain, false, func() { a.allowUnconfined(k.Kind, true) }))
		}
		if state != "off" {
			for _, o := range k.Overridden {
				ws = append(ws, v.muted(o+": not enforced on Windows"))
			}
		}
		hint := strings.TrimSpace(unconfinedText[k.Kind][1] + " " + k.Warning)
		out = append(out, v.row(kindTitle(k.Kind), hint, func(gtx C) D { return vbox(gtx, ws...) }))
	}
	if u.Error != "" {
		out = append(out, v.errorText(u.Error))
	}
	if a.tools.unconfErr != "" {
		out = append(out, v.errorText(a.tools.unconfErr))
	}
	return out
}
