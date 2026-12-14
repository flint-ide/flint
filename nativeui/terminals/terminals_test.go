package terminals

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/terminal"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

type fakeBackend struct {
	mu      sync.Mutex
	started []string // "id cwd"
	closed  []string
	input   strings.Builder
	env     map[string]string
	attach  []string
	live    Live
}

func (f *fakeBackend) Start(id, cwd string, cols, rows int, env map[string]string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, id+" "+cwd)
	f.env = env
	return nil
}
func (f *fakeBackend) Attach(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attach = append(f.attach, id)
	if id == "gone" {
		return fmt.Errorf("no such terminal")
	}
	return nil
}
func (f *fakeBackend) ClaudeCommand(folder string) (string, error) {
	if folder == "" {
		return "", fmt.Errorf("open a trusted folder first")
	}
	return "claude --settings x", nil
}
func (f *fakeBackend) Live() Live {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live
}
func (f *fakeBackend) Write(id, data string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.input.WriteString(data)
	return nil
}
func (f *fakeBackend) Resize(string, int, int) error { return nil }
func (f *fakeBackend) Close(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, id)
}
func (f *fakeBackend) OpenURL(string) error { return nil }

func (f *fakeBackend) snapshot() (started, closed []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.started), slices.Clone(f.closed)
}

func TestTabTitle(t *testing.T) {
	long := strings.Repeat("x", 50)
	for _, tt := range []struct{ command, cwd, program, want string }{
		{"", "/home/me/src/api", "", "api"},
		{"", "/", "", "~"},
		{"", "", "", "~"},
		{"npm run dev", "/p", "", "npm run dev"},
		{"claude", "/p", " ✳ Fix the login ", "✳ Fix the login"},
		{long, "/p", "", strings.Repeat("x", 39) + "…"},
	} {
		if got := TabTitle(tt.command, tt.cwd, tt.program); got != tt.want {
			t.Errorf("TabTitle(%q, %q, %q) = %q, want %q", tt.command, tt.cwd, tt.program, got, tt.want)
		}
	}
}

func setup(t *testing.T) (*shell.Shell, *shelltest.Host, *Area, *fakeBackend) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{}
	var a *Area
	n := 0
	h.Do(func() {
		a = Install(s, b)
		a.NewID = func() string { n++; return fmt.Sprintf("t%d", n) }
	})
	return s, h, a, b
}

func TestFirstTerminalOnlyInATrustedFolder(t *testing.T) {
	s, h, _, b := setup(t)
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}, Trusted: map[string]bool{}}) })
	h.Do(func() {
		if n := len(s.TabsOfKind(TabKind)); n != 0 {
			t.Errorf("%d terminals in an untrusted folder", n)
		}
	})
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}, Trusted: map[string]bool{"/p": true}}) })
	h.Do(func() {}) // the subscription runs after the publish's post
	h.Eventually(t, func() bool { st, _ := b.snapshot(); return len(st) == 1 })
	if st, _ := b.snapshot(); st[0] != "t1 /p" {
		t.Fatalf("started %q", st)
	}
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/q"}, Trusted: map[string]bool{"/q": true}}) })
	h.Do(func() {
		if n := len(s.TabsOfKind(TabKind)); n != 1 {
			t.Errorf("%d terminals: only the first is opened by itself", n)
		}
	})
}

func TestTerminalsOutputTitleExitClose(t *testing.T) {
	s, h, a, b := setup(t)
	h.Do(func() {
		a.New("/p")
		a.New("/q")
	})
	h.Eventually(t, func() bool { st, _ := b.snapshot(); return len(st) == 2 })
	h.Do(func() {
		if n := len(s.TabsOfKind(TabKind)); n != 2 || s.ActiveTab() != TabID("t2") {
			t.Errorf("%d terminals, active %s", n, s.ActiveTab())
		}
	})

	s.Bus.Publish(Output{ID: "t1", Data: []byte("hello\r\n")}) // on this goroutine (SubscribeDirect)
	if row := a.lookup("t1").screen.LineText(0); !strings.Contains(row, "hello") {
		t.Fatalf("screen row 0 = %q", row)
	}
	s.Bus.Publish(Title{ID: "t1", Info: terminal.Info{Command: "make test", Cwd: "/p"}})
	h.Eventually(t, func() bool { tab, _ := s.Tab(TabID("t1")); return tab.Title == "make test" })

	s.Bus.Publish(Exited{ID: "t2", Code: 3})
	h.Eventually(t, func() bool { tab, _ := s.Tab(TabID("t2")); return tab.Dimmed })

	// An exited terminal closes at once; a live one asks first.
	h.Do(func() { s.RequestCloseTab(TabID("t2")) })
	h.Eventually(t, func() bool { _, ok := s.Tab(TabID("t2")); return !ok })
	h.Eventually(t, func() bool { _, cl := b.snapshot(); return slices.Equal(cl, []string{"t2"}) })
	h.Do(func() { s.RequestCloseTab(TabID("t1")) })
	d := waitDialog(t, s)
	if !strings.HasPrefix(d.Title, "Close make test?") {
		t.Fatalf("question %q", d.Title)
	}
	s.Dialogs.Answer(d, 0)
	h.Eventually(t, func() bool { _, cl := b.snapshot(); return len(cl) == 2 })
	h.Do(func() {
		if len(s.TabsOfKind(TabKind)) != 0 || a.lookup("t1") != nil {
			t.Error("closed terminal still there")
		}
	})
	s.Bus.Publish(Output{ID: "t1", Data: []byte("late")}) // dropped, no panic
}

