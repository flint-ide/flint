package terminals

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"flint/internal/terminal"
	"flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// sessFake adds SessionBackend to the fake.
type sessFake struct {
	*fakeBackend
	cwd    map[string]string
	resume map[string]terminal.Resume
}

func (f sessFake) Cwd(id string) string             { return f.cwd[id] }
func (f sessFake) Resume(id string) terminal.Resume { return f.resume[id] }
func (f sessFake) MachineIDs() []string             { return []string{"box"} }
func (f *fakeBackend) attached() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.attach)
}
func (f *fakeBackend) typed() string { f.mu.Lock(); defer f.mu.Unlock(); return f.input.String() }
func (f *fakeBackend) setLive(ids ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		f.live.Terminals = append(f.live.Terminals, LiveTerminal{ID: id, Running: true})
	}
}

const convID = "0123abcd-0123-4567-89ab-0123456789ab"

func sessionSetup(t *testing.T) (*shell.Shell, *shelltest.Host, *Area, *fakeBackend, *sessiontest.Rec) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{}
	sb := sessFake{b, map[string]string{"t1": "/p/sub"}, map[string]terminal.Resume{"t1": {Agent: "claude", Session: convID}}}
	rec := sessiontest.Record(s)
	var a *Area
	n := 0
	h.Do(func() {
		a = Install(s, sb)
		a.NewID = func() string { n++; return fmt.Sprintf("t%d", n) }
	})
	rec.Wait(t, h, 1, 0)
	return s, h, a, b, rec
}

func TestSessionSavesTerminals(t *testing.T) {
	s, h, a, _, rec := sessionSetup(t)
	f := session.Folders{Roots: []string{"/p"}}
	h.Do(func() {
		a.Create(NewRequest{Cwd: "/p", Env: map[string]string{"AWS_PROFILE": "prod"}, Tag: "aws:prod"})
		a.Create(NewRequest{Cwd: "/elsewhere", Title: "Pinned"})
	})
	s.Bus.Publish(Output{ID: "t1", Data: []byte("hello\r\nworld\r\n")})
	s.Bus.Publish(Title{ID: "t1", Info: terminal.Info{Command: "claude", Cwd: "/p"}})
	h.Eventually(t, func() bool { return a.lookup("t1").command == "claude" })
	var got []string
	h.Do(func() { got = rec.Save(s, f) })
	want := `{"kind":"terminal","id":"t1","title":"aws:prod · claude","env":{"AWS_PROFILE":"prod"},"tag":"aws:prod","cwd":"/p/sub",` +
		`"output":"hello\nworld","project":"/p","resume":{"agent":"claude","session":"` + convID + `"}}`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("saved %q", got)
	}
	// An exited shell keeps the folder it was last known in and what it ran.
	s.Bus.Publish(Exited{ID: "t1", Code: 0})
	h.Eventually(t, func() bool { return a.lookup("t1").exitCode != nil })
	h.Do(func() { got = rec.Save(s, f) })
	if len(got) != 1 || !strings.Contains(got[0], `"cwd":"/p"`) || !strings.Contains(got[0], convID) {
		t.Errorf("saved %q", got)
	}
	// The pinned one in the workspace: saved with its title.
	h.Do(func() { got = rec.Save(s, session.Folders{Roots: []string{"/p", "/elsewhere"}}) })
	if len(got) != 2 || !strings.Contains(got[1], `"title":"Pinned","pinned":true`) {
		t.Errorf("saved %q", got)
	}
}

