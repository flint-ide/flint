// Package settings is the settings area of Flint's native window
// (docs/design/native-ui.md): the Settings tab (⌘, / Ctrl+,) with its pages,
// applying the settings live (the theme through shell.SetTheme, the keymap
// through Commands.SetKeyOverrides), following settings.json edited outside
// Flint, the VS Code import and the GitHub account. It ports the web UI's
// components/settings/*, components/accounts/*, store/settings.ts,
// store/vscodeImport.ts, store/accounts.ts and lib/settings.ts.
//
// Other areas follow the settings through the bus: every change publishes
// Changed with the settings in use. They open a page with OpenRequest.
package settings

import (
	"context"
	"reflect"
	"slices"
	"time"

	"flint/internal/accounts"
	"flint/internal/lsp"
	iremote "flint/internal/remote"
	isettings "flint/internal/settings"
	"flint/internal/vscodeimport"
	"flint/nativeui/shell"
)

// Backend is what the area calls: SettingsAPI's, ImportAPI's and
// AccountsAPI's methods with their names, the two of AlertsAPI the Agents
// page shows, and the few things the window itself knows. Every call is made
// off the UI goroutine.
type Backend interface {
	// SettingsAPI
	Load() View
	Save(next isettings.Settings, base string) (View, error)
	FilePath() string
	CheckAgent(name string, a isettings.AgentSettings) string

	// ImportAPI
	Sources() ([]vscodeimport.Source, error)
	Preview(sourceID string) (vscodeimport.Plan, error)
	Apply(planID string) (isettings.Settings, error)

	// AccountsAPI
	Providers() []Provider
	StartSignIn(provider string) (SignInCode, error)
	FinishSignIn(ctx context.Context, id string) (accounts.Account, error)
	OpenSignInPage(id string) error
	CancelSignIn(id string)
	SignOut(provider string) error
	OpenAuthorizedApps() error
	ImportGitHubCLI() (accounts.Account, error)

	// AlertsAPI (Settings ▸ Agents ▸ Notifications)
	Status() NotificationStatus
	Test() error

	// MachinesAPI (Settings ▸ Machines)
	MachineStatus() []iremote.MachineStatus
	MachineIssues() []isettings.MachineIssue
	CheckMachineList(list []isettings.Machine) string
	CheckMachine(id string) (iremote.CheckResult, error)
	InstallSteps() iremote.InstallInstructions

	// CompletionsAPI (Settings ▸ AI in the Editor)
	HasAPIKey() (bool, error)
	SetAPIKey(key string) error

	// LSPAPI's Languages and SettingsAPI's checks (Settings ▸ Language Servers)
	Languages() []lsp.LanguageInfo
	CheckLanguageServer(language string, l isettings.LanguageServerSettings) string
	CheckCustomLanguageServers(list []isettings.CustomLanguageServer) []isettings.CustomLanguageCheck

	// DebugAPI's Tools (Settings ▸ Debugger)
	DebugTools(root string) DebugTools

	// SettingsAPI (Settings ▸ Windows)
	UnconfinedView() Unconfined
	AllowUnconfined(kind string, on bool) error

	// Themes are the color themes of the enabled extensions (extensions.API
	// List, lib/features.ts themes).
	Themes() []Theme
	// SystemDark reports whether the system prefers a dark appearance.
	SystemDark() bool
	// OpenURL opens a web page in the browser.
	OpenURL(url string) error
}

// View is main's SettingsView: the settings in use, the revision of the
// file they came from, its problem and the values that need a restart.
type View struct {
	Settings isettings.Settings
	Revision string
	Problem  *isettings.Problem
	Restart  []Restart
	// Origin is what applied the values: "ui", "import", "file" ("" for Load).
	Origin string
}

// Restart is main's SettingsRestart: a value saved but read once.
type Restart struct{ Key, When string }

// Provider is main's ProviderInfo (an account provider: GitHub).
type Provider struct {
	ID, Name, Host string
	Account        *accounts.Account
	// EnvToken names the environment variable whose token is used while no
	// account is signed in.
	EnvToken string
	// SignIn is "" when Sign in can start, else why not.
	SignIn string
}

// SignInCode is main's SignInCode: a started device-flow sign-in.
type SignInCode struct {
	ID, UserCode, VerificationURI string
	ExpiresIn                     int // seconds
}

// NotificationStatus is main's NotificationStatus.
type NotificationStatus struct{ State, Detail string }

// The events this area takes from the bus (the host decodes them).
type (
	// FileChanged is settings:changed: new settings applied by the backend.
	FileChanged View
	// FileProblem is settings:problem: settings.json cannot be applied.
	FileProblem View
	// AccountsChanged is accounts:changed.
	AccountsChanged struct{}
	// OpenRequest opens the Settings tab, at Page if set ("accounts",
	// "keymap", …: the web UI's section ids). menu:settings publishes it;
	// other areas may too (openSettings(page) in the web UI).
	OpenRequest struct{ Page string }
)

