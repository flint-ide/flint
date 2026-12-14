package remote

import (
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	as "flint/internal/agentsession"
	iremote "flint/internal/remote"
	"flint/internal/remoteproto"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
	"flint/nativeui/terminals"
)

// fake is a machine "box" serving /srv/api.
type fake struct {
	mu        sync.Mutex
	calls     []string
	connected bool
	content   string
	version   string
	writeErr  error
	statVer   string
	events    []as.Event
	lsp       lspFake
}

func (f *fake) log(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

func (f *fake) called(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fake) info() Info {
	st := iremote.WorkspaceStatus{ID: "box", Name: "Box", State: iremote.StateIdle}
	if f.connected {
		st.State = iremote.StateConnected
	}
	return Info{Machine: "box", Files: true, Folders: []Folder{{Path: "/srv/api", Name: "api", Trusted: true}}, Status: st}
}

func (f *fake) MachineStatus() []iremote.MachineStatus {
	return []iremote.MachineStatus{{ID: "box", Name: "Box", State: iremote.StateIdle}}
}
func (f *fake) Open(m string) (Info, error) {
	f.log("Open " + m)
	f.mu.Lock()
	defer f.mu.Unlock()
	if m == "down" {
		return Info{}, errors.New("ssh: refused")
	}
	f.connected = true
	return f.info(), nil
}
func (f *fake) Info(m string) (Info, error) {
	f.log("Info " + m)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.info(), nil
}
func (f *fake) Disconnect(m string) error { f.log("Disconnect " + m); return nil }
func (f *fake) InstallSteps() iremote.InstallInstructions {
	return iremote.InstallInstructions{Steps: []iremote.InstallStep{{Title: "Find", Command: "uname -sm"}}}
}
func (f *fake) Workflows(m, fo string) (remoteproto.WorkflowList, error) {
	return remoteproto.WorkflowList{Workflows: []remoteproto.Workflow{{Name: "ship"}, {Name: "bad", Problem: "x"}}}, nil
}
func (f *fake) Runs(m, fo string) ([]remoteproto.Run, error) {
	f.log("Runs")
	return []remoteproto.Run{{ID: "r1", Workflow: "ship", State: "waiting", Actions: []string{"approve", "stop", "sendBack"},
		Steps: []remoteproto.Step{{ID: "s1", Title: "Build", Kind: "script", Outputs: []remoteproto.OutputFile{{Kept: true}}}}}}, nil
}
func (f *fake) RunLog(m, fo, run, step string, attempt int) (remoteproto.StepOutput, error) {
	return remoteproto.StepOutput{Text: "log"}, nil
}
func (f *fake) StartRun(m, fo, w, task, agent string) (remoteproto.Run, error) {
	f.log("StartRun " + w + " " + task)
	return remoteproto.Run{ID: "r2"}, nil
}
func (f *fake) Retry(m, fo, run string) (remoteproto.Run, error) { return remoteproto.Run{}, nil }
func (f *fake) SendBack(m, fo, run, step, note string) (remoteproto.Run, error) {
	f.log("SendBack " + step + " " + note)
	return remoteproto.Run{}, nil
}
func (f *fake) Approve(m, fo, run string) (remoteproto.Run, error) {
	f.log("Approve " + run)
	return remoteproto.Run{}, nil
}
func (f *fake) StopRun(m, fo, run string) (remoteproto.Run, error) { return remoteproto.Run{}, nil }
func (f *fake) Tasks(m, fo string) ([]remoteproto.Task, error) {
	return []remoteproto.Task{{ID: "t1", Title: "Fix", State: "working"}}, nil
}
func (f *fake) NewTask(m, fo, d, a string) (remoteproto.Task, error) {
	f.log("NewTask " + d)
	return remoteproto.Task{}, nil
}
func (f *fake) StopTask(m, fo, task string) error { f.log("StopTask " + task); return nil }
func (f *fake) Chats(m, fo string) ([]remoteproto.Chat, error) {
	return []remoteproto.Chat{{ID: "c1", Agent: "claude", State: "idle", Task: "t1", Live: true}}, nil
}
func (f *fake) ChatEvents(m, fo, chat string, after uint64) (remoteproto.ChatEvents, error) {
	f.log("ChatEvents " + chat)
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []as.Event
	for _, e := range f.events {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return remoteproto.ChatEvents{Chat: chat, Events: out}, nil
}
func (f *fake) SendMessage(m, fo, chat, text string) error { f.log("Send " + text); return nil }
func (f *fake) StopChat(m, fo, chat string) error          { return nil }
func (f *fake) Questions(m, fo string) ([]remoteproto.Question, error) {
	return []remoteproto.Question{{Chat: "c1", Request: "q1", Title: "Run ls?"}}, nil
}
func (f *fake) Allow(m, fo, chat, req string) error { f.log("Allow " + req); return nil }
func (f *fake) Deny(m, fo, chat, req string) error  { f.log("Deny " + req); return nil }
func (f *fake) ListDir(m, fo, p string) (Listing, error) {
	f.log("ListDir " + p)
	if p == "" {
		return Listing{Entries: []Entry{{Name: "main.go", Kind: "file", Size: 10}, {Name: "pkg", Kind: "dir"}}}, nil
	}
	return Listing{Entries: []Entry{{Name: "x.go", Kind: "file"}}}, nil
}
func (f *fake) StatFile(m, fo, p string) (Stat, error) {
	f.log("StatFile " + p)
	f.mu.Lock()
	defer f.mu.Unlock()
	return Stat{Kind: "file", Version: f.statVer}, nil
}
func (f *fake) ReadFile(m, fo, p string) (File, error) {
	f.log("ReadFile " + p)
	f.mu.Lock()
	defer f.mu.Unlock()
	return File{Content: f.content, Version: f.version, Size: int64(len(f.content))}, nil
}
func (f *fake) WriteFile(m, fo, p, content, expect string) (string, error) {
	f.log("WriteFile " + p + " " + expect + " " + content)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return "", f.writeErr
	}
	f.content, f.version = content, "v-"+content
	return f.version, nil
}
func (f *fake) GitStatus(m, fo string) (remoteproto.GitStatus, error) {
	f.log("GitStatus")
	return remoteproto.GitStatus{Branch: "main", Files: []remoteproto.GitFile{{Path: "main.go", Kind: "modified"}}}, nil
}
func (f *fake) GitShow(m, fo, p string) (File, error) { return File{Content: "old\n"}, nil }
func (f *fake) GitCommit(m, fo, msg string, paths []string) (string, error) {
	f.log("GitCommit " + msg + " " + strings.Join(paths, ","))
	return "abc123", nil
}
func (f *fake) StartSearch(m, fo, id string, o SearchOptions) error {
	f.log("StartSearch " + id + " " + o.Query)
	return nil
}
func (f *fake) CancelSearch(m string) error { return nil }
func (f *fake) RunConfigs(m, fo string) (RunConfigs, error) {
	return RunConfigs{Configs: []RunConfig{{ID: "1", Name: "api", Type: "go", Debug: "dlv"}}}, nil
}

func frame(w interface{ Layout(C) D }) {
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(900, 700)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Now: time.Now()}
	w.Layout(gtx)
}

