//go:build gio && !headless

package main

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/key"

	"flint/internal/extensions/host"
	"flint/internal/features/extensions"
	"flint/internal/terminal"
	"flint/internal/workspace"
)

// The Gio host's logic that needs no window: event routing, the dialog
// queue, the command list, the pickers' filters and the quit handshake.

// recordSink records what the router asked of the window.
type recordSink struct {
	mu    sync.Mutex
	calls []string
}

func (r *recordSink) add(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, fmt.Sprintf(format, args...))
}

func (r *recordSink) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

func (r *recordSink) termOutput(id string, data []byte) { r.add("output %s %q", id, data) }
func (r *recordSink) termExited(id string, code int)    { r.add("exit %s %d", id, code) }
func (r *recordSink) termTitle(id string, info terminal.Info) {
	r.add("title %s %s %s", id, info.Command, info.Cwd)
}
func (r *recordSink) filesChanged(paths []string) { r.add("changed %v", paths) }
func (r *recordSink) rootRescan(root string)      { r.add("rescan %s", root) }
func (r *recordSink) notice(text string)          { r.add("notice %s", text) }
func (r *recordSink) extensionsChanged()          { r.add("extensions") }
func (r *recordSink) extensionRefresh(ext, view, key string) {
	r.add("refresh %s %s %s", ext, view, key)
}
func (r *recordSink) openFile(path string, line int) { r.add("open %s %d", path, line) }
func (r *recordSink) installRequest(req extensions.InstallRequest) {
	r.add("install %s %s", req.Dir, req.Error)
}
func (r *recordSink) openFolder(path string) { r.add("folder %s", path) }
func (r *recordSink) openRecent()            { r.add("recent") }
func (r *recordSink) addFolder()             { r.add("add") }
func (r *recordSink) beforeClose()           { r.add("before-close") }

var _ gioSink = (*recordSink)(nil)

func TestGioRoutesTheEventsTheWindowShows(t *testing.T) {
	events := []struct {
		name string
		data []any
		want string
	}{
		{eventTermData, []any{TermData{ID: "t1", Seq: 1, Data: []byte("hi")}}, `output t1 "hi"`},
		{eventTermData, []any{&TermData{ID: "t1", Seq: 2, Data: []byte("ptr")}}, `output t1 "ptr"`},
		{eventTermExit, []any{TermExit{ID: "t1", Code: 3}}, "exit t1 3"},
		{eventTermTitle, []any{TermTitle{ID: "t1", Info: terminal.Info{Command: "make", Cwd: "/p"}}}, "title t1 make /p"},
		{eventFSChanged, []any{[]string{"/p/a.go", "/p/b"}}, "changed [/p/a.go /p/b]"},
		{eventFSRescan, []any{"/p"}, "rescan /p"},
		{eventFSWarning, []any{"out of inotify watches"}, "notice out of inotify watches"},
		{host.EventChanged, nil, "extensions"},
		{host.EventRefresh, []any{host.RefreshEvent{Extension: "x.y", View: "x.y.v"}}, "refresh x.y x.y.v "},
		{host.EventMessage, []any{host.MessageEvent{Extension: "x.y", Name: "Stats", Message: "done"}}, "notice Stats: done"},
		{host.EventOpenFile, []any{host.OpenFileEvent{Path: "/p/a.go", Line: 7}}, "open /p/a.go 7"},
		{extensions.EventInstallRequest, []any{extensions.InstallRequest{Dir: "/ext"}}, "install /ext "},
		{eventMenuOpenFolder, []any{"/q"}, "folder /q"},
		{eventMenuOpenRecent, nil, "recent"},
		{eventMenuAddProject, nil, "add"},
		{eventBeforeClose, nil, "before-close"},
	}
	for _, e := range events {
		s := &recordSink{}
		if !routeEvent(s, e.name, e.data) {
			t.Errorf("%s: not handled", e.name)
			continue
		}
		if got := s.got(); len(got) != 1 || got[0] != e.want {
			t.Errorf("%s: window got %q, want %q", e.name, got, e.want)
		}
	}
}

