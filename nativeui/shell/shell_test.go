package shell

import (
	"context"
	"image"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"flint/nativeui/theme"
)

// The shell's registries, keymap, dispatcher, bus and tab logic, without a
// window: a Shell made with no Host runs Post at once.

func newTestShell(t *testing.T, mac bool) *Shell {
	t.Helper()
	return New(Options{Theme: theme.Default(true), Mac: mac})
}

func TestBusDeliversByType(t *testing.T) {
	var posted []func()
	b := NewBus(func(f func()) { posted = append(posted, f) })
	type A struct{ N int }
	type B struct{ S string }
	var gotA []int
	var direct []string
	cancel := Subscribe(b, func(a A) { gotA = append(gotA, a.N) })
	SubscribeDirect(b, func(v B) { direct = append(direct, v.S) })

	if !b.Publish(A{1}) || !b.Publish(B{"x"}) {
		t.Fatal("Publish reported no subscriber")
	}
	if b.Publish(struct{}{}) || b.Publish(nil) {
		t.Fatal("Publish of an unsubscribed type or nil reported a subscriber")
	}
	if len(gotA) != 0 || !reflect.DeepEqual(direct, []string{"x"}) {
		t.Fatalf("before the posts ran: %v %v", gotA, direct)
	}
	b.Publish(A{2})
	for _, f := range posted {
		f()
	}
	if !reflect.DeepEqual(gotA, []int{1, 2}) {
		t.Fatalf("got %v, want in order", gotA)
	}
	cancel()
	if b.Publish(A{3}) || b.Subscribed(A{}) {
		t.Fatal("still subscribed after cancel")
	}
	if !b.Subscribed(B{}) {
		t.Fatal("Subscribed(B) = false")
	}
}

func TestBusIsSafeForConcurrentUse(t *testing.T) {
	b := NewBus(nil)
	type E struct{}
	var mu sync.Mutex
	n := 0
	Subscribe(b, func(E) { mu.Lock(); n++; mu.Unlock() })
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				b.Publish(E{})
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 50 {
			Subscribe(b, func(E) {})()
		}
	}()
	wg.Wait()
	if n != 800 {
		t.Fatalf("n = %d, want 800", n)
	}
}

func TestParseAndFormatKeys(t *testing.T) {
	for _, tt := range []struct {
		keys string
		mac  bool
		want Chord
		show string
	}{
		{"Mod+Shift+P", false, Chord{"P", key.ModCtrl | key.ModShift}, "Ctrl+Shift+P"},
		{"Mod+Shift+P", true, Chord{"P", key.ModCommand | key.ModShift}, "⇧⌘P"},
		{"Ctrl+Tab", true, Chord{key.NameTab, key.ModCtrl}, "⌃⇥"},
		{"Meta+K", false, Chord{"K", key.ModSuper}, "Super+K"},
		{"Alt+Enter", false, Chord{key.NameReturn, key.ModAlt}, "Alt+Enter"},
		{"Mod++", false, Chord{"+", key.ModCtrl}, "Ctrl++"},
		{"F5", false, Chord{key.NameF5, 0}, "F5"},
		{"Mod+[", true, Chord{"[", key.ModCommand}, "⌘["},
	} {
		got, err := ParseKeys(tt.keys, tt.mac)
		if err != nil || got != tt.want {
			t.Errorf("ParseKeys(%q, %v) = %+v, %v; want %+v", tt.keys, tt.mac, got, err, tt.want)
		}
		if s := FormatKeys(tt.keys, tt.mac); s != tt.show {
			t.Errorf("FormatKeys(%q, %v) = %q, want %q", tt.keys, tt.mac, s, tt.show)
		}
	}
	for _, bad := range []string{"Hyper+K", "Mod+Nope", ""} {
		if _, err := ParseKeys(bad, false); err == nil {
			t.Errorf("ParseKeys(%q) parsed", bad)
		}
	}
	c, _ := ParseKeys("Mod+P", false)
	if !c.Matches(key.Event{Name: "P", Modifiers: key.ModCtrl}) || c.Matches(key.Event{Name: "P", Modifiers: key.ModCtrl | key.ModShift}) {
		t.Error("Matches must compare the modifiers exactly")
	}
	enter, _ := ParseKeys("Mod+Enter", false)
	if !enter.Matches(key.Event{Name: key.NameEnter, Modifiers: key.ModCtrl}) {
		t.Error("the keypad's Enter is Return")
	}
}