func setup(t *testing.T) (*Area, *shell.Shell, *shelltest.Host, *fake) {
	s, h := shelltest.New(t, false)
	f := &fake{content: "package main\n", version: "v1", statVer: "v1"}
	var a *Area
	h.Do(func() {
		a = Install(s, f)
		a.Start()
		s.Bus.Publish(settings.Changed{Settings: isettings.Settings{Machines: []isettings.Machine{{ID: "box", Name: "Box", Target: "me@box"}}}})
	})
	h.Eventually(t, func() bool { return len(a.Machines()) == 1 && len(a.Statuses()) == 1 })
	return a, s, h, f
}

func TestMachinesTerminalsAndStatus(t *testing.T) {
	a, s, h, _ := setup(t)
	var reqs []terminals.NewRequest
	var pages []string
	shell.Subscribe(s.Bus, func(r terminals.NewRequest) { reqs = append(reqs, r) })
	shell.Subscribe(s.Bus, func(r settings.OpenRequest) { pages = append(pages, r.Page) })
	h.Do(func() {
		s.Commands.Run("terminal.onMachine")
		if !a.PickerOpen() {
			t.Fatal("no picker")
		}
		rows := a.pickerRows(newUI(s), func() {})
		if len(rows) != 3 {
			t.Errorf("%d rows", len(rows))
		}
		a.closePicker()
		a.NewTerminalOnMachine("box")
		a.NewTerminalOnMachine("nope")
		s.Bus.Publish(iremote.MachineStatus{ID: "box", Name: "Box", State: iremote.StateFailed, Error: "refused"})
	})
	h.Eventually(t, func() bool { return len(reqs) == 1 })
	h.Do(func() {
		if reqs[0].Machine != "box" || reqs[0].MachineName != "Box" {
			t.Errorf("%+v", reqs)
		}
		if ts := s.Toasts(); len(ts) != 1 || !strings.Contains(ts[0], `No machine "nope"`) {
			t.Errorf("toasts %q", ts)
		}
		sum := MachinesSummary(a.Statuses())
		if sum == nil || sum.Label != "Box: connection failed" {
			t.Errorf("%+v", sum)
		}
		a.openMachinesSettings()
		items := a.newTabItems()
		if len(items) != 1 || items[0].Label != "Terminal on Box" || items[0].Hint != "me@box" {
			t.Errorf("%+v", items)
		}
	})
	h.Eventually(t, func() bool { return slices.Equal(pages, []string{"machines"}) })
}

