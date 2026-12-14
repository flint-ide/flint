package run

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"

	"flint/internal/dap"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// remoteFake is a Backend with RemoteWorkspaceAPI's debugger.
type remoteFake struct {
	*fake
	remoteBps map[string][]dap.SourceBreakpoint
}

func (f *remoteFake) RemoteDebugStart(id, machine, folder, configID string, bps map[string][]dap.SourceBreakpoint) error {
	f.log("RemoteDebugStart %s %s %s %s", id, machine, folder, configID)
	f.mu.Lock()
	f.remoteBps = bps
	f.mu.Unlock()
	return nil
}
func (f *remoteFake) RemoteDebugStop(id string) error { f.log("RemoteDebugStop %s", id); return nil }
func (f *remoteFake) RemoteSetBreakpoints(id, uri string, bps []dap.SourceBreakpoint) ([]dap.Breakpoint, error) {
	f.log("RemoteSetBreakpoints %s %s %v", id, uri, bps)
	return nil, nil
}
func (f *remoteFake) RemoteStep(id, action string, t int) error {
	f.log("RemoteStep %s %s %d", id, action, t)
	return nil
}
func (f *remoteFake) RemoteStackTrace(id string, t int) ([]dap.StackFrame, error) {
	f.log("RemoteStackTrace %s %d", id, t)
	return f.frames, nil
}
func (f *remoteFake) RemoteScopes(id string, fr int) ([]dap.Scope, error) {
	f.log("RemoteScopes %s %d", id, fr)
	return f.scopes, nil
}
func (f *remoteFake) RemoteVariables(id string, ref int) ([]dap.Variable, error) {
	f.log("RemoteVariables %s %d", id, ref)
	return f.vars[ref], nil
}
func (f *remoteFake) RemoteEvaluate(id, expr string, fr int) (dap.EvaluateResult, error) {
	f.log("RemoteEvaluate %s %s %d", id, expr, fr)
	return dap.EvaluateResult{Result: "7"}, nil
}

// ParseRemoteURI: flint-remote://<machine>/<folder escaped>/<path>.
func (f *remoteFake) ParseRemoteURI(uri string) (RemoteAddress, bool) {
	rest, ok := strings.CutPrefix(uri, remoteScheme)
	if !ok {
		return RemoteAddress{}, false
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 {
		return RemoteAddress{}, false
	}
	folder, err := url.PathUnescape(parts[1])
	if err != nil {
		return RemoteAddress{}, false
	}
	p := ""
	if len(parts) == 3 {
		p = parts[2]
	}
	return RemoteAddress{Machine: parts[0], Folder: folder, Path: p}, true
}

var _ RemoteDebugger = (*remoteFake)(nil)

const (
	remoteGo    = "flint-remote://box/%2Fsrv%2Fapp/main.go"
	otherFolder = "flint-remote://box/%2Fsrv%2Fother/main.go"
)

func setupRemote(t *testing.T) (*shell.Shell, *shelltest.Host, *Area, *remoteFake) {
	t.Helper()
	s, h := shelltest.New(t, false)
	f := &remoteFake{fake: newFake()}
	var a *Area
	h.Do(func() {
		a = Install(s, f)
		n := 0
		a.NewID = func() string { n++; return fmt.Sprintf("id%d", n) }
		if _, err := s.RegisterTabKind(shell.TabKind{ID: RemoteFileKind}); err != nil {
			t.Fatal(err)
		}
	})
	return s, h, a, f
}

func TestRemoteDebugSession(t *testing.T) {
	s, h, a, f := setupRemote(t)
	f.frames = []dap.StackFrame{{ID: 8, Name: "main.main", Source: &dap.Source{Path: remoteGo}, Line: 4}}
	f.scopes = []dap.Scope{{Name: "Locals", VariablesReference: 100}}
	f.vars[100] = []dap.Variable{{Name: "x", Value: "1"}}
	var opened []OpenRemoteFileRequest
	var active []bool
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r OpenRemoteFileRequest) { opened = append(opened, r) })
		shell.Subscribe(s.Bus, func(e DebugActive) { active = append(active, e.Active) })
		a.ToggleBreakpoint(remoteGo, 4)
		a.ToggleBreakpoint(otherFolder, 2)
		a.ToggleBreakpoint("/local/main.go", 3)
		s.Bus.Publish(DebugRemoteRequest{Machine: "box", Folder: "/srv/app", Label: "Box", ConfigID: "srv", Name: "Server", Adapter: "dlv"})
	})
	h.Eventually(t, func() bool { return a.DebugStatus() == statusRunning })
	if got := f.called("RemoteDebugStart"); len(got) != 1 || got[0] != "RemoteDebugStart id1 box /srv/app srv" {
		t.Fatalf("start %q", got)
	}
	// Only the breakpoints of its own machine and folder.
	if fmt.Sprint(f.remoteBps) != "map["+remoteGo+":[{4   }]]" {
		t.Fatalf("launch breakpoints %v", f.remoteBps)
	}
	h.Do(func() {
		if title := s.TabsOfKind(DebugTabKind)[0].Title; title != "Debug Server on Box" {
			t.Errorf("title %q", title)
		}
		if !strings.HasPrefix(a.DebugOutput(), "Building and starting Server on Box…") {
			t.Errorf("output %q", a.DebugOutput())
		}
		body, _ := json.Marshal(dap.StoppedEvent{Reason: "breakpoint", ThreadID: 2})
		s.Bus.Publish(DebugEvent{ID: "id1", Name: "stopped", Body: body})
	})
	h.Eventually(t, func() bool { return len(f.called("RemoteVariables id1 100")) == 1 })
	h.Do(func() {
		if p, l, ok := a.PausedAt(); !ok || p != remoteGo || l != 4 {
			t.Errorf("paused at %s:%d", p, l)
		}
		if len(opened) != 1 || opened[0] != (OpenRemoteFileRequest{Machine: "box", Folder: "/srv/app", Path: "main.go", Line: 4}) {
			t.Errorf("opened %+v", opened)
		}
		a.DebugStep("next")
		a.Evaluate("x")
		// A local file's breakpoint does not go to a remote session; its own does.
		a.ToggleBreakpoint("/local/main.go", 9)
		a.ToggleBreakpoint(otherFolder, 9)
		a.ToggleBreakpoint(remoteGo, 6)
	})
	h.Eventually(t, func() bool {
		return len(f.called("RemoteStep id1 next 2")) == 1 && strings.Contains(a.DebugOutput(), "› x = 7") &&
			len(f.called("RemoteSetBreakpoints")) == 1
	})
	if got := f.called("RemoteSetBreakpoints")[0]; got != "RemoteSetBreakpoints id1 "+remoteGo+" [{4   } {6   }]" {
		t.Fatalf("set %q", got)
	}
	if len(f.called("SetBreakpoints")) != 0 || len(f.called("Step")) != 0 || len(f.called("StackTrace")) != 0 || len(f.called("Scopes")) != 0 {
		t.Fatalf("local calls %q", f.calls)
	}
	h.Do(func() { a.StopDebug() })
	h.Eventually(t, func() bool { return len(f.called("RemoteDebugStop id1")) == 1 })
	h.Do(func() { s.Bus.Publish(DebugEvent{ID: "id1", Name: "ended"}) })
	h.Eventually(t, func() bool { return a.DebugStatus() == statusEnded })
	h.Do(func() {
		if !slices.Equal(active, []bool{true, false}) {
			t.Errorf("active %v", active)
		}
	})
}