// Changed is published on the bus whenever the settings in use change (at
// start, by a change in the tab, by an edit of settings.json or an import):
// the effective settings, and whether the palette in use is dark. Other
// areas follow it (editor fonts and Vim mode, terminal fonts and shell,
// auto save, …). Settings is a copy the receiver may keep.
type Changed struct {
	Settings isettings.Settings
	Dark     bool
}

// TabKind and TabID are the Settings tab's (the web UI's kind and id).
const (
	TabKind = "settings"
	TabID   = "settings"
)

// saveDelay: typing a font size saves once (SAVE_DELAY_MS).
const saveDelay = 300 * time.Millisecond

// Area is the settings area.
type Area struct {
	s *shell.Shell
	b Backend

	cur       isettings.Settings // what the tab shows and the window uses
	curGen    int                // bumped by every change of cur
	lastSaved isettings.Settings
	revision  string
	problem   *isettings.Problem
	restart   []Restart
	loaded    bool

	systemDark  bool
	appliedKeys map[string]string
	appliedLook string // what the theme was made from

	pending     bool // a change waits for its save
	timerGen    int
	timer       *time.Timer
	saving      bool
	queue       []func(done func())
	externalSeq int
	lastProblem string

	themes []Theme

	tools      toolState
	unconfined *Unconfined // nil until Go answered

	view *view
	imp  importState
	acc  accountsState
}

// Install registers the area's tab kind, commands and bus subscriptions.
// Call Start once the window is up.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, cur: isettings.Default()}
	a.lastSaved = a.cur
	a.view = newView(a)
	if _, err := s.RegisterTabKind(shell.TabKind{ID: TabKind, Icon: "settings"}); err != nil {
		s.Toast(err.Error(), shell.ToastError)
	}
	s.Commands.RegisterAll(
		shell.Command{ID: "app.settings", Title: "Settings…", Category: "General",
			Keywords: "preferences options theme dark light font size keymap shortcuts keyboard agent", Run: func() { a.Open("") }},
		shell.Command{ID: "app.importVSCode", Title: "Import from VS Code…", Category: "General",
			Keywords: "migrate switch cursor vscodium settings keybindings shortcuts theme colors", Run: a.OpenImport},
	)
	shell.Subscribe(s.Bus, func(e OpenRequest) { a.Open(e.Page) })
	shell.Subscribe(s.Bus, func(e FileChanged) { a.fileChanged(View(e)) })
	shell.Subscribe(s.Bus, func(e FileProblem) { a.setProblem(e.Problem) })
	shell.Subscribe(s.Bus, func(AccountsChanged) { a.loadAccounts() })
	shell.Subscribe(s.Bus, a.machineStatus)
	return a
}

// Start asks for the system appearance and loads the settings, which are
// then applied (theme, keymap) and published.
func (a *Area) Start() {
	shell.Go(a.s, func() (bool, error) { return a.b.SystemDark(), nil }, func(dark bool, _ error) {
		a.systemDark = dark
		a.Load()
	})
	a.loadUnconfined() // whether Settings ▸ Windows is listed
}

// Settings are the settings the window uses now.
func (a *Area) Settings() isettings.Settings { return a.cur.Clone() }

// Problem is why settings.json on disk can't be applied (nil when it can).
func (a *Area) Problem() *isettings.Problem { return a.problem }

// Open opens (or shows) the Settings tab at page (the first page for "").
func (a *Area) Open(page string) {
	if page != "" {
		a.view.show(page)
	}
	if _, ok := a.s.Tab(TabID); ok {
		a.s.ActivateTab(TabID)
		return
	}
	a.s.OpenTab(shell.Tab{ID: TabID, Kind: TabKind, Title: "Settings", Content: a.view})
}

// Load fetches the settings from the backend (at start, and after a refused
// save); then runs after, if set.
func (a *Area) Load() { a.load(nil) }

func (a *Area) load(after func()) {
	shell.Go(a.s, func() (View, error) { return a.b.Load(), nil }, func(v View, _ error) {
		a.replace(v.Settings)
		a.loaded, a.revision, a.restart = true, v.Revision, v.Restart
		a.setProblem(v.Problem)
		if after != nil {
			after()
		}
	})
}

// update applies a change right away and saves it shortly after (the
// store's update): change gets a copy to modify.
func (a *Area) update(change func(s *isettings.Settings)) {
	next := a.cur.Clone()
	change(&next)
	a.cur = next
	a.curGen++
	a.apply()
	a.scheduleSave()
}

// replace takes settings the backend applied by another path.
func (a *Area) replace(s isettings.Settings) {
	a.cur = s.Clone()
	a.curGen++
	a.lastSaved = a.cur
	a.apply()
}

