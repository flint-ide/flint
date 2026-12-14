package settings

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/internal/accounts"
	isettings "flint/internal/settings"
	"flint/internal/vscodeimport"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// fakeBackend records the calls the area makes.
type fakeBackend struct {
	mu       sync.Mutex
	view     View
	saves    []saveCall
	saveErr  []error // popped per save
	loads    int
	calls    []string
	sources  []vscodeimport.Source
	plan     vscodeimport.Plan
	applied  isettings.Settings
	provs    []Provider
	finish   chan error
	themes   []Theme
	dark     bool
	checkMsg string
	tools    fakeTools
}

type saveCall struct {
	s    isettings.Settings
	base string
}

func (f *fakeBackend) note(c string) {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
}

func (f *fakeBackend) called(c string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.calls, c)
}

func (f *fakeBackend) Load() View {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads++
	return f.view
}

func (f *fakeBackend) Save(next isettings.Settings, base string) (View, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saves = append(f.saves, saveCall{next, base})
	if len(f.saveErr) > 0 {
		err := f.saveErr[0]
		f.saveErr = f.saveErr[1:]
		if err != nil {
			return View{}, err
		}
	}
	f.view = View{Settings: next, Revision: "r" + string(rune('0'+len(f.saves)+1)), Origin: "ui"}
	return f.view, nil
}

func (f *fakeBackend) FilePath() string { return "/cfg/settings.json" }
func (f *fakeBackend) CheckAgent(name string, a isettings.AgentSettings) string {
	f.note("check:" + name + ":" + a.Path)
	return f.checkMsg
}
func (f *fakeBackend) Sources() ([]vscodeimport.Source, error) {
	f.note("sources")
	return f.sources, nil
}
func (f *fakeBackend) Preview(id string) (vscodeimport.Plan, error) {
	f.note("preview:" + id)
	return f.plan, nil
}
func (f *fakeBackend) Apply(id string) (isettings.Settings, error) {
	f.note("apply:" + id)
	return f.applied, nil
}
func (f *fakeBackend) Providers() []Provider { f.note("providers"); return f.provs }
func (f *fakeBackend) StartSignIn(p string) (SignInCode, error) {
	f.note("start:" + p)
	return SignInCode{ID: "c1", UserCode: "ABCD-1234", ExpiresIn: 900}, nil
}
func (f *fakeBackend) FinishSignIn(ctx context.Context, id string) (accounts.Account, error) {
	f.note("finish:" + id)
	select {
	case err := <-f.finish:
		if err != nil {
			return accounts.Account{}, err
		}
		return accounts.Account{Host: "github.com", Login: "octo"}, nil
	case <-ctx.Done():
		return accounts.Account{}, ctx.Err()
	}
}
func (f *fakeBackend) OpenSignInPage(id string) error { f.note("open:" + id); return nil }
func (f *fakeBackend) CancelSignIn(id string)         { f.note("cancel:" + id) }
func (f *fakeBackend) SignOut(p string) error         { f.note("signout:" + p); return nil }
func (f *fakeBackend) OpenAuthorizedApps() error      { f.note("authorized"); return nil }
func (f *fakeBackend) ImportGitHubCLI() (accounts.Account, error) {
	f.note("cli")
	return accounts.Account{}, errors.New("cancelled by the user")
}
func (f *fakeBackend) Status() NotificationStatus {
	f.note("status")
	return NotificationStatus{State: "unavailable", Detail: "not here"}
}
func (f *fakeBackend) Test() error              { f.note("test"); return errors.New("no notifications") }
func (f *fakeBackend) Themes() []Theme          { f.note("themes"); return f.themes }
func (f *fakeBackend) SystemDark() bool         { return f.dark }
func (f *fakeBackend) OpenURL(url string) error { f.note("url:" + url); return nil }

func (f *fakeBackend) saveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.saves)
}

func (f *fakeBackend) lastSave() saveCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saves[len(f.saves)-1]
}

func newArea(t *testing.T, s0 isettings.Settings) (*shell.Shell, *shelltest.Host, *Area, *fakeBackend, *[]Changed) {
	t.Helper()
	s, h := shelltest.New(t, false)
	b := &fakeBackend{view: View{Settings: s0, Revision: "r1"}, finish: make(chan error, 1)}
	var a *Area
	var changes []Changed
	h.Do(func() {
		shell.Subscribe(s.Bus, func(c Changed) { changes = append(changes, c) })
		a = Install(s, b)
		a.Start()
	})
	h.Eventually(t, func() bool { return a.loaded })
	return s, h, a, b, &changes
}

