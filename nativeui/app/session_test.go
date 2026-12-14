package app

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"flint/nativeui/files"
	"flint/nativeui/session"
	"flint/nativeui/shell"
)

// fakeContent draws nothing.
type fakeContent struct{}

func (fakeContent) Layout(gtx shell.C) shell.D { return shell.D{} }

// fakeKind registers tab kind "note" saved as kind "file" (path only), and
// a Part saving run selections.
func fakeKind(t *testing.T, s *shell.Shell) (restored *[]string, parts *[]*session.Snapshot) {
	t.Helper()
	restored, parts = &[]string{}, &[]*session.Snapshot{}
	if _, err := s.RegisterTabKind(shell.TabKind{ID: "note"}); err != nil {
		t.Fatal(err)
	}
	s.Bus.Publish(session.Kind{Saved: "file", Tab: "note",
		Save: func(tab *shell.Tab, f session.Folders) func() any {
			if !f.Inside(tab.Path) {
				return nil
			}
			v := session.FileTab{Kind: "file", Path: tab.Path}
			return func() any { return v }
		},
		Prepare: func(tabs []json.RawMessage, f session.Folders) any { return len(tabs) },
		Restore: func(raw json.RawMessage, prep any, f session.Folders) string {
			var ft session.FileTab
			session.Decode(raw, &ft)
			if prep.(int) != 2 || f.Exists == nil {
				t.Errorf("prepare %v", prep)
			}
			*restored = append(*restored, ft.Path)
			id := "note:" + ft.Path
			s.AddTab(shell.Tab{ID: id, Kind: "note", Title: ft.Path, Path: ft.Path, Content: fakeContent{}})
			return id
		}})
	s.Bus.Publish(session.Part{
		Save: func(snap *session.Snapshot, f session.Folders) {
			snap.RunConfigs = map[string]string{f.Root(): "go"}
		},
		Restore: func(snap *session.Snapshot, f session.Folders) {
			*parts = append(*parts, snap)
			if len(*restored) != 0 {
				t.Error("parts are restored before the tabs")
			}
		}})
	return restored, parts
}

func shortDelays(t *testing.T) {
	d, m := saveDelay, saveMaxWait
	saveDelay, saveMaxWait = 20*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { saveDelay, saveMaxWait = d, m })
}

func TestSessionRestore(t *testing.T) {
	shortDelays(t)
	b := &fakeBackend{session: map[string]string{
		"/p": `{"version":1,"active":2,"tabs":[` +
			`{"kind":"file","path":"/p/a.go"},` +
			`{"kind":"chat","title":"Claude","chat":{"id":"c1"}},` +
			`{"kind":"file","path":"/p/b.go"},` +
			`{"kind":"run","id":"x"},` +
			`{"kind":"contrib","view":"bad view","key":"k","title":"T"}],` +
			`"roots":["/q","rel"],"runConfig":"old","breakpoints":{"/p/a.go":[3,1,"x"],"rel":[1]}}`,
	}}
	s, h, a := setup(t, b, nil)
	var restored *[]string
	var parts *[]*session.Snapshot
	var attached []string
	var after []string
	h.Do(func() {
		restored, parts = fakeKind(t, s)
		shell.Subscribe(s.Bus, func(r files.AddRootRequest) { attached = append(attached, r.Path) })
	})
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}})
		// Asked before the restore ends: runs after it.
		if !s.Bus.Publish(session.AfterRestore{Root: "/p", Run: func() { after = append(after, "/p:"+s.ActiveTab()) }}) {
			t.Error("AfterRestore not subscribed")
		}
	})
	h.Eventually(t, func() bool { return len(after) == 1 })
	h.Do(func() {
		if strings.Join(*restored, ",") != "/p/a.go,/p/b.go" {
			t.Errorf("restored %v", *restored)
		}
		if s.ActiveTab() != "note:/p/b.go" || after[0] != "/p:note:/p/b.go" {
			t.Errorf("active %q, after %v", s.ActiveTab(), after)
		}
		if len(attached) != 1 || attached[0] != "/q" {
			t.Errorf("attached %v", attached)
		}
		snap := (*parts)[0]
		if snap.RunConfigs["/p"] != "old" || len(snap.Breakpoints) != 1 || len(snap.Breakpoints["/p/a.go"]) != 2 {
			t.Errorf("part got %+v", snap)
		}
		if len(a.session.carried) != 1 || session.KindOf(a.session.carried[0]) != "chat" {
			t.Errorf("carried %s", a.session.carried)
		}
		// Asked after the restore: at once.
		s.Bus.Publish(session.AfterRestore{Root: "/p", Run: func() { after = append(after, "again") }})
	})
	h.Eventually(t, func() bool { return len(after) == 2 })

	// Nothing was saved while restoring; a change saves, after the delay.
	if n := len(b.savedSessions()); n != 0 {
		t.Fatalf("saved during restore: %d", n)
	}
	h.Do(func() { s.CloseTab("note:/p/a.go") })
	h.Eventually(t, func() bool { return len(b.savedSessions()) == 1 })
	got := b.savedSessions()[0]
	var snap struct {
		Version     int               `json:"version"`
		Active      int               `json:"active"`
		Tabs        []json.RawMessage `json:"tabs"`
		RunConfigs  map[string]string `json:"runConfigs"`
		Breakpoints map[string][]int  `json:"breakpoints"`
		Roots       []string          `json:"roots"`
	}
	if got.root != "/p" || json.Unmarshal([]byte(got.data), &snap) != nil {
		t.Fatalf("saved %+v", got)
	}
	if snap.Version != 1 || snap.Active != 0 || len(snap.Tabs) != 2 || session.KindOf(snap.Tabs[1]) != "chat" ||
		snap.RunConfigs["/p"] != "go" || snap.Breakpoints == nil || snap.Roots != nil {
		t.Errorf("snapshot %s", got.data)
	}
	if !strings.Contains(got.data, `"breakpoints":{}`) {
		t.Errorf("breakpoints are always written: %s", got.data)
	}
}

