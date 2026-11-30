package main

import (
	"context"
	"strings"
	"testing"

	"flint/internal/dap"
	"flint/internal/mcptools"
	"flint/internal/remote"
	"flint/internal/remoteproto"
)

func TestRemoteAddressAgreesWithTheFrontendEncoding(t *testing.T) {
	// The same cases as lib/remoteUri.test.ts: lib/remoteUri.ts's remoteUri.
	for _, tc := range []struct {
		machine, folder, rel, want string
	}{
		{"box", "/srv/p", "", "flint-remote://box/%2Fsrv%2Fp"},
		{"box", "/srv/p", "src/main.go", "flint-remote://box/%2Fsrv%2Fp/src/main.go"},
		{"box", "/srv/my proj", "a b/ü#?.go", "flint-remote://box/%2Fsrv%2Fmy%20proj/a%20b/%C3%BC%23%3F.go"},
		{"box", "/srv/p", "it's (1)!~*.go", "flint-remote://box/%2Fsrv%2Fp/it's%20(1)!~*.go"},
		{"box", "relative", "a", ""},
		{"bad machine!", "/srv/p", "a", ""},
		{"box", "/srv/p", "../a", ""},
		{"box", "/srv/p", ".git/config", ""},
	} {
		got := remoteAddress(tc.machine, tc.folder, tc.rel)
		if got != tc.want {
			t.Errorf("remoteAddress(%q, %q, %q) = %q, want %q", tc.machine, tc.folder, tc.rel, got, tc.want)
		}
		if tc.want == "" {
			continue
		}
		m, f, r, ok := parseRemoteAddress(got)
		if !ok || m != tc.machine || f != tc.folder || r != tc.rel {
			t.Errorf("parseRemoteAddress(%q) = %q %q %q %v", got, m, f, r, ok)
		}
	}
	for _, uri := range []string{
		"", "flint-remote://box", "flint-remote://box/%2Fsrv%2Fp/../x", "flint-remote://box/%2Fsrv%2Fp/a%2Fb", "flint-remote://box/%2Fsrv%2Fp/%zz",
		"flint-remote://box/srv/p/a", "FLINT-REMOTE://box/%2Fsrv%2Fp/a", "flint-remote://box/%2Fsrv%2Fp/.git/config", "file:///srv/p/a",
		"flint-remote://box/%2Fsrv%2Fp/a%20b ", "flint-remote://box/%2fsrv%2fp/a",
	} {
		if _, _, _, ok := parseRemoteAddress(uri); ok {
			t.Errorf("parseRemoteAddress(%q) accepted a non-canonical address", uri)
		}
	}
}