func TestStartAppliesThemeKeymapAndPublishes(t *testing.T) {
	s0 := isettings.Default()
	s0.Theme = isettings.ThemeLight
	s0.Keymap = map[string]string{"app.commandPalette": "Mod+Shift+L"}
	s, h, a, _, changes := newArea(t, s0)
	h.Do(func() {
		if s.Theme.Dark {
			t.Error("the light theme was not applied")
		}
		cmd, _ := s.Commands.Get("app.commandPalette")
		if got := s.Commands.EffectiveKeys(cmd); got != "Mod+Shift+L" {
			t.Errorf("keymap not applied: %q", got)
		}
		if n := len(*changes); n == 0 || (*changes)[n-1].Dark || (*changes)[n-1].Settings.Theme != isettings.ThemeLight {
			t.Errorf("Changed not published: %+v", *changes)
		}
		if a.Settings().Theme != isettings.ThemeLight {
			t.Error("Settings()")
		}
	})
}

func TestSystemThemeFollowsTheSystem(t *testing.T) {
	s0 := isettings.Default()
	s0.Theme = isettings.ThemeSystem
	s, h := shelltest.New(t, false)
	b := &fakeBackend{view: View{Settings: s0}, dark: false}
	var a *Area
	h.Do(func() { a = Install(s, b); a.Start() })
	h.Eventually(t, func() bool { return a.loaded && !s.Theme.Dark })
}

func TestChangesSaveOnceAfterTheDelay(t *testing.T) {
	_, h, a, b, changes := newArea(t, isettings.Default())
	h.Do(func() {
		a.update(func(s *isettings.Settings) { s.Editor.FontSize = 14 })
		a.update(func(s *isettings.Settings) { s.Editor.FontSize = 15 })
		if !a.Saving() {
			t.Error("not saving")
		}
	})
	h.Do(func() { // Subscribe handlers run after the publishing turn
		if c := (*changes)[len(*changes)-1]; c.Settings.Editor.FontSize != 15 {
			t.Error("Changed carries the change at once")
		}
	})
	h.Eventually(t, func() bool { return b.saveCount() == 1 && !a.Saving() })
	time.Sleep(2 * saveDelay)
	if n := b.saveCount(); n != 1 {
		t.Fatalf("%d saves, want 1", n)
	}
	if sc := b.lastSave(); sc.s.Editor.FontSize != 15 || sc.base != "r1" {
		t.Fatalf("saved %+v on %q", sc.s.Editor.Font, sc.base)
	}
	h.Do(func() {
		if a.revision != "r2" {
			t.Errorf("revision %q after the save", a.revision)
		}
		a.update(func(s *isettings.Settings) { s.AutoSave = true })
		a.Flush() // at once
	})
	h.Eventually(t, func() bool { return b.saveCount() == 2 && !a.Saving() })
	if sc := b.lastSave(); !sc.s.AutoSave || sc.base != "r2" {
		t.Fatalf("second save %+v on %q", sc.s.AutoSave, sc.base)
	}
}

func TestRefusedSaves(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	b.mu.Lock()
	b.saveErr = []error{errors.New("settings-changed: settings.json was changed outside Flint")}
	onDisk := isettings.Default()
	onDisk.Theme = isettings.ThemeLight
	b.view = View{Settings: onDisk, Revision: "r9"}
	b.mu.Unlock()
	h.Do(func() {
		a.update(func(s *isettings.Settings) { s.AutoSave = true })
		a.Flush()
	})
	h.Eventually(t, func() bool { return len(s.Toasts()) > 0 && !a.Saving() })
	h.Do(func() {
		if !strings.Contains(s.Toasts()[0], "your change to autoSave was not saved") {
			t.Errorf("toast %q", s.Toasts())
		}
		if a.cur.Theme != isettings.ThemeLight || a.cur.AutoSave || a.revision != "r9" {
			t.Errorf("the file was not loaded after a conflict: %+v %q", a.cur.Theme, a.revision)
		}
	})

	b.mu.Lock()
	b.saveErr = []error{errors.New("disk full")}
	b.mu.Unlock()
	h.Do(func() {
		a.update(func(s *isettings.Settings) { s.Editor.VimMode = true })
		a.Flush()
	})
	h.Eventually(t, func() bool { return len(s.Toasts()) > 1 && !a.Saving() })
	h.Do(func() {
		if !slices.Contains(s.Toasts(), "Settings not saved: disk full") {
			t.Errorf("toasts %q", s.Toasts())
		}
		if a.cur.Editor.VimMode {
			t.Error("not reverted to what is on disk")
		}
	})
}