func TestTerminalOwnsKey(t *testing.T) {
	chord := func(k string) Chord { c, _ := ParseKeys(k, false); return c }
	for k, want := range map[string]bool{
		"Ctrl+C": true, "Ctrl+R": true, "Ctrl+[": true, "Ctrl+\\": true,
		"Ctrl+J": false, "Ctrl+Shift+C": true, "Ctrl+Shift+V": true, "Ctrl+Shift+P": false,
		"Ctrl+Alt+C": false, "Alt+C": false, "Ctrl+F5": false,
	} {
		if got := TerminalOwnsKey(chord(k), false); got != want {
			t.Errorf("TerminalOwnsKey(%s) = %v, want %v", k, got, want)
		}
	}
	if TerminalOwnsKey(chord("Ctrl+C"), true) {
		t.Error("on macOS the terminal owns no Flint shortcut")
	}
}

func TestDefaultKeysParse(t *testing.T) {
	for _, mac := range []bool{false, true} {
		for id, k := range DefaultKeys(mac) {
			if _, err := ParseKeys(k, mac); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		}
	}
	for id, k := range DefaultHintKeys {
		if _, err := ParseKeys(k, false); err != nil {
			t.Errorf("hint %s: %v", id, err)
		}
	}
	if DefaultKeys(false)["app.commandPalette"] != "Mod+Shift+P" || DefaultKeys(false)["terminal.new"] != "Mod+Shift+T" {
		t.Error("the palette and New Terminal keys are the web UI's")
	}
}

func TestCommandsRegistry(t *testing.T) {
	c := NewCommands(false)
	off := c.Register(Command{ID: "terminal.new", Title: "New Terminal"})
	cmd, ok := c.Get("terminal.new")
	if !ok || cmd.Keys != "Mod+Shift+T" {
		t.Fatalf("default keys not filled in: %+v", cmd)
	}
	c.Register(Command{ID: "x.hint", Title: "Find", HintKeys: "Mod+F"})
	h, _ := c.Get("x.hint")
	if c.EffectiveKeys(h) != "" || c.ShownKeys(h) != "Mod+F" {
		t.Fatal("hint keys are shown, never dispatched")
	}
	// Register replaces by id.
	c.Register(Command{ID: "terminal.new", Title: "Shell", Keys: "Alt+T"})
	if got, _ := c.Get("terminal.new"); got.Title != "Shell" || len(c.List()) != 2 {
		t.Fatalf("replace: %+v, %d commands", got, len(c.List()))
	}
	off() // removes only its own registration (gone already)
	if _, ok := c.Get("terminal.new"); !ok {
		t.Fatal("unregister removed a later registration")
	}
	c.SetKeyOverrides(map[string]string{"terminal.new": "Mod+Alt+T", "x.bad": "Hyper+Q", "x.hint": "Mod+G"})
	got, _ := c.Get("terminal.new")
	if c.EffectiveKeys(got) != "Mod+Alt+T" {
		t.Fatal("override not used")
	}
	if c.EffectiveKeys(h) != "" {
		t.Fatal("a hint's keys can't be overridden")
	}
	c.SetKeyOverrides(map[string]string{"terminal.new": ""})
	if c.EffectiveKeys(got) != "" {
		t.Fatal(`"" removes the shortcut`)
	}
	ran := 0
	c.Register(Command{ID: "x.when", When: func() bool { panic("boom") }, Run: func() { ran++ }})
	c.Register(Command{ID: "x.run", Run: func() { ran++ }})
	if c.Run("x.when") || !c.Run("x.run") || c.Run("x.none") || ran != 1 {
		t.Fatal("Run must skip unavailable (or panicking When) and unknown commands")
	}
}

