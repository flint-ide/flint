// Package remote is the remote area of Flint's native window
// (docs/design/native-ui.md): machines of Settings ▸ Machines and remote
// workspaces. It ports store/machines.ts, components/layout/{MachinePicker,
// MachinesStatus}.tsx (the picker, the status bar item, the "+" menu's
// "Terminal on <machine>"), features/remoteworkspace/* (the remote
// workspace tab with its machines, folders, runs, agent tasks and chats;
// the Remote panel with the folder's files, search, run configurations and
// git changes; read-only diffs; the status bar line) and
// components/editor/RemoteFileView.tsx (remote file tabs with the
// conflict bar). Terminals on a machine are the terminals area's, asked
// for with terminals.NewRequest{Machine}. Go owns every connection and
// decision; nothing here connects on its own: the first connection asks in
// a native dialog.
package remote

import (
	"slices"
	"strconv"
	"strings"

	ilsp "flint/internal/lsp"
	iremote "flint/internal/remote"
	"flint/internal/remoteproto"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/terminals"
)

// Mirrored types of package main (api_remote_workspace*.go).
type (
	// Folder is main.RemoteFolder: a folder the machine's daemon serves.
	Folder struct {
		Path, Name string
		Trusted    bool
	}
	// Info is main.RemoteWorkspaceInfo.
	Info struct {
		Machine, Name, Version string
		Folders                []Folder
		Files                  bool
		Status                 iremote.WorkspaceStatus
	}
	// Entry is main.RemoteEntry: file, dir, outside or other.
	Entry struct {
		Name, Kind string
		Size       int64
	}
	// Listing is main.RemoteListing.
	Listing struct {
		Entries   []Entry
		Truncated bool
	}
	// Stat is main.RemoteStat.
	Stat struct {
		Kind    string
		Size    int64
		Version string
	}
	// File is main.RemoteFile.
	File struct {
		Content                     string
		Size                        int64
		Version                     string
		Binary, ReadOnly, Truncated bool
	}
	// SearchOptions is main.RemoteSearchOptions.
	SearchOptions struct {
		Query                           string
		Regex, CaseSensitive, WholeWord bool
		Include, Exclude                string
	}
	// RunConfig is main.RemoteRunConfig.
	RunConfig struct {
		ID, Name, Type string
		Detected       bool
		Debug, Why     string
	}
	// RunConfigs is main.RemoteRunConfigs.
	RunConfigs struct {
		Configs []RunConfig
		Error   string
	}
)

// Backend is what the area calls: MachinesAPI.Status (as MachineStatus:
// RemoteWorkspaceAPI has a Status of its own) and RemoteWorkspaceAPI's
// methods, with their signatures. Every call is made off the UI goroutine.
type Backend interface {
	MachineStatus() []iremote.MachineStatus

	Open(machine string) (Info, error)
	Info(machine string) (Info, error)
	Disconnect(machine string) error
	InstallSteps() iremote.InstallInstructions

	Workflows(machine, folder string) (remoteproto.WorkflowList, error)
	Runs(machine, folder string) ([]remoteproto.Run, error)
	RunLog(machine, folder, run, step string, attempt int) (remoteproto.StepOutput, error)
	StartRun(machine, folder, workflow, task, agent string) (remoteproto.Run, error)
	Retry(machine, folder, run string) (remoteproto.Run, error)
	SendBack(machine, folder, run, step, note string) (remoteproto.Run, error)
	Approve(machine, folder, run string) (remoteproto.Run, error)
	StopRun(machine, folder, run string) (remoteproto.Run, error)
	Tasks(machine, folder string) ([]remoteproto.Task, error)
	NewTask(machine, folder, description, agent string) (remoteproto.Task, error)
	StopTask(machine, folder, task string) error
	Chats(machine, folder string) ([]remoteproto.Chat, error)
	ChatEvents(machine, folder, chat string, after uint64) (remoteproto.ChatEvents, error)
	SendMessage(machine, folder, chat, text string) error
	StopChat(machine, folder, chat string) error
	Questions(machine, folder string) ([]remoteproto.Question, error)
	Allow(machine, folder, chat, request string) error
	Deny(machine, folder, chat, request string) error

	ListDir(machine, folder, path string) (Listing, error)
	StatFile(machine, folder, path string) (Stat, error)
	ReadFile(machine, folder, path string) (File, error)
	WriteFile(machine, folder, path, content, expect string) (version string, err error)
	GitStatus(machine, folder string) (remoteproto.GitStatus, error)
	GitShow(machine, folder, path string) (File, error)
	GitCommit(machine, folder, message string, paths []string) (string, error)
	StartSearch(machine, folder, id string, opts SearchOptions) error
	CancelSearch(machine string) error
	RunConfigs(machine, folder string) (RunConfigs, error)

	// The machine's language servers (api_remote_workspace_code.go).
	LSPOpen(machine, folder, path, text string) (LSPStatus, error)
	LSPChange(machine, folder, path, text string) error
	LSPSaved(machine, folder, path string) error
	LSPClose(machine, folder, path string) error
	LSPCompletion(machine, folder, path string, line, character int) (ilsp.CompletionList, error)
	LSPHover(machine, folder, path string, line, character int) (string, error)
	LSPDefinition(machine, folder, path string, line, character int) (Locations, error)
	LSPReferences(machine, folder, path string, line, character int) (Locations, error)
	LSPFormat(machine, folder, path string, tabSize int, insertSpaces bool) ([]ilsp.TextEdit, error)
}