func TestWorkspaceTabFlow(t *testing.T) {
	a, s, h, f := setup(t)
	h.Do(func() { s.Commands.Run("remote.openWorkspace") })
	h.Do(func() {
		if _, ok := s.Tab(WorkspaceTabID("", "")); !ok {
			t.Fatal("no machine list")
		}
		frame(s.TabsOfKind(WorkspaceKind)[0].Content.(*workspaceTab))
		// Settings ▸ Machines' "Open Remote Workspace…".
		if !s.Bus.Publish(settings.MachineWorkspaceRequest{Machine: "box"}) {
			t.Error("MachineWorkspaceRequest not served")
		}
	})
	h.Eventually(t, func() bool { _, ok := s.Tab(WorkspaceTabID("box", "")); return ok })
	h.Do(func() {
		frame(mustTab[*workspaceTab](t, s, WorkspaceTabID("box", "")))
		a.OpenWorkspace("box", "/srv/api")
	})
	var w *workspaceTab
	h.Do(func() { w = mustTab[*workspaceTab](t, s, WorkspaceTabID("box", "/srv/api")) })
	h.Eventually(t, func() bool {
		return len(w.runs) == 1 && len(w.tasks) == 1 && len(w.chats) == 1 && len(w.questions) == 1 && len(w.workflows) == 1
	})
	f.mu.Lock()
	f.events = []as.Event{{Seq: 1, Kind: as.KindUserMessage, Text: "hello"}, {Seq: 2, Kind: as.KindMessageChunk, Text: "hi"}}
	f.mu.Unlock()
	h.Do(func() {
		w.openRun = "r1"
		w.newRun, w.newTask, w.backStep = true, true, "s1"
		w.pickChat("c1")
	})
	h.Eventually(t, func() bool { return len(w.tr.Chat.Items) == 2 && w.tr.Last == 2 })
	// remote:changed for the open chat reads only what is new.
	f.mu.Lock()
	f.events = append(f.events, as.Event{Seq: 3, Kind: as.KindMessageChunk, Text: "!"})
	f.mu.Unlock()
	s.Bus.Publish(Changed{Machine: "box", Changed: remoteproto.Changed{ChatSeqs: map[string]uint64{"c1": 3}}})
	h.Eventually(t, func() bool { return w.tr.Last == 3 && w.tr.Chat.Items[1].Text() == "hi!" })
	h.Do(func() {
		frame(w)
		b := w.a.b
		w.act(func() error { _, err := b.Approve("box", "/srv/api", "r1"); return err }, nil)
		w.act(func() error { return b.Allow("box", "/srv/api", "c1", "q1") }, nil)
	})
	h.Eventually(t, func() bool { return f.called("Approve r1") == 1 && f.called("Allow q1") == 1 })
	// Closing the machine's last workspace tabs ends its link.
	h.Do(func() {
		s.CloseTab(WorkspaceTabID("box", "/srv/api"))
		if f.called("Disconnect") != 0 {
			t.Error("disconnected while a tab of the machine is open")
		}
		s.CloseTab(WorkspaceTabID("box", ""))
	})
	h.Eventually(t, func() bool { return f.called("Disconnect box") == 1 })
}

func mustTab[T any](t *testing.T, s *shell.Shell, id string) T {
	t.Helper()
	tab, ok := s.Tab(id)
	if !ok {
		t.Fatalf("no tab %s", id)
	}
	return tab.Content.(T)
}

func connect(t *testing.T, a *Area, h *shelltest.Host) {
	h.Do(func() { a.Connect("box", nil) })
	h.Eventually(t, func() bool { return ActionsEnabled(a.Link("box")) })
}

