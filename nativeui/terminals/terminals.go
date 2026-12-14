// Package terminals is the terminal area of Flint's native window
// (docs/design/native-ui.md): any number of shells, each in an editor tab
// of kind "terminal", as in the web UI (store/terminal.ts,
// components/editor/EditorArea.tsx, lib/terminalTitle.ts; there is no
// bottom panel there). It ports what the native window had of them; what is
// not here yet (restore, remote machines, agent state, tags, Claude
// terminals) is listed in the design doc.
package terminals

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"flint/internal/terminal"
	"flint/nativeui/shell"
	gioterm "flint/nativeui/terminal"
	"flint/nativeui/terminal/vt"
)

// Backend is what the area calls: TerminalAPI's methods and the app's
// link opener. Every call is made off the UI goroutine.
type Backend interface {
	Start(id, cwd string, cols, rows int) error
	Write(id, data string) error
	Resize(id string, cols, rows int) error
	Close(id string)
	// OpenURL opens a link clicked in a terminal in the browser.
	OpenURL(url string) error
}

// The events this area takes from the bus (the host decodes them).
type (
	// Output is a terminal's output (term:data). It is delivered on the
	// publishing goroutine (shell.SubscribeDirect), in the order the
	// backend sent it: TerminalAPI emits a terminal's output under one lock.
	Output struct {
		ID   string
		Data []byte
	}
	// Exited: a terminal's shell exited (term:exit).
	Exited struct {
		ID   string
		Code int
	}
	// Title: what a terminal runs and where (term:title).
	Title struct {
		ID   string
		Info terminal.Info
	}
)

// TabKind is the kind of the terminal tabs ("term:<id>").
const TabKind = "terminal"

// TabID is the id of the tab of a terminal (store/terminal.ts terminalTabId).
func TabID(id string) string { return "term:" + id }

// MaxTitle is the longest tab name (lib/terminalTitle.ts MAX_TITLE).
const MaxTitle = 40

// TabTitle names a terminal's tab after what it runs: a program's own title
// (OSC 0/2) while it runs, else its command line; at the prompt, the folder
// the shell is in (lib/terminalTitle.ts terminalTitle).
func TabTitle(command, cwd, programTitle string) string {
	name := ""
	if command != "" {
		name = strings.TrimSpace(programTitle)
		if name == "" {
			name = command
		}
	} else {
		parts := strings.FieldsFunc(cwd, func(r rune) bool { return r == '/' })
		name = "~"
		if len(parts) > 0 {
			name = parts[len(parts)-1]
		}
	}
	if utf8.RuneCountInString(name) > MaxTitle {
		r := []rune(name)
		name = string(r[:MaxTitle-1]) + "…"
	}
	return name
}

// Area is the terminal area.
type Area struct {
	s *shell.Shell
	b Backend
	// NewID makes a terminal's id; random by default.
	NewID func() string

	mu    sync.Mutex
	terms map[string]*term // guarded by mu: Output looks terminals up off the UI goroutine
}