func TestDispatchScopesAndLatestWins(t *testing.T) {
	c := NewCommands(false)
	var ran []string
	run := func(s string) func() { return func() { ran = append(ran, s) } }
	c.Register(Command{ID: "a.save", Keys: "Mod+S", IgnoredIn: ScopeTerminal, Run: run("save")})
	c.Register(Command{ID: "a.kill", Keys: "Mod+K", Run: run("first")})
	c.Register(Command{ID: "b.kill", Keys: "Mod+K", Run: run("second")})
	c.Register(Command{ID: "a.off", Keys: "Mod+O", When: func() bool { return false }, Run: run("off")})
	c.Register(Command{ID: "a.copy", Keys: "Mod+Shift+C", Run: run("copy")})

	ev := func(k string) key.Event {
		ch, _ := ParseKeys(k, false)
		return key.Event{Name: ch.Name, Modifiers: ch.Mods, State: key.Press}
	}
	if cmd, ok := c.ForKey(ev("Mod+K"), 0); !ok || cmd.ID != "b.kill" {
		t.Fatalf("Mod+K ran %q, want the latest registered", cmd.ID)
	}
	if _, ok := c.ForKey(ev("Mod+S"), ScopeTerminal); ok {
		t.Fatal("Mod+S is the terminal's")
	}
	if _, ok := c.ForKey(ev("Mod+S"), ScopeEditor); !ok {
		t.Fatal("Mod+S in an editor saves")
	}
	if _, ok := c.ForKey(ev("Mod+O"), 0); ok {
		t.Fatal("an unavailable command took its key")
	}
	if _, ok := c.ForKey(ev("Mod+Shift+C"), ScopeTerminal); ok {
		t.Fatal("Ctrl+Shift+C is the terminal's copy")
	}
	if n := len(c.KeyFilters(0)); n != 4 { // save, kill twice, copy
		t.Fatalf("%d filters, want 4", n)
	}
	// In a terminal on Linux, Ctrl+K and Ctrl+Shift+C are the terminal's and
	// Mod+S is ignored there: nothing is left.
	if n := len(c.KeyFilters(ScopeTerminal)); n != 0 {
		t.Fatalf("%d filters in a terminal, want 0", n)
	}
}

func TestFuzzyAndRank(t *testing.T) {
	m := Fuzzy("ntm", "New Terminal")
	if m == nil || len(m.Positions) != 3 {
		t.Fatalf("Fuzzy = %+v", m)
	}
	if Fuzzy("xyz", "New Terminal") != nil {
		t.Fatal("matched letters that aren't there")
	}
	items := []Rankable{
		{ID: "terminal.new", Title: "New Terminal", Category: "Terminal", Keywords: "shell"},
		{ID: "editor.save", Title: "Save", Category: "Editor"},
		{ID: "view.files", Title: "Show Files", Category: "View", Keywords: "folder tree explorer"},
	}
	ids := func(r []Ranked) []string {
		var out []string
		for _, x := range r {
			out = append(out, items[x.Index].ID)
		}
		return out
	}
	if got := ids(Rank(items, "", []string{"editor.save"})); !reflect.DeepEqual(got, []string{"editor.save", "terminal.new", "view.files"}) {
		t.Fatalf("empty query: %v", got)
	}
	if got := ids(Rank(items, "save", nil)); len(got) == 0 || got[0] != "editor.save" {
		t.Fatalf("save: %v", got)
	}
	if got := ids(Rank(items, "explorer", nil)); !reflect.DeepEqual(got, []string{"view.files"}) {
		t.Fatalf("keywords: %v", got)
	}
	if got := PushRecent([]string{"a", "b", "c"}, "c", 2); !reflect.DeepEqual(got, []string{"c", "a"}) {
		t.Fatalf("PushRecent = %v", got)
	}
}

