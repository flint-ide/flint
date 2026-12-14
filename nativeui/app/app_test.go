package app

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/input"
	"time"

	fupdate "flint/internal/features/update"
	isettings "flint/internal/settings"
	"flint/internal/tools"
	"flint/internal/update"
	"flint/nativeui/files"
	nsettings "flint/nativeui/settings"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

type fakeBackend struct {
	mu       sync.Mutex
	notes    []Notice
	badges   []int
	front    Front
	calls    []string
	session  map[string]string
	saved    []savedSession
	saveRes  *SaveResult
	saveErr  error
	logged   []string
	missing  map[string]bool
	tools    []tools.Status
	firstRun bool
}

func (f *fakeBackend) call(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeBackend) called(s string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c == s {
			return true
		}
	}
	return false
}

func (f *fakeBackend) Notify(title, body, tab string) error {
	f.mu.Lock()
	f.notes = append(f.notes, Notice{title, body, tab})
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) SetBadge(n int) error {
	f.mu.Lock()
	f.badges = append(f.badges, n)
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) lastBadge() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.badges) == 0 {
		return -1
	}
	return f.badges[len(f.badges)-1]
}

func (f *fakeBackend) notified() []Notice {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Notice(nil), f.notes...)
}

func (f *fakeBackend) InFront() Front            { return f.front }
func (f *fakeBackend) Report() (string, error)   { f.call("Report"); return "report", nil }
func (f *fakeBackend) OpenIssue(string) error    { f.call("OpenIssue"); return nil }
func (f *fakeBackend) RevealLogs() error         { f.call("RevealLogs"); return errors.New("no file manager") }
func (f *fakeBackend) Tools() []tools.Status     { f.call("Tools"); return f.tools }
func (f *fakeBackend) ToolCheckOnFirstRun() bool { return f.firstRun }
func (f *fakeBackend) OpenURL(link string) error { f.call("OpenURL " + link); return nil }
func (f *fakeBackend) LoadSession(root string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.session[root]
}

type savedSession struct{ root, data string }

func (f *fakeBackend) SaveSession(root, data string) (SaveResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saved = append(f.saved, savedSession{root, data})
	if f.saveErr != nil {
		return SaveResult{}, f.saveErr
	}
	if f.saveRes != nil {
		return *f.saveRes, nil
	}
	return SaveResult{Saved: true, Size: len(data), Limit: 4 << 20}, nil
}

func (f *fakeBackend) savedSessions() []savedSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.saved)
}

func (f *fakeBackend) LogSession(text string) {
	f.mu.Lock()
	f.logged = append(f.logged, text)
	f.mu.Unlock()
}
func (f *fakeBackend) Exists(p string) bool { return !f.missing[p] }

type fakeUpdates struct {
	fakeBackend
	result  update.Result
	pending *update.Result
	notes   *update.Notes
}

func (u *fakeUpdates) Check() (update.Result, error)       { return u.result, nil }
func (u *fakeUpdates) Pending() *update.Result             { return u.pending }
func (u *fakeUpdates) Skip(tag string) error               { u.call("Skip " + tag); return nil }
func (u *fakeUpdates) OpenRelease() error                  { u.call("OpenRelease"); return nil }
func (u *fakeUpdates) WhatsNew() (*update.Notes, error)    { return u.notes, nil }
func (u *fakeUpdates) ReleaseNotes() (update.Notes, error) { return update.Notes{Tag: "v1.0.0"}, nil }
func (u *fakeUpdates) OpenLink(l string) error             { u.call("OpenLink " + l); return nil }

func setup(t *testing.T, b *fakeBackend, up Updates) (*shell.Shell, *shelltest.Host, *Area) {
	t.Helper()
	s, h := shelltest.New(t, false)
	var a *Area
	h.Do(func() { a = Install(s, b, up) })
	return s, h, a
}

func hasToast(s *shell.Shell, sub string) bool {
	for _, t := range s.Toasts() {
		if strings.Contains(t, sub) {
			return true
		}
	}
	return false
}

