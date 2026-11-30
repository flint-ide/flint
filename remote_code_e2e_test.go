//go:build headless

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"flint/internal/cli"
	"flint/internal/dap"
	"flint/internal/lsp"
	"flint/internal/remoteproto"
	"flint/internal/runconfig"
	"flint/internal/settings"
)

// Stage (c) end to end (docs/design/remote-workspaces-code.md, "Tests"): the
// real daemon side with remotecode, a fake ssh that runs this test binary as
// the bridge, the real DaemonLink and RemoteWorkspaceAPI, and a fake language
// server and debug adapter (internal/remotecode/codetest) on the remote side.
// The daemon refuses a bridge run as root, so a root test process runs the
// same test as an unprivileged user (unprivileged).

type codeRig struct {
	*remoteRig
	folder string
	log    string
	mu     sync.Mutex
	diags  []RemoteDiagnostics
	status []RemoteLSPStatus
	debug  []DebugEvent
}

// fakeProgram writes a script that runs this test binary as the fake named by
// env, and returns its path.
func fakeProgram(t *testing.T, dir, name, env string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexec env "+env+" "+exe+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func newCodeRig(t *testing.T, trusted bool) *codeRig {
	t.Helper()
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(p, text string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(folder, "a.fk"), "first line of a\nsecond\n")
	write(filepath.Join(folder, "app.py"), "x = 1\ny = 2\nprint(x + y)\n")
	write(filepath.Join(folder, ".git", "config"), "[core]\n")
	write(filepath.Join(outside, "secret.txt"), "SECRET-OUTSIDE\n")
	if err := os.Symlink(outside, filepath.Join(folder, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := runconfig.Save(folder, []runconfig.Config{{Name: "app", Type: runconfig.TypePython, Program: "app.py"}}); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "fake.log")
	t.Setenv("FLINT_FAKE_LOG", log)
	t.Setenv("FLINT_FAKE_FOLDER", folder)
	server := fakeProgram(t, bin, "server", "FLINT_FAKE_LSP=1")
	python := fakeProgram(t, bin, "python", "FLINT_FAKE_DAP=1")
	lsp.SetCustomLanguages([]lsp.CustomLanguage{{Language: "fake", Label: "Fake", Extensions: []string{".fk"}, Command: []string{server}}})
	t.Cleanup(func() { lsp.SetCustomLanguages(nil) })

	daemon := &App{ctx: context.Background(), roots: []string{folder}, settings: settings.Default()}
	daemon.settings.Debug.Python = python
	if trusted {
		daemon.state.TrustedFolders = []string{folder}
	}
	reg, err := cli.NewRegistry(nil)
	if err != nil {
		t.Fatal(err)
	}
	rig := newRemoteRig(t, daemon, reg, true, sshTree{})
	rig.desk.debugEvents = newDebugEvents(rig.desk)
	r := &codeRig{remoteRig: rig, folder: folder, log: log}
	hook := rig.desk.emitHook
	rig.desk.emitHook = func(name string, data ...any) {
		r.mu.Lock()
		switch name {
		case eventRemoteDiagnostics:
			r.diags = append(r.diags, data[0].(RemoteDiagnostics))
		case eventRemoteLSPStatus:
			r.status = append(r.status, data[0].(RemoteLSPStatus))
		case eventDebug:
			r.debug = append(r.debug, data[0].(DebugEvent))
		}
		r.mu.Unlock()
		hook(name, data...)
	}
	return r
}

func (r *codeRig) logLines() []string {
	b, _ := os.ReadFile(r.log)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (r *codeRig) started(prefix string) []int {
	var out []int
	for _, l := range r.logLines() {
		if rest, ok := strings.CutPrefix(l, prefix+" "); ok {
			if n, err := strconv.Atoi(rest); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

func (r *codeRig) gone(what string, pids []int) {
	r.t.Helper()
	if len(pids) == 0 {
		r.t.Fatalf("no %s was started", what)
	}
	untilT(r.t, what+" to be gone", func() bool {
		for _, p := range pids {
			if syscall.Kill(p, 0) == nil {
				if b, err := os.ReadFile("/proc/" + strconv.Itoa(p) + "/stat"); err == nil && strings.Contains(string(b), ") Z ") {
					continue // exited, not yet reaped
				}
				return false
			}
		}
		return true
	})
}

func (r *codeRig) events(id, name string) []DebugEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []DebugEvent
	for _, ev := range r.debug {
		if ev.ID == id && ev.Name == name {
			out = append(out, ev)
		}
	}
	return out
}

func (r *codeRig) waitDebug(id, name string) DebugEvent {
	r.t.Helper()
	var ev DebugEvent
	untilT(r.t, "the "+name+" event of "+id, func() bool {
		evs := r.events(id, name)
		if len(evs) == 0 {
			return false
		}
		ev = evs[0]
		return true
	})
	return ev
}

func (r *codeRig) output(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	for _, ev := range r.debug {
		if ev.ID == id && ev.Name == "output" {
			var o dap.OutputEvent
			_ = json.Unmarshal(ev.Body, &o)
			b.WriteString(o.Output)
		}
	}
	return b.String()
}

func TestRemoteCodeLanguageServer(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	r := newCodeRig(t, true)
	info, err := r.api.Open("box")
	if err != nil || !info.Languages || !info.Debug || !info.Files {
		t.Fatalf("Open = %+v, %v", info, err)
	}
	addr := remoteAddress("box", r.folder, "a.fk")
	st, err := r.api.LSPOpen("box", r.folder, "a.fk", "first line of a\nsecond\n")
	if err != nil || !st.Served || st.Language != "fake" {
		t.Fatalf("LSPOpen = %+v, %v", st, err)
	}
	comp, err := r.api.LSPCompletion("box", r.folder, "a.fk", 0, 1)
	if err != nil || len(comp.Items) != 3 || comp.Items[0].Label != "item0" {
		t.Fatalf("completion = %+v, %v", comp, err)
	}
	if h, err := r.api.LSPHover("box", r.folder, "a.fk", 0, 1); err != nil || h != "hhhhh" {
		t.Fatalf("hover = %q, %v", h, err)
	}
	for name, call := range map[string]func() (RemoteLocations, error){
		"definition": func() (RemoteLocations, error) { return r.api.LSPDefinition("box", r.folder, "a.fk", 0, 1) },
		"references": func() (RemoteLocations, error) { return r.api.LSPReferences("box", r.folder, "a.fk", 0, 1) },
	} {
		res, err := call()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// The fake answers with six; the folder's own file comes back as an
		// address of this machine and folder, the rest is dropped and counted.
		if len(res.Locations) != 1 || res.Locations[0].Path != addr || res.Outside != 4 {
			t.Errorf("%s = %+v, want one location at %s and 4 outside", name, res, addr)
		}
		if m, f, rel, ok := parseRemoteAddress(res.Locations[0].Path); !ok || m != "box" || f != r.folder || rel != "a.fk" {
			t.Errorf("%s: %q is not this folder's address", name, res.Locations[0].Path)
		}
		if res.Locations[0].Preview != "first line of a" {
			t.Errorf("%s: preview %q", name, res.Locations[0].Preview)
		}
	}
	edits, err := r.api.LSPFormat("box", r.folder, "a.fk", 4, false)
	if err != nil || len(edits) != 1 || edits[0].NewText != "x" {
		t.Fatalf("format = %+v, %v", edits, err)
	}
	untilT(t, "diagnostics", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.diags) > 0
	})
	r.mu.Lock()
	for _, d := range r.diags {
		if d.URI != addr {
			t.Errorf("diagnostics for %s: only the open document's reach the desktop", d.URI)
		}
	}
	r.mu.Unlock()
	if err := r.api.LSPChange("box", r.folder, "a.fk", "changed\n"); err != nil {
		t.Errorf("LSPChange = %v", err)
	}
	if err := r.api.LSPSaved("box", r.folder, "a.fk"); err != nil {
		t.Errorf("LSPSaved = %v", err)
	}
	// A hostile request is refused by the daemon too, not only by the binding.
	if _, err := r.api.LSPHover("box", r.folder, "b.fk", 0, 0); err == nil {
		t.Error("hover of a document that is not open")
	}
	if _, err := r.api.LSPOpen("box", "/etc", "passwd", "x"); err == nil {
		t.Error("a folder that is not the daemon's")
	}

	// Nothing ran on this computer's side of the link.
	if r.desk.lsp != nil || r.desk.debugs != nil {
		t.Error("the desktop App started a local language server or debug manager")
	}
	pids := r.started("lsp start")
	if len(pids) != 1 {
		t.Fatalf("language servers started: %v", pids)
	}
	if err := r.api.Disconnect("box"); err != nil {
		t.Fatal(err)
	}
	r.gone("language server", pids)
}

func TestRemoteCodeRestrictedFolderStartsNothing(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	r := newCodeRig(t, false)
	info, err := r.api.Open("box")
	if err != nil || info.Folders[0].Trusted {
		t.Fatalf("Open = %+v, %v", info, err)
	}
	st, err := r.api.LSPOpen("box", r.folder, "a.fk", "x")
	if err != nil || !st.Served {
		t.Fatalf("LSPOpen = %+v, %v", st, err)
	}
	// The custom server runs the folder's code only where the machine trusts it: the status says so, with the remote's own sentence.
	untilT(t, "the Restricted Mode status", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, s := range r.status {
			if s.State == remoteproto.StateRestricted && strings.HasPrefix(s.Message, "On Build box: Restricted Mode") {
				return true
			}
		}
		return false
	})
	if len(r.started("lsp start")) != 0 {
		t.Error("a language server started in an untrusted folder")
	}

	cfgs, err := r.api.RunConfigs("box", r.folder)
	if err != nil || len(cfgs.Configs) == 0 {
		t.Fatalf("RunConfigs = %+v, %v", cfgs, err)
	}
	var id string
	for _, c := range cfgs.Configs {
		if c.Name == "app" {
			id = c.ID
			if c.Debug != "debugpy" || c.Detected {
				t.Errorf("config = %+v", c)
			}
		}
	}
	err = r.api.DebugStart("d1", "box", r.folder, id, nil)
	if err == nil || !strings.HasPrefix(err.Error(), remoteRefusedPrefix+"On Build box: ") || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Fatalf("DebugStart = %v", err)
	}
	if len(r.started("dap start")) != 0 {
		t.Error("the interpreter ran in an untrusted folder")
	}
	if len(r.events("d1", "stopped")) != 0 {
		t.Error("a refused start produced a stop")
	}
	// Unknown configurations are refused with the machine's sentence too.
	if err := r.api.DebugStart("d2", "box", r.folder, "no-such", nil); err == nil {
		t.Error("an unknown configuration started")
	}
}