func TestSessionSave(t *testing.T) {
	shortDelays(t)
	b := &fakeBackend{}
	s, h, a := setup(t, b, nil)
	h.Do(func() { fakeKind(t, s) })
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}}) })
	h.Eventually(t, func() bool { return a.session.restored == "/p" })

	open := func(p string) {
		h.Do(func() { s.OpenTab(shell.Tab{ID: "note:" + p, Kind: "note", Title: p, Path: p, Content: fakeContent{}}) })
	}
	open("/p/a.go")
	open("/elsewhere/x.go") // outside the workspace: not saved
	h.Eventually(t, func() bool { return len(b.savedSessions()) == 1 })
	if d := b.savedSessions()[0].data; !strings.Contains(d, `"tabs":[{"kind":"file","path":"/p/a.go"}]`) || !strings.Contains(d, `"active":-1`) {
		t.Errorf("saved %s", d)
	}

	// The same session is not sent again; a change of state is.
	h.Do(func() { s.Bus.Publish(session.Changed{}) })
	time.Sleep(60 * time.Millisecond)
	if n := len(b.savedSessions()); n != 1 {
		t.Fatalf("resent: %d", n)
	}
	h.Do(func() { s.ActivateTab("note:/p/a.go") })
	h.Eventually(t, func() bool { return len(b.savedSessions()) == 2 })
	if d := b.savedSessions()[1].data; !strings.Contains(d, `"active":0`) {
		t.Errorf("saved %s", d)
	}

	// Losing the focus saves (cursor moves change no tab); an attached
	// folder is saved with the project.
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p", "/r"}})
		s.Bus.Publish(shell.WindowFocus{Focused: false})
	})
	h.Eventually(t, func() bool { return len(b.savedSessions()) == 3 })
	if d := b.savedSessions()[2].data; !strings.Contains(d, `"roots":["/r"]`) {
		t.Errorf("saved %s", d)
	}

	// Quitting saves at once, on the calling goroutine.
	h.Do(func() {
		s.OpenTab(shell.Tab{ID: "note:/p/c.go", Kind: "note", Title: "c", Path: "/p/c.go", Content: fakeContent{}})
		a.SaveSessionNow()
		if n := len(b.savedSessions()); n != 4 {
			t.Errorf("quit saves at once: %d", n)
		}
	})

	// Another project: the previous one's session is saved first.
	h.Do(func() {
		s.OpenTab(shell.Tab{ID: "note:/p/d.go", Kind: "note", Title: "d", Path: "/p/d.go", Content: fakeContent{}})
		s.SetWorkspace(shell.Workspace{Roots: []string{"/other"}})
	})
	h.Eventually(t, func() bool {
		ss := b.savedSessions()
		return len(ss) == 5 && ss[4].root == "/p" && strings.Contains(ss[4].data, "/p/d.go")
	})
}