func TestGioLeavesOtherEventsAndBadPayloads(t *testing.T) {
	var nilData *TermData
	for _, e := range []struct {
		name string
		data []any
	}{
		{"git:changed", []any{"/p"}},        // not in the native window
		{"menu:settings", nil},              // a menu item not ported
		{eventTermData, nil},                // no payload
		{eventTermData, []any{"text"}},      // the wrong type
		{eventTermData, []any{nilData}},     // a nil pointer
		{eventFSChanged, []any{"/p/a.go"}},  // a string, not a list
		{host.EventOpenFile, []any{42}},     // the wrong type
		{eventMenuOpenFolder, []any{nil}},   // nil
		{eventTermExit, []any{TermData{}}},  // another event's payload
		{host.EventRefresh, []any{"x.y.v"}}, // the wrong type
	} {
		s := &recordSink{}
		if routeEvent(s, e.name, e.data) {
			t.Errorf("%s %v: handled", e.name, e.data)
		}
		if got := s.got(); len(got) != 0 {
			t.Errorf("%s %v: window got %q", e.name, e.data, got)
		}
	}
}

func TestGioLogsUnknownEventsOncePerNameInDebugOnly(t *testing.T) {
	var out bytes.Buffer
	u := unknownEvents{debug: true, out: &out}
	if !u.note("git:changed") || u.note("git:changed") || !u.note("agent:event") {
		t.Fatal("note should report only the first time of each name")
	}
	if n := strings.Count(out.String(), "\n"); n != 2 || !strings.Contains(out.String(), `"git:changed"`) {
		t.Fatalf("logged %q, want one line per name", out.String())
	}
	out.Reset()
	quiet := unknownEvents{out: &out}
	quiet.note("git:changed")
	if out.Len() != 0 {
		t.Fatalf("logged without debug: %q", out.String())
	}
}

// testGioHost is a host whose window is never shown (no native window is
// made before Window.Event is called).
func testGioHost(a *App) *gioHost {
	return newGioHost(a, new(app.Window), "test")
}

func TestGioEmitTellsAboutMenuItemsNotPorted(t *testing.T) {
	h := testGioHost(&App{})
	s := &recordSink{}
	h.sink = s
	h.Emit("git:changed", "/p")
	h.Emit(eventMenuSettings)
	h.Emit(eventFSRescan, "/p")
	got := s.got()
	if len(got) != 2 || !strings.HasPrefix(got[0], "notice Not in the native window yet (menu:settings)") || got[1] != "rescan /p" {
		t.Fatalf("window got %q", got)
	}
	// Without a window content nothing panics.
	h.sink = nil
	h.Emit(eventTermData, TermData{ID: "x"})
}