func TestFileEvents(t *testing.T) {
	s, h, a, _, _ := newArea(t, isettings.Default())
	edited := isettings.Default()
	edited.Theme = isettings.ThemeLight
	h.Do(func() {
		s.Bus.Publish(FileChanged{Settings: edited, Revision: "r5", Origin: "file", Restart: []Restart{{Key: "sessions.background", When: "after restart"}}})
	})
	h.Eventually(t, func() bool { return a.revision == "r5" })
	h.Do(func() {
		if s.Theme.Dark || a.cur.Theme != isettings.ThemeLight {
			t.Error("an edit outside Flint was not applied")
		}
		if !slices.Contains(s.Toasts(), "sessions.background takes effect after restart.") {
			t.Errorf("toasts %q", s.Toasts())
		}
		// A pending change is not dropped by an outside edit.
		a.update(func(s *isettings.Settings) { s.AutoSave = true })
		s.Bus.Publish(FileChanged{Settings: isettings.Default(), Revision: "r6", Origin: "file"})
	})
	h.Do(func() {
		if !a.cur.AutoSave || a.revision != "r5" {
			t.Error("the pending change was replaced")
		}
		a.Flush()
	})
	h.Eventually(t, func() bool { return !a.Saving() })

	p := &isettings.Problem{Line: 3, Column: 7, Message: "invalid character"}
	h.Do(func() {
		s.Bus.Publish(FileProblem{Problem: p})
		s.Bus.Publish(FileProblem{Problem: p}) // toasted once
	})
	h.Do(func() {
		n := 0
		for _, t := range s.Toasts() {
			if strings.Contains(t, "line 3, column 7") {
				n++
			}
		}
		if n != 1 || a.Problem() != p {
			t.Errorf("problem toasted %d times", n)
		}
		s.Bus.Publish(FileChanged{Settings: a.cur, Origin: "ui"})
	})
	h.Do(func() {
		if a.Problem() != nil {
			t.Error("the tab's own save did not clear the problem")
		}
	})
}

func TestOpenTheTab(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	h.Do(func() {
		if !s.Commands.Run("app.settings") {
			t.Fatal("app.settings did not run")
		}
		if s.ActiveTab() != TabID {
			t.Fatalf("active tab %q", s.ActiveTab())
		}
		s.Bus.Publish(OpenRequest{Page: "accounts"})
	})
	h.Eventually(t, func() bool { return a.view.Page() == "accounts" && b.called("providers") })
	h.Do(func() {
		s.Bus.Publish(OpenRequest{Page: "no-such-page"}) // stays
		if len(s.TabsOfKind(TabKind)) != 1 {
			t.Error("a second Settings tab")
		}
	})
	h.Do(func() {
		if a.view.Page() != "accounts" {
			t.Error("an unknown page was shown")
		}
		a.view.show("appearance")
	})
	h.Eventually(t, func() bool { return b.called("themes") })
	h.Do(func() { a.view.show("agents") })
	h.Eventually(t, func() bool { return a.view.notify.status != nil && a.view.notify.status.State == "unavailable" })
}

func TestOpenSettingsFile(t *testing.T) {
	s, h, a, _, _ := newArea(t, isettings.Default())
	var opened []files.OpenFileRequest
	h.Do(func() {
		a.openSettingsFile() // no files area: says so
	})
	h.Eventually(t, func() bool { return len(s.Toasts()) == 1 })
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
		a.openSettingsFile()
	})
	h.Eventually(t, func() bool { return len(opened) == 1 && opened[0].Path == "/cfg/settings.json" })
}

func TestChooseContributedTheme(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	b.themes = []Theme{{ID: "acme.paper", Label: "Paper", Group: "Acme",
		Custom: isettings.CustomTheme{Name: "Paper", Base: isettings.ThemeLight, Colors: map[string]string{"--accent": "#123456"}, Source: "acme.paper"}}}
	h.Do(a.loadThemes)
	h.Eventually(t, func() bool { return len(a.themes) == 1 })
	h.Do(func() {
		a.chooseTheme("acme.paper")
		if a.cur.Theme != isettings.ThemeCustom || a.cur.CustomTheme.Source != "acme.paper" {
			t.Fatal("the theme did not become the custom theme")
		}
		if s.Theme.Dark || s.Theme.Color("--accent").G != 0x34 {
			t.Error("the custom theme was not applied to the window")
		}
		if activeThemeID(a.cur, a.themes) != "acme.paper" {
			t.Error("not shown as chosen")
		}
	})
}