// apply makes the window use cur: the palette, the keymap, and Changed for
// the other areas.
func (a *Area) apply() {
	dark := resolveDark(a.cur, a.systemDark)
	look := a.cur.Theme
	if a.cur.Theme == isettings.ThemeCustom {
		look += "\x00" + fingerprint(a.cur.CustomTheme)
	}
	if dark {
		look += "\x00dark"
	}
	if look != a.appliedLook {
		a.appliedLook = look
		t := themeFor(a.cur, a.systemDark)
		// Fonts and sizes are the window's (gio_shell.go): keep them.
		old := a.s.Theme
		t.UIFont, t.MonoFont, t.UISize, t.MonoSize = old.UIFont, old.MonoFont, old.UISize, old.MonoSize
		a.s.SetTheme(t)
	}
	if !reflect.DeepEqual(a.appliedKeys, a.cur.Keymap) {
		a.appliedKeys = cloneMap(a.cur.Keymap)
		a.s.Commands.SetKeyOverrides(a.cur.Keymap)
	}
	a.s.Bus.Publish(Changed{Settings: a.cur.Clone(), Dark: dark})
	a.s.Invalidate()
}

func fingerprint(c isettings.CustomTheme) string {
	b, _ := jsonMarshal(c)
	return string(b)
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// ---- saving (store/settings.ts) ----

func (a *Area) scheduleSave() {
	a.pending = true
	a.timerGen++
	gen := a.timerGen
	if a.timer != nil {
		a.timer.Stop()
	}
	a.timer = time.AfterFunc(saveDelay, func() {
		a.s.Post(func() {
			if gen == a.timerGen {
				a.Flush()
			}
		})
		a.s.Invalidate()
	})
}

// Flush writes a pending change now instead of after the delay.
func (a *Area) Flush() {
	if !a.pending {
		return
	}
	a.pending = false
	a.timerGen++
	if a.timer != nil {
		a.timer.Stop()
	}
	next, gen, seq := a.cur, a.curGen, a.externalSeq
	a.enqueue(func(done func()) { a.save(next, gen, seq, done) })
}

// enqueue runs saves one after the other, each on the revision the one
// before it wrote.
func (a *Area) enqueue(job func(done func())) {
	a.queue = append(a.queue, job)
	a.runQueue()
}

func (a *Area) runQueue() {
	if a.saving || len(a.queue) == 0 {
		return
	}
	job := a.queue[0]
	a.queue = a.queue[1:]
	a.saving = true
	job(func() {
		a.saving = false
		a.runQueue()
	})
}

// Saving reports whether a change waits for its save or is being saved.
func (a *Area) Saving() bool { return a.pending || a.saving || len(a.queue) > 0 }

func (a *Area) save(next isettings.Settings, gen, seq int, done func()) {
	if seq != a.externalSeq {
		// Replaced from outside while this save waited.
		a.saveFailed(next, gen, errReplaced, done)
		return
	}
	base := a.revision
	shell.Go(a.s, func() (View, error) { return a.b.Save(next, base) }, func(v View, err error) {
		if err != nil {
			a.saveFailed(next, gen, err, done)
			return
		}
		a.lastSaved = next
		a.revision, a.restart, a.problem = v.Revision, v.Restart, nil
		done()
	})
}

var errReplaced = errorString("settings-changed: replaced while this save waited")

type errorString string

func (e errorString) Error() string { return string(e) }

func (a *Area) saveFailed(next isettings.Settings, gen int, err error, done func()) {
	if isConflict(err) {
		// Edited outside Flint since the tab loaded: show the file, say
		// what was not saved.
		keys := changedKeys(next, a.lastSaved)
		a.load(func() {
			a.s.Toast(conflictText(keys), shell.ToastError)
			done()
		})
		return
	}
	if isInvalid(err) && a.problem != nil {
		a.s.Toast(notAppliedText(a.problem)+" Fix the file first.", shell.ToastError)
	} else {
		a.s.Toast("Settings not saved: "+err.Error(), shell.ToastError)
	}
	// Back to what is on disk, unless the user changed something meanwhile.
	if a.curGen == gen {
		a.cur = a.lastSaved
		a.curGen++
		a.apply()
	}
	done()
}

// ---- settings.json edited outside Flint ----

// fileChanged takes settings the backend applied (settingsChanged).
func (a *Area) fileChanged(v View) {
	if v.Origin == "ui" {
		// This tab's own save: its result brings the revision.
		a.restart, a.problem, a.lastProblem = v.Restart, nil, ""
		return
	}
	// A pending edit is not dropped: its save is refused and names what it
	// changed.
	if a.pending {
		return
	}
	a.externalSeq++
	before := a.restart
	a.replace(v.Settings)
	a.revision, a.restart, a.problem, a.lastProblem = v.Revision, v.Restart, nil, ""
	a.loaded = true
	var later []Restart
	for _, r := range v.Restart {
		if !slices.ContainsFunc(before, func(b Restart) bool { return b.Key == r.Key }) {
			later = append(later, r)
		}
	}
	if v.Origin == "file" && len(later) > 0 {
		a.s.Toast(restartToast(later), shell.ToastInfo)
	}
	a.s.Invalidate()
}

// setProblem keeps the file's problem and toasts each distinct one once.
func (a *Area) setProblem(p *isettings.Problem) {
	a.problem = p
	a.s.Invalidate()
	if p == nil {
		return
	}
	if text := notAppliedText(p); text != a.lastProblem {
		a.lastProblem = text
		a.s.Toast(text, shell.ToastError)
	}
}
