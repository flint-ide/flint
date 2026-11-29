package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"strings"
	"sync"

	"flint/internal/cli"
	"flint/internal/dap"
	"flint/internal/lsp"
	"flint/internal/redact"
	"flint/internal/remote"
	"flint/internal/remoteproto"
)

// Remote workspaces, stage (c) (docs/design/remote-workspaces-code.md):
// language servers and debugging on the machine. Each binding checks the
// machine against the settings, the folder against the daemon's hello and the
// path's shape, bounds its texts and builds its protocol params in Go. Nothing
// here starts a process: the bindings only send requests over the link, and
// the daemon runs the server or the adapter from its own settings, trust and
// run configurations (a debug start names a configuration by id). Every path
// that comes back is relative to the request's folder and becomes a
// flint-remote:// address of the request's own machine and folder, built
// here; it is only ever opened as a remote file tab. Logs say the method, the
// machine and the kind of result, never texts, paths, expressions or values.

// Frontend events.
const (
	// eventRemoteDiagnostics carries a RemoteDiagnostics.
	eventRemoteDiagnostics = "remote:diagnostics"
	// eventRemoteLSPStatus carries a RemoteLSPStatus.
	eventRemoteLSPStatus = "remote:lspStatus"
)

// RemoteDiagnostics are the diagnostics of an open remote document. They go
// to the frontend only: never to the local diagnostics or an agent's tools.
type RemoteDiagnostics struct {
	URI         string           `json:"uri"`
	Diagnostics []lsp.Diagnostic `json:"diagnostics"`
}

// RemoteLSPStatus is a remote language server's state for the status bar.
// Message is the remote's sentence, cleaned and prefixed by the machine.
type RemoteLSPStatus struct {
	Machine  string `json:"machine"`
	Folder   string `json:"folder"`
	Language string `json:"language"`
	State    string `json:"state"`
	Message  string `json:"message"`
	// Served (LSPOpen's result): the machine has a language server for the
	// file.
	Served bool `json:"served"`
}

// RemoteLocations are the results of a definition or references request:
// the ones inside the folder, as addresses, and how many the machine dropped
// because they were outside it.
type RemoteLocations struct {
	Locations []lsp.Location `json:"locations"`
	Outside   int            `json:"outside"`
	Truncated bool           `json:"truncated"`
}

// RemoteRunConfig is a run configuration of the machine.
type RemoteRunConfig struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Detected bool   `json:"detected"`
	// Debug is the adapter it is debugged with, "" when it cannot be (then
	// Why says why).
	Debug string `json:"debug"`
	Why   string `json:"why"`
}

// RemoteRunConfigs lists the folder's run configurations as the machine
// reads them.
type RemoteRunConfigs struct {
	Configs []RemoteRunConfig `json:"configs"`
	Error   string            `json:"error"`
}

// remoteDebug is a running remote debug session's machine and folder, so a
// later call cannot be pointed at another machine.
type remoteDebug struct {
	machine, folder string
	unregister      func()
}

// remoteDebugs keeps the sessions by the frontend's id.
type remoteDebugs struct {
	mu sync.Mutex
	m  map[string]*remoteDebug
}

func (r *remoteDebugs) get(id string) (*remoteDebug, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d, ok := r.m[id]
	return d, ok
}

func (r *remoteDebugs) put(id string, d *remoteDebug) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		r.m = map[string]*remoteDebug{}
	}
	if _, ok := r.m[id]; ok {
		return false
	}
	r.m[id] = d
	return true
}

func (r *remoteDebugs) drop(id string) {
	r.mu.Lock()
	d := r.m[id]
	delete(r.m, id)
	r.mu.Unlock()
	if d != nil && d.unregister != nil {
		d.unregister()
	}
}

