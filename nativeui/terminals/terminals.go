// Package terminals is the terminal area of Flint's native window
// (docs/design/native-ui.md): any number of shells, each in an editor tab
// of kind "terminal", as in the web UI (store/terminal.ts,
// components/editor/EditorArea.tsx, lib/terminalTitle.ts; there is no
// bottom panel there). It ports what the native window had of them; what is
// not here yet (agent state, tags, Claude
// terminals) is listed in the design doc.
package terminals

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gioui.org/layout"

	iremote "flint/internal/remote"
	"flint/internal/terminal"
	"flint/nativeui/session"
	"flint/nativeui/shell"
	gioterm "flint/nativeui/terminal"
	"flint/nativeui/terminal/vt"
)

// Backend is what the area calls: TerminalAPI's methods, SessionAPI.Live
// and the app's link opener. Every call is made off the UI goroutine.
type Backend interface {
	// Start starts a shell in cwd with extra environment variables (a
	// tag's AWS_PROFILE…; nil for none).
	Start(id, cwd string, cols, rows int, env map[string]string) error
	// Attach shows a shell the background host kept running (its buffered
	// output is replayed on Output).
	Attach(id string) error
	// ClaudeCommand is the line that starts Claude Code with Flint's hooks
	// in folder (an error for an untrusted folder says why).
	ClaudeCommand(folder string) (string, error)
	// Live is what the background host holds (SessionAPI.Live).
	Live() Live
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
	// AgentState: what an agent CLI in a terminal reported (term:agent:
	// working, waiting, done, idle). The agents area owns term:agent; the
	// adapter hands its agents.TerminalAgent on as this.
	AgentState struct {
		ID, State string
	}
	// AgentChanged is published when a terminal's agent state changed,
	// from Prev to Next ("" for none), with the folder and command Go read
	// from the process (store/terminal.ts calls terminalAgentChanged): the
	// platform area tells the user, as for a chat.
	AgentChanged struct {
		ID, Cwd, Command, Prev, Next string
	}
	// Gone is published when a terminal's shell exited or its tab closed:
	// an agent that waited there waits no more (store/terminal.ts
	// tabClosed).
	Gone struct{ ID string }
	// NewRequest opens a terminal (store/terminal.ts create with its
	// CreateOptions): in Cwd ("" for the home folder), for other areas
	// (git's "open terminal there", the file tree's "Open in Terminal", an
	// extension's terminal, a session restore).
	NewRequest struct {
		Cwd string
		// Title is a fixed tab name; "" names the tab after what runs.
		Title string
		// Input is typed into the shell once it started (a command line,
		// Return included).
		Input string
		// Restored is output from before a restart, shown dimmed first.
		Restored string
		// Background opens the tab without switching to it.
		Background bool
		// Project is the workspace folder the terminal is for (Cwd if "").
		Project string
		// Env are extra environment variables of the shell.
		Env map[string]string
		// Tag is shown first in the tab name ("aws:prod").
		Tag string
		// AttachID shows the background host's terminal of this id instead
		// of starting a shell (a new one starts should it be gone).
		AttachID string
		// Machine opens a shell on that machine of Settings ▸ Machines
		// (store/terminal.ts create with opts.machine): the id is
		// "<machine>:<session>", the shell starts in the remote home (Cwd
		// and Env are not sent) through RemoteBackend.StartRemote, and a
		// failure ends the tab instead of starting a local shell.
		// MachineName is shown before the title ("<name> ▸ <title>").
		Machine, MachineName string
		// EndedWith opens the tab ended, showing this text and starting
		// nothing (a restored terminal whose machine is gone).
		EndedWith string
	}
)

// RemoteBackend is implemented by a Backend that can start shells on
// remote machines (TerminalAPI.StartRemote). Without it a NewRequest with
// a Machine fails in its tab.
type RemoteBackend interface {
	StartRemote(id string, cols, rows int) error
}