// waitQuestion waits until q shows a question.
func waitQuestion(t *testing.T, q *dialogQueue) *dialogReq {
	t.Helper()
	for range 500 {
		if r := q.current(); r != nil {
			return r
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no question shown")
	return nil
}

func TestGioDialogAnswers(t *testing.T) {
	h := testGioHost(&App{})
	ctx := context.Background()

	ok := make(chan bool)
	go func() { ok <- h.Ask(ctx, "Install?", "It runs a program.", "Install") }()
	r := waitQuestion(t, &h.dialogs)
	if r.title != "Install?" || !reflect.DeepEqual(r.buttons, []string{"Install"}) || r.cancelLabel != "Cancel" {
		t.Fatalf("question = %+v", r)
	}
	h.dialogs.answer(r, 0)
	if !<-ok {
		t.Fatal("Ask = false after the ok button")
	}

	go func() { ok <- h.Ask(ctx, "Install?", "", "Install") }()
	h.dialogs.answer(waitQuestion(t, &h.dialogs), dialogCancel)
	if <-ok {
		t.Fatal("Ask = true after Cancel")
	}

	chosen := make(chan string)
	go func() { chosen <- h.Choose(ctx, "Quit?", "", []string{"Save", "Discard"}) }()
	h.dialogs.answer(waitQuestion(t, &h.dialogs), 1)
	if got := <-chosen; got != "Discard" {
		t.Fatalf("Choose = %q, want Discard", got)
	}
	go func() { chosen <- h.Choose(ctx, "Quit?", "", []string{"Save", "Discard"}) }()
	r = waitQuestion(t, &h.dialogs)
	h.dialogs.answer(r, 5) // no such button: ignored
	if h.dialogs.current() != r {
		t.Fatal("an answer out of range closed the question")
	}
	h.dialogs.answer(r, dialogCancel)
	if got := <-chosen; got != "" {
		t.Fatalf("Choose after Cancel = %q", got)
	}
	if h.dialogs.current() != nil {
		t.Fatal("a question is still shown")
	}
}

func TestGioDialogEndsWithItsContext(t *testing.T) {
	q := &dialogQueue{}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan int)
	go func() { got <- q.ask(ctx, "Run?", "", []string{"Run"}, "") }()
	r := waitQuestion(t, q)
	cancel()
	if i := <-got; i != dialogCancel {
		t.Fatalf("ask = %d after the context ended, want Cancel", i)
	}
	if q.current() != nil {
		t.Fatal("the question stays on screen after its context ended")
	}
	q.answer(r, 0) // too late: ignored, and nothing blocks
}

func TestGioDialogsQueueInOrder(t *testing.T) {
	changed := 0
	var mu sync.Mutex
	q := &dialogQueue{changed: func() { mu.Lock(); changed++; mu.Unlock() }}
	ctx := context.Background()
	first, second := make(chan int), make(chan int)
	go func() { first <- q.ask(ctx, "first", "", []string{"A"}, "Close") }()
	r1 := waitQuestion(t, q)
	go func() { second <- q.ask(ctx, "second", "", []string{"B"}, "") }()
	for range 500 {
		q.mu.Lock()
		n := len(q.reqs)
		q.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if q.current() != r1 || r1.cancelLabel != "Close" {
		t.Fatal("the first question isn't the one shown")
	}
	q.answer(r1, 0)
	r2 := waitQuestion(t, q)
	if r2.title != "second" {
		t.Fatalf("next question = %q", r2.title)
	}
	q.answer(r2, dialogCancel)
	if <-first != 0 || <-second != dialogCancel {
		t.Fatal("wrong answers")
	}
	mu.Lock()
	defer mu.Unlock()
	if changed < 4 {
		t.Fatalf("the window was asked for %d frames, want one per change", changed)
	}
}

func TestGioDialogKeysChooseCancel(t *testing.T) {
	for _, n := range []key.Name{key.NameEscape, key.NameReturn, key.NameEnter} {
		if a, ok := dialogKey(n); !ok || a != dialogCancel {
			t.Errorf("%s: %d %v, want Cancel", n, a, ok)
		}
	}
	if _, ok := dialogKey("A"); ok {
		t.Error("A answers the dialog")
	}
}

func TestGioMenuCommands(t *testing.T) {
	var ran []string
	do := func(s string) func() { return func() { ran = append(ran, s) } }
	items := []menuItem{
		submenu("flint", menuItem{Role: roleAbout}, menuSeparator, menuItem{Role: roleHide}, menuItem{Role: roleQuit}),
		submenu("File",
			action("Open Folder…", do("open")),
			submenu("Open Recent", action("api — ~/src", do("recent")), menuItem{Label: "No Recent Folders", Disabled: true}),
			submenu("Empty"),
			menuSeparator,
			menuItem{Label: "Quit and Stop Background Sessions", Action: do("stop"), Hidden: true},
		),
		{Role: roleEditMenu},
	}
	cmds := menuCommands(items, do("about"), do("quit"))
	var labels []string
	for _, c := range cmds {
		labels = append(labels, c.label)
		c.run()
	}
	want := []string{"flint › About Flint", "flint › Quit", "File › Open Folder…", "File › Open Recent › api — ~/src"}
	if !reflect.DeepEqual(labels, want) {
		t.Fatalf("labels = %q, want %q", labels, want)
	}
	if !reflect.DeepEqual(ran, []string{"about", "quit", "open", "recent"}) {
		t.Fatalf("ran %q", ran)
	}
}

// The real menu: every item the user can choose on this system is a command.
func TestGioMenuCommandsOfBuildMenu(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	cmds := menuCommands(a.buildMenu(), func() {}, func() {})
	var labels []string
	for _, c := range cmds {
		labels = append(labels, c.label)
	}
	for _, want := range []string{"File › Open Folder…", "File › Add Folder to Workspace…", "Help › Check Tools…"} {
		if !strings.Contains(strings.Join(labels, "\n"), want) {
			t.Errorf("no command %q in %q", want, labels)
		}
	}
}

func TestGioFilterCommands(t *testing.T) {
	cmds := []command{{label: "File › Open Folder…"}, {label: "File › Quit"}, {label: "Help › Show Logs in File Manager"}}
	label := func(cs []command) []string {
		var out []string
		for _, c := range cs {
			out = append(out, c.label)
		}
		return out
	}
	if got := label(filterCommands(cmds, "  ")); len(got) != 3 {
		t.Errorf("empty query: %q", got)
	}
	if got := label(filterCommands(cmds, "file QUIT")); !reflect.DeepEqual(got, []string{"File › Quit"}) {
		t.Errorf("file QUIT: %q", got)
	}
	if got := label(filterCommands(cmds, "file")); len(got) != 3 {
		t.Errorf("file: %q (File Manager counts)", got)
	}
	if got := filterCommands(cmds, "nothing"); len(got) != 0 {
		t.Errorf("nothing: %q", label(got))
	}
}

func TestGioPalette(t *testing.T) {
	var p palette
	ran := ""
	p.show("Commands", []command{{label: "Save", run: func() { ran = "save" }}, {label: "New Terminal"}, {label: "File › Quit"}})
	if !p.open || p.sel != 0 || len(p.shown) != 3 {
		t.Fatalf("after show: %+v", p)
	}
	p.move(-1)
	if p.sel != 0 {
		t.Fatal("moved above the first")
	}
	p.move(5)
	if p.sel != 2 {
		t.Fatalf("sel = %d, want the last", p.sel)
	}
	p.setQuery("sa")
	if len(p.shown) != 1 || p.sel != 0 {
		t.Fatalf("filtered: %v sel %d", p.shown, p.sel)
	}
	c, ok := p.choose()
	if !ok || c.label != "Save" || p.open {
		t.Fatalf("choose = %q %v, open %v", c.label, ok, p.open)
	}
	c.run()
	if ran != "save" {
		t.Fatal("the command didn't run")
	}
	p.show("Commands", nil)
	if _, ok := p.choose(); ok {
		t.Fatal("chose from an empty list")
	}
}

func TestGioPickerFilters(t *testing.T) {
	for _, tt := range []struct {
		filters []fileFilter
		want    []string
	}{
		{nil, nil},
		{[]fileFilter{{"Images", "*.png;*.jpg"}, {"SQL", "*.sql"}}, []string{".png", ".jpg", ".sql"}},
		{[]fileFilter{{"Images", "*.png"}, {"All", "*"}}, nil}, // can't express "*": no filter at all
		{[]fileFilter{{"Make", "Makefile"}}, nil},
		{[]fileFilter{{"Tar", "*.tar.gz"}}, nil},
	} {
		if got := filterExtensions(tt.filters); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("filterExtensions(%v) = %q, want %q", tt.filters, got, tt.want)
		}
	}
	if pickerSupported("js") || !pickerSupported("linux") {
		t.Error("pickerSupported")
	}
}

func TestGioOpenURLOpensOnlyWebLinks(t *testing.T) {
	h := testGioHost(&App{})
	for _, link := range []string{"file:///etc/passwd", "/etc/passwd", "javascript:alert(1)", "https://", "-n"} {
		if err := h.OpenURL(link); err == nil {
			t.Errorf("OpenURL(%q) = nil", link)
		}
	}
}

func TestGioChangedDirs(t *testing.T) {
	listed := map[string][]workspace.Entry{"/p": nil, "/p/src": nil}
	got := changedDirs([]string{"/p/src/a.go", "/p/src", "/p/b.go", "/p/gone/c.go", "/q/d.go"}, listed)
	if !reflect.DeepEqual(got, []string{"/p/src", "/p"}) {
		t.Fatalf("changedDirs = %q", got)
	}
}

// Quit runs the quit handshake first (app:before-close goes to the window),
// and closes the window only once it is done.
func TestGioQuitAsksFirst(t *testing.T) {
	a := &App{}
	var events []string
	a.emitHook = func(name string, _ ...any) { events = append(events, name) }
	h := testGioHost(a)
	a.ui = h
	h.Quit()
	if len(h.takeWinOps()) != 0 {
		t.Fatal("the window closes before the handshake")
	}
	if !reflect.DeepEqual(events, []string{eventBeforeClose}) {
		t.Fatalf("events = %q", events)
	}
	(&AppAPI{app: a}).Quit() // the window's answer: quit
	if n := len(h.takeWinOps()); n != 1 {
		t.Fatalf("%d window actions after the handshake, want the close", n)
	}
}

func TestGioHostQueuesWindowWork(t *testing.T) {
	h := testGioHost(&App{})
	h.SetTitle("api — flint")
	h.Raise()
	if n := len(h.takeWinOps()); n != 2 {
		t.Fatalf("%d window actions, want 2", n)
	}
	h.CopyText("hello")
	if s, ok := h.takeClip(); !ok || s != "hello" {
		t.Fatalf("clipboard %q %v", s, ok)
	}
	if _, ok := h.takeClip(); ok {
		t.Fatal("copied twice")
	}
	done := false
	h.post(func() { done = true })
	for _, f := range h.takePosts() {
		f()
	}
	if !done {
		t.Fatal("post didn't run")
	}
	items := []menuItem{action("A", func() {})}
	h.SetMenu(items)
	if got := h.menuItems(); len(got) != 1 || got[0].Label != "A" {
		t.Fatalf("menu = %+v", got)
	}
}