// Install registers the area: the terminal tab kind, its commands, the "+"
// menu's terminals, the status bar's count and the bus subscriptions. The
// first terminal starts when a trusted folder opens (App.tsx: "a shell in
// the project is the first tab once the folder is known — only in a trusted
// folder").
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, NewID: randomID, terms: map[string]*term{}}
	if _, err := s.RegisterTabKind(shell.TabKind{ID: TabKind, Icon: "terminal"}); err != nil {
		panic("terminals: " + err.Error())
	}
	s.Commands.RegisterAll(
		shell.Command{ID: "terminal.toggle", Title: "Toggle Terminal", Category: "Terminal", Run: a.Toggle},
		shell.Command{ID: "terminal.new", Title: "New Terminal", Category: "Terminal", Keywords: "shell",
			Run: func() { a.New(s.ActiveRoot()) }},
	)
	s.AddNewTabItems(50, a.newTabItems)
	s.AddStatusItem(shell.BarItem{ID: "terminals.count", Side: shell.Right, Order: 20, Text: func() string {
		n := len(s.TabsOfKind(TabKind))
		if n == 1 {
			return "1 terminal"
		}
		return fmt.Sprintf("%d terminals", n)
	}})
	shell.SubscribeDirect(s.Bus, a.output)
	shell.Subscribe(s.Bus, a.exited)
	shell.Subscribe(s.Bus, a.title)
	shell.Subscribe(s.Bus, func(e shell.WorkspaceChanged) {
		root := e.Workspace.Root()
		if root != "" && e.Workspace.Trusted[root] && len(s.TabsOfKind(TabKind)) == 0 {
			a.New(root)
		}
	})
	return a
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// New opens a terminal in cwd ("" for the home folder) in a new tab and
// starts its shell; it returns the terminal's id.
func (a *Area) New(cwd string) string {
	id := a.NewID()
	t := &term{a: a, id: id, cwd: cwd}
	t.screen = vt.New(80, 24, termInput{a.b, id}, vt.Options{})
	t.redraw = vt.Throttle(8*time.Millisecond, a.s.Invalidate)
	t.calls.Lock() // held until the shell started: resizes wait for it
	t.w = &gioterm.Terminal{
		Screen:   t.screen,
		Shaper:   a.s.MonoShaper,
		OnResize: t.resized,
		OnOpenLink: func(link string) {
			go func() {
				if err := a.b.OpenURL(link); err != nil {
					a.s.Toast(err.Error(), shell.ToastError)
				}
			}()
		},
	}
	a.mu.Lock()
	a.terms[id] = t
	a.mu.Unlock()
	a.s.OpenTab(shell.Tab{ID: TabID(id), Kind: TabKind, Title: TabTitle("", cwd, ""), Tip: cwd, Path: cwd, Content: t})
	go func() {
		defer t.calls.Unlock()
		cols, rows := t.screen.Size()
		if err := a.b.Start(id, cwd, cols, rows); err != nil {
			_, _ = t.screen.Write([]byte(notice("the terminal could not start: " + err.Error())))
			t.redraw()
		}
	}()
	return id
}

// Toggle jumps to the terminal used last, or back to where the user was
// when a terminal is active; with none it opens one (store/terminal.ts
// toggleTerminal, ⌘J).
func (a *Area) Toggle() {
	s := a.s
	if t, ok := s.Tab(s.ActiveTab()); ok && t.Kind == TabKind {
		s.GoBack()
		return
	}
	back := s.BackHistory()
	for i := len(back) - 1; i >= 0; i-- {
		if t, ok := s.Tab(back[i]); ok && t.Kind == TabKind {
			s.ActivateTab(t.ID)
			return
		}
	}
	if ts := s.TabsOfKind(TabKind); len(ts) > 0 {
		s.ActivateTab(ts[0].ID)
		return
	}
	a.New(s.ActiveRoot())
}

// newTabItems are the "+" menu's terminals: one in the active folder, then
// one per other folder (EditorArea.tsx NewTabMenu).
func (a *Area) newTabItems() []shell.MenuItem {
	s := a.s
	roots := s.Workspace().Roots
	here := s.ActiveRoot()
	labels := shell.RootLabels(roots)
	label := "Terminal"
	if len(roots) > 1 {
		for i, r := range roots {
			if r == here {
				label = "Terminal in " + labels[i]
			}
		}
	}
	items := []shell.MenuItem{{Label: label, Keys: s.KeyHint("terminal.new"), Run: func() { a.New(here) }}}
	for i, r := range roots {
		if r != here {
			items = append(items, shell.MenuItem{Label: "Terminal in " + labels[i], Run: func() { a.New(r) }})
		}
	}
	return items
}

func (a *Area) lookup(id string) *term {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.terms[id]
}

// output writes a terminal's output to its screen, on the publishing
// goroutine (the screen is safe for concurrent use).
func (a *Area) output(e Output) {
	t := a.lookup(e.ID)
	if t == nil {
		return
	}
	_, _ = t.screen.Write(e.Data)
	if title := t.screen.Title(); title != t.lastScreenTitle.Load() {
		t.lastScreenTitle.Store(title)
		a.s.Post(func() { t.setProgramTitle(title) })
	}
	t.redraw()
}

func (a *Area) exited(e Exited) {
	t := a.lookup(e.ID)
	if t == nil || t.exitCode != nil {
		return
	}
	code := e.Code
	t.exitCode = &code
	_, _ = t.screen.Write([]byte(notice(fmt.Sprintf("the shell exited with code %d: %s starts another", code, a.newHint()))))
	a.s.SetTabDimmed(TabID(t.id), true)
	t.redraw()
}

