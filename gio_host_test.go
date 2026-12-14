//go:build gio && !headless

package main

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/app"

	"flint/internal/extensions/host"
	"flint/internal/features/extensions"
	"flint/internal/terminal"
	nativeext "flint/nativeui/extensions"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
	"flint/nativeui/terminals"
)

// The Gio host's logic that needs no window: event decoding, the areas, the
// dialogs, the menu's commands, the pickers' filters and the quit handshake.
// The shell and the areas are tested in nativeui.

// decodes is what each event the window takes decodes to.
// gioEventCase is one event and what it decodes to.
type gioEventCase struct {
	name string
	data []any
	want any
}

// gioEventCases and gioWantAreas are where an area's own test file
// (gio_<area>_test.go) adds, in its init, the cases for its decoders and its
// area name, so that areas ported in parallel never edit this file.
var (
	gioEventCases []gioEventCase
	gioWantAreas  []string
)

func TestGioDecodesTheEventsTheWindowShows(t *testing.T) {
	events := []gioEventCase{
		{eventTermData, []any{TermData{ID: "t1", Seq: 1, Data: []byte("hi")}}, terminals.Output{ID: "t1", Data: []byte("hi")}},
		{eventTermData, []any{&TermData{ID: "t1", Seq: 2, Data: []byte("ptr")}}, terminals.Output{ID: "t1", Data: []byte("ptr")}},
		{eventTermExit, []any{TermExit{ID: "t1", Code: 3}}, terminals.Exited{ID: "t1", Code: 3}},
		{eventTermTitle, []any{TermTitle{ID: "t1", Info: terminal.Info{Command: "make", Cwd: "/p"}}}, terminals.Title{ID: "t1", Info: terminal.Info{Command: "make", Cwd: "/p"}}},
		{eventFSChanged, []any{[]string{"/p/a.go", "/p/b"}}, files.Changed{Paths: []string{"/p/a.go", "/p/b"}}},
		{eventFSRescan, []any{"/p"}, files.Rescan{Root: "/p"}},
		{eventFSWarning, []any{"out of inotify watches"}, files.Warning{Message: "out of inotify watches"}},
		{host.EventChanged, nil, nativeext.Changed{}},
		{host.EventRefresh, []any{host.RefreshEvent{Extension: "x.y", View: "x.y.v"}}, host.RefreshEvent{Extension: "x.y", View: "x.y.v"}},
		{host.EventMessage, []any{host.MessageEvent{Extension: "x.y", Name: "Stats", Message: "done"}}, host.MessageEvent{Extension: "x.y", Name: "Stats", Message: "done"}},
		{host.EventOpenFile, []any{host.OpenFileEvent{Path: "/p/a.go", Line: 7}}, files.OpenFileRequest{Path: "/p/a.go", Line: 7}},
		{extensions.EventInstallRequest, []any{extensions.InstallRequest{Dir: "/ext"}}, extensions.InstallRequest{Dir: "/ext"}},
		{eventMenuOpenFolder, []any{"/q"}, files.OpenFolderRequest{Path: "/q"}},
		{eventMenuOpenRecent, nil, files.RecentRequest{}},
		{eventMenuAddProject, nil, files.AddFolderRequest{}},
		{eventBeforeClose, nil, gioBeforeClose{}},
	}
	events = append(events, gioEventCases...)
	covered := map[string]bool{}
	for _, e := range events {
		covered[e.name] = true
		got, ok := decodeGioEvent(e.name, e.data)
		if !ok {
			t.Errorf("%s: not decoded", e.name)
			continue
		}
		if !reflect.DeepEqual(got, e.want) {
			t.Errorf("%s: decoded %#v, want %#v", e.name, got, e.want)
		}
	}
	for _, name := range gioDecodedEvents() {
		if !covered[name] {
			t.Errorf("%s has a decoder but no case here", name)
		}
	}
}

func TestGioLeavesOtherEventsAndBadPayloads(t *testing.T) {
	var nilData *TermData
	for _, e := range []struct {
		name string
		data []any
	}{
		{"example:not-an-event", []any{"/p"}}, // not in the native window
		{"menu:example-not-ported", nil},      // a menu item not ported
		{eventTermData, nil},                  // no payload
		{eventTermData, []any{"text"}},        // the wrong type
		{eventTermData, []any{nilData}},       // a nil pointer
		{eventFSChanged, []any{"/p/a.go"}},    // a string, not a list
		{host.EventOpenFile, []any{42}},       // the wrong type
		{eventMenuOpenFolder, []any{nil}},     // nil
		{eventTermExit, []any{TermData{}}},    // another event's payload
		{host.EventRefresh, []any{"x.y.v"}},   // the wrong type
	} {
		if v, ok := decodeGioEvent(e.name, e.data); ok {
			t.Errorf("%s %v: decoded to %#v", e.name, e.data, v)
		}
	}
}

func TestGioDecoderNamesAreUnique(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("a second decoder for term:data was accepted")
		}
	}()
	gioEventNoData(eventTermData, struct{}{})
}