// Live is what the background host holds (main's LiveTerminals).
type Live struct {
	// Background: this run's terminals are in the background host.
	Background bool
	Terminals  []LiveTerminal
	// Notice says, once, why background terminals are off although on.
	Notice string
}

// LiveTerminal is a terminal the host holds.
type LiveTerminal struct {
	ID      string
	Running bool
}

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
	return TaggedTitle(command, cwd, programTitle, "")
}

// TaggedTitle is TabTitle with the terminal's tag first ("aws:prod · ~").
func TaggedTitle(command, cwd, programTitle, tag string) string {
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
	if tag != "" {
		return tag + " · " + name
	}
	return name
}

// Badge is what a terminal agent's state shows on its tab, with the theme
// colour and the hint; "" for none (lib/agentList.ts terminalBadge).
func Badge(state string) (label, colorVar, hint string) {
	switch state {
	case "working":
		return "working", "--info", "The agent in this terminal is working"
	case "waiting":
		return "waiting", "--warn", "The agent in this terminal waits for you"
	case "done":
		return "done", "--ok", "The agent in this terminal finished its turn"
	}
	return "", "", ""
}

// BackgroundLabel is a background terminal's line in the list
// (lib/backgroundTerminals.ts backgroundTerminalLabel).
func BackgroundLabel(t LiveTerminal, index int) string {
	id := t.ID
	if len(id) > 8 {
		id = id[:8]
	}
	state := "ended"
	if t.Running {
		state = "running"
	}
	return fmt.Sprintf("Terminal %d (%s) — %s", index+1, id, state)
}

// Unclaimed are the host's terminals no open tab shows, in its order.
func Unclaimed(live []LiveTerminal, open []string) []LiveTerminal {
	var out []LiveTerminal
	for _, t := range live {
		if !slices.Contains(open, t.ID) {
			out = append(out, t)
		}
	}
	return out
}

