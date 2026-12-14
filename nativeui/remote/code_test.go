package remote

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	ilsp "flint/internal/lsp"
	iremote "flint/internal/remote"
	isettings "flint/internal/settings"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/terminals"
)

// lspFake is what the fake machine's language server answers.
type lspFake struct {
	unserved bool
	tooOld   bool
	locs     Locations
	edits    []ilsp.TextEdit
}

func (f *fake) LSPOpen(m, fo, p, text string) (LSPStatus, error) {
	f.log("LSPOpen " + p + " " + text)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lsp.tooOld {
		return LSPStatus{}, errors.New("remote-too-old: old")
	}
	if f.lsp.unserved {
		return LSPStatus{Message: "On Box: no server for .txt"}, nil
	}
	return LSPStatus{Language: "go", State: "ready", Served: true}, nil
}
func (f *fake) LSPChange(m, fo, p, text string) error {
	f.log("LSPChange " + p + " " + text)
	return nil
}
func (f *fake) LSPSaved(m, fo, p string) error { f.log("LSPSaved " + p); return nil }
func (f *fake) LSPClose(m, fo, p string) error { f.log("LSPClose " + p); return nil }
func (f *fake) LSPCompletion(m, fo, p string, line, ch int) (ilsp.CompletionList, error) {
	f.log("LSPCompletion " + strconv.Itoa(line) + ":" + strconv.Itoa(ch))
	return ilsp.CompletionList{Items: []ilsp.CompletionItem{{Label: "Println", Kind: 3, InsertText: "Println"}}}, nil
}
func (f *fake) LSPHover(m, fo, p string, line, ch int) (string, error) {
	f.log("LSPHover")
	return "```go\nfunc main()\n```", nil
}
func (f *fake) LSPDefinition(m, fo, p string, line, ch int) (Locations, error) {
	f.log("LSPDefinition")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lsp.locs, nil
}
func (f *fake) LSPReferences(m, fo, p string, line, ch int) (Locations, error) {
	f.log("LSPReferences")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lsp.locs, nil
}
func (f *fake) LSPFormat(m, fo, p string, tabSize int, spaces bool) ([]ilsp.TextEdit, error) {
	f.log("LSPFormat " + strconv.Itoa(tabSize) + " " + strconv.FormatBool(spaces))
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lsp.edits, nil
}