func TestPanelFilesSearchAndCommit(t *testing.T) {
	a, s, h, f := setup(t)
	connect(t, a, h)
	h.Do(func() {
		if a.panelShown() {
			t.Error("panel without a remote tab")
		}
		a.OpenWorkspace("box", "/srv/api")
		if !a.panelShown() {
			t.Error("no panel with a remote tab")
		}
		frame(a.panel)
	})
	tg := Target{"box", "/srv/api"}
	h.Eventually(t, func() bool {
		st := a.state(tg)
		return st.tree != nil && len(st.tree.Dirs[""]) == 2 && st.changes.loaded && st.runs.loaded
	})
	h.Do(func() {
		a.ToggleDir(tg, "pkg")
		a.Search(tg, SearchOptions{Query: "main"})
	})
	h.Eventually(t, func() bool { return len(a.state(tg).tree.VisibleRows()) == 3 && f.called("StartSearch s1 main") == 1 })
	s.Bus.Publish(SearchBatch{Machine: "box", ID: "s1", Matches: []remoteproto.Match{{Path: "main.go", Line: 1, Text: "package main"}}})
	s.Bus.Publish(SearchDone{Machine: "box", ID: "s1", Summary: remoteproto.SearchSummary{Matches: 1, Files: 1}})
	h.Eventually(t, func() bool { sr := a.state(tg).search; return sr.Done && len(sr.Matches) == 1 })
	h.Do(func() {
		p := a.panel
		p.closed = map[string]bool{}
		frame(p)
		c := &a.state(tg).changes
		c.included = []string{"main.go"}
		a.Commit(tg, "fix", nil)
		a.ShowGitDiff(tg, c.files[0])
	})
	h.Eventually(t, func() bool { return f.called("GitCommit fix main.go") == 1 && len(s.TabsOfKind(DiffKind)) == 1 })
	h.Do(func() {
		frame(s.TabsOfKind(DiffKind)[0].Content.(*diffTab))
		if ts := s.Toasts(); !slices.Contains(ts, "Committed abc123") {
			t.Errorf("toasts %q", ts)
		}
		if a.state(tg).changes.included != nil {
			t.Error("included kept after the commit")
		}
	})
}

func TestRemoteFileSaveAndConflict(t *testing.T) {
	a, s, h, f := setup(t)
	connect(t, a, h)
	addr := Address{"box", "/srv/api", "main.go"}
	id := FileTabID(URI(addr))
	h.Do(func() { a.OpenFile(addr, 1) })
	var ft *fileTab
	h.Do(func() { ft = mustTab[*fileTab](t, s, id) })
	h.Eventually(t, func() bool { return ft.ed != nil })
	h.Do(func() {
		frame(ft)
		ft.ed.SetText("package api\n")
		frame(ft)
		if !ft.dirty {
			t.Error("not dirty")
		}
		s.SaveActive()
	})
	h.Eventually(t, func() bool { return f.called("WriteFile main.go v1 package api") == 1 && !ft.dirty })
	// Changed on the machine while edited: the bar, then Overwrite with its version.
	f.mu.Lock()
	f.statVer = "v9"
	f.writeErr = errors.New("remote-changed: v9")
	f.mu.Unlock()
	h.Do(func() {
		ft.ed.SetText("package x\n")
		frame(ft)
		ft.check()
	})
	h.Eventually(t, func() bool { return ft.bar == barChanged && ft.over == "v9" })
	f.mu.Lock()
	f.writeErr = nil
	f.mu.Unlock()
	h.Do(func() {
		frame(ft)
		ft.save(ft.over, nil)
	})
	h.Eventually(t, func() bool { return f.called("WriteFile main.go v9") == 1 && ft.bar == barNone })
	// A clean buffer reloads in place.
	f.mu.Lock()
	f.content, f.statVer = "package y\n", "v10"
	f.mu.Unlock()
	h.Do(func() { ft.check() })
	h.Eventually(t, func() bool { return ft.ed.Text() == "package y\n" })
	// Dirty tabs ask before closing.
	h.Do(func() {
		ft.ed.SetText("edited")
		frame(ft)
		s.RequestCloseTab(id)
		if _, ok := s.Tab(id); !ok {
			t.Error("closed without asking")
		}
	})
}

func TestNotConnectedFileWaitsForConnect(t *testing.T) {
	a, s, h, f := setup(t)
	addr := Address{"box", "/srv/api", "main.go"}
	h.Do(func() {
		a.OpenFile(addr, 0)
		frame(mustTab[*fileTab](t, s, FileTabID(URI(addr))))
		if f.called("ReadFile") != 0 {
			t.Error("read before the link is up")
		}
	})
	connect(t, a, h)
	h.Eventually(t, func() bool { return f.called("ReadFile main.go") == 1 })
}

// panelShown asks the panel's When.
func (a *Area) panelShown() bool { return len(a.openTargets()) > 0 }