// jsEscape is encodeURIComponent: everything but A-Z a-z 0-9 - _ . ! ~ * ' ( ).
func jsEscape(s string) string {
	const keep = "-_.!~*'()"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// remoteAddress is the flint-remote:// address of a file (lib/remoteUri.ts's
// remoteUri, which this must agree with): the folder and each element of the
// path percent-encoded. "" when an element is not valid.
func remoteAddress(machine, folder, rel string) string {
	if !remoteMachineID.MatchString(machine) || !strings.HasPrefix(folder, "/") || len(folder) > remoteproto.MaxPath || remoteproto.CheckPath(rel) != nil {
		return ""
	}
	p := ""
	if rel != "" {
		parts := strings.Split(rel, "/")
		for i := range parts {
			parts[i] = jsEscape(parts[i])
		}
		p = "/" + strings.Join(parts, "/")
	}
	return remoteScheme + "//" + machine + "/" + jsEscape(folder) + p
}

// parseRemoteAddress is the address a canonical flint-remote:// URI names;
// ok is false for anything else.
func parseRemoteAddress(uri string) (machine, folder, rel string, ok bool) {
	rest, found := strings.CutPrefix(uri, remoteScheme+"//")
	if !found {
		return "", "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return "", "", "", false
	}
	machine = parts[0]
	f, err := url.PathUnescape(parts[1])
	if err != nil {
		return "", "", "", false
	}
	var elems []string
	for _, e := range parts[2:] {
		d, err := url.PathUnescape(e)
		if err != nil {
			return "", "", "", false
		}
		elems = append(elems, d)
	}
	rel = strings.Join(elems, "/")
	if remoteAddress(machine, f, rel) != uri {
		return "", "", "", false
	}
	return machine, f, rel, true
}

// codeLink checks the machine, the folder and that the daemon serves the
// stage (c) half (debug: debugging, else language servers); it returns the
// link and the machine's name.
func (w *RemoteWorkspaceAPI) codeLink(machine, folder string, debug bool) (*remote.DaemonLink, string, error) {
	l, m, err := w.link(machine)
	if err != nil {
		return nil, "", err
	}
	name := cli.Clean(machineName(m))
	h, ok := l.Hello()
	if !ok {
		return nil, name, fmt.Errorf("%s%w: %s is not connected", remoteNotConnectedPrefix, remote.ErrNotConnected, name)
	}
	if (debug && !h.HasDebug()) || (!debug && !h.HasLanguages()) {
		return nil, name, fmt.Errorf("%sFlint on %s is too old for language servers and debugging: update it", remoteTooOldPrefix, name)
	}
	if folder != "" && !hasRemoteFolder(h, folder) {
		return nil, name, errors.New("that folder is not one of the folders Flint on the machine serves")
	}
	return l, name, nil
}

// codeCall runs one stage (c) method and maps its failure to the sentence the
// UI shows.
func (w *RemoteWorkspaceAPI) codeCall(l *remote.DaemonLink, machine, name, method string, params, result any) error {
	ctx, cancel := context.WithCancel(w.app.quitContextOrBackground())
	defer cancel()
	err := l.CodeRequest(ctx, method, params, result)
	kind := "ok"
	var ref *remoteproto.Refusal
	switch {
	case errors.As(err, &ref) && ref.Code == remoteproto.CodeRefused:
		// The remote's reason (Restricted Mode, an unknown configuration), said
		// as the machine's: cleaned, bounded, and prefixed by its name.
		err, kind = errors.New(remoteRefusedPrefix+onMachine(name, ref.Message)), "refused"
	case err != nil:
		err, kind = w.fileError(name, err)
	}
	slog.Info("remote code", "machine", machine, "method", method, "result", kind)
	return err
}

// codeText is the remote's sentence after "On <machine>:", cleaned.
func onMachine(name, text string) string {
	return "On " + name + ": " + cli.Clean(redact.String(text))
}

// LSPOpen opens a document of the folder on the machine's language server,
// with its current text, and reports whether the machine serves the file and
// the server's state.
func (w *RemoteWorkspaceAPI) LSPOpen(machine, folder, rel, text string) (RemoteLSPStatus, error) {
	p := remoteproto.DocText{Folder: folder, Path: rel, Text: text}
	if err := p.Check(); err != nil {
		return RemoteLSPStatus{}, fmt.Errorf("invalid document: %w", err)
	}
	l, name, err := w.codeLink(machine, folder, false)
	if err != nil {
		return RemoteLSPStatus{}, err
	}
	var res remoteproto.OpenResult
	if err := w.codeCall(l, machine, name, remoteproto.MethodLSPOpen, p, &res); err != nil {
		return RemoteLSPStatus{}, err
	}
	if res.Check() != nil {
		return RemoteLSPStatus{}, w.notUnderstood(machine, remoteproto.MethodLSPOpen)
	}
	return w.statusOf(machine, name, folder, res.Status, res.Served), nil
}

func (w *RemoteWorkspaceAPI) statusOf(machine, name, folder string, st remoteproto.LSPStatus, served bool) RemoteLSPStatus {
	out := RemoteLSPStatus{Machine: machine, Folder: folder, Language: st.Language, State: st.State, Served: served}
	if st.Message != "" {
		out.Message = onMachine(name, st.Message)
	}
	return out
}

// LSPChange sends the document's full text to the machine's server.
func (w *RemoteWorkspaceAPI) LSPChange(machine, folder, rel, text string) error {
	p := remoteproto.DocText{Folder: folder, Path: rel, Text: text}
	if err := p.Check(); err != nil {
		return fmt.Errorf("invalid document: %w", err)
	}
	l, name, err := w.codeLink(machine, folder, false)
	if err != nil {
		return err
	}
	return w.codeCall(l, machine, name, remoteproto.MethodLSPChange, p, &struct{}{})
}

// LSPSaved tells the machine's server the document was saved.
func (w *RemoteWorkspaceAPI) LSPSaved(machine, folder, rel string) error {
	return w.docCall(machine, folder, rel, remoteproto.MethodLSPSaved)
}

// LSPClose closes the document on the machine's server.
func (w *RemoteWorkspaceAPI) LSPClose(machine, folder, rel string) error {
	return w.docCall(machine, folder, rel, remoteproto.MethodLSPClose)
}

func (w *RemoteWorkspaceAPI) docCall(machine, folder, rel, method string) error {
	p := remoteproto.DocRef{Folder: folder, Path: rel}
	if err := p.Check(); err != nil {
		return fmt.Errorf("invalid document: %w", err)
	}
	l, name, err := w.codeLink(machine, folder, false)
	if err != nil {
		return err
	}
	return w.codeCall(l, machine, name, method, p, &struct{}{})
}

func (w *RemoteWorkspaceAPI) positionCall(machine, folder, rel string, line, character int, method string, result any) (*remote.DaemonLink, string, error) {
	p := remoteproto.DocPos{Folder: folder, Path: rel, Line: line, Character: character}
	if err := p.Check(); err != nil {
		return nil, "", fmt.Errorf("invalid position: %w", err)
	}
	l, name, err := w.codeLink(machine, folder, false)
	if err != nil {
		return nil, "", err
	}
	return l, name, w.codeCall(l, machine, name, method, p, result)
}

// LSPCompletion returns the machine's completion items at a position.
func (w *RemoteWorkspaceAPI) LSPCompletion(machine, folder, rel string, line, character int) (lsp.CompletionList, error) {
	var res remoteproto.CompletionResult
	if _, _, err := w.positionCall(machine, folder, rel, line, character, remoteproto.MethodLSPCompletion, &res); err != nil {
		return lsp.CompletionList{Items: []lsp.CompletionItem{}}, err
	}
	if res.Check() != nil {
		return lsp.CompletionList{Items: []lsp.CompletionItem{}}, w.notUnderstood(machine, remoteproto.MethodLSPCompletion)
	}
	out := lsp.CompletionList{Incomplete: res.Incomplete, Items: make([]lsp.CompletionItem, 0, len(res.Items))}
	for _, it := range res.Items {
		item := lsp.CompletionItem{
			Label: it.Label, Kind: it.Kind, Detail: it.Detail, Documentation: it.Documentation,
			InsertText: it.InsertText, FilterText: it.FilterText, SortText: it.SortText,
		}
		if it.Edit != nil {
			item.Edit = &lsp.TextEdit{Range: localRange(it.Edit.Range), NewText: it.Edit.NewText}
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// LSPHover returns the machine's hover text at a position (plain text).
func (w *RemoteWorkspaceAPI) LSPHover(machine, folder, rel string, line, character int) (string, error) {
	var res remoteproto.HoverResult
	if _, _, err := w.positionCall(machine, folder, rel, line, character, remoteproto.MethodLSPHover, &res); err != nil {
		return "", err
	}
	if res.Check() != nil {
		return "", w.notUnderstood(machine, remoteproto.MethodLSPHover)
	}
	return res.Text, nil
}

// LSPDefinition returns where the symbol at a position is defined, inside the
// folder.
func (w *RemoteWorkspaceAPI) LSPDefinition(machine, folder, rel string, line, character int) (RemoteLocations, error) {
	return w.locations(machine, folder, rel, line, character, remoteproto.MethodLSPDefinition)
}

// LSPReferences returns the usages of the symbol at a position, inside the
// folder.
func (w *RemoteWorkspaceAPI) LSPReferences(machine, folder, rel string, line, character int) (RemoteLocations, error) {
	return w.locations(machine, folder, rel, line, character, remoteproto.MethodLSPReferences)
}

func (w *RemoteWorkspaceAPI) locations(machine, folder, rel string, line, character int, method string) (RemoteLocations, error) {
	var res remoteproto.LocationsResult
	if _, _, err := w.positionCall(machine, folder, rel, line, character, method, &res); err != nil {
		return RemoteLocations{Locations: []lsp.Location{}}, err
	}
	if res.Check() != nil {
		return RemoteLocations{Locations: []lsp.Location{}}, w.notUnderstood(machine, method)
	}
	out := RemoteLocations{Locations: make([]lsp.Location, 0, len(res.Locations)), Outside: res.Outside, Truncated: res.Truncated}
	for _, l := range res.Locations {
		addr := remoteAddress(machine, folder, l.Path)
		if addr == "" {
			out.Outside++
			continue
		}
		out.Locations = append(out.Locations, lsp.Location{Path: addr, Range: localRange(l.Range), Preview: l.Preview})
	}
	return out, nil
}

// LSPFormat returns the edits that format the document on the machine.
func (w *RemoteWorkspaceAPI) LSPFormat(machine, folder, rel string, tabSize int, insertSpaces bool) ([]lsp.TextEdit, error) {
	p := remoteproto.FormatParams{Folder: folder, Path: rel, TabSize: tabSize, InsertSpaces: insertSpaces}
	if err := p.Check(); err != nil {
		return []lsp.TextEdit{}, fmt.Errorf("invalid request: %w", err)
	}
	l, name, err := w.codeLink(machine, folder, false)
	if err != nil {
		return []lsp.TextEdit{}, err
	}
	var res remoteproto.FormatResult
	if err := w.codeCall(l, machine, name, remoteproto.MethodLSPFormat, p, &res); err != nil {
		return []lsp.TextEdit{}, err
	}
	if res.Check() != nil {
		return []lsp.TextEdit{}, w.notUnderstood(machine, remoteproto.MethodLSPFormat)
	}
	out := make([]lsp.TextEdit, 0, len(res.Edits))
	for _, e := range res.Edits {
		out = append(out, lsp.TextEdit{Range: localRange(e.Range), NewText: e.NewText})
	}
	return out, nil
}

func localRange(r remoteproto.LSPRange) lsp.Range {
	return lsp.Range{
		Start: lsp.Position{Line: r.Start.Line, Character: r.Start.Character},
		End:   lsp.Position{Line: r.End.Line, Character: r.End.Character},
	}
}

// remoteLanguageEvent turns a machine's language server notification into a
// frontend event. Diagnostics go to the remote tabs only (never to the local
// diagnostics, the Problems panel or an agent's tools); a status carries the
// remote's sentence prefixed by the machine.
func (a *App) remoteLanguageEvent(machine string, ev remote.LanguageEvent) {
	name := machine
	if a.remote != nil {
		for _, m := range a.remote.Machines() {
			if m.ID == machine {
				name = cli.Clean(machineName(m))
			}
		}
	}
	switch {
	case ev.Diagnostics != nil:
		n := ev.Diagnostics
		uri := remoteAddress(machine, n.Folder, n.Path)
		if uri == "" {
			return
		}
		out := RemoteDiagnostics{URI: uri, Diagnostics: make([]lsp.Diagnostic, 0, len(n.Diagnostics))}
		for _, d := range n.Diagnostics {
			out.Diagnostics = append(out.Diagnostics, lsp.Diagnostic{Range: localRange(d.Range), Severity: d.Severity, Message: d.Message, Source: d.Source})
		}
		a.emit(eventRemoteDiagnostics, out)
	case ev.Status != nil:
		n := ev.Status
		st := RemoteLSPStatus{Machine: machine, Folder: n.Folder, Language: n.Language, State: n.State}
		if n.Message != "" {
			st.Message = onMachine(name, n.Message)
		}
		a.emit(eventRemoteLSPStatus, st)
	case ev.Disconnected:
		a.emit(eventRemoteLSPStatus, RemoteLSPStatus{Machine: machine, State: remoteproto.StateDisconnected, Message: "Disconnected from " + name})
	}
}

// RunConfigs lists the folder's run configurations as the machine reads
// them, with the adapter each is debugged with.
func (w *RemoteWorkspaceAPI) RunConfigs(machine, folder string) (RemoteRunConfigs, error) {
	l, name, err := w.codeLink(machine, folder, true)
	if err != nil {
		return RemoteRunConfigs{Configs: []RemoteRunConfig{}}, err
	}
	var res remoteproto.RunConfigsResult
	if err := w.codeCall(l, machine, name, remoteproto.MethodRunConfigs, remoteproto.DocRef{Folder: folder}, &res); err != nil {
		return RemoteRunConfigs{Configs: []RemoteRunConfig{}}, err
	}
	if res.Check() != nil {
		return RemoteRunConfigs{Configs: []RemoteRunConfig{}}, w.notUnderstood(machine, remoteproto.MethodRunConfigs)
	}
	out := RemoteRunConfigs{Configs: make([]RemoteRunConfig, 0, len(res.Configs)), Error: res.Error}
	for _, c := range res.Configs {
		out.Configs = append(out.Configs, RemoteRunConfig{ID: c.ID, Name: c.Name, Type: c.Type, Detected: c.Detected, Debug: c.Debug, Why: c.Why})
	}
	return out, nil
}

// remoteDebugText is what the daemon's last words of a session say.
func remoteEndedText(name, reason string) string {
	switch reason {
	case "":
		return ""
	case remote.ReasonDropped:
		return "Ended: the connection to " + name + " dropped, so Flint stopped the program there"
	case remote.ReasonClosed:
		return "Ended: the connection to " + name + " was closed, so Flint stopped the program there"
	case remote.ReasonFlood:
		return "Ended: the debug adapter on " + name + " sent too many events"
	}
	return "Ended: " + onMachine(name, reason)
}

// DebugStart debugs a run configuration of the machine's folder, by id, under
// the frontend's session id. Breakpoints are keyed by flint-remote:// address:
// only those of this machine and folder are sent, as relative paths. It returns
// once the program runs; the machine refuses it in Restricted Mode with its own
// sentence.
func (w *RemoteWorkspaceAPI) DebugStart(id, machine, folder, configID string, breakpoints Breakpoints) error {
	if !remoteproto.ValidID(id) {
		return errors.New("invalid debug session id")
	}
	if configID == "" || len(configID) > 200 {
		return errors.New("invalid run configuration")
	}
	if w.app.debugEvents == nil {
		return errors.New("debugging is not available")
	}
	bps := remoteBreakpoints(breakpoints, machine, folder)
	p := remoteproto.DebugStartParams{Folder: folder, Session: id, Config: configID, Breakpoints: bps}
	if err := p.Check(); err != nil {
		return fmt.Errorf("invalid debug start: %w", err)
	}
	l, name, err := w.codeLink(machine, folder, true)
	if err != nil {
		return err
	}
	st := &remoteDebug{machine: machine, folder: folder}
	if !w.debugs.put(id, st) {
		return errors.New("that debug session exists already")
	}
	unreg, err := l.RegisterDebug(id, func(ev remoteproto.DebugEvent) { w.debugEvent(id, name, ev) })
	if err != nil {
		w.debugs.drop(id)
		return err
	}
	st.unregister = unreg
	w.app.debugEvents.output(id, "console", "Starting on "+name+"…\n")
	var res remoteproto.DebugStartResult
	if err := w.codeCall(l, machine, name, remoteproto.MethodDapStart, p, &res); err != nil {
		w.debugs.drop(id)
		w.app.debugEvents.finish(id)
		return err
	}
	if res.Check() != nil {
		w.debugs.drop(id)
		w.app.debugEvents.finish(id)
		return w.notUnderstood(machine, remoteproto.MethodDapStart)
	}
	return nil
}

// remoteBreakpoints are the breakpoints of one machine's folder, by path
// relative to it: those keyed by another machine's or folder's address, by a
// local path or by an address that is not canonical are ignored, so a remote
// session never gets a breakpoint of anything else.
func remoteBreakpoints(breakpoints Breakpoints, machine, folder string) map[string][]remoteproto.BreakpointLine {
	out := map[string][]remoteproto.BreakpointLine{}
	for addr, list := range breakpoints {
		m, f, rel, ok := parseRemoteAddress(addr)
		if !ok || m != machine || f != folder || rel == "" {
			continue
		}
		for _, b := range list {
			out[rel] = append(out[rel], remoteproto.BreakpointLine{Line: b.Line})
		}
	}
	return out
}

// debugEvent turns the machine's event into the debug:event the local
// debugger emits (debugEvents), so output merging and ordering are the local
// ones. It runs on the link's reading goroutine.
func (w *RemoteWorkspaceAPI) debugEvent(id, name string, ev remoteproto.DebugEvent) {
	de := w.app.debugEvents
	switch ev.Name {
	case remoteproto.EventEnded:
		var b remoteproto.EndedBody
		_ = json.Unmarshal(ev.Body, &b)
		if text := remoteEndedText(name, b.Reason); text != "" {
			de.output(id, "important", text+"\n")
		}
		w.debugs.drop(id)
		de.Ended(id)
	case remoteproto.EventTerminated:
		de.Event(id, dap.Event{Name: ev.Name})
	default:
		de.Event(id, dap.Event{Name: ev.Name, Body: ev.Body})
	}
}

// debugOf checks that id is one of this API's remote sessions and returns its
// link: a call cannot be pointed at another machine.
func (w *RemoteWorkspaceAPI) debugOf(id string) (*remote.DaemonLink, *remoteDebug, string, error) {
	if !remoteproto.ValidID(id) {
		return nil, nil, "", errors.New("invalid debug session id")
	}
	st, ok := w.debugs.get(id)
	if !ok {
		return nil, nil, "", dap.ErrNoSession
	}
	l, name, err := w.codeLink(st.machine, st.folder, true)
	return l, st, name, err
}

// DebugStop ends a remote debug session and its program.
func (w *RemoteWorkspaceAPI) DebugStop(id string) error {
	l, st, name, err := w.debugOf(id)
	if err != nil {
		if errors.Is(err, dap.ErrNoSession) {
			return nil
		}
		return err
	}
	return w.codeCall(l, st.machine, name, remoteproto.MethodDapStop, remoteproto.SessionParams{Session: id}, &struct{}{})
}

// DebugSetBreakpoints replaces the breakpoints of one remote file in a running
// remote session.
func (w *RemoteWorkspaceAPI) DebugSetBreakpoints(id, uri string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	l, st, name, err := w.debugOf(id)
	if err != nil {
		return nil, err
	}
	m, f, rel, ok := parseRemoteAddress(uri)
	if !ok || m != st.machine || f != st.folder || rel == "" {
		return nil, errors.New("that file is not in this debug session's folder")
	}
	lines := make([]remoteproto.BreakpointLine, 0, len(bps))
	for _, b := range bps {
		lines = append(lines, remoteproto.BreakpointLine{Line: b.Line})
	}
	p := remoteproto.BreakpointsParams{Session: id, Folder: f, Path: rel, Breakpoints: lines}
	if err := p.Check(); err != nil {
		return nil, fmt.Errorf("invalid breakpoints: %w", err)
	}
	var res remoteproto.BreakpointsResult
	if err := w.codeCall(l, st.machine, name, remoteproto.MethodDapBreakpoint, p, &res); err != nil {
		return nil, err
	}
	if res.Check() != nil {
		return nil, w.notUnderstood(st.machine, remoteproto.MethodDapBreakpoint)
	}
	out := make([]dap.Breakpoint, 0, len(res.Breakpoints))
	for _, b := range res.Breakpoints {
		out = append(out, dap.Breakpoint{ID: b.ID, Verified: b.Verified, Line: b.Line, Message: b.Message})
	}
	return out, nil
}

// DebugStep runs one of continue, next, stepIn, stepOut or pause.
func (w *RemoteWorkspaceAPI) DebugStep(id, action string, thread int) error {
	p := remoteproto.StepParams{Session: id, Action: action, Thread: thread}
	if err := p.Check(); err != nil {
		return fmt.Errorf("invalid step: %w", err)
	}
	l, st, name, err := w.debugOf(id)
	if err != nil {
		return err
	}
	return w.codeCall(l, st.machine, name, remoteproto.MethodDapStep, p, &struct{}{})
}

// DebugThreads lists the program's threads.
func (w *RemoteWorkspaceAPI) DebugThreads(id string) ([]dap.Thread, error) {
	l, st, name, err := w.debugOf(id)
	if err != nil {
		return nil, err
	}
	var res remoteproto.ThreadsResult
	if err := w.codeCall(l, st.machine, name, remoteproto.MethodDapThreads, remoteproto.SessionParams{Session: id}, &res); err != nil {
		return nil, err
	}
	if res.Check() != nil {
		return nil, w.notUnderstood(st.machine, remoteproto.MethodDapThreads)
	}
	out := make([]dap.Thread, 0, len(res.Threads))
	for _, t := range res.Threads {
		out = append(out, dap.Thread{ID: t.ID, Name: t.Name})
	}
	return out, nil
}

// DebugStack returns the innermost frames of a thread. A frame in a file of
// the folder has its flint-remote:// address; one outside the folder (the
// runtime, a library) has a name and a line and no source.
func (w *RemoteWorkspaceAPI) DebugStack(id string, thread int) ([]dap.StackFrame, error) {
	p := remoteproto.ThreadParams{Session: id, Thread: thread}
	if err := p.Check(); err != nil {
		return nil, fmt.Errorf("invalid request: %w", err)
	}
	l, st, name, err := w.debugOf(id)
	if err != nil {
		return nil, err
	}
	var res remoteproto.StackResult
	if err := w.codeCall(l, st.machine, name, remoteproto.MethodDapStack, p, &res); err != nil {
		return nil, err
	}
	if res.Check() != nil {
		return nil, w.notUnderstood(st.machine, remoteproto.MethodDapStack)
	}
	out := make([]dap.StackFrame, 0, len(res.Frames))
	for _, f := range res.Frames {
		fr := dap.StackFrame{ID: f.ID, Name: f.Name, Line: f.Line, Column: f.Column}
		if f.Path != "" {
			if addr := remoteAddress(st.machine, st.folder, f.Path); addr != "" {
				fr.Source = &dap.Source{Name: path.Base(f.Path), Path: addr}
			}
		}
		out = append(out, fr)
	}
	return out, nil
}

// DebugScopes lists a frame's scopes.
func (w *RemoteWorkspaceAPI) DebugScopes(id string, frame int) ([]dap.Scope, error) {
	p := remoteproto.FrameParams{Session: id, Frame: frame}
	if err := p.Check(); err != nil {
		return nil, fmt.Errorf("invalid request: %w", err)
	}
	l, st, name, err := w.debugOf(id)
	if err != nil {
		return nil, err
	}
	var res remoteproto.ScopesResult
	if err := w.codeCall(l, st.machine, name, remoteproto.MethodDapScopes, p, &res); err != nil {
		return nil, err
	}
	if res.Check() != nil {
		return nil, w.notUnderstood(st.machine, remoteproto.MethodDapScopes)
	}
	out := make([]dap.Scope, 0, len(res.Scopes))
	for _, s := range res.Scopes {
		out = append(out, dap.Scope{Name: s.Name, VariablesReference: s.Ref, Expensive: s.Expensive})
	}
	return out, nil
}

// DebugVariables lists the children of a scope or variable.
func (w *RemoteWorkspaceAPI) DebugVariables(id string, ref int) ([]dap.Variable, error) {
	p := remoteproto.RefParams{Session: id, Ref: ref}
	if err := p.Check(); err != nil {
		return nil, fmt.Errorf("invalid request: %w", err)
	}
	l, st, name, err := w.debugOf(id)
	if err != nil {
		return nil, err
	}
	var res remoteproto.VariablesResult
	if err := w.codeCall(l, st.machine, name, remoteproto.MethodDapVariables, p, &res); err != nil {
		return nil, err
	}
	if res.Check() != nil {
		return nil, w.notUnderstood(st.machine, remoteproto.MethodDapVariables)
	}
	out := make([]dap.Variable, 0, len(res.Variables))
	for _, v := range res.Variables {
		out = append(out, dap.Variable{Name: v.Name, Value: v.Value, Type: v.Type, EvaluateName: v.EvaluateName, VariablesReference: v.Ref})
	}
	return out, nil
}

// DebugEvaluate evaluates an expression in the program on the machine, in a
// frame (-1: no frame). That is what the debugger is for: it needs a debug
// session, which needs a folder trusted on the machine.
func (w *RemoteWorkspaceAPI) DebugEvaluate(id, expr string, frame int) (dap.EvaluateResult, error) {
	p := remoteproto.EvaluateParams{Session: id, Expression: expr, Frame: frame}
	if err := p.Check(); err != nil {
		return dap.EvaluateResult{}, fmt.Errorf("invalid expression: %w", err)
	}
	l, st, name, err := w.debugOf(id)
	if err != nil {
		return dap.EvaluateResult{}, err
	}
	var res remoteproto.EvaluateResult
	if err := w.codeCall(l, st.machine, name, remoteproto.MethodDapEvaluate, p, &res); err != nil {
		return dap.EvaluateResult{}, err
	}
	if res.Check() != nil {
		return dap.EvaluateResult{}, w.notUnderstood(st.machine, remoteproto.MethodDapEvaluate)
	}
	return dap.EvaluateResult{Result: res.Result, Type: res.Type, VariablesReference: res.Ref}, nil
}

// DebugExceptionInfo describes the exception a thread stopped on.
func (w *RemoteWorkspaceAPI) DebugExceptionInfo(id string, thread int) (dap.ExceptionInfo, error) {
	p := remoteproto.ThreadParams{Session: id, Thread: thread}
	if err := p.Check(); err != nil {
		return dap.ExceptionInfo{}, fmt.Errorf("invalid request: %w", err)
	}
	l, st, name, err := w.debugOf(id)
	if err != nil {
		return dap.ExceptionInfo{}, err
	}
	var res remoteproto.ExceptionResult
	if err := w.codeCall(l, st.machine, name, remoteproto.MethodDapException, p, &res); err != nil {
		return dap.ExceptionInfo{}, err
	}
	if res.Check() != nil {
		return dap.ExceptionInfo{}, w.notUnderstood(st.machine, remoteproto.MethodDapException)
	}
	return dap.ExceptionInfo{ExceptionID: res.ExceptionID, Description: res.Description, BreakMode: res.BreakMode}, nil
}