func TestTabModel(t *testing.T) {
	var m tabModel
	m.open("a", false)
	m.open("b", false)
	m.open("c", false)
	m.activate("a")
	m.open("d", false) // after the active tab
	if !reflect.DeepEqual(m.order, []string{"a", "d", "b", "c"}) || m.active != "d" {
		t.Fatalf("order %v active %s", m.order, m.active)
	}
	m.open("e", true) // background: appended, not active
	if m.order[len(m.order)-1] != "e" || m.active != "d" {
		t.Fatalf("background open: %v %s", m.order, m.active)
	}
	m.remove("d") // the previously used tab comes back
	if m.active != "a" {
		t.Fatalf("after closing d: active %s, want a", m.active)
	}
	m.activate("c")
	m.goBack()
	if m.active != "a" {
		t.Fatalf("back: %s", m.active)
	}
	m.goForward()
	if m.active != "c" {
		t.Fatalf("forward: %s", m.active)
	}
	m.cycle(1)
	if m.active != "e" {
		t.Fatalf("cycle: %s", m.active)
	}
	m.cycle(1)
	if m.active != "a" {
		t.Fatalf("cycle wraps: %s", m.active)
	}
	if !m.hide("a") || m.active == "a" || slices.Contains(m.drawn(), "a") {
		t.Fatalf("hide: active %s drawn %v", m.active, m.drawn())
	}
	m.activate("a")
	if !slices.Contains(m.drawn(), "a") {
		t.Fatal("activating a hidden tab draws it")
	}
	for _, id := range slices.Clone(m.order) {
		m.remove(id)
	}
	if m.active != "" || len(m.order) != 0 {
		t.Fatalf("all closed: %+v", m)
	}
}

type testContent struct {
	active, focused, disposed int
	askClose                  bool
	pending                   func()
	dirty                     bool
	saved                     []string
	saveErr                   error
}

func (c *testContent) Layout(gtx C) D { return D{} }
func (c *testContent) SetActive(on bool) {
	if on {
		c.active++
	}
}
func (c *testContent) Focus()   { c.focused++ }
func (c *testContent) Dispose() { c.disposed++ }
func (c *testContent) RequestClose(close func()) {
	if c.askClose {
		c.pending = close
		return
	}
	close()
}
func (c *testContent) Save(done func(error)) { c.saved = append(c.saved, "x"); done(c.saveErr) }

func TestTabsRegistry(t *testing.T) {
	s := newTestShell(t, false)
	if _, err := s.RegisterTabKind(TabKind{ID: "file", AskBeforeQuit: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterTabKind(TabKind{ID: "file"}); err == nil {
		t.Fatal("duplicate kind accepted")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("a tab of an unknown kind opened")
			}
		}()
		s.OpenTab(Tab{ID: "x:1", Kind: "nope"})
	}()
	a, b := &testContent{}, &testContent{askClose: true}
	s.OpenTab(Tab{ID: "file:/a", Kind: "file", Title: "a", Content: a})
	s.OpenTab(Tab{ID: "file:/b", Kind: "file", Title: "b", Content: b})
	if s.ActiveTab() != "file:/b" || len(s.TabsOfKind("file")) != 2 {
		t.Fatalf("active %s", s.ActiveTab())
	}
	s.tabs.show()
	if b.active != 1 || b.focused != 1 {
		t.Fatalf("the shown tab is told and focused: %+v", b)
	}
	s.SetTabTitle("file:/b", "b*")
	s.SetTabDirty("file:/b", true)
	if tb, _ := s.Tab("file:/b"); tb.Title != "b*" || !tb.Dirty || s.tabs.state.Tab(1).Title != "b*" || !s.tabs.state.Tab(1).Dirty {
		t.Fatal("title/dirty not shown")
	}
	s.RequestCloseTab("file:/b")
	if _, ok := s.Tab("file:/b"); !ok || b.pending == nil {
		t.Fatal("closed without asking")
	}
	b.pending()
	if _, ok := s.Tab("file:/b"); ok || b.disposed != 1 || s.ActiveTab() != "file:/a" {
		t.Fatalf("after the close: disposed %d active %s", b.disposed, s.ActiveTab())
	}
	if !s.Commands.Run("editor.save") || len(a.saved) != 1 {
		t.Fatal("editor.save saves the active tab")
	}
}