func TestGioLogsUnknownEventsOncePerNameInDebugOnly(t *testing.T) {
	var out bytes.Buffer
	u := unknownEvents{debug: true, out: &out}
	if !u.note("example:unknown") || u.note("example:unknown") || !u.note("example:other") {
		t.Fatal("note should report only the first time of each name")
	}
	if n := strings.Count(out.String(), "\n"); n != 2 || !strings.Contains(out.String(), `"example:unknown"`) {
		t.Fatalf("logged %q, want one line per name", out.String())
	}
	out.Reset()
	quiet := unknownEvents{out: &out}
	quiet.note("example:unknown")
	if out.Len() != 0 {
		t.Fatalf("logged without debug: %q", out.String())
	}
}

// testGioHost is a host whose window is never shown (no native window is
// made before Window.Event is called).
func testGioHost(a *App) *gioHost {
	return newGioHost(a, new(app.Window), "test")
}

func TestGioEmitPublishesOnTheShellsBus(t *testing.T) {
	h := testGioHost(&App{})
	h.Emit(eventFSWarning, "x") // no shell yet: dropped, no panic
	s, th := shelltest.New(t, false)
	h.ui.Store(s)
	var got []string
	th.Do(func() {
		shell.Subscribe(s.Bus, func(e files.Rescan) { got = append(got, e.Root) })
	})
	h.Emit("example:unknown", "/p")
	h.Emit("menu:example-not-ported")
	h.Emit(eventFSRescan, "/p")
	h.Emit(eventFSChanged, []string{"/p"}) // decoded, but no area takes it here
	th.Eventually(t, func() bool { return len(got) == 1 })
	if got[0] != "/p" {
		t.Fatalf("rescan %q", got)
	}
	if toasts := s.Toasts(); len(toasts) != 1 || !strings.HasPrefix(toasts[0], "Not in the native window yet (menu:example-not-ported)") {
		t.Fatalf("toasts %q", toasts)
	}
	if h.unknown.note("example:unknown") || h.unknown.note(eventFSChanged) || !h.unknown.note(eventFSRescan) {
		t.Fatal("unknown events not noted (or a handled one noted)")
	}
}

func TestGioMenuItemsAreCommands(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	h := testGioHost(a)
	s, th := shelltest.New(t, false)
	ran := make(chan string, 1)
	u := &gioUI{h: h, s: s}
	th.Do(func() { u.setMenu([]menuItem{submenu("File", action("Open Folder…", func() { ran <- "open" }))}) })
	cmd, ok := s.Commands.Get("menu:File › Open Folder…")
	if !ok || cmd.Title != "File › Open Folder…" || cmd.Category != "Menu" {
		t.Fatalf("command %+v", cmd)
	}
	th.Do(cmd.Run)
	if <-ran != "open" {
		t.Fatal("the menu action didn't run")
	}
	th.Do(func() { u.setMenu([]menuItem{action("Other", func() {})}) })
	if _, ok := s.Commands.Get("menu:File › Open Folder…"); ok {
		t.Fatal("the old menu's commands stay")
	}
}

func TestGioAreasRegistered(t *testing.T) {
	var names []string
	for _, a := range sortedGioAreas() {
		names = append(names, a.name)
	}
	want := append([]string{"files", "terminals", "extensions"}, gioWantAreas...)
	slices.Sort(names)
	slices.Sort(want)
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("areas %q, want %q", names, want)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("a second area named files was accepted")
		}
	}()
	registerGioArea(gioArea{name: "files"})
}

// waitQuestion waits until q shows a question.
func waitQuestion(t *testing.T, q *shell.Dialogs) *shell.Dialog {
	t.Helper()
	for range 500 {
		if r := q.Current(); r != nil {
			return r
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no question shown")
	return nil
}

// Ask and Choose are the window's dialogs (shell.Dialogs; the queue itself
// is tested in nativeui/shell).
func TestGioDialogAnswers(t *testing.T) {
	h := testGioHost(&App{})
	ctx := context.Background()

	ok := make(chan bool)
	go func() { ok <- h.Ask(ctx, "Install?", "It runs a program.", "Install") }()
	r := waitQuestion(t, h.dialogs)
	if r.Title != "Install?" || !reflect.DeepEqual(r.Buttons, []string{"Install"}) || r.Default != shell.DialogCancel {
		t.Fatalf("question = %+v", r)
	}
	h.dialogs.Answer(r, 0)
	if !<-ok {
		t.Fatal("Ask = false after the ok button")
	}

	go func() { ok <- h.Ask(ctx, "Install?", "", "Install") }()
	h.dialogs.Answer(waitQuestion(t, h.dialogs), shell.DialogCancel)
	if <-ok {
		t.Fatal("Ask = true after Cancel")
	}

	chosen := make(chan string)
	go func() { chosen <- h.Choose(ctx, "Quit?", "", []string{"Save", "Discard"}) }()
	h.dialogs.Answer(waitQuestion(t, h.dialogs), 1)
	if got := <-chosen; got != "Discard" {
		t.Fatalf("Choose = %q, want Discard", got)
	}
	go func() { chosen <- h.Choose(ctx, "Quit?", "", []string{"Save", "Discard"}) }()
	h.dialogs.Answer(waitQuestion(t, h.dialogs), shell.DialogCancel)
	if got := <-chosen; got != "" {
		t.Fatalf("Choose after Cancel = %q", got)
	}
	if h.dialogs.Current() != nil {
		t.Fatal("a question is still shown")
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