func TestRemoteEditorsGetBreakpoints(t *testing.T) {
	s, h, a, _ := setupRemote(t)
	ed := editor.New(editor.Config{})
	md := editor.New(editor.Config{})
	h.Do(func() {
		ed.SetText("a\nb\nc\n")
		s.OpenTab(shell.Tab{ID: RemoteFileKind + ":" + remoteGo, Kind: RemoteFileKind, Title: "main.go", Content: fileTab{ed}})
		s.Bus.Publish(RemoteEditorOpened{URI: remoteGo, Editor: ed})
		s.Bus.Publish(RemoteEditorOpened{URI: "flint-remote://box/%2Fsrv%2Fapp/README.md", Editor: md})
	})
	h.Do(func() {
		if md.Hooks.ToggleBreakpoint != nil {
			t.Error("breakpoints in a Markdown file")
		}
		ed.Hooks.ToggleBreakpoint(1)
		if got := a.Breakpoints()[remoteGo]; !slices.Equal(got, []int{2}) || !slices.Equal(ed.Breakpoints(), []int{1}) {
			t.Errorf("breakpoints %v editor %v", got, ed.Breakpoints())
		}
		// The command's When is a local file's (breakpointFile in
		// featureCommands.ts); toggleBreakpointAtCursor itself takes the
		// remote file.
		a.ToggleBreakpointAtCursor() // the cursor is on line 1
		if got := a.Breakpoints()[remoteGo]; !slices.Equal(got, []int{1, 2}) {
			t.Errorf("at cursor %v", got)
		}
		// A remote session paused in the file shows the line.
		a.dbg.session = &debugSession{id: "x", status: statusPaused, remote: &RemoteTarget{"box", "/srv/app"},
			frames: []dap.StackFrame{{ID: 1, Source: &dap.Source{Path: remoteGo}, Line: 3}}, frameID: 1}
		a.pausedChanged()
		if p, l, ok := a.PausedAt(); !ok || p != remoteGo || l != 3 {
			t.Errorf("paused at %s:%d", p, l)
		}
		s.Bus.Publish(RemoteEditorClosed{URI: remoteGo})
	})
	h.Do(func() {
		if a.editors[remoteGo] != nil {
			t.Error("closed editor kept")
		}
	})
}

func TestRemoteDebugWithoutRemoteDebugger(t *testing.T) {
	s, h, a, f := setup(t)
	h.Do(func() {
		s.Bus.Publish(DebugRemoteRequest{Machine: "box", Folder: "/srv", Name: "x"})
	})
	h.Do(func() {
		if a.DebugStatus() != "" || len(f.called("Debug")) != 0 {
			t.Errorf("status %q", a.DebugStatus())
		}
		// Remote addresses never reach a local session.
		a.ToggleBreakpoint(remoteGo, 1)
		if bps := a.launchBreakpoints(nil); len(bps) != 0 {
			t.Errorf("launch %v", bps)
		}
	})
}