func TestSessionRestoresTerminals(t *testing.T) {
	s, h, a, b, rec := sessionSetup(t)
	b.setLive("bg1")
	f := session.Folders{Roots: []string{"/p"}, Exists: func(p string) bool { return p != "/p/gone" }}
	tabs := []string{
		`{"kind":"terminal","id":"old1","title":"x","cwd":"/p/sub","output":"earlier","project":"/p","resume":{"agent":"claude","session":"` + convID + `"}}`,
		`{"kind":"terminal","id":"old2","title":"Pinned","pinned":true,"cwd":"/p/gone","output":"","resume":{"agent":"codex","session":""}}`,
		`{"kind":"terminal","id":"bg1","title":"y","cwd":"/p","output":"z","tag":"aws:prod"}`,
		`{"kind":"terminal","id":"box:s1","title":"r","cwd":"","output":""}`,
		`{"kind":"terminal","id":"gonebox:s2","title":"r","cwd":"","output":"before"}`,
	}
	var ids []string
	h.Do(func() { ids = rec.Restore(s, tabs, f, 2) })
	if ids[0] != "term:t1" || ids[1] != "term:t2" || ids[2] != "term:bg1" || ids[3] != "term:box:s1" || ids[4] != "term:gonebox:s2" {
		t.Fatalf("ids %q", ids)
	}
	h.Eventually(t, func() bool {
		st, _ := b.snapshot()
		return len(st) == 2 && len(b.attached()) == 2
	})
	st, _ := b.snapshot()
	if !slices.Contains(st, "t1 /p/sub") || !slices.Contains(st, "t2 /p") {
		t.Errorf("started %q", st)
	}
	if at := b.attached(); !slices.Contains(at, "bg1") || !slices.Contains(at, "box:s1") {
		t.Errorf("attached %q", at)
	}
	// The agent comes back only in the folder it ran in.
	h.Eventually(t, func() bool { return strings.Contains(b.typed(), "claude --resume "+convID+"\r") })
	if strings.Contains(b.typed(), "codex") {
		t.Errorf("typed %q", b.typed())
	}
	h.Do(func() {
		if s.ActiveTab() != "term:bg1" {
			t.Errorf("active %q", s.ActiveTab())
		}
		if tab, _ := s.Tab("term:t2"); tab.Title != "Pinned" {
			t.Errorf("pinned title %q", tab.Title)
		}
		if tt := a.lookup("t1"); !strings.Contains(RecentOutput(tt.screen, 100), "earlier\n── restored ──") || tt.project != "/p" {
			t.Errorf("t1 %q", RecentOutput(tt.screen, 100))
		}
		gone := a.lookup("gonebox:s2")
		if gone.exitCode == nil || !strings.Contains(RecentOutput(gone.screen, 100), `The machine "gonebox" is no longer in Settings`) {
			t.Errorf("ended %q", RecentOutput(gone.screen, 100))
		}
		if tab, _ := s.Tab("term:gonebox:s2"); !tab.Dimmed {
			t.Error("not dimmed")
		}
		// A terminal a tab already shows is not attached twice.
		if id := rec.Restore(s, []string{`{"kind":"terminal","id":"bg1","title":"y","cwd":"/p","output":""}`}, f, 0)[0]; id == "term:bg1" {
			t.Error("attached twice")
		}
	})
}

func TestFirstTerminalAfterTheRestore(t *testing.T) {
	s, h, _, b := setup(t)
	var after []session.AfterRestore
	shell.Subscribe(s.Bus, func(r session.AfterRestore) { after = append(after, r) })
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}, Trusted: map[string]bool{"/p": true}}) })
	h.Eventually(t, func() bool { return len(after) == 1 })
	h.Do(func() {
		if n := len(s.TabsOfKind(TabKind)); n != 0 {
			t.Errorf("%d terminals before the restore", n)
		}
		after[0].Run()
	})
	h.Eventually(t, func() bool { st, _ := b.snapshot(); return len(st) == 1 && st[0] == "t1 /p" })
}

func TestResume(t *testing.T) {
	for _, tt := range []struct {
		in   terminal.Resume
		want string
	}{
		{terminal.Resume{Agent: "claude", Session: convID}, "claude --resume " + convID},
		{terminal.Resume{Agent: "claude", Session: "; rm -rf /"}, "claude --continue"},
		{terminal.Resume{Agent: "codex", Session: convID}, "codex resume --last"},
		{terminal.Resume{Agent: "sh"}, ""},
	} {
		if got := ResumeCommand(CoerceResume(tt.in)); got != tt.want {
			t.Errorf("%+v: %q", tt.in, got)
		}
	}
	if ResumeCommand(&session.Resume{Agent: "claude", Session: "x y"}) != "claude --continue" || ResumeCommand(nil) != "" {
		t.Error("saved resume")
	}
}