// Area is the terminal area.
type Area struct {
	s *shell.Shell
	b Backend
	// NewID makes a terminal's id; random by default.
	NewID func() string

	mu    sync.Mutex
	terms map[string]*term // guarded by mu: Output looks terminals up off the UI goroutine

	agents *agentIn // the agent CLIs saved with the session

	live      Live    // what the background host held, as last asked
	listClose func()  // closes the Background Terminals list
	list      *bgList // its state while open

	machines map[string]MachineView // the remote area's Machines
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
		shell.Command{ID: "terminal.newClaude", Title: "New Claude Terminal", Category: "Terminal", Keywords: "claude agent hooks status",
			Run: a.NewClaude},
		shell.Command{ID: "terminal.new", Title: "New Terminal", Category: "Terminal", Keywords: "shell",
			Run: func() { a.New(s.ActiveRoot()) }},
		shell.Command{ID: "terminal.background", Title: "Show Background Terminals…", Category: "Terminal", Keywords: "attach detach sessions host",
			When: func() bool { return a.live.Background }, Run: a.ShowBackground},
	)
	s.AddNewTabItems(50, a.newTabItems)
	s.AddTitleItem(shell.BarItem{ID: "terminals.toggle", Side: shell.Right, Order: 31, Draw: s.KindDraw("terminal"), IconSize: 16,
		Tooltip: func() string {
			return "Terminal (" + s.KeyHint("terminal.toggle") + ") · new terminal " + s.KeyHint("terminal.new")
		},
		OnClick: a.Toggle})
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
	shell.Subscribe(s.Bus, a.agentState)
	a.followMachines()
	shell.Subscribe(s.Bus, func(r NewRequest) { a.Create(r) })
	shell.Subscribe(s.Bus, func(e shell.WorkspaceChanged) {
		root := e.Workspace.Root()
		if root == "" || !e.Workspace.Trusted[root] || len(s.TabsOfKind(TabKind)) > 0 {
			return
		}
		// After the session's restore, when it left no terminal (App.tsx).
		first := func() {
			if len(s.TabsOfKind(TabKind)) == 0 && s.Workspace().Root() == root {
				a.New(root)
			}
		}
		if !s.Bus.Publish(session.AfterRestore{Root: root, Run: first}) {
			first()
		}
	})
	a.publishSession()
	return a
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Start asks the background host what it holds (for Show Background
// Terminals) and shows, once, why it is off although switched on
// (backgroundTerminals.ts refreshBackgroundTerminals).
func (a *Area) Start() { a.fetchLive(nil) }

func (a *Area) fetchLive(done func()) {
	shell.Go(a.s, func() (Live, error) { return a.b.Live(), nil }, func(l Live, _ error) {
		if l.Notice != "" {
			a.s.Toast(l.Notice, shell.ToastError)
		}
		a.live = l
		if done != nil {
			done()
		}
		a.s.Invalidate()
	})
}

// New opens a terminal in cwd ("" for the home folder) in a new tab and
// starts its shell; it returns the terminal's id.
func (a *Area) New(cwd string) string { return a.Create(NewRequest{Cwd: cwd}) }

// NewClaude opens a terminal in the active folder typing Claude Code's
// command with Flint's hooks (store/terminalAgent.ts newClaudeTerminal).
func (a *Area) NewClaude() {
	root := a.s.ActiveRoot()
	shell.Go(a.s, func() (string, error) { return a.b.ClaudeCommand(root) }, func(line string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.Create(NewRequest{Cwd: root, Input: line})
	})
}

// Create opens a terminal as r says and returns its id.
func (a *Area) Create(r NewRequest) string {
	cwd := r.Cwd
	id := r.AttachID
	if r.Machine != "" {
		cwd, id = "", r.Machine+":"+a.NewID()
	}
	if id == "" {
		id = a.NewID()
	}
	project := r.Project
	if project == "" {
		project = cwd
	}
	t := &term{a: a, id: id, cwd: cwd, tag: r.Tag, pinned: r.Title, machine: r.Machine, machineName: r.MachineName,
		env: r.Env, project: project}
	// A restored terminal on a machine re-attaches there and never starts
	// a local shell (store/terminal.ts create with attachId).
	remoteAttach := r.Machine == "" && iremote.IsRemoteID(id)
	if remoteAttach {
		t.machine, _, _ = iremote.SplitID(id)
		t.project = r.Project
	}
	if n := a.knownName(t.machine); t.machine != "" && n != "" {
		t.machineName = n // the label of Settings ▸ Machines (store/terminal.ts tabTitle)
	}
	if t.machineName == "" {
		t.machineName = t.machine
	}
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
	if r.EndedWith != "" {
		_, _ = t.screen.Write([]byte("\x1b[2m" + strings.ReplaceAll(r.EndedWith, "\n", "\r\n") + "\x1b[0m\r\n"))
	} else if r.Restored != "" {
		_, _ = t.screen.Write([]byte("\x1b[2m" + strings.ReplaceAll(r.Restored, "\n", "\r\n") + "\r\n── restored ──\x1b[0m\r\n"))
	}
	title := r.Title
	if title == "" {
		title = t.titled(TaggedTitle("", cwd, "", r.Tag))
	}
	tab := shell.Tab{ID: TabID(id), Kind: TabKind, Title: title, Tip: cwd, Path: cwd, Content: t}
	if r.Background {
		a.s.AddTab(tab)
	} else {
		a.s.OpenTab(tab)
	}
	if t.machine != "" {
		t.showMachineBadge()
	}
	env, input, attach := r.Env, r.Input, r.AttachID != ""
	if r.EndedWith != "" {
		code := -1
		t.exitCode = &code
		a.s.SetTabDimmed(TabID(id), true)
		t.calls.Unlock()
		return id
	}
	if remoteAttach {
		go func() {
			defer t.calls.Unlock()
			cols, rows := t.screen.Size()
			err := a.b.Attach(id)
			if err == nil {
				err = a.b.Resize(id, cols, rows)
			}
			if err != nil {
				a.s.Post(func() { a.failRemote(t, err) })
			}
		}()
		return id
	}
	if r.Machine != "" {
		go func() {
			defer t.calls.Unlock()
			cols, rows := t.screen.Size()
			err := errors.New("remote machines are not available")
			if rb, ok := a.b.(RemoteBackend); ok {
				err = rb.StartRemote(id, cols, rows)
			}
			if err != nil {
				// A terminal on a machine is never replaced by a local
				// shell: the tab says why and ends (failRemoteTerminal).
				a.s.Post(func() { a.failRemote(t, err) })
			}
		}()
		return id
	}
	go func() {
		defer t.calls.Unlock()
		cols, rows := t.screen.Size()
		start := func() error { return a.b.Start(id, cwd, cols, rows, env) }
		var err error
		if attach {
			// Attaching replays what the host kept; the resize then fits
			// the program to this window. Should the shell be gone, a new
			// one starts (TerminalView.tsx startSession).
			if err = a.b.Attach(id); err == nil {
				err = a.b.Resize(id, cols, rows)
			} else {
				err = start()
			}
		} else {
			err = start()
		}
		if err != nil {
			_, _ = t.screen.Write([]byte(notice("the terminal could not start: " + err.Error())))
			t.redraw()
			return
		}
		if input != "" {
			_ = a.b.Write(id, input+"\r")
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
	a.s.Bus.Publish(Gone{ID: t.id})
	_, _ = t.screen.Write([]byte(notice(fmt.Sprintf("the shell exited with code %d: %s starts another", code, a.newHint()))))
	a.s.SetTabDimmed(TabID(t.id), true)
	t.agent = ""
	t.showMachineBadge()
	t.redraw()
	a.s.Bus.Publish(session.Changed{})
}

// failRemote ends a terminal on a machine that could not start
// (store/terminal.ts failRemoteTerminal and the toast of TerminalView.tsx).
func (a *Area) failRemote(t *term, err error) {
	if t.exitCode != nil || t.disposedNow() {
		return
	}
	code := -1
	t.exitCode = &code
	_, _ = t.screen.Write([]byte(notice(err.Error())))
	a.s.SetTabDimmed(TabID(t.id), true)
	a.s.Toast("Terminal failed: "+err.Error(), shell.ToastError)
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
	a.s.Bus.Publish(session.Changed{})
}

func (a *Area) agentState(e AgentState) {
	t := a.lookup(e.ID)
	if t == nil || t.exitCode != nil {
		return
	}
	label, col, _ := Badge(e.State)
	if prev := t.agent; prev != e.State {
		a.s.Bus.Publish(AgentChanged{ID: t.id, Cwd: t.cwd, Command: t.command, Prev: prev, Next: e.State})
	}
	t.agent = e.State
	if label == "" {
		t.showMachineBadge()
		return
	}
	a.s.SetTabBadge(TabID(t.id), label, col)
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
	tag, pinned                string // pinned: a fixed title
	agent                      string // the agent CLI's state
	machine, machineName       string // a terminal on a machine
	env                        map[string]string
	project                    string // the workspace folder it is for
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
	if t.pinned != "" {
		return
	}
	t.a.s.SetTabTitle(TabID(t.id), t.titled(TaggedTitle(t.command, t.cwd, t.programTitle, t.tag)))
}

// titled puts the machine before a remote terminal's title
// (lib/machines.ts remoteTabTitle).
func (t *term) titled(title string) string {
	if t.machine == "" {
		return title
	}
	return t.machineName + " ▸ " + title
}

// Layout draws the terminal.
// A terminal on a machine has the machine's banner above it.
func (t *term) Layout(gtx shell.C) shell.D {
	b := t.banner()
	if b == nil {
		return t.w.Layout(gtx, t.a.s.Theme)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(b),
		layout.Flexed(1, func(gtx shell.C) shell.D { return t.w.Layout(gtx, t.a.s.Theme) }))
}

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
	a.s.Bus.Publish(Gone{ID: t.id})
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