func TestAttentionModel(t *testing.T) {
	p := NotifyPrefs{NotifyInBackground: true, NotifyOnApproval: true}
	a := emptyAttention()
	// In front: counted, not announced; leaving announces it once.
	st := needOpened(a, Need{Key: "k", Kind: "approval", Title: "T"}, false, p)
	if len(st.notify) != 0 || len(st.state.Needs) != 1 {
		t.Fatalf("in front: %+v", st)
	}
	st = frontChanged(st.state, false, 1, p)
	if len(st.notify) != 1 || !st.state.Needs[0].Announced {
		t.Fatalf("leaving: %+v", st)
	}
	again := frontChanged(st.state, true, 1, p) // same seq, other value: newer events only
	if !again.state.Front {
		t.Fatal("coming back ignored")
	}
	if old := frontChanged(again.state, false, 0, p); !old.state.Front {
		t.Fatal("an older event applied")
	}
	// Finished work counts only in the background; the badge adds needs.
	bg := frontChanged(again.state, false, 2, p).state
	w := workFinished(bg, Notice{Title: "done"}, true, p)
	if w.state.Finished != 1 || badgeCount(w.state, p) != 2 {
		t.Fatalf("badge %d", badgeCount(w.state, p))
	}
	if badgeCount(w.state, NotifyPrefs{NotifyInBackground: true}) != 1 || badgeCount(w.state, NotifyPrefs{}) != 0 {
		t.Fatal("badge ignores the settings")
	}
	if back := frontChanged(w.state, true, 3, p); back.state.Finished != 0 {
		t.Fatal("finished work not seen on coming back")
	}
	if n := needsOfTabClosed(needClosed(w.state, "x"), "chat:none"); len(n.Needs) != 1 {
		t.Fatal("wrong need closed")
	}
	// A question is counted, never announced here (Go does it).
	q := needOpened(bg, Need{Key: "question:1", Kind: "question"}, true, p)
	if len(q.notify) != 0 || !q.state.Needs[len(q.state.Needs)-1].Announced {
		t.Fatalf("question: %+v", q)
	}
}

func TestAlertsNotifyAndBadge(t *testing.T) {
	b := &fakeBackend{front: Front{Front: true}}
	s, h, a := setup(t, b, nil)
	h.Do(a.Start)
	// In front: Tell is a toast.
	h.Do(func() { s.Bus.Publish(Tell{Title: "Run", Body: "failed", Kind: "error"}) })
	h.Eventually(t, func() bool { return hasToast(s, "Run: failed") })
	// Behind: notifications, badge, and the toast kept for later.
	h.Do(func() { s.Bus.Publish(Front{Front: false, Seq: 1}) })
	h.Do(func() { s.Bus.Publish(WorkDone{Title: "Tests", Body: "passed", Tab: "run:x"}) })
	h.Do(func() { s.Bus.Publish(Alert{Title: "Task", Body: "did not start", Kind: "error"}) })
	h.Do(func() { s.Bus.Publish(Question{ID: "7", Title: "Allow?", Open: true}) })
	h.Eventually(t, func() bool { return len(b.notified()) == 2 && b.lastBadge() == 3 })
	// Each notice is sent on its own goroutine, so their order is not fixed.
	var tabs []string
	for _, n := range b.notified() {
		tabs = append(tabs, n.Tab)
	}
	if !slices.Contains(tabs, "run:x") {
		t.Fatalf("notices %+v", b.notified())
	}
	h.Do(func() { s.Bus.Publish(Question{ID: "7", Open: false}) })
	h.Eventually(t, func() bool { return b.lastBadge() == 2 })
	h.Do(func() { s.Bus.Publish(Front{Front: true, Seq: 2}) })
	h.Eventually(t, func() bool { return b.lastBadge() == 0 && hasToast(s, "Task: did not start") })
	// The settings turn the badge off.
	h.Do(func() {
		s.Bus.Publish(NeedOpened{Need: Need{Key: "a", Kind: "approval", Tab: "chat:1"}})
	})
	h.Eventually(t, func() bool { return b.lastBadge() == 1 })
	h.Do(func() { s.Bus.Publish(TabNeedsClosed{Tab: "chat:1"}) })
	h.Eventually(t, func() bool { return b.lastBadge() == 0 })
}