func (a *Area) newHint() string {
	if k := a.s.KeyHint("terminal.new"); k != "" {
		return "New Terminal (" + k + ")"
	}
	return "New Terminal"
}

func (a *Area) title(e Title) {
	t := a.lookup(e.ID)
	if t == nil {
		return
	}
	if e.Info.Command != t.command {
		t.programTitle = ""
	}
	t.command = e.Info.Command
	if e.Info.Cwd != "" {
		t.cwd = e.Info.Cwd
	}
	t.retitle()
}

// notice is a dimmed line shown in a terminal (store/terminal.ts
// showNotice).
func notice(text string) string { return "\r\n\x1b[2m[" + text + "]\x1b[0m\r\n" }

// term is one terminal: its screen model, widget and what its tab shows.
type term struct {
	a      *Area
	id     string
	screen *vt.Screen
	w      *gioterm.Terminal
	redraw func()

	// The terminal's calls into the backend go out one at a time, Start
	// first, so a resize never reaches the shell before it exists or out
	// of order.
	calls sync.Mutex
	size  struct {
		sync.Mutex
		cols, rows int
	}

	lastScreenTitle atomicString

	// UI goroutine only.
	cwd, command, programTitle string
	exitCode                   *int
	disposed                   bool
}

func (t *term) resized(cols, rows int) {
	t.size.Lock()
	t.size.cols, t.size.rows = cols, rows
	t.size.Unlock()
	go func() {
		t.calls.Lock() // after Start; the last call sends the latest size
		defer t.calls.Unlock()
		t.size.Lock()
		c, r := t.size.cols, t.size.rows
		t.size.Unlock()
		if !t.disposedNow() {
			_ = t.a.b.Resize(t.id, c, r)
		}
	}()
}

// setProgramTitle: a title the program set; shells setting one at the
// prompt are ignored (store/terminal.ts setProgramTitle).
func (t *term) setProgramTitle(title string) {
	if t.command == "" {
		return
	}
	t.programTitle = title
	t.retitle()
}

func (t *term) retitle() {
	t.a.s.SetTabTitle(TabID(t.id), TabTitle(t.command, t.cwd, t.programTitle))
}

// Layout draws the terminal.
func (t *term) Layout(gtx shell.C) shell.D { return t.w.Layout(gtx, t.a.s.Theme) }

// Focus focuses the terminal when its tab is activated.
func (t *term) Focus() { t.w.Focus() }

// FocusScope: shortcuts the terminal owns stay its own.
func (t *term) FocusScope() shell.Scope {
	if t.w.Focused() {
		return shell.ScopeTerminal
	}
	return 0
}

// RequestClose asks before a live shell is stopped (EditorArea.tsx).
func (t *term) RequestClose(close func()) {
	if t.exitCode != nil {
		close()
		return
	}
	title := TabTitle(t.command, t.cwd, t.programTitle)
	if tab, ok := t.a.s.Tab(TabID(t.id)); ok {
		title = tab.Title
	}
	t.a.s.Confirm("Close "+title+"? Programs running in it (e.g. an agent) are stopped.", "Close", func(ok bool) {
		if ok {
			close()
		}
	})
}

// Dispose stops the shell and forgets the terminal.
func (t *term) Dispose() {
	a := t.a
	a.mu.Lock()
	delete(a.terms, t.id)
	t.disposed = true
	a.mu.Unlock()
	go func() {
		t.calls.Lock()
		defer t.calls.Unlock()
		a.b.Close(t.id)
		_ = t.screen.Close()
	}()
}

func (t *term) disposedNow() bool {
	t.a.mu.Lock()
	defer t.a.mu.Unlock()
	return t.disposed
}

// termInput sends the terminal's input to its shell; the screen calls it
// from a goroutine of its own.
type termInput struct {
	b  Backend
	id string
}

func (t termInput) Write(p []byte) (int, error) {
	if err := t.b.Write(t.id, string(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}

var _ io.Writer = termInput{}

type atomicString struct {
	mu sync.Mutex
	s  string
}

func (a *atomicString) Load() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.s
}

func (a *atomicString) Store(s string) {
	a.mu.Lock()
	a.s = s
	a.mu.Unlock()
}
