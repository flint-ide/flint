//go:build gio && !headless

package main

import (
	"flint/internal/lsp"
	"flint/internal/remote"
	"flint/internal/remoteproto"
	nativeremote "flint/nativeui/remote"
)

// The remote area (nativeui/remote): machines, the machine picker, remote
// workspaces, the Remote panel and remote file tabs, on MachinesAPI and
// RemoteWorkspaceAPI. Terminals on a machine are the terminals area's tabs:
// gioTerminals gets StartRemote here.

func init() {
	registerGioArea(gioArea{name: "remote", order: 25, install: func(env *gioAreaEnv) func() {
		m, ok := gioService[*MachinesAPI](env)
		if !ok {
			return nil
		}
		w, ok := gioService[*RemoteWorkspaceAPI](env)
		if !ok {
			return nil
		}
		a := nativeremote.Install(env.shell, gioRemote{m: m, w: w})
		return a.Start
	}})
	gioEvent(eventMachineStatus, func(st remote.MachineStatus) any { return st })
	gioEvent(eventMachineWorkspace, func(st remote.WorkspaceStatus) any { return st })
	gioEvent(eventRemoteChanged, func(c RemoteChanged) any {
		return nativeremote.Changed{Machine: c.Machine, Changed: c.Changed}
	})
	gioEvent(eventRemoteSearch, func(b RemoteSearchBatch) any {
		return nativeremote.SearchBatch{Machine: b.Machine, ID: b.ID, Matches: b.Matches}
	})
	gioEvent(eventRemoteDiagnostics, func(d RemoteDiagnostics) any {
		return nativeremote.Diagnostics{URI: d.URI, Diagnostics: d.Diagnostics}
	})
	gioEvent(eventRemoteLSPStatus, func(st RemoteLSPStatus) any { return gioRemoteLSPStatus(st) })
	gioEvent(eventRemoteSearchDone, func(d RemoteSearchDone) any {
		return nativeremote.SearchDone{Machine: d.Machine, ID: d.ID, Summary: d.Summary, Error: d.Error}
	})
}

// StartRemote opens a shell on a machine (terminals.RemoteBackend).
func (g gioTerminals) StartRemote(id string, cols, rows int) error {
	return g.api.StartRemote(id, cols, rows)
}

// gioRemote is nativeremote.Backend on the bound APIs.
type gioRemote struct {
	m *MachinesAPI
	w *RemoteWorkspaceAPI
}

func gioRemoteInfo(i RemoteWorkspaceInfo) nativeremote.Info {
	out := nativeremote.Info{Machine: i.Machine, Name: i.Name, Version: i.Version, Files: i.Files, Status: i.Status}
	for _, f := range i.Folders {
		out.Folders = append(out.Folders, nativeremote.Folder{Path: f.Path, Name: f.Name, Trusted: f.Trusted})
	}
	return out
}

func gioRemoteFile(f RemoteFile) nativeremote.File {
	return nativeremote.File{Content: f.Content, Size: f.Size, Version: f.Version, Binary: f.Binary, ReadOnly: f.ReadOnly, Truncated: f.Truncated}
}

func (g gioRemote) MachineStatus() []remote.MachineStatus { return g.m.Status() }

func (g gioRemote) Open(machine string) (nativeremote.Info, error) {
	i, err := g.w.Open(machine)
	return gioRemoteInfo(i), err
}

func (g gioRemote) Info(machine string) (nativeremote.Info, error) {
	i, err := g.w.Info(machine)
	return gioRemoteInfo(i), err
}

func (g gioRemote) Disconnect(machine string) error          { return g.w.Disconnect(machine) }
func (g gioRemote) InstallSteps() remote.InstallInstructions { return g.w.InstallSteps() }
func (g gioRemote) Workflows(m, f string) (remoteproto.WorkflowList, error) {
	return g.w.Workflows(m, f)
}
func (g gioRemote) Runs(m, f string) ([]remoteproto.Run, error) { return g.w.Runs(m, f) }
func (g gioRemote) RunLog(m, f, run, step string, attempt int) (remoteproto.StepOutput, error) {
	return g.w.RunLog(m, f, run, step, attempt)
}
func (g gioRemote) StartRun(m, f, workflow, task, agent string) (remoteproto.Run, error) {
	return g.w.StartRun(m, f, workflow, task, agent)
}
func (g gioRemote) Retry(m, f, run string) (remoteproto.Run, error) { return g.w.Retry(m, f, run) }
func (g gioRemote) SendBack(m, f, run, step, note string) (remoteproto.Run, error) {
	return g.w.SendBack(m, f, run, step, note)
}
func (g gioRemote) Approve(m, f, run string) (remoteproto.Run, error) { return g.w.Approve(m, f, run) }
func (g gioRemote) StopRun(m, f, run string) (remoteproto.Run, error) { return g.w.StopRun(m, f, run) }
func (g gioRemote) Tasks(m, f string) ([]remoteproto.Task, error)     { return g.w.Tasks(m, f) }
func (g gioRemote) NewTask(m, f, description, agent string) (remoteproto.Task, error) {
	return g.w.NewTask(m, f, description, agent)
}
func (g gioRemote) StopTask(m, f, task string) error              { return g.w.StopTask(m, f, task) }
func (g gioRemote) Chats(m, f string) ([]remoteproto.Chat, error) { return g.w.Chats(m, f) }
func (g gioRemote) ChatEvents(m, f, chat string, after uint64) (remoteproto.ChatEvents, error) {
	return g.w.ChatEvents(m, f, chat, after)
}
func (g gioRemote) SendMessage(m, f, chat, text string) error {
	return g.w.SendMessage(m, f, chat, text)
}
func (g gioRemote) StopChat(m, f, chat string) error { return g.w.StopChat(m, f, chat) }
func (g gioRemote) Questions(m, f string) ([]remoteproto.Question, error) {
	return g.w.Questions(m, f)
}
func (g gioRemote) Allow(m, f, chat, request string) error { return g.w.Allow(m, f, chat, request) }
func (g gioRemote) Deny(m, f, chat, request string) error  { return g.w.Deny(m, f, chat, request) }