func TestCodeWords(t *testing.T) {
	for _, c := range []struct {
		st   LSPStatus
		want string
	}{
		{LSPStatus{Language: "go", State: "ready"}, "Go on Box: ready"},
		{LSPStatus{Language: "go", State: "starting"}, "Go on Box: starting…"},
		{LSPStatus{Language: "go", State: "unavailable", Message: "On Box: gopls not found"}, "Go not installed on Box: gopls not found"},
		{LSPStatus{State: "restricted", Message: "On Box: untrusted"}, "Restricted Mode on Box: untrusted"},
		{LSPStatus{Language: "python", State: "disconnected"}, "Python on Box: not connected"},
		{LSPStatus{State: "failed"}, "Language on Box: stopped"},
	} {
		if got := LSPStatusLine("Box", c.st); got != c.want {
			t.Errorf("%+v: %q, want %q", c.st, got, c.want)
		}
	}
	if got := UnservedLine("Box", "On Box: no server"); got != "No language server on Box: no server" {
		t.Error(got)
	}
	if got := UnservedLine("Box", ""); got != "No language server on Box for this file" {
		t.Error(got)
	}
	uri := URI(Address{"box", "/srv/my api", "cmd/a b.go"})
	if a, ok := ToAddress(uri); !ok || a != (Address{"box", "/srv/my api", "cmd/a b.go"}) {
		t.Errorf("%q → %+v %v", uri, a, ok)
	}
	for _, bad := range []string{"/srv/a.go", "flint-remote://box", "flint-remote://box/%2Fsrv/%zz", "flint-remote://b@x/%2Fsrv/a",
		"flint-remote://box/%2Fsrv/../a"} {
		if _, ok := ToAddress(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, ok := LocationAddress(uri, "box", "/srv/other"); ok {
		t.Error("another folder opens")
	}
	if _, ok := LocationAddress(URI(Address{"box", "/srv/my api", ""}), "box", "/srv/my api"); ok {
		t.Error("the folder itself opens")
	}
	if got := stripFences("```go\nfunc f()\n```\ndoc"); got != "func f()\ndoc" {
		t.Errorf("%q", got)
	}
	if txt, failed := TabBanner(&iremote.MachineStatus{ID: "box", Name: "Box", State: iremote.StateFailed, Error: "refused"}); txt != "Box: refused" || !failed {
		t.Errorf("%q %v", txt, failed)
	}
	if txt, _ := TabBanner(&iremote.MachineStatus{ID: "box", State: iremote.StateConnected}); txt != "" {
		t.Errorf("%q", txt)
	}
}

func openLSPFile(t *testing.T) (*Area, *shell.Shell, *fileTab, func(func()), *fake) {
	a, s, h, f := setup(t)
	connect(t, a, h)
	addr := Address{"box", "/srv/api", "main.go"}
	h.Do(func() { a.OpenFile(addr, 0) })
	var ft *fileTab
	h.Do(func() { ft = mustTab[*fileTab](t, s, FileTabID(URI(addr))) })
	h.Eventually(t, func() bool { return f.called("LSPOpen main.go package main\n") == 1 })
	h.Eventually(t, func() bool { return ft.code != nil && ft.code.served })
	return a, s, ft, func(fn func()) { h.Do(fn) }, f
}

func TestRemoteLSPDocument(t *testing.T) {
	a, s, ft, do, f := openLSPFile(t)
	do(func() {
		if got := a.lspStatusText(); got != "Go on Box: ready" {
			t.Errorf("status %q", got)
		}
		// Diagnostics of the open document reach its editor; others are dropped.
		s.Bus.Publish(Diagnostics{URI: ft.code.uri, Diagnostics: []ilsp.Diagnostic{{Severity: 1, Message: "undefined: x",
			Range: ilsp.Range{Start: ilsp.Position{Line: 0, Character: 0}, End: ilsp.Position{Line: 0, Character: 7}}}}})
		s.Bus.Publish(Diagnostics{URI: "flint-remote://box/%2Fsrv%2Fapi/other.go", Diagnostics: []ilsp.Diagnostic{{Message: "x"}}})
	})
	do(func() {
		if ds := ft.ed.Diagnostics(); len(ds) != 1 || ds[0].Message != "undefined: x" {
			t.Errorf("diagnostics %+v", ds)
		}
		s.Bus.Publish(LSPStatus{Machine: "box", Folder: "/srv/api", Language: "go", State: "failed", Message: "On Box: crashed"})
	})
	do(func() {
		if got := a.lspStatusText(); got != "Go on Box: crashed" {
			t.Errorf("status %q", got)
		}
		// Edits are sent after a pause, and before a request.
		ft.ed.SetText("package main\n\nfunc main() {}\n")
		frame(ft)
		ft.ed.Hooks.Hover(buffer.Pos{Line: 2, Col: 6})
		ft.ed.Hooks.Complete(buffer.Pos{Line: 2, Col: 6}, true)
	})
	waitFor(t, do, func() bool {
		return f.called("LSPChange main.go package main\n\nfunc main() {}\n") == 1 && f.called("LSPHover") == 1
	})
	waitFor(t, do, func() bool { return f.called("LSPCompletion 2:6") == 1 })
}

// waitFor polls cond on the UI goroutine.
func waitFor(t *testing.T, do func(func()), cond func() bool) {
	t.Helper()
	for range 400 {
		ok := false
		do(func() { ok = cond() })
		if ok {
			return
		}
		shortSleep()
	}
	do(func() {})
	t.Fatalf("condition not met")
}

func TestRemoteLSPNavigationFormatAndClose(t *testing.T) {
	a, s, ft, do, f := openLSPFile(t)
	other := URI(Address{"box", "/srv/api", "util.go"})
	f.mu.Lock()
	f.lsp.locs = Locations{Locations: []ilsp.Location{{Path: other, Range: ilsp.Range{Start: ilsp.Position{Line: 4}}}}}
	f.mu.Unlock()
	do(func() { ft.ed.Hooks.Definition(buffer.Pos{}) })
	waitFor(t, do, func() bool { _, ok := s.Tab(FileTabID(other)); return ok })
	// Every definition outside the folder: the editor says so.
	f.mu.Lock()
	f.lsp.locs = Locations{Outside: 2}
	f.mu.Unlock()
	do(func() {
		s.ActivateTab(ft.id)
		ft.ed.Hooks.Definition(buffer.Pos{})
	})
	waitFor(t, do, func() bool {
		return len(s.Toasts()) > 0 && strings.Contains(s.Toasts()[len(s.Toasts())-1], "outside /srv/api on Box")
	})
	// Several usages: a list.
	f.mu.Lock()
	f.lsp.locs = Locations{Locations: []ilsp.Location{{Path: other}, {Path: URI(Address{"box", "/srv/api", "b.go"})}}}
	f.mu.Unlock()
	do(func() { ft.ed.Hooks.FindUsages(buffer.Pos{}) })
	waitFor(t, do, func() bool { return s.PickerOpen() })
	// Format on save formats with the machine's formatter, then writes and tells the server.
	f.mu.Lock()
	f.lsp.edits = []ilsp.TextEdit{{Range: ilsp.Range{Start: ilsp.Position{Line: 0, Character: 8}, End: ilsp.Position{Line: 0, Character: 12}}, NewText: "api"}}
	f.mu.Unlock()
	do(func() {
		s.Bus.Publish(settings.Changed{Settings: isettings.Settings{Machines: a.Machines(),
			Editor: isettings.EditorSettings{FormatOnSave: true}}})
	})
	waitFor(t, do, func() bool { return a.formatOnSave })
	do(func() {
		ft.ed.SetText("package main\n")
		frame(ft)
		ft.Save(nil)
	})
	waitFor(t, do, func() bool {
		return f.called("WriteFile main.go v1 package api") == 1 && f.called("LSPSaved main.go") == 1
	})
	if f.called("LSPFormat 4 false") != 1 { // a Go file is indented with tabs
		t.Error("not formatted")
	}
	// The link goes down: the document is closed on the machine; it opens again on reconnect.
	do(func() { s.Bus.Publish(iremote.WorkspaceStatus{ID: "box", State: iremote.StateReconnecting}) })
	waitFor(t, do, func() bool { return ft.code == nil && f.called("LSPClose main.go") == 1 })
	do(func() { s.Bus.Publish(iremote.WorkspaceStatus{ID: "box", State: iremote.StateConnected}) })
	waitFor(t, do, func() bool { return ft.code != nil && f.called("LSPOpen main.go") == 2 })
	// Closing the tab closes the document.
	var uri string
	do(func() {
		uri = ft.code.uri
		s.CloseTab(ft.id)
	})
	waitFor(t, do, func() bool { _, open := a.lspDocs[uri]; return f.called("LSPClose main.go") == 2 && !open })
}

func TestRemoteLSPUnservedAndTooOld(t *testing.T) {
	a, s, h, f := setup(t)
	f.lsp.unserved = true
	connect(t, a, h)
	addr := Address{"box", "/srv/api", "notes.txt"}
	h.Do(func() { a.OpenFile(addr, 0) })
	var ft *fileTab
	h.Do(func() { ft = mustTab[*fileTab](t, s, FileTabID(URI(addr))) })
	h.Eventually(t, func() bool { return f.called("LSPOpen") == 1 })
	do := func(fn func()) { h.Do(fn) }
	waitFor(t, do, func() bool { return a.lspStatusText() == "No language server on Box: no server for .txt" })
	do(func() {
		ft.ed.Hooks.Definition(buffer.Pos{})
		ft.ed.Hooks.Hover(buffer.Pos{})
		if f.called("LSPDefinition")+f.called("LSPHover") != 0 {
			t.Error("asked a machine without a server")
		}
		if ts := s.Toasts(); len(ts) == 0 || !strings.Contains(ts[len(ts)-1], "No language server on Box") {
			t.Errorf("toasts %q", ts)
		}
		s.CloseTab(ft.id)
	})
	f.mu.Lock()
	f.lsp.tooOld = true
	f.mu.Unlock()
	h.Do(func() { a.OpenFile(addr, 0) })
	waitFor(t, do, func() bool {
		return a.lspStatusText() == "No language server on Box: Flint on Box is too old for language servers and debugging: update it"
	})
}

func TestWindowFocusAndTerminalMachines(t *testing.T) {
	a, s, h, f := setup(t)
	var got []terminals.Machines
	shell.Subscribe(s.Bus, func(m terminals.Machines) { got = append(got, m) })
	h.Do(func() {
		s.Bus.Publish(iremote.MachineStatus{ID: "box", Name: "Box", State: iremote.StateReconnecting})
	})
	h.Eventually(t, func() bool { return len(got) > 0 })
	h.Do(func() {
		v := got[len(got)-1].ByID["box"]
		if v.Name != "Box" || v.Badge != "Box" || v.Banner != "Box: reconnecting…" || v.Failed {
			t.Errorf("%+v", v)
		}
	})
	connect(t, a, h)
	addr := Address{"box", "/srv/api", "main.go"}
	h.Do(func() { a.OpenFile(addr, 0) })
	h.Eventually(t, func() bool { return f.called("LSPOpen") == 1 })
	h.Do(func() { s.ShowPanel(PanelID) })
	shortSleep()
	n, g, l := f.called("StatFile"), f.called("GitStatus"), f.called("ListDir")
	h.Do(func() { s.Bus.Publish(shell.WindowFocus{Focused: false}) })
	shortSleep()
	if f.called("StatFile") != n {
		t.Error("losing the focus read the file")
	}
	h.Do(func() { s.Bus.Publish(shell.WindowFocus{Focused: true}) })
	h.Eventually(t, func() bool {
		return f.called("StatFile main.go") > n && f.called("GitStatus") > g && f.called("ListDir") > l
	})
}

func shortSleep() { time.Sleep(5 * time.Millisecond) }