func TestNotificationOpenShowsTab(t *testing.T) {
	b := &fakeBackend{front: Front{Front: true}}
	s, h, _ := setup(t, b, nil)
	h.Do(func() {
		_, _ = s.RegisterTabKind(shell.TabKind{ID: "x"})
		s.OpenTab(shell.Tab{ID: "x:1", Kind: "x", Title: "one", Content: nil})
		s.OpenTab(shell.Tab{ID: "x:2", Kind: "x", Title: "two", Content: nil})
		s.Bus.Publish(NotificationOpen{Tab: "x:1"})
		s.Bus.Publish(NotificationOpen{Tab: "gone"})
	})
	h.Eventually(t, func() bool { return s.ActiveTab() == "x:1" })
}

func TestDiagnosticsCommands(t *testing.T) {
	b := &fakeBackend{}
	s, h, _ := setup(t, b, nil)
	h.Do(func() {
		s.Bus.Publish(ReportIssueRequest{})
		s.Bus.Publish(CopyDiagnosticsRequest{})
		s.Commands.Run("help.showLogs")
	})
	h.Eventually(t, func() bool {
		return b.called("OpenIssue") && hasToast(s, "review the issue") && hasToast(s, "Diagnostics copied (") && hasToast(s, "no file manager")
	})
}

func TestUpdates(t *testing.T) {
	u := &fakeUpdates{result: update.Result{Current: "v1.0.0", Latest: update.Release{Tag: "v1.1.0"}, Available: true},
		notes: &update.Notes{Tag: "v1.0.0", URL: "https://github.com/flint-ide/flint/releases/v1.0.0",
			PublishedAt: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC), Features: []update.NoteItem{{Text: "A *thing*", URL: "https://github.com/flint-ide/flint/pull/80"}}}}
	s, h, a := setup(t, &u.fakeBackend, u)
	h.Do(a.Start)
	h.Eventually(t, func() bool { _, ok := s.Tab(releaseNotesTabID("v1.0.0")); return ok })
	h.Do(func() { s.Bus.Publish(CheckUpdatesRequest{}) })
	h.Eventually(t, func() bool {
		return a.updates.offer != nil && hasToast(s, "Flint v1.1.0 is available (you have v1.0.0)")
	})
	h.Do(a.skipUpdate)
	h.Eventually(t, func() bool { return u.called("Skip v1.1.0") && a.updates.offer == nil })
	// The event offers; a development build is never offered.
	h.Do(func() {
		s.Bus.Publish(UpdateAvailable{Result: update.Result{Latest: update.Release{Tag: "v2"}, Available: true, Dev: true}})
	})
	h.Do(func() {
		if a.updates.offer != nil {
			t.Error("a dev build offered an update")
		}
		s.Bus.Publish(UpdateAvailable{Result: update.Result{Latest: update.Release{Tag: "v2"}, Available: true}})
	})
	h.Eventually(t, func() bool { return a.updates.offer != nil })
	h.Do(a.downloadUpdate)
	h.Eventually(t, func() bool { return u.called("OpenRelease") && a.updates.offer == nil })
	h.Do(func() { s.Commands.Run("help.releaseNotes") })
}

func TestNotesMarkdown(t *testing.T) {
	md := notesMarkdown(update.Notes{Tag: "v1.3.0", URL: "https://x/r", PublishedAt: time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC),
		Fixes: []update.NoteItem{{Text: "fix_it", URL: "https://github.com/flint-ide/flint/pull/80"}, {Text: "plain"}}})
	for _, want := range []string{"# What's New in Flint v1.3.0", "Released October 30, 2026 · [View on GitHub](https://x/r)", "## Bug Fixes (2)", `- fix\_it [#80](https://github.com/flint-ide/flint/pull/80)`, "- plain\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q in\n%s", want, md)
		}
	}
	if strings.Contains(md, "New Features") {
		t.Error("empty section shown")
	}
	if !strings.Contains(notesMarkdown(update.Notes{Tag: "v1"}), "This release has no notes.") {
		t.Error("no empty text")
	}
	if upToDateText(update.Result{Current: "dev", Latest: update.Release{Tag: "v1"}, Dev: true}) != "This is a development build (dev); the latest release is v1" {
		t.Error("dev text")
	}
}