func (g gioRemote) ListDir(m, f, path string) (nativeremote.Listing, error) {
	l, err := g.w.ListDir(m, f, path)
	out := nativeremote.Listing{Truncated: l.Truncated}
	for _, e := range l.Entries {
		out.Entries = append(out.Entries, nativeremote.Entry{Name: e.Name, Kind: e.Kind, Size: e.Size})
	}
	return out, err
}

func (g gioRemote) StatFile(m, f, path string) (nativeremote.Stat, error) {
	st, err := g.w.StatFile(m, f, path)
	return nativeremote.Stat{Kind: st.Kind, Size: st.Size, Version: st.Version}, err
}

func (g gioRemote) ReadFile(m, f, path string) (nativeremote.File, error) {
	file, err := g.w.ReadFile(m, f, path)
	return gioRemoteFile(file), err
}

func (g gioRemote) WriteFile(m, f, path, content, expect string) (string, error) {
	s, err := g.w.WriteFile(m, f, path, content, expect)
	return s.Version, err
}

func (g gioRemote) GitStatus(m, f string) (remoteproto.GitStatus, error) { return g.w.GitStatus(m, f) }

func (g gioRemote) GitShow(m, f, path string) (nativeremote.File, error) {
	file, err := g.w.GitShow(m, f, path)
	return gioRemoteFile(file), err
}

func (g gioRemote) GitCommit(m, f, message string, paths []string) (string, error) {
	return g.w.GitCommit(m, f, message, paths)
}

func (g gioRemote) StartSearch(m, f, id string, o nativeremote.SearchOptions) error {
	return g.w.StartSearch(m, f, id, RemoteSearchOptions{Query: o.Query, Regex: o.Regex, CaseSensitive: o.CaseSensitive,
		WholeWord: o.WholeWord, Include: o.Include, Exclude: o.Exclude})
}

func (g gioRemote) CancelSearch(m string) error { return g.w.CancelSearch(m) }

func (g gioRemote) RunConfigs(m, f string) (nativeremote.RunConfigs, error) {
	rc, err := g.w.RunConfigs(m, f)
	out := nativeremote.RunConfigs{Error: rc.Error}
	for _, c := range rc.Configs {
		out.Configs = append(out.Configs, nativeremote.RunConfig{ID: c.ID, Name: c.Name, Type: c.Type, Detected: c.Detected, Debug: c.Debug, Why: c.Why})
	}
	return out, err
}

func gioRemoteLSPStatus(st RemoteLSPStatus) nativeremote.LSPStatus {
	return nativeremote.LSPStatus{Machine: st.Machine, Folder: st.Folder, Language: st.Language, State: st.State,
		Message: st.Message, Served: st.Served}
}

func gioRemoteLocations(l RemoteLocations) nativeremote.Locations {
	return nativeremote.Locations{Locations: l.Locations, Outside: l.Outside, Truncated: l.Truncated}
}

func (g gioRemote) LSPOpen(m, f, path, text string) (nativeremote.LSPStatus, error) {
	st, err := g.w.LSPOpen(m, f, path, text)
	return gioRemoteLSPStatus(st), err
}
func (g gioRemote) LSPChange(m, f, path, text string) error { return g.w.LSPChange(m, f, path, text) }
func (g gioRemote) LSPSaved(m, f, path string) error        { return g.w.LSPSaved(m, f, path) }
func (g gioRemote) LSPClose(m, f, path string) error        { return g.w.LSPClose(m, f, path) }
func (g gioRemote) LSPCompletion(m, f, path string, line, ch int) (lsp.CompletionList, error) {
	return g.w.LSPCompletion(m, f, path, line, ch)
}
func (g gioRemote) LSPHover(m, f, path string, line, ch int) (string, error) {
	return g.w.LSPHover(m, f, path, line, ch)
}
func (g gioRemote) LSPDefinition(m, f, path string, line, ch int) (nativeremote.Locations, error) {
	l, err := g.w.LSPDefinition(m, f, path, line, ch)
	return gioRemoteLocations(l), err
}
func (g gioRemote) LSPReferences(m, f, path string, line, ch int) (nativeremote.Locations, error) {
	l, err := g.w.LSPReferences(m, f, path, line, ch)
	return gioRemoteLocations(l), err
}
func (g gioRemote) LSPFormat(m, f, path string, tabSize int, insertSpaces bool) ([]lsp.TextEdit, error) {
	return g.w.LSPFormat(m, f, path, tabSize, insertSpaces)
}

var (
	_ nativeremote.Backend = gioRemote{}
)