func TestRemoteCodeBindingsRefuseBeforeAnythingIsSent(t *testing.T) {
	// No hub at all: every binding fails on the machine before it could send.
	w := &RemoteWorkspaceAPI{app: &App{ctx: context.Background()}}
	checks := map[string]error{}
	_, checks["LSPOpen"] = w.LSPOpen("box", "/srv/a", "x.go", "package x")
	checks["LSPChange"] = w.LSPChange("box", "/srv/a", "x.go", "package x")
	checks["LSPSaved"] = w.LSPSaved("box", "/srv/a", "x.go")
	checks["LSPClose"] = w.LSPClose("box", "/srv/a", "x.go")
	_, checks["LSPCompletion"] = w.LSPCompletion("box", "/srv/a", "x.go", 0, 0)
	_, checks["LSPHover"] = w.LSPHover("box", "/srv/a", "x.go", 0, 0)
	_, checks["LSPDefinition"] = w.LSPDefinition("box", "/srv/a", "x.go", 0, 0)
	_, checks["LSPReferences"] = w.LSPReferences("box", "/srv/a", "x.go", 0, 0)
	_, checks["LSPFormat"] = w.LSPFormat("box", "/srv/a", "x.go", 4, false)
	_, checks["RunConfigs"] = w.RunConfigs("box", "/srv/a")
	for name, err := range checks {
		if err == nil || !strings.Contains(err.Error(), "not available") {
			t.Errorf("%s with no machines = %v", name, err)
		}
	}

	// Bad shapes are refused by the bindings themselves, whatever the machine.
	for _, p := range []string{"../x", "/etc/passwd", `C:\x`, ".git/config", "a//b", ""} {
		if _, err := w.LSPOpen("box", "/srv/a", p, "x"); err == nil || !strings.Contains(err.Error(), "invalid document") {
			t.Errorf("LSPOpen(%q) = %v", p, err)
		}
		if _, err := w.LSPHover("box", "/srv/a", p, 0, 0); err == nil || !strings.Contains(err.Error(), "invalid position") {
			t.Errorf("LSPHover(%q) = %v", p, err)
		}
		if _, err := w.LSPFormat("box", "/srv/a", p, 4, true); err == nil || !strings.Contains(err.Error(), "invalid request") {
			t.Errorf("LSPFormat(%q) = %v", p, err)
		}
	}
	if _, err := w.LSPOpen("box", "/srv/a", "x.go", strings.Repeat("x", remoteproto.MaxEdit+1)); err == nil || !strings.Contains(err.Error(), "invalid document") {
		t.Errorf("an oversized document: %v", err)
	}
	if _, err := w.LSPOpen("box", "/srv/a", "x.go", "caf\xe9"); err == nil {
		t.Error("invalid UTF-8 accepted")
	}
	if _, err := w.LSPHover("box", "/srv/a", "x.go", -1, 0); err == nil || !strings.Contains(err.Error(), "invalid position") {
		t.Errorf("a negative position: %v", err)
	}
	if _, err := w.LSPFormat("box", "/srv/a", "x.go", 1000, false); err == nil {
		t.Error("a tab size of 1000 accepted")
	}

	// Debugging: the id's shape, the configuration, an expression's size, and a session that is not ours.
	de := newDebugEvents(&App{})
	w.app.debugEvents = de
	for name, err := range map[string]error{
		"bad id":      w.DebugStart("../x", "box", "/srv/a", "cfg", nil),
		"no config":   w.DebugStart("d1", "box", "/srv/a", "", nil),
		"long config": w.DebugStart("d1", "box", "/srv/a", strings.Repeat("c", 300), nil),
		"step action": w.DebugStep("d1", "rm -rf", 1),
		"step id":     w.DebugStep("../d", "next", 1),
	} {
		if err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := w.DebugEvaluate("d1", strings.Repeat("x", remoteproto.MaxExpression+1), 0); err == nil || !strings.Contains(err.Error(), "invalid expression") {
		t.Errorf("an oversized expression: %v", err)
	}
	if _, err := w.DebugThreads("d1"); err == nil {
		t.Error("a session that does not exist answered")
	}
	if err := w.DebugStop("d1"); err != nil {
		t.Errorf("stopping a session that does not exist = %v", err)
	}
	if _, err := w.DebugSetBreakpoints("../x", "flint-remote://box/%2Fsrv%2Fa/x.go", nil); err == nil {
		t.Error("a bad id accepted")
	}
}

// A debug call cannot be pointed at another machine or folder than the
// session's.
func TestRemoteDebugSessionsKeepTheirMachineAndFolder(t *testing.T) {
	w := idleWorkspaceAPI(t)
	w.app.debugEvents = newDebugEvents(w.app)
	w.debugs.put("d1", &remoteDebug{machine: "box", folder: "/srv/a"})
	// The session's link is not up: the call stops on the machine named by the session, not on anything the caller says.
	if _, err := w.DebugStack("d1", 1); err == nil || strings.Contains(err.Error(), "no such debug session") {
		t.Errorf("DebugStack = %v", err)
	}
	if _, err := w.DebugSetBreakpoints("d1", remoteAddress("other", "/srv/a", "x.go"), nil); err == nil {
		t.Error("a file of another machine accepted")
	}
	if _, err := w.DebugSetBreakpoints("d1", remoteAddress("box", "/srv/b", "x.go"), nil); err == nil {
		t.Error("a file of another folder accepted")
	}
	if _, err := w.DebugSetBreakpoints("d1", "/srv/a/x.go", nil); err == nil {
		t.Error("a local path accepted")
	}
	if _, err := w.DebugThreads("d2"); err == nil || !strings.Contains(err.Error(), dap.ErrNoSession.Error()) {
		t.Errorf("another id = %v", err)
	}
}

func TestDebugStartSendsOnlyTheBreakpointsOfItsMachineAndFolder(t *testing.T) {
	bps := Breakpoints{
		remoteAddress("box", "/srv/a", "app.py"):     {{Line: 3}, {Line: 9}},
		remoteAddress("box", "/srv/b", "other.py"):   {{Line: 1}},
		remoteAddress("other", "/srv/a", "alien.py"): {{Line: 2}},
		"/home/me/local.py":                          {{Line: 5}},
		"flint-remote://box/%2Fsrv%2Fa/../x":         {{Line: 7}},
		remoteAddress("box", "/srv/a", ""):           {{Line: 8}},
	}
	got := remoteBreakpoints(bps, "box", "/srv/a")
	if len(got) != 1 || len(got["app.py"]) != 2 {
		t.Errorf("breakpoints = %v", got)
	}
}

// Remote diagnostics go to the remote tabs: never to the local diagnostics of
// an agent's tools or the local event.
func TestRemoteDiagnosticsNeverReachTheLocalSources(t *testing.T) {
	var events []string
	a := &App{emitHook: func(name string, data ...any) { events = append(events, name) }}
	a.mcpSources = mcptools.NewSources()
	a.remote = remote.NewHub(remote.HubConfig{Version: "t"})
	t.Cleanup(a.remote.Detach)
	a.remoteLanguageEvent("box", remote.LanguageEvent{Diagnostics: &remoteproto.DiagnosticsNotice{
		Folder: "/srv/a", Path: "x.go", Diagnostics: []remoteproto.Diagnostic{{Severity: 1, Message: "secret remote text"}},
	}})
	a.remoteLanguageEvent("box", remote.LanguageEvent{Diagnostics: &remoteproto.DiagnosticsNotice{Folder: "/srv/a", Path: "../x.go"}})
	a.remoteLanguageEvent("box", remote.LanguageEvent{Status: &remoteproto.StatusNotice{Folder: "/srv/a", Language: "go", State: remoteproto.StateRestricted, Message: "Restricted Mode: x"}})
	a.remoteLanguageEvent("box", remote.LanguageEvent{Disconnected: true})
	want := []string{eventRemoteDiagnostics, eventRemoteLSPStatus, eventRemoteLSPStatus}
	if strings.Join(events, ",") != strings.Join(want, ",") {
		t.Errorf("events = %v, want %v (an invalid path is dropped)", events, want)
	}
	for _, e := range events {
		if e == eventLSPDiagnostics {
			t.Error("the local diagnostics event was used")
		}
	}
	if m := a.mcpSources.Diagnostics.In("/srv/a"); len(m) != 0 {
		t.Errorf("an agent's diagnostics hold %v", m)
	}
	if m := a.mcpSources.Diagnostics.In("flint-remote://box/%2Fsrv%2Fa"); len(m) != 0 {
		t.Errorf("an agent's diagnostics hold %v", m)
	}
}