func TestImportFromVSCode(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	imported := isettings.Default()
	imported.Editor.FontSize = 16
	b.sources = []vscodeimport.Source{{ID: "code", Name: "VS Code"}, {ID: "cursor", Name: "Cursor"}}
	b.plan = vscodeimport.Plan{ID: "p1", Source: b.sources[0], Items: []vscodeimport.Item{{Kind: "setting", Name: "editor.fontSize", Value: "16 px"}}}
	b.applied = imported
	h.Do(func() {
		if !s.Commands.Run("app.importVSCode") {
			t.Fatal("app.importVSCode did not run")
		}
		if !a.imp.open || s.ActiveTab() != TabID || a.view.Page() != "import" {
			t.Error("the dialog is not open on the Import page")
		}
	})
	h.Eventually(t, func() bool { return a.imp.plan != nil && b.called("preview:code") })
	h.Do(func() { a.previewImport("cursor") })
	h.Eventually(t, func() bool { return b.called("preview:cursor") && !a.imp.busy })
	h.Do(func() {
		a.update(func(s *isettings.Settings) { s.AutoSave = true }) // written before the import
		a.applyImport()
	})
	h.Eventually(t, func() bool { return !a.imp.open && b.called("apply:p1") })
	h.Do(func() {
		if b.saveCount() != 1 || !b.lastSave().s.AutoSave {
			t.Error("the pending change was not saved before the import")
		}
		if a.cur.Editor.FontSize != 16 {
			t.Error("the imported settings were not applied")
		}
		if !slices.Contains(s.Toasts(), "Imported 1 setting from VS Code") {
			t.Errorf("toasts %q", s.Toasts())
		}
		a.OpenImport()
		a.CloseImport()
		if a.imp.open {
			t.Error("not closed")
		}
	})
}

func TestAccounts(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	b.provs = []Provider{{ID: "github", Name: "GitHub", Host: "github.com"}}
	h.Do(func() { s.Bus.Publish(AccountsChanged{}) })
	h.Eventually(t, func() bool { return a.provider() != nil })
	h.Do(a.startSignIn)
	h.Eventually(t, func() bool { return a.acc.signIn != nil && a.acc.signIn.code != nil && b.called("finish:c1") })
	h.Do(a.openSignInPage)
	h.Eventually(t, func() bool { return b.called("open:c1") })
	b.finish <- nil
	h.Eventually(t, func() bool {
		return a.acc.signIn == nil && slices.Contains(s.Toasts(), "Signed in to github.com as octo")
	})

	h.Do(a.startSignIn)
	h.Eventually(t, func() bool { return a.acc.signIn != nil && a.acc.signIn.code != nil })
	h.Do(a.cancelSignIn)
	h.Eventually(t, func() bool { return b.called("cancel:c1") })
	h.Do(func() {
		if a.acc.signIn != nil || a.acc.err != "" {
			t.Errorf("cancel left %+v %q", a.acc.signIn, a.acc.err)
		}
		a.importGitHubCLI()
	})
	h.Eventually(t, func() bool { return b.called("cli") && !a.acc.busy })
	h.Do(func() {
		if a.acc.err != "" {
			t.Errorf("a cancelled import shows %q", a.acc.err)
		}
		a.signOut()
		a.openAuthorizedApps()
		a.openURL(oauthAppsDocs)
	})
	h.Eventually(t, func() bool {
		return b.called("signout:github") && b.called("authorized") && b.called("url:"+oauthAppsDocs)
	})
}

func TestNotificationTest(t *testing.T) {
	_, h, a, b, _ := newArea(t, isettings.Default())
	h.Do(a.testNotification)
	h.Eventually(t, func() bool { return b.called("test") && !a.view.notify.testing })
	h.Do(func() {
		if a.view.notify.testResult != "Not delivered: no notifications" {
			t.Errorf("result %q", a.view.notify.testResult)
		}
	})
}

func TestCheck(t *testing.T) {
	_, h, a, _, _ := newArea(t, isettings.Default())
	h.Do(func() {
		if msg := a.check(func(s *isettings.Settings) { s.Terminal.Shell = "not a name/../x y" }); msg == "" {
			t.Error("an invalid shell passed")
		}
		if msg := a.check(func(s *isettings.Settings) { s.Terminal.Shell = "pwsh" }); msg != "" {
			t.Errorf("pwsh refused: %s", msg)
		}
	})
}