func TestPanelsRegistry(t *testing.T) {
	s := newTestShell(t, false)
	if _, err := s.AddPanel(SidePanel{ID: "git", Title: "Git", Order: 30}); err != nil {
		t.Fatal(err)
	}
	rmFiles, _ := s.AddPanel(SidePanel{ID: "files", Title: "Files", Order: 10})
	s.AddPanel(SidePanel{ID: "ext.p", Title: "Ext", Order: 1000, NoCommand: true})
	if _, err := s.AddPanel(SidePanel{ID: "git"}); err == nil {
		t.Fatal("duplicate panel accepted")
	}
	if got := s.Panels(); !reflect.DeepEqual(got, []string{"files", "git", "ext.p"}) {
		t.Fatalf("order %v", got)
	}
	if cmd, ok := s.Commands.Get("view.git"); !ok || cmd.Title != "Show Git" || cmd.Category != "View" {
		t.Fatalf("show command %+v", cmd)
	}
	if _, ok := s.Commands.Get("view.ext.p"); ok {
		t.Fatal("NoCommand registered one")
	}
	if id, vis := s.ActivePanel(); id != "files" || !vis {
		t.Fatalf("fallback: %s %v", id, vis)
	}
	s.Commands.Run("view.git")
	if id, _ := s.ActivePanel(); id != "git" {
		t.Fatalf("view.git showed %s", id)
	}
	s.ToggleSidebar()
	if _, vis := s.ActivePanel(); vis {
		t.Fatal("still visible")
	}
	rmFiles()
	if _, ok := s.Commands.Get("view.files"); ok || slices.Contains(s.Panels(), "files") {
		t.Fatal("remove left the panel or its command")
	}
	s.ShowPanel("nope")
	if id, _ := s.ActivePanel(); id != "git" {
		t.Fatalf("unknown panel falls back to the first: %s", id)
	}
}

func TestBarsOrder(t *testing.T) {
	s := newTestShell(t, false)
	s.AddStatusItem(BarItem{ID: "b", Order: 20})
	rm := s.AddStatusItem(BarItem{ID: "a", Order: 10})
	s.AddStatusItem(BarItem{ID: "c", Order: 20})
	ids := func() []string {
		var out []string
		for _, e := range s.status.items {
			out = append(out, e.ID)
		}
		return out
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("order %v", got)
	}
	rm()
	if got := ids(); !reflect.DeepEqual(got, []string{"b", "c"}) {
		t.Fatalf("after remove %v", got)
	}
}

func TestToasts(t *testing.T) {
	s := newTestShell(t, false)
	now := time.Unix(1000, 0)
	s.toasts.now = func() time.Time { return now }
	s.Toast("saved", ToastInfo)
	s.Toast("failed", ToastError)
	s.Toast("saved", ToastInfo) // the same message shows once, newest last
	if got := s.Toasts(); !reflect.DeepEqual(got, []string{"failed", "saved"}) {
		t.Fatalf("toasts %v", got)
	}
	now = now.Add(3 * time.Second) // info gone, error stays
	if got := s.Toasts(); !reflect.DeepEqual(got, []string{"failed"}) {
		t.Fatalf("after 3s %v", got)
	}
	for i := range 8 {
		s.Toast(string(rune('a'+i)), ToastError)
	}
	if n := len(s.Toasts()); n != maxToasts {
		t.Fatalf("%d toasts, want at most %d", n, maxToasts)
	}
}