func TestSessionSaveProblems(t *testing.T) {
	shortDelays(t)
	b := &fakeBackend{saveErr: errors.New("disk full")}
	s, h, a := setup(t, b, nil)
	h.Do(func() { fakeKind(t, s) })
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}}) })
	h.Eventually(t, func() bool { return a.session.restored == "/p" })
	h.Do(func() {
		s.OpenTab(shell.Tab{ID: "note:/p/a", Kind: "note", Title: "a", Path: "/p/a", Content: fakeContent{}})
	})
	h.Eventually(t, func() bool { return hasToast(s, "Could not save open tabs: disk full") })

	// Refused by Go: told once (and logged); the same JSON is not resent.
	b.mu.Lock()
	b.saveErr, b.saveRes = nil, &SaveResult{Saved: false, Size: 5 << 20, Limit: 4 << 20}
	b.mu.Unlock()
	h.Do(func() {
		s.OpenTab(shell.Tab{ID: "note:/p/b", Kind: "note", Title: "b", Path: "/p/b", Content: fakeContent{}})
	})
	h.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.logged) == 1 && strings.Contains(b.logged[0], "the session is 5 MB even after shortening chats (limit 4 MB)")
	})
	n := len(b.savedSessions())
	h.Do(func() { s.Bus.Publish(session.Changed{}) })
	time.Sleep(60 * time.Millisecond)
	if len(b.savedSessions()) != n {
		t.Error("a refused session was sent again")
	}
}

func TestSessionFit(t *testing.T) {
	line := strings.Repeat("x", 99) + "\n"
	big := strings.Repeat(line, 30000) // 3 MB
	term := func(out string) json.RawMessage {
		raw, _ := json.Marshal(session.TerminalTab{Kind: "terminal", Title: "t", Cwd: "/p", Output: out})
		return raw
	}
	// Under the budget: as it is.
	data, _, fitted := fit(&session.Snapshot{Version: 1, Tabs: []json.RawMessage{term("a\nb")}})
	if fitted != nil || !strings.Contains(data, `"output":"a\nb"`) {
		t.Fatalf("small: %s", data)
	}
	// Two big terminals: the first is cut to its last lines, which is enough.
	data, size, fitted := fit(&session.Snapshot{Version: 1, Tabs: []json.RawMessage{term(big), term(big)}})
	if fitted == nil || fitted.Terminals != 1 || size > session.Budget || data == "" {
		t.Fatalf("fitted %+v size %d", fitted, size)
	}
	var snap session.Snapshot
	_ = json.Unmarshal([]byte(data), &snap)
	var first session.TerminalTab
	_ = json.Unmarshal(snap.Tabs[0], &first)
	if strings.Count(first.Output, "\n") != terminalLines-1 {
		t.Errorf("kept %d lines", strings.Count(first.Output, "\n")+1)
	}
	// Something else too big: not sent.
	other, _ := json.Marshal(map[string]string{"kind": "chat", "x": strings.Repeat("y", session.Limit)})
	if data, _, _ := fit(&session.Snapshot{Version: 1, Tabs: []json.RawMessage{other}}); data != "" {
		t.Error("over the limit was kept")
	}
	// Chats: the settled one is shortened first, then the dormant one; the
	// active one last.
	chat := func(id string, settled bool) json.RawMessage {
		var items []session.ChatItem
		for i := 0; i < 100; i++ {
			items = append(items, session.ChatItem{Type: "assistant", Text: strings.Repeat("z", 15_000)})
		}
		raw, _ := json.Marshal(session.ChatTab{Kind: "chat", Title: id, Settled: settled,
			Chat: session.SavedChat{ID: id, Agent: "claude", Cwd: "/p", Draft: "keep", Chat: session.ChatState{Items: items}}})
		return raw
	}
	in := &session.Snapshot{Version: 1, Active: 2, Tabs: []json.RawMessage{chat("d", false), chat("s", true), chat("a", false)},
		Dormant: map[string]bool{"d": true}}
	data, size, fitted = fit(in)
	if fitted == nil || fitted.Chats != 1 || fitted.Terminals != 0 || size != len(data) || size > session.Budget {
		t.Fatalf("chats fitted %+v size %d/%d", fitted, size, len(data))
	}
	snap = session.Snapshot{}
	_ = json.Unmarshal([]byte(data), &snap)
	var tabs []session.ChatTab
	for _, raw := range snap.Tabs {
		var c session.ChatTab
		_ = json.Unmarshal(raw, &c)
		tabs = append(tabs, c)
	}
	if s := tabs[1].Chat; s.Shortened != session.ShortenedMessages || len(s.Chat.Items) != 50 || s.Draft != "keep" ||
		tabs[0].Chat.Shortened != "" || tabs[2].Chat.Shortened != "" {
		t.Errorf("shortened %q %d, others %q %q", s.Shortened, len(s.Chat.Items), tabs[0].Chat.Shortened, tabs[2].Chat.Shortened)
	}
	if megabytes(5<<20) != "5 MB" || megabytes(3<<19) != "1.5 MB" {
		t.Error("megabytes")
	}
}
