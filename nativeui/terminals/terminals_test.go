package terminals

import (
	"fmt"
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
}

func (f *fakeBackend) Start(id, cwd string, cols, rows int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, id+" "+cwd)
	return nil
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