func TestToolCheck(t *testing.T) {
	b := &fakeBackend{firstRun: true, tools: []tools.Status{
		{ID: "git", Name: "Git", Group: "core", Required: true, State: "ok", Version: "2.43.0", Binaries: []string{"git"}},
		{ID: "ts", Name: "TypeScript", Group: "languages", State: "ok", Binary: "vtsls", Version: "0.2.3", Binaries: []string{"vtsls", "tsls"}},
		{ID: "x", Name: "X", Group: "weird", State: "error"},
		{ID: "rg", Name: "ripgrep", Group: "core", State: "missing", Required: true},
	}}
	s, h, a := setup(t, b, nil)
	h.Do(a.Start)
	h.Eventually(t, func() bool { _, ok := s.Tab(ToolCheckTabID); return ok && a.tools.tools != nil })
	g := groupTools(b.tools)
	if len(g) != 3 || g[0].id != "core" || g[0].tools[0].ID != "rg" || g[2].id != "other" {
		t.Fatalf("groups %+v", g)
	}
	text, tone := summarize(b.tools)
	if text != "2 of 4 installed · ripgrep required · X not working" || tone != "bad" {
		t.Fatalf("summary %q %q", text, tone)
	}
	if statusLabel(b.tools[1]) != "vtsls 0.2.3" || statusLabel(b.tools[3]) != "Not installed" || statusLabel(tools.Status{State: "ok"}) != "Installed" {
		t.Fatal("labels")
	}
	h.Do(func() { s.CloseTab(ToolCheckTabID); s.Bus.Publish(CheckToolsRequest{}) })
	h.Eventually(t, func() bool { _, ok := s.Tab(ToolCheckTabID); return ok })
}

func TestDrop(t *testing.T) {
	if p := planDrop([]DroppedPath{{"/a", true}, {"/b", true}, {"/f", false}}, nil); p.open != "/a" || len(p.add) != 1 || len(p.files) != 1 {
		t.Fatalf("plan %+v", p)
	}
	if p := planDrop([]DroppedPath{{"/a", true}}, []string{"/a"}); p.open != "" || len(p.add) != 0 {
		t.Fatalf("plan %+v", p)
	}

	b := &fakeBackend{}
	s, h, _ := setup(t, b, nil)
	var opened []files.OpenFileRequest
	var folders []string
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
		shell.Subscribe(s.Bus, func(r files.OpenFolderRequest) { folders = append(folders, r.Path) })
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}})
		s.Bus.Publish(Dropped{Paths: []DroppedPath{{"/q", true}, {"/p/c.go", false}}})
	})
	h.Eventually(t, func() bool { return len(opened) == 1 && hasToast(s, "/q") && len(folders) == 0 })
}

func TestUpdatesSettingsPage(t *testing.T) {
	u := &fakeUpdates{result: update.Result{Current: "v1.0.0", Latest: update.Release{Tag: "v1.0.0"}}}
	s, h := shelltest.New(t, false)
	sa, sb := settingstest.Install(t, s, h, isettings.Default())
	var a *Area
	h.Do(func() { a = Install(s, &u.fakeBackend, u) })
	var r input.Router
	h.Do(func() {
		got := sa.Pages()
		if !slices.Contains(got, UpdatesPage) {
			t.Errorf("pages %v", got)
		}
		s.Bus.Publish(nsettings.OpenRequest{Page: UpdatesPage})
	})
	h.Do(func() {
		settingstest.Frame(s, &r)
		f := sa.PageForm(UpdatesPage)
		if rows := a.updatesRows(f); len(rows) != 4 {
			t.Errorf("%d rows", len(rows))
		}
		f.Update(func(st *isettings.Settings) { *st = fupdate.Enabled.With(*st, false) })
	})
	sb.Saved(t, h, func(st isettings.Settings) bool { return !fupdate.Enabled.Get(st) })
	h.Do(a.checkForUpdates)
	h.Eventually(t, func() bool { return hasToast(s, "You're up to date (v1.0.0)") })
}