// The events this area takes from the bus. machine:status and
// machine:workspace are published as iremote.MachineStatus and
// iremote.WorkspaceStatus.
type (
	// Changed is remote:changed: which lists of a machine to read again.
	Changed struct {
		Machine string
		remoteproto.Changed
	}
	// SearchBatch is remote:search.
	SearchBatch struct {
		Machine, ID string
		Matches     []remoteproto.Match
	}
	// SearchDone is remote:search-done.
	SearchDone struct {
		Machine, ID string
		Summary     remoteproto.SearchSummary
		Error       string
	}
)

// The tab kinds and the panel (features/remoteworkspace/index.ts,
// store/editor.ts).
const (
	FileKind = "remote-file"
	DiffKind = "remote-diff"
	PanelID  = "remote"
)

// Target is a workspace: a machine and a folder.
type Target struct{ Machine, Folder string }

func (t Target) key() string { return t.Machine + "\x00" + t.Folder }

// Area is the remote area. Its fields are used on the UI goroutine.
type Area struct {
	s *shell.Shell
	b Backend

	debugging bool // a debug session is active (run.DebugActive)

	machines []isettings.Machine
	statuses []iremote.MachineStatus             // machine:status
	links    map[string]*iremote.WorkspaceStatus // machine:workspace, by machine
	folders  map[string][]Folder
	serves   map[string]bool // the daemon serves files; absent: unknown

	current *Target // the workspace the panel shows
	panel   *panel
	files   map[string]*filesState // by Target.key

	searchSeq int
	diffSeq   int

	closePicker func()

	lspDocs      map[string]LSPStatus // the open documents' servers, by address
	lspQueue     serial
	formatOnSave bool
}