func TestRemoteCodeDebugSession(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	r := newCodeRig(t, true)
	if _, err := r.api.Open("box"); err != nil {
		t.Fatal(err)
	}
	cfgs, err := r.api.RunConfigs("box", r.folder)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, c := range cfgs.Configs {
		if c.Name == "app" {
			id = c.ID
		}
	}
	if id == "" {
		t.Fatalf("RunConfigs = %+v", cfgs)
	}
	app := remoteAddress("box", r.folder, "app.py")
	bps := Breakpoints{
		app: {{Line: 3}},
		remoteAddress("box", "/somewhere/else", "app.py"): {{Line: 1}}, // another folder's: not sent
		"/home/me/app.py": {{Line: 2}}, // a local one: not sent
	}
	if err := r.api.DebugStart("d1", "box", r.folder, id, bps); err != nil {
		t.Fatalf("DebugStart = %v", err)
	}
	// The adapter got the absolute path of the folder's file, only.
	lines := strings.Join(r.logLines(), "\n")
	if !strings.Contains(lines, "dap setBreakpoints "+r.folder+"/app.py 3") || strings.Count(lines, "dap setBreakpoints") != 1 {
		t.Errorf("the adapter saw:\n%s", lines)
	}
	stop := r.waitDebug("d1", "stopped")
	if !strings.Contains(string(stop.Body), `"reason":"breakpoint"`) || strings.Contains(string(stop.Body), "secret") {
		t.Errorf("stopped = %s", stop.Body)
	}
	if out := r.output("d1"); !strings.HasPrefix(out, "Starting on Build box") || !strings.Contains(out, "hello from the program") {
		t.Errorf("console = %q", out)
	}
	frames, err := r.api.DebugStack("d1", 1)
	if err != nil || len(frames) != 3 {
		t.Fatalf("DebugStack = %+v, %v", frames, err)
	}
	if f := frames[0]; f.Source == nil || f.Source.Path != app || f.Line != 3 {
		t.Errorf("frame 0 = %+v, want app.py at line 3 as %s", f, app)
	}
	for _, f := range frames[1:] {
		if f.Source != nil || f.Name == "" {
			t.Errorf("a frame outside the folder opens nothing: %+v", f)
		}
	}
	scopes, err := r.api.DebugScopes("d1", 1)
	if err != nil || len(scopes) != 1 {
		t.Fatalf("DebugScopes = %+v, %v", scopes, err)
	}
	vars, err := r.api.DebugVariables("d1", scopes[0].VariablesReference)
	if err != nil || len(vars) != 1 || vars[0].Name != "x" || vars[0].Value != "42" {
		t.Fatalf("DebugVariables = %+v, %v", vars, err)
	}
	if ev, err := r.api.DebugEvaluate("d1", "x+1", 1); err != nil || ev.Result != "evaluated: x+1" {
		t.Fatalf("DebugEvaluate = %+v, %v", ev, err)
	}
	if _, err := r.api.DebugSetBreakpoints("d1", app, nil); err != nil {
		t.Errorf("DebugSetBreakpoints = %v", err)
	}
	if err := r.api.DebugStep("d1", "continue", 1); err != nil {
		t.Fatal(err)
	}
	r.waitDebug("d1", "terminated")
	r.waitDebug("d1", "ended")
	r.gone("debug adapter", r.started("dap start"))

	// A second run, stopped by the connection going away: ended says why, and no adapter is left.
	if err := r.api.DebugStart("d2", "box", r.folder, id, bps); err != nil {
		t.Fatal(err)
	}
	r.waitDebug("d2", "stopped")
	if err := r.api.Disconnect("box"); err != nil {
		t.Fatal(err)
	}
	r.waitDebug("d2", "ended")
	untilT(t, "the reason on the console", func() bool {
		return strings.Contains(r.output("d2"), "Ended: the connection to Build box")
	})
	r.gone("debug adapters", r.started("dap start"))
	if _, err := r.api.DebugThreads("d2"); err == nil {
		t.Error("an ended session answered")
	}

	// Nothing local: the desktop App has no language server, no debug session,
	// and the local bindings refuse a remote folder or file.
	if r.desk.lsp != nil || r.desk.debugs != nil {
		t.Error("the desktop App started something local")
	}
	if err := (&DebugAPI{app: r.desk}).Start("x", remoteAddress("box", r.folder, ""), runconfig.Config{Name: "app", Type: runconfig.TypePython, Program: "app.py"}, nil); err == nil {
		t.Error("DebugAPI.Start accepted a remote folder")
	}
	if err := (&DebugAPI{app: r.desk}).StartFile("x", remoteAddress("box", r.folder, ""), app, nil); err == nil {
		t.Error("DebugAPI.StartFile accepted a remote file")
	}
}

func TestRemoteCodeOlderDaemon(t *testing.T) {
	if !unprivileged(t) {
		return
	}
	prev := remoteServesCode
	remoteServesCode = false
	t.Cleanup(func() { remoteServesCode = prev })
	r := newCodeRig(t, true)
	info, err := r.api.Open("box")
	if err != nil || info.Languages || info.Debug || !info.Files {
		t.Fatalf("Open = %+v, %v", info, err)
	}
	if _, err := r.api.ListDir("box", r.folder, ""); err != nil {
		t.Errorf("files still work: %v", err)
	}
	if _, err := r.api.LSPOpen("box", r.folder, "a.fk", "x"); err == nil || !strings.HasPrefix(err.Error(), remoteTooOldPrefix) || !strings.Contains(err.Error(), "update it") {
		t.Errorf("LSPOpen = %v", err)
	}
	if _, err := r.api.RunConfigs("box", r.folder); err == nil || !strings.HasPrefix(err.Error(), remoteTooOldPrefix) {
		t.Errorf("RunConfigs = %v", err)
	}
	if len(r.started("lsp start")) != 0 {
		t.Error("a server started on an older daemon")
	}
}
