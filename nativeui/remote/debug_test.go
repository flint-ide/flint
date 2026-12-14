package remote

import (
	"slices"
	"testing"

	"flint/nativeui/run"
	"flint/nativeui/shell"
)

func TestDebugButtonAsksTheDebugger(t *testing.T) {
	a, s, h, _ := setup(t)
	var reqs []run.DebugRemoteRequest
	h.Do(func() { shell.Subscribe(s.Bus, func(r run.DebugRemoteRequest) { reqs = append(reqs, r) }) })
	tg := Target{"box", "/srv/api"}
	h.Do(func() {
		a.DebugConfig(tg, "Box", RunConfig{ID: "1", Name: "api", Type: "go", Debug: "dlv"})
		a.DebugConfig(tg, "Box", RunConfig{ID: "2", Name: "make", Type: "make", Why: "no"}) // not debuggable
	})
	h.Do(func() {
		want := run.DebugRemoteRequest{Machine: "box", Folder: "/srv/api", Label: "Box", ConfigID: "1", Name: "api", Adapter: "dlv"}
		if len(reqs) != 1 || reqs[0] != want {
			t.Errorf("requests %+v", reqs)
		}
		// While a session is active, Debug is off (isDebugging).
		s.Bus.Publish(run.DebugActive{Active: true})
	})
	h.Do(func() {
		if !a.Debugging() {
			t.Error("not debugging")
		}
		a.DebugConfig(tg, "Box", RunConfig{ID: "1", Name: "api", Type: "go", Debug: "dlv"})
		s.Bus.Publish(run.DebugActive{Active: false})
	})
	h.Do(func() {
		if len(reqs) != 1 || a.Debugging() {
			t.Errorf("requests %+v debugging %v", reqs, a.Debugging())
		}
	})
}

func TestRemoteFileEditorGoesToTheDebugger(t *testing.T) {
	a, s, h, _ := setup(t)
	connect(t, a, h)
	addr := Address{"box", "/srv/api", "main.go"}
	uri := URI(addr)
	var opened []run.RemoteEditorOpened
	var closed []run.RemoteEditorClosed
	h.Do(func() {
		shell.Subscribe(s.Bus, func(e run.RemoteEditorOpened) { opened = append(opened, e) })
		shell.Subscribe(s.Bus, func(e run.RemoteEditorClosed) { closed = append(closed, e) })
		a.OpenFile(addr, 0)
	})
	var ft *fileTab
	h.Do(func() { ft = mustTab[*fileTab](t, s, FileTabID(uri)) })
	h.Eventually(t, func() bool { return ft.ed != nil && len(opened) == 1 })
	h.Do(func() {
		if opened[0].URI != uri || opened[0].Editor != ft.ed {
			t.Errorf("opened %+v", opened[0])
		}
		s.CloseTab(FileTabID(uri))
	})
	h.Eventually(t, func() bool { return len(closed) == 1 })
	if closed[0].URI != uri {
		t.Fatalf("closed %+v", closed)
	}
	// A stack frame's source opens as a remote file tab at its line.
	h.Do(func() {
		s.Bus.Publish(run.OpenRemoteFileRequest{Machine: "box", Folder: "/srv/api", Path: "main.go", Line: 1})
	})
	h.Eventually(t, func() bool { _, ok := s.Tab(FileTabID(uri)); return ok })
	h.Do(func() {
		if !slices.Contains(s.Tabs(), FileTabID(uri)) || s.ActiveTab() != FileTabID(uri) {
			t.Errorf("tabs %q active %q", s.Tabs(), s.ActiveTab())
		}
	})
}