// Install registers the area: the tab kinds, the Remote panel, the
// commands, the "+" menu's machines, the status bar items and the bus
// subscriptions.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, links: map[string]*iremote.WorkspaceStatus{}, folders: map[string][]Folder{},
		serves: map[string]bool{}, files: map[string]*filesState{}, lspDocs: map[string]LSPStatus{}}
	must(s.RegisterTabKind(shell.TabKind{ID: WorkspaceKind, Icon: "cloud"}))
	must(s.RegisterTabKind(shell.TabKind{ID: FileKind, Icon: "file", AskBeforeQuit: true}))
	must(s.RegisterTabKind(shell.TabKind{ID: DiffKind, Icon: "diff"}))
	a.panel = newPanel(a)
	must(s.AddPanel(shell.SidePanel{ID: PanelID, Title: "Remote", Icon: "cloud", Order: 25, Content: a.panel,
		When: func() bool { return len(a.openTargets()) > 0 },
		Command: &shell.PanelCommand{ID: "view.remote", Title: "Show Remote Files", Category: "Machines",
			Keywords: "ssh remote machine server files search git commit"}}))
	s.Commands.RegisterAll(
		shell.Command{ID: "remote.openWorkspace", Title: "Open Remote Workspace…", Category: "Machines",
			Keywords: "ssh remote machine server daemon headless workflow runs agent tasks chats",
			Run:      func() { a.OpenWorkspace("", "") }},
		shell.Command{ID: "terminal.onMachine", Title: "New Terminal on Machine…", Category: "Terminal",
			Keywords: "ssh remote server host", Run: a.OpenMachinePicker},
	)
	s.AddNewTabItems(51, a.newTabItems)
	s.AddStatusItem(shell.BarItem{ID: "remote.machines", Side: shell.Right, Order: 89,
		Text: func() string {
			sum := MachinesSummary(a.statuses)
			if sum == nil {
				return ""
			}
			if sum.Tone == ToneError {
				return "⚠ " + sum.Label
			}
			return "⟳ " + sum.Label
		},
		Color: func() string {
			if sum := MachinesSummary(a.statuses); sum != nil && sum.Tone == ToneError {
				return "--danger"
			}
			return ""
		},
		Tooltip: func() string {
			if sum := MachinesSummary(a.statuses); sum != nil {
				return strings.Join(sum.Details, "\n") + "\n\nClick to open Settings ▸ Machines"
			}
			return ""
		},
		OnClick: a.openMachinesSettings})
	s.AddStatusItem(shell.BarItem{ID: "remote.workspace", Side: shell.Right, Order: 90,
		Text: func() string {
			lines := a.workspaceLines()
			switch len(lines) {
			case 0:
				return ""
			case 1:
				return lines[0]
			}
			return strconv.Itoa(len(lines)) + " remote workspaces need attention"
		},
		Tooltip: func() string { return strings.Join(a.workspaceLines(), "\n") }})

	s.AddStatusItem(shell.BarItem{ID: "remote.lsp", Side: shell.Right, Order: 50, Text: a.lspStatusText, Tooltip: a.lspStatusText})

	shell.Subscribe(s.Bus, func(e settings.Changed) {
		a.machines = slices.Clone(e.Settings.Machines)
		a.formatOnSave = e.Settings.Editor.FormatOnSave
		a.machinesChanged()
	})
	shell.Subscribe(s.Bus, a.lspStatus)
	shell.Subscribe(s.Bus, a.diagnostics)
	shell.Subscribe(s.Bus, a.windowFocus)
	shell.Subscribe(s.Bus, func(st iremote.MachineStatus) {
		a.statuses = WithStatus(a.statuses, st)
		a.machinesChanged()
	})
	shell.Subscribe(s.Bus, func(e settings.MachineWorkspaceRequest) { a.OpenMachineWorkspace(e.Machine) })
	shell.Subscribe(s.Bus, a.workspaceStatus)
	shell.Subscribe(s.Bus, a.changed)
	shell.Subscribe(s.Bus, a.searchBatch)
	shell.Subscribe(s.Bus, a.searchDone)
	shell.Subscribe(s.Bus, func(e shell.ActiveTabChanged) { a.followActive(e.ID) })
	a.subscribeDebug()
	a.publishSession()
	return a
}

func must[T any](_ T, err error) {
	if err != nil {
		panic("remote: " + err.Error())
	}
}

// Start reads the machines' states once (subscribeMachineEvents).
func (a *Area) Start() {
	shell.Go(a.s, func() ([]iremote.MachineStatus, error) { return a.b.MachineStatus(), nil },
		func(list []iremote.MachineStatus, _ error) {
			// Events that arrived meanwhile are newer.
			for _, st := range list {
				if !slices.ContainsFunc(a.statuses, func(x iremote.MachineStatus) bool { return x.ID == st.ID }) {
					a.statuses = append(a.statuses, st)
				}
			}
		})
}

// Machines are the machines of Settings ▸ Machines.
func (a *Area) Machines() []isettings.Machine { return slices.Clone(a.machines) }

// Statuses are the machines' connection states.
func (a *Area) Statuses() []iremote.MachineStatus { return slices.Clone(a.statuses) }

func (a *Area) machine(id string) (isettings.Machine, bool) {
	for _, m := range a.machines {
		if m.ID == id {
			return m, true
		}
	}
	return isettings.Machine{}, false
}

// MachineName is the name the user gave a machine, or its id (machineName).
func (a *Area) MachineName(id string) string {
	if m, ok := a.machine(id); ok && m.Name != "" {
		return m.Name
	}
	return id
}

func (a *Area) statusOf(id string) *iremote.MachineStatus {
	for i := range a.statuses {
		if a.statuses[i].ID == id {
			return &a.statuses[i]
		}
	}
	return nil
}

// Link is a machine's workspace link state (nil: none reported).
func (a *Area) Link(machine string) *iremote.WorkspaceStatus { return a.links[machine] }