// waitDialog waits until q shows a question.
func waitDialog(t *testing.T, q *Dialogs) *Dialog {
	t.Helper()
	for range 500 {
		if d := q.Current(); d != nil {
			return d
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no question shown")
	return nil
}

func TestDialogsQueueAndContext(t *testing.T) {
	q := NewDialogs(nil)
	ctx := context.Background()
	first, second := make(chan int), make(chan int)
	go func() { first <- q.Ask(ctx, "first", "", []string{"A"}, "Close") }()
	d1 := waitDialog(t, q)
	go func() { second <- q.Ask(ctx, "second", "", []string{"B"}, "") }()
	for q.Len() != 2 {
		time.Sleep(time.Millisecond)
	}
	if q.Current() != d1 || d1.CancelLabel != "Close" {
		t.Fatal("the first question isn't the one shown")
	}
	q.Answer(d1, 5) // no such button: ignored
	if q.Current() != d1 {
		t.Fatal("an answer out of range closed the question")
	}
	q.Answer(d1, 0)
	d2 := waitDialog(t, q)
	q.Answer(d2, DialogCancel)
	if <-first != 0 || <-second != DialogCancel {
		t.Fatal("wrong answers")
	}

	cctx, cancel := context.WithCancel(ctx)
	got := make(chan int)
	go func() { got <- q.Ask(cctx, "Run?", "", []string{"Run"}, "") }()
	d := waitDialog(t, q)
	cancel()
	if <-got != DialogCancel || q.Current() != nil {
		t.Fatal("a question ends with its context")
	}
	q.Answer(d, 0) // too late: ignored
}

func TestDialogKeysAndConfirmText(t *testing.T) {
	ask := &Dialog{Buttons: []string{"Install"}, Default: DialogCancel}
	for _, n := range []key.Name{key.NameEscape, key.NameReturn, key.NameEnter} {
		if a, ok := DialogKey(ask, n); !ok || a != DialogCancel {
			t.Errorf("%s: %d %v, want Cancel", n, a, ok)
		}
	}
	confirm := &Dialog{Buttons: []string{"Close"}, Default: 0}
	if a, ok := DialogKey(confirm, key.NameReturn); !ok || a != 0 {
		t.Error("Return confirms a confirmation")
	}
	if _, ok := DialogKey(ask, "A"); ok {
		t.Error("A answers the dialog")
	}
	if title, desc := SplitConfirm("Close zsh? Programs running in it (e.g. an agent) are stopped."); title != "Close zsh?" || desc == "" {
		t.Errorf("SplitConfirm = %q, %q", title, desc)
	}
	if !Destructive("Delete") || !Destructive("Close") || Destructive("Install") {
		t.Error("Destructive")
	}
}

func TestBeforeQuitAsksAboutDirtyTabs(t *testing.T) {
	s := newTestShell(t, false)
	s.RegisterTabKind(TabKind{ID: "file", AskBeforeQuit: true})
	s.RegisterTabKind(TabKind{ID: "terminal"})
	quit, cancel := make(chan string, 2), make(chan string, 2)
	q := func() { quit <- "quit" }
	c := func() { cancel <- "cancel" }

	s.OpenTab(Tab{ID: "term:1", Kind: "terminal", Dirty: true, Content: &testContent{}})
	s.BeforeQuit(context.Background(), q, c)
	if <-quit != "quit" {
		t.Fatal("nothing to ask: quit")
	}
	f := &testContent{}
	s.OpenTab(Tab{ID: "file:/a", Kind: "file", Title: "a.go", Dirty: true, Content: f})
	s.BeforeQuit(context.Background(), q, c)
	d := waitDialog(t, s.Dialogs)
	if d.Title != "Quit Flint?" || d.Message != "1 file(s) have unsaved changes: a.go" {
		t.Fatalf("question %+v", d)
	}
	s.Dialogs.Answer(d, 0) // Save All and Quit
	if <-quit != "quit" || len(f.saved) != 1 {
		t.Fatal("Save All and Quit")
	}
	f.saveErr = context.Canceled
	s.BeforeQuit(context.Background(), q, c)
	s.Dialogs.Answer(waitDialog(t, s.Dialogs), 0)
	if <-cancel != "cancel" {
		t.Fatal("a failed save cancels the quit")
	}
	s.BeforeQuit(context.Background(), q, c)
	s.Dialogs.Answer(waitDialog(t, s.Dialogs), DialogCancel)
	if <-cancel != "cancel" {
		t.Fatal("Cancel")
	}
}

func TestWorkspaceHelpers(t *testing.T) {
	s := newTestShell(t, false)
	var seen []Workspace
	Subscribe(s.Bus, func(e WorkspaceChanged) { seen = append(seen, e.Workspace) })
	s.SetWorkspace(Workspace{Roots: []string{"/p/api", "/q/web"}, Trusted: map[string]bool{"/p/api": true}})
	if len(seen) != 1 || seen[0].Root() != "/p/api" {
		t.Fatalf("WorkspaceChanged %v", seen)
	}
	if RootOf(s.Workspace().Roots, "/q/web/src/a.ts") != "/q/web" || RootOf(s.Workspace().Roots, "/elsewhere") != "" {
		t.Fatal("RootOf")
	}
	if s.ActiveRoot() != "/p/api" {
		t.Fatalf("ActiveRoot with no tab = %q", s.ActiveRoot())
	}
	s.RegisterTabKind(TabKind{ID: "file"})
	s.OpenTab(Tab{ID: "file:/q/web/a.ts", Kind: "file", Path: "/q/web/a.ts", Content: &testContent{}})
	if s.ActiveRoot() != "/q/web" {
		t.Fatalf("ActiveRoot follows the active tab: %q", s.ActiveRoot())
	}
	if got := RootLabels([]string{"/a/x", "/b/x", "/c/y"}); len(got) != 3 || got[0] == got[1] {
		t.Fatalf("RootLabels tells same names apart: %v", got)
	}
}

func TestPaletteListsAvailableCommandsAndRemembersRecent(t *testing.T) {
	s := newTestShell(t, false)
	ran := ""
	s.Commands.Register(Command{ID: "x.hidden", Title: "Hidden", When: func() bool { return false }, Run: func() {}})
	s.Commands.Register(Command{ID: "x.go", Title: "Go Somewhere", Category: "Test", Run: func() { ran = "go" }})
	s.OpenCommandPalette()
	if !s.PickerOpen() {
		t.Fatal("palette not open")
	}
	var labels []string
	for _, it := range s.picker.items {
		labels = append(labels, it.Label)
	}
	if slices.Contains(labels, "Hidden") || !slices.Contains(labels, "Go Somewhere") || !slices.Contains(labels, "Find Action…") {
		t.Fatalf("items %v", labels)
	}
	s.ask(s.picker, "go somew")
	if len(s.picker.items) == 0 || s.picker.items[0].Label != "Go Somewhere" {
		t.Fatalf("query: %+v", s.picker.items)
	}
	s.pick(s.picker, 0)
	if ran != "go" || s.PickerOpen() {
		t.Fatal("pick runs and closes")
	}
	s.OpenCommandPalette()
	if s.picker.items[0].Label != "Go Somewhere" || !s.picker.items[1].Separated {
		t.Fatalf("recent first, then a separator: %+v", s.picker.items[:2])
	}
}

func TestActiveTabChangedIsPublished(t *testing.T) {
	s := newTestShell(t, false)
	if _, err := s.RegisterTabKind(TabKind{ID: "k", Icon: "terminal"}); err != nil {
		t.Fatal(err)
	}
	var got []ActiveTabChanged
	Subscribe(s.Bus, func(e ActiveTabChanged) { got = append(got, e) })
	s.OpenTab(Tab{ID: "a", Kind: "k", Path: "/p/a", Content: nopContent{}})
	s.OpenTab(Tab{ID: "b", Kind: "k", Path: "/p/b", Content: nopContent{}})
	s.ActivateTab("b") // already active: nothing
	s.ActivateTab("a")
	s.CloseTab("a")
	s.CloseTab("b")
	want := []ActiveTabChanged{{"a", "k", "/p/a"}, {"b", "k", "/p/b"}, {"a", "k", "/p/a"}, {"b", "k", "/p/b"}, {}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestTabIconAndBadgeReachTheStrip(t *testing.T) {
	s := newTestShell(t, false)
	if _, err := s.RegisterTabKind(TabKind{ID: "k", Icon: "terminal"}); err != nil {
		t.Fatal(err)
	}
	s.OpenTab(Tab{ID: "a", Kind: "k", Content: nopContent{}})
	s.SetTabBadge("a", "waiting", "--warn")
	s.OpenTab(Tab{ID: "b", Kind: "k", Content: nopContent{}}) // rebuilds the strip: the badge stays
	tab := s.tabs.state.Tab(s.tabs.state.Index("a"))
	if tab.Icon != "kind:terminal" || tab.Badge != "waiting" || tab.BadgeColor != "--warn" {
		t.Fatalf("strip tab = %+v", tab)
	}
}

func TestPickerPreselectsRefreshesAndRunsRowActions(t *testing.T) {
	s := newTestShell(t, false)
	rows := []string{"a", "b", "c"}
	var ran []string
	s.OpenPicker(Picker{Query: func(q string, reply func([]PickItem)) {
		var items []PickItem
		for _, r := range rows {
			items = append(items, PickItem{Label: r, Selected: r == "b",
				Run: func() { ran = append(ran, "run "+r) },
				Actions: []PickAction{
					{Icon: "trash", KeepOpen: true, Run: func() {
						rows = slices.DeleteFunc(rows, func(x string) bool { return x == r })
						s.RefreshPicker()
					}},
					{Icon: "terminal", Run: func() { ran = append(ran, "term "+r) }},
				}})
		}
		reply(items)
	}})
	if s.PickerSelected() != 1 {
		t.Fatalf("selected %d, want the preselected row 1", s.PickerSelected())
	}
	s.PickAction(2, 0) // delete c, the picker stays open
	if !s.PickerOpen() || len(s.PickerItems()) != 2 || s.PickerSelected() != 1 {
		t.Fatalf("after the delete: open %v, %d rows, selected %d", s.PickerOpen(), len(s.PickerItems()), s.PickerSelected())
	}
	s.PickAction(0, 1)
	if s.PickerOpen() || !reflect.DeepEqual(ran, []string{"term a"}) {
		t.Fatalf("the closing action: open %v, ran %v", s.PickerOpen(), ran)
	}
}

func TestPromptValidatesAndAnswers(t *testing.T) {
	s := newTestShell(t, false)
	var answers []string
	done := func(v string, ok bool) {
		if !ok {
			v = "<cancel>"
		}
		answers = append(answers, v)
	}
	s.Prompt(PromptOptions{Title: "Name", Value: "old", Done: done})
	s.Prompt(PromptOptions{Title: "Name", Value: "x", Done: done,
		Validate: func(v string) string {
			if v == "x" {
				return "taken"
			}
			return ""
		}}) // replaces the first: it is cancelled
	if s.AnswerPrompt(true) || !s.PromptOpen() {
		t.Fatal("an invalid value was taken")
	}
	s.SetPromptValue("y")
	if !s.AnswerPrompt(true) || s.PromptOpen() {
		t.Fatal("a valid value was not taken")
	}
	if !reflect.DeepEqual(answers, []string{"<cancel>", "y"}) {
		t.Fatalf("answers %v", answers)
	}
}

func TestModalsStackAndClose(t *testing.T) {
	s := newTestShell(t, false)
	closed := 0
	closeA := s.OpenModal(Modal{Title: "A", OnClose: func() { closed++ }})
	s.OpenModal(Modal{Title: "B", OnClose: func() { closed += 10 }})
	s.CloseTopModal() // B, as the user would
	if closed != 10 || !s.ModalOpen() {
		t.Fatalf("closed %d, open %v", closed, s.ModalOpen())
	}
	closeA() // by the area: OnClose isn't called
	if closed != 10 || s.ModalOpen() {
		t.Fatalf("closed %d, open %v", closed, s.ModalOpen())
	}
}

func TestOpenMenuAt(t *testing.T) {
	s := newTestShell(t, false)
	s.OpenMenuAt([]MenuItem{{Label: "x", Run: func() {}}}, image.Pt(30, 40))
	if !s.MenuOpen() || s.menu.at != image.Pt(30, 40) || !s.menu.placed || len(s.MenuItems()) != 1 {
		t.Fatalf("menu %+v", s.menu)
	}
}

type nopContent struct{}

func (nopContent) Layout(gtx C) D { return D{} }