func waitDialog(t *testing.T, s *shell.Shell) *shell.Dialog {
	t.Helper()
	for range 1000 {
		if d := s.Dialogs.Current(); d != nil {
			return d
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no question shown")
	return nil
}

func TestToggleTerminal(t *testing.T) {
	s, h, a, _ := setup(t)
	h.Do(func() {
		s.RegisterTabKind(shell.TabKind{ID: "file"})
		s.OpenTab(shell.Tab{ID: "file:/a", Kind: "file", Content: nopContent{}})
		a.Toggle() // none yet: opens one
		if s.ActiveTab() != TabID("t1") {
			t.Errorf("toggle opened %s", s.ActiveTab())
		}
		a.Toggle() // in a terminal: back
		if s.ActiveTab() != "file:/a" {
			t.Errorf("toggle went to %s, want back to the file", s.ActiveTab())
		}
		a.Toggle() // to the terminal used last
		if s.ActiveTab() != TabID("t1") {
			t.Errorf("toggle went to %s", s.ActiveTab())
		}
		if !s.Commands.Run("terminal.new") || len(s.TabsOfKind(TabKind)) != 2 {
			t.Error("terminal.new")
		}
	})
}

type nopContent struct{}

func (nopContent) Layout(gtx shell.C) shell.D { return shell.D{} }

func TestTaggedTitleAndBadge(t *testing.T) {
	if got := TaggedTitle("", "/p/api", "", "aws:prod"); got != "aws:prod · api" {
		t.Fatalf("TaggedTitle = %q", got)
	}
	if l, c, _ := Badge("waiting"); l != "waiting" || c != "--warn" {
		t.Fatalf("Badge(waiting) = %q %q", l, c)
	}
	if l, _, _ := Badge("idle"); l != "" {
		t.Fatalf("Badge(idle) = %q", l)
	}
	if got := BackgroundLabel(LiveTerminal{ID: "0123456789", Running: true}, 1); got != "Terminal 2 (01234567) — running" {
		t.Fatalf("BackgroundLabel = %q", got)
	}
}

func TestNewRequestOptions(t *testing.T) {
	s, h, _, b := setup(t)
	s.Bus.Publish(NewRequest{Cwd: "/p/wt", Tag: "aws:prod", Env: map[string]string{"AWS_PROFILE": "prod"}, Input: "make", Restored: "old line"})
	h.Eventually(t, func() bool { started, _ := b.snapshot(); return len(started) == 1 })
	h.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.input.String() == "make\r"
	})
	h.Do(func() {
		tab, ok := s.Tab(TabID("t1"))
		if !ok || tab.Title != "aws:prod · wt" || s.ActiveTab() != tab.ID {
			t.Errorf("tab %+v", tab)
		}
		sc := tab.Content.(*term).screen
		var lines []string
		for r := 0; r < sc.Rows(); r++ {
			lines = append(lines, sc.LineText(r))
		}
		if got := strings.Join(lines, "\n"); !strings.Contains(got, "old line") || !strings.Contains(got, "── restored ──") {
			t.Errorf("screen %q", got)
		}
		b.mu.Lock()
		if b.env["AWS_PROFILE"] != "prod" {
			t.Errorf("env %v", b.env)
		}
		b.mu.Unlock()
	})
	// A fixed title stays; a background tab doesn't take the focus.
	s.Bus.Publish(NewRequest{Cwd: "/p", Title: "agent: conflicts", Background: true})
	h.Eventually(t, func() bool { _, ok := s.Tab(TabID("t2")); return ok })
	s.Bus.Publish(Title{ID: "t2", Info: terminal.Info{Command: "vim", Cwd: "/p"}})
	h.Do(func() {
		tab, _ := s.Tab(TabID("t2"))
		if tab.Title != "agent: conflicts" || s.ActiveTab() != TabID("t1") {
			t.Errorf("pinned background tab %+v, active %s", tab, s.ActiveTab())
		}
	})
	// Attaching: a shell that is gone starts anew.
	s.Bus.Publish(NewRequest{Cwd: "/p", AttachID: "live1"})
	s.Bus.Publish(NewRequest{Cwd: "/p", AttachID: "gone"})
	h.Eventually(t, func() bool { started, _ := b.snapshot(); return len(started) == 3 })
	b.mu.Lock()
	attach := slices.Clone(b.attach)
	b.mu.Unlock()
	started, _ := b.snapshot()
	slices.Sort(attach) // the two requests attach concurrently
	if !reflect.DeepEqual(attach, []string{"gone", "live1"}) || started[2] != "gone /p" {
		t.Fatalf("attach %v started %v", attach, started)
	}
}