func (a *Area) workspaceLines() []string {
	ids := make([]string, 0, len(a.links))
	for id := range a.links {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []string
	for _, id := range ids {
		if l := WorkspaceLine(a.links[id]); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (a *Area) openMachinesSettings() { a.s.Bus.Publish(settings.OpenRequest{Page: "machines"}) }

// NewTerminalOnMachine opens a terminal tab on a machine (newTerminalOnMachine).
func (a *Area) NewTerminalOnMachine(id string) {
	if _, ok := a.machine(id); !ok {
		a.s.Toast(`No machine "`+id+`" in Settings ▸ Machines`, shell.ToastError)
		return
	}
	a.s.Bus.Publish(terminals.NewRequest{Machine: id, MachineName: a.MachineName(id), Project: a.s.ActiveRoot()})
}

// newTabItems: "Terminal on <machine>" per machine (EditorArea.tsx NewTabMenu).
func (a *Area) newTabItems() []shell.MenuItem {
	items := make([]shell.MenuItem, 0, len(a.machines))
	for _, m := range a.machines {
		id := m.ID
		items = append(items, shell.MenuItem{Label: "Terminal on " + MachineLabel(m), Hint: m.Target,
			Run: func() { a.NewTerminalOnMachine(id) }})
	}
	return items
}

// ---- workspace links ------------------------------------------------------------

func (a *Area) workspaceStatus(st iremote.WorkspaceStatus) {
	was := ActionsEnabled(a.links[st.ID])
	a.links[st.ID] = &st
	if ActionsEnabled(&st) && !was {
		a.linkUp(st.ID)
	}
	if was && !ActionsEnabled(&st) {
		for _, f := range a.fileTabs() {
			if f.t.Machine == st.ID {
				f.syncLSP() // a reconnect opens the document again
			}
		}
	}
	a.s.Invalidate()
}

// linkUp: after a connect or a reconnect the tabs and the panel read
// everything again.
func (a *Area) linkUp(machine string) {
	for _, w := range a.workspaceTabs() {
		if w.machine == machine && w.folder != "" {
			w.connected()
		}
	}
	for _, t := range a.openTargets() {
		if t.Machine == machine {
			a.refreshAll(t)
		}
	}
	for _, f := range a.fileTabs() {
		if f.t.Machine == machine {
			f.linkUp()
		}
	}
}

// Connect connects to the machine's daemon (Go asks first, in a native
// dialog) and remembers its folders; done gets the error text, "" when it
// connected (connectMachine).
func (a *Area) Connect(machine string, done func(errText string)) {
	shell.Go(a.s, func() (Info, error) { return a.b.Open(machine) }, func(info Info, err error) {
		if err != nil {
			a.RefreshStatus(machine)
			if done != nil {
				done(err.Error())
			}
			return
		}
		a.folders[machine] = info.Folders
		a.serves[machine] = info.Files
		a.workspaceStatus(info.Status)
		if done != nil {
			done("")
		}
	})
}

// RefreshStatus reads the link's state (refreshStatus).
func (a *Area) RefreshStatus(machine string) {
	shell.Go(a.s, func() (Info, error) { return a.b.Info(machine) }, func(info Info, err error) {
		if err != nil {
			return
		}
		if len(info.Folders) > 0 {
			a.folders[machine] = info.Folders
		}
		a.serves[machine] = info.Files
		a.workspaceStatus(info.Status)
	})
}

// Disconnect ends the link; the daemon keeps running (disconnectMachine).
func (a *Area) Disconnect(machine string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Disconnect(machine) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// OpenMachineWorkspace connects, then shows the machine's folders
// (openMachineWorkspace, the Machines settings row's button).
func (a *Area) OpenMachineWorkspace(machine string) {
	a.Connect(machine, func(e string) {
		if e != "" {
			a.s.Toast(e, shell.ToastError)
		}
		a.OpenWorkspace(machine, "")
	})
}

// changed: a machine's lists changed (remote:changed).
func (a *Area) changed(c Changed) {
	for _, w := range a.workspaceTabs() {
		if w.machine == c.Machine && w.folder != "" {
			w.read(ReadsFor(c.Changed, w.openChat, w.tr.Last))
		}
	}
}

// ---- tabs ------------------------------------------------------------------------

func (a *Area) workspaceTabs() []*workspaceTab {
	var out []*workspaceTab
	for _, t := range a.s.TabsOfKind(WorkspaceKind) {
		if w, ok := t.Content.(*workspaceTab); ok {
			out = append(out, w)
		}
	}
	return out
}

func (a *Area) fileTabs() []*fileTab {
	var out []*fileTab
	for _, t := range a.s.TabsOfKind(FileKind) {
		if f, ok := t.Content.(*fileTab); ok {
			out = append(out, f)
		}
	}
	return out
}

// targetOfTab is the workspace a tab belongs to (targetOf).
func (a *Area) targetOfTab(id string) (Target, bool) {
	t, ok := a.s.Tab(id)
	if !ok {
		return Target{}, false
	}
	switch c := t.Content.(type) {
	case *fileTab:
		return c.t, true
	case *workspaceTab:
		if c.machine != "" && c.folder != "" {
			return Target{c.machine, c.folder}, true
		}
	}
	return Target{}, false
}

// openTargets: every workspace with a tab open, once, in tab order.
func (a *Area) openTargets() []Target {
	var out []Target
	for _, id := range a.s.Tabs() {
		if t, ok := a.targetOfTab(id); ok && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// followActive: the panel shows the workspace of the active tab.
func (a *Area) followActive(id string) {
	if t, ok := a.targetOfTab(id); ok && (a.current == nil || *a.current != t) {
		a.current = &t
	}
}

// panelTarget is the workspace the panel shows: the chosen one while it
// has a tab, else the first.
func (a *Area) panelTarget() (Target, bool) {
	ts := a.openTargets()
	if a.current != nil && slices.Contains(ts, *a.current) {
		return *a.current, true
	}
	if len(ts) > 0 {
		return ts[0], true
	}
	return Target{}, false
}

// machinesWithTabs are the machines with a remote workspace tab.
func (a *Area) machinesWithTabs() map[string]bool {
	out := map[string]bool{}
	for _, w := range a.workspaceTabs() {
		if w.machine != "" {
			out[w.machine] = true
		}
	}
	return out
}

// OpenWorkspace opens (or shows) the workspace tab of a machine and folder;
// "" machine is the machine list, "" folder the machine's folders
// (openRemoteWorkspacePicker, openRemoteFolder).
func (a *Area) OpenWorkspace(machine, folder string) {
	id := WorkspaceTabID(machine, folder)
	if _, ok := a.s.Tab(id); ok {
		a.s.ActivateTab(id)
		return
	}
	name := ""
	if machine != "" {
		name = a.MachineName(machine)
	}
	w := newWorkspaceTab(a, machine, folder)
	a.s.OpenTab(shell.Tab{ID: id, Kind: WorkspaceKind, Title: WorkspaceTitle(name, folder), Tip: folder, Content: w})
	a.followActive(id)
	w.opened()
}

// workspaceClosed: the link reconnects only while a tab of the machine is
// open; closing the last one ends it (subscribeRemoteEvents).
func (a *Area) workspaceClosed(machine string) {
	if machine != "" && !a.machinesWithTabs()[machine] {
		go func() { _ = a.b.Disconnect(machine) }()
	}
}

// TabBanner is the banner of a terminal on a machine: its state while
// connecting, reconnecting or failed; "" otherwise (tabBanner).
func TabBanner(st *iremote.MachineStatus) (text string, failed bool) {
	if st == nil || (st.State != iremote.StateConnecting && st.State != iremote.StateReconnecting && st.State != iremote.StateFailed) {
		return "", false
	}
	return MachineLine(*st), st.State == iremote.StateFailed
}

// machinesChanged tells the terminals each machine's label, badge and
// banner (TerminalTabView, TerminalMachineBadge, store/terminal.ts tabTitle).
func (a *Area) machinesChanged() {
	by := map[string]terminals.MachineView{}
	for _, m := range a.machines {
		name := MachineLabel(m)
		by[m.ID] = terminals.MachineView{Name: name, Badge: MachineBadge(name)}
	}
	for i := range a.statuses {
		st := &a.statuses[i]
		v := by[st.ID]
		if v.Name == "" {
			v.Badge = MachineBadge(st.ID) // a machine no longer configured keeps its id
		}
		v.Banner, v.Failed = TabBanner(st)
		by[st.ID] = v
	}
	a.s.Bus.Publish(terminals.Machines{ByID: by})
}

// windowFocus: when the window regains the focus the Remote panel, while
// shown, reads its tree and changes again (RemotePanel.tsx), and the
// active remote file tab asks for its file's version (RemoteFileView.tsx).
func (a *Area) windowFocus(e shell.WindowFocus) {
	if !e.Focused {
		return
	}
	if id, visible := a.s.ActivePanel(); id == PanelID && visible {
		if t, ok := a.panelTarget(); ok && ActionsEnabled(a.Link(t.Machine)) {
			a.RefreshTree(t)
			a.ReadChanges(t)
		}
	}
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok {
		if f, ok := t.Content.(*fileTab); ok {
			f.check()
		}
	}
}