// gioFrame lays the shell out through a real input.Router.
type gioFrame struct {
	s   *shell.Shell
	r   input.Router
	ops op.Ops
}

func (g *gioFrame) frame() {
	g.ops.Reset()
	gtx := layout.Context{Ops: &g.ops, Source: g.r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1200, 800)), Now: time.Now()}
	g.s.Layout(gtx)
	g.r.Frame(&g.ops)
}

func (g *gioFrame) key(name key.Name, mods key.Modifiers) {
	g.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	g.frame()
}

// Recording a shortcut takes the keys pressed (the dispatcher is off while
// it records), saves the override and turns the dispatcher back on.
func TestKeymapRecordsAChord(t *testing.T) {
	s, h, a, _, _ := newArea(t, isettings.Default())
	ran := 0
	g := &gioFrame{s: s}
	h.Do(func() {
		s.Commands.Register(shell.Command{ID: "x.thing", Title: "Thing", Category: "Test", Keys: "Ctrl+K", Run: func() { ran++ }})
		a.Open("keymap")
		g.frame()
		g.frame()
		a.view.startRecording("x.thing")
		if !s.KeyCapture() {
			t.Fatal("recording did not capture the keys")
		}
		g.frame() // the recorder takes the focus
		g.frame()
		g.key("K", key.ModCtrl) // the old chord: recorded, not run
		if ran != 0 {
			t.Error("the command ran while recording")
		}
		if a.view.Recording() != "" || s.KeyCapture() {
			t.Error("still recording")
		}
		if a.cur.Keymap["x.thing"] != "Mod+K" {
			// Ctrl+K is the default: recording it again resets.
			if _, set := a.cur.Keymap["x.thing"]; set {
				t.Errorf("keymap %v", a.cur.Keymap)
			}
		}
		a.view.startRecording("x.thing")
		g.frame()
		g.frame()
		g.key("J", key.ModCtrl|key.ModShift)
		if a.cur.Keymap["x.thing"] != "Mod+Shift+J" {
			t.Errorf("keymap %v", a.cur.Keymap)
		}
		cmd, _ := s.Commands.Get("x.thing")
		if s.Commands.EffectiveKeys(cmd) != "Mod+Shift+J" {
			t.Error("override not applied to the dispatcher")
		}
		g.key("J", key.ModCtrl|key.ModShift) // dispatched now
		if ran != 1 {
			t.Errorf("ran %d times after recording", ran)
		}
		a.view.startRecording("x.thing")
		g.frame()
		g.frame()
		g.key(key.NameEscape, 0) // cancels
		if a.view.Recording() != "" || a.cur.Keymap["x.thing"] != "Mod+Shift+J" {
			t.Error("Escape did not cancel")
		}
		a.view.startRecording("x.thing")
		a.view.SetActive(false) // leaving the tab stops it
		if s.KeyCapture() {
			t.Error("still capturing after the tab was hidden")
		}
	})
}

// Every page draws without a panic, with the controls' state kept.
func TestEveryPageDraws(t *testing.T) {
	s, h, a, b, _ := newArea(t, isettings.Default())
	b.provs = []Provider{{ID: "github", Name: "GitHub", Host: "github.com", Account: &accounts.Account{Login: "octo", Host: "github.com", Scopes: []string{"repo"}}}}
	g := &gioFrame{s: s}
	h.Do(func() { a.Open(""); a.loadAccounts() })
	h.Eventually(t, func() bool { return a.provider() != nil })
	for _, p := range pages() {
		h.Do(func() {
			a.view.show(p.id)
			g.frame()
			g.frame()
		})
	}
	h.Do(func() {
		a.problem = &isettings.Problem{Key: "theme", Message: "bad"}
		a.imp = importState{open: true, looked: true, sources: []vscodeimport.Source{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}},
			plan: &vscodeimport.Plan{Source: vscodeimport.Source{ID: "a", Name: "A"}, Items: []vscodeimport.Item{{Kind: "keybinding", Name: "x", Value: "Mod+K", Target: "git.commit"}},
				Skipped: []vscodeimport.Skipped{{Kind: "setting", Name: "y", Reason: "unknown"}}}, showSkipped: true}
		g.frame()
		a.acc.signIn = &signIn{code: &SignInCode{UserCode: "X", ExpiresIn: 60}, started: time.Now(), cancel: func() {}}
		a.acc.providers[0].Account = nil
		a.view.show("accounts")
		g.frame()
	})
}