func TestAgentBadgeClaudeAndBackground(t *testing.T) {
	s, h, a, b := setup(t)
	var mu sync.Mutex
	var changed []AgentChanged
	var gone []Gone
	shell.Subscribe(s.Bus, func(e AgentChanged) { mu.Lock(); changed = append(changed, e); mu.Unlock() })
	shell.Subscribe(s.Bus, func(e Gone) { mu.Lock(); gone = append(gone, e); mu.Unlock() })
	h.Do(func() { a.New("/p") })
	s.Bus.Publish(Title{ID: "t1", Info: terminal.Info{Command: "claude", Cwd: "/p/sub"}})
	s.Bus.Publish(AgentState{ID: "t1", State: "waiting"})
	s.Bus.Publish(AgentState{ID: "t1", State: "waiting"})
	h.Do(func() {
		if term := a.lookup("t1"); term.agent != "waiting" {
			t.Errorf("agent state %q", term.agent)
		}
	})
	s.Bus.Publish(Exited{ID: "t1", Code: 0})
	h.Do(func() {
		if a.lookup("t1").agent != "" {
			t.Error("the badge stayed after the exit")
		}
	})
	h.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(gone) == 1 })
	mu.Lock()
	if want := []AgentChanged{{ID: "t1", Cwd: "/p/sub", Command: "claude", Next: "waiting"}}; !reflect.DeepEqual(changed, want) {
		t.Errorf("changes %+v", changed)
	}
	mu.Unlock()

	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}, Trusted: map[string]bool{"/p": true}}) })
	h.Do(func() { s.Commands.Run("terminal.newClaude") })
	h.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return strings.Contains(b.input.String(), "claude --settings x\r")
	})

	b.mu.Lock()
	b.live = Live{Background: true, Terminals: []LiveTerminal{{ID: "t1", Running: true}, {ID: "bg", Running: true}}}
	b.mu.Unlock()
	h.Do(a.Start)
	h.Eventually(t, func() bool { c, _ := s.Commands.Get("terminal.background"); return shell.Available(c) })
	h.Do(a.ShowBackground)
	h.Do(func() {
		if !s.ModalOpen() {
			t.Error("no list")
		}
		if got := Unclaimed(a.live.Terminals, a.openIDs()); len(got) != 1 || got[0].ID != "bg" {
			t.Errorf("unclaimed %v", got)
		}
		a.AttachBackground("bg")
		a.CloseBackground()
	})
	h.Eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return slices.Contains(b.attach, "bg")
	})
}

// remoteFake is a backend that starts shells on machines.
type remoteFake struct {
	fakeBackend
	remote []string
}

func (f *remoteFake) StartRemote(id string, cols, rows int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.remote = append(f.remote, id)
	if strings.HasPrefix(id, "down:") {
		return fmt.Errorf("ssh: connection refused")
	}
	return nil
}

func TestTerminalOnMachine(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &remoteFake{}
	var a *Area
	n := 0
	h.Do(func() {
		a = Install(s, b)
		a.NewID = func() string { n++; return fmt.Sprintf("t%d", n) }
	})
	// The shell starts on the machine, in its home: no cwd, no env, no local Start.
	s.Bus.Publish(NewRequest{Cwd: "/p", Env: map[string]string{"A": "1"}, Machine: "box", MachineName: "Build box"})
	h.Eventually(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.remote) == 1 })
	s.Bus.Publish(Title{ID: "box:t1", Info: terminal.Info{Command: "top", Cwd: "/home/me"}})
	h.Do(func() {
		tab, ok := s.Tab(TabID("box:t1"))
		if !ok || tab.Title != "Build box ▸ top" || tab.Dimmed {
			t.Errorf("remote tab %+v", tab)
		}
	})
	if started, _ := b.snapshot(); len(started) != 0 {
		t.Errorf("a local shell started: %v", started)
	}
	// A failure ends the tab and says why; nothing local starts instead.
	s.Bus.Publish(NewRequest{Machine: "down"})
	h.Eventually(t, func() bool { tab, ok := s.Tab(TabID("down:t2")); return ok && tab.Dimmed })
	h.Do(func() {
		tab, _ := s.Tab(TabID("down:t2"))
		if tab.Title != "down ▸ ~" || len(s.Toasts()) == 0 || !strings.Contains(s.Toasts()[0], "connection refused") {
			t.Errorf("failed tab %+v, toasts %q", tab, s.Toasts())
		}
	})
	// A backend without remote support fails the same way.
	s2, h2 := shelltest.New(t, false)
	h2.Do(func() { Install(s2, &fakeBackend{}).NewID = func() string { return "x" } })
	s2.Bus.Publish(NewRequest{Machine: "box"})
	h2.Eventually(t, func() bool { tab, ok := s2.Tab(TabID("box:x")); return ok && tab.Dimmed })
}
