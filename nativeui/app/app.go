// Package app is the "platform" area of Flint's native window
// (docs/design/native-ui.md): what the web UI does for the app as a whole
// rather than for one panel. It ports
//
//   - store/alerts.ts and lib/attention.ts: the desktop notifications and
//     the Dock badge for what waits for the user and for work that finished
//     while Flint was in the background (alerts.go, attention.go);
//   - features/update/*: "Check for Updates…", the status bar notice, the
//     "What's New" tab (update.go);
//   - components/layout/ToolCheck.tsx and store/toolCheck.ts: the tool
//     check (toolcheck.go);
//   - store/diagnostics.ts and the Help commands of commands/appCommands.ts:
//     Report an Issue, Copy Diagnostics, Show Logs (this file);
//   - store/drop.ts: files and folders handed to Flint from outside
//     (files:dropped: a second launch, Finder's Open With) (drop.go);
//   - store/session.ts: a project's session is saved and comes back, each
//     area saving its own (nativeui/session; session.go).
//
// It knows nothing of package main: Backend is the bound APIs' methods it
// calls (AlertsAPI, DiagnosticsAPI, SessionAPI, the update feature's API).
package app

import (
	"runtime"

	"flint/internal/tools"
	"flint/internal/update"
	"flint/nativeui/shell"
)

// Backend is what the area calls. Every call goes through shell.Go.
type Backend interface {
	// AlertsAPI.
	Notify(title, body, tab string) error
	SetBadge(count int) error
	InFront() Front

	// DiagnosticsAPI.
	Report() (string, error)
	OpenIssue(title string) error
	RevealLogs() error
	Tools() []tools.Status
	ToolCheckOnFirstRun() bool
	// OpenURL opens a link in the browser (the tool check's Docs links;
	// the web UI's BrowserOpenURL).
	OpenURL(link string) error

	// SessionAPI.
	LoadSession(root string) string
	SaveSession(root, data string) (SaveResult, error)
	Exists(path string) bool
	// LogSession writes a session problem to the log
	// (DiagnosticsAPI.LogFrontend("session", text, "")).
	LogSession(text string)
}

// Updates is the update feature's API (internal/features/update); nil when
// the module is off.
type Updates interface {
	Check() (update.Result, error)
	Pending() *update.Result
	Skip(tag string) error
	OpenRelease() error
	WhatsNew() (*update.Notes, error)
	ReleaseNotes() (update.Notes, error)
	OpenLink(link string) error
}

// Events the area takes from the bus (the adapter decodes them).
type (
	// Front mirrors main's FrontEvent ("attention:front", AlertsAPI.InFront).
	Front struct {
		Front bool
		Seq   uint64
	}
	// Question mirrors main's QuestionEvent ("attention:question").
	Question struct {
		ID, Title string
		Open      bool
	}
	// Alert mirrors main's AlertEvent ("attention:alert"); Kind is "info"
	// or "error".
	Alert struct{ Title, Body, Tab, Kind string }
	// NotificationOpen: the user clicked a notification about Tab
	// ("notification:open").
	NotificationOpen struct{ Tab string }
	// UpdateAvailable: the daily check found a release ("update:available").
	UpdateAvailable struct{ Result update.Result }
	// Dropped mirrors main's []DroppedPath ("files:dropped").
	Dropped struct{ Paths []DroppedPath }
	// DroppedPath is one path handed to Flint.
	DroppedPath struct {
		Path string
		Dir  bool
	}

	// The menu's Help items (menu:check-tools, menu:check-updates,
	// menu:report-issue, menu:show-logs, menu:copy-diagnostics).
	CheckToolsRequest      struct{}
	CheckUpdatesRequest    struct{}
	ReportIssueRequest     struct{}
	ShowLogsRequest        struct{}
	CopyDiagnosticsRequest struct{}
)

// Requests other areas publish to tell the user about something (the web
// UI's alertDone, tellUser, and the signals of chats and terminals).
type (
	// WorkDone: work finished (a run, CI, a project event): a notification
	// and a count on the badge while Flint is in the background and the
	// settings allow it (alertDone).
	WorkDone struct{ Title, Body, Tab string }
	// Tell: a toast in front; in the background a notification, and the
	// toast once the user is back (tellUser). Kind is "info" or "error".
	Tell struct{ Title, Body, Tab, Kind string }
	// NeedOpened: something started waiting for the user (an approval, an
	// agent CLI waiting in a terminal).
	NeedOpened struct{ Need Need }
	// NeedClosed: the need with Key was answered or withdrawn.
	NeedClosed struct{ Key string }
	// TabNeedsClosed: every need of Tab is gone (its turn ended, its tab
	// closed); a closed terminal's notification times are forgotten too
	// (tabClosed).
	TabNeedsClosed struct{ Tab string }
	// TerminalAgentChanged: an agent CLI in a terminal tab changed state
	// from Prev to Next ("" for none; working, waiting, done, idle)
	// (store/alerts.ts terminalAgentChanged). Cwd and Command are what Go
	// read from the process, never the terminal's output.
	TerminalAgentChanged struct{ Tab, Cwd, Command, Prev, Next string }
)

// Area is the platform area.
type Area struct {
	s  *shell.Shell
	b  Backend
	up Updates

	alerts  alerts
	updates updateState
	tools   *toolCheck
	session sessionState
}

// Install registers the area's commands, status items, tab kinds and
// subscriptions. up may be nil (the update module is off).
func Install(s *shell.Shell, b Backend, up Updates) *Area {
	a := &Area{s: s, b: b, up: up}
	a.installAlerts()
	a.installUpdates()
	a.installToolCheck()
	a.installDiagnostics()
	a.installDrop()
	a.installSession()
	return a
}

// Start does the first backend calls: where Flint is, a pending update and
// the What's New tab, the tool check on the first launch.
func (a *Area) Start() {
	a.startAlerts()
	a.startUpdates()
	a.startToolCheck()
}

// fileManagerName is lib/platform.ts's.
func fileManagerName() string {
	if runtime.GOOS == "darwin" {
		return "Finder"
	}
	return "File Manager"
}

// installDiagnostics: the Help commands of store/diagnostics.ts.
func (a *Area) installDiagnostics() {
	a.s.Commands.RegisterAll(
		shell.Command{ID: "help.reportIssue", Title: "Report an Issue…", Category: "Help", Keywords: "bug feedback github diagnostics logs", Run: a.reportIssue},
		shell.Command{ID: "help.copyDiagnostics", Title: "Copy Diagnostics", Category: "Help", Keywords: "logs versions support", Run: a.copyDiagnostics},
		shell.Command{ID: "help.showLogs", Title: "Show Logs in " + fileManagerName(), Category: "Help", Keywords: "log file debug", Run: a.showLogs},
	)
	shell.Subscribe(a.s.Bus, func(ReportIssueRequest) { a.reportIssue() })
	shell.Subscribe(a.s.Bus, func(CopyDiagnosticsRequest) { a.copyDiagnostics() })
	shell.Subscribe(a.s.Bus, func(ShowLogsRequest) { a.showLogs() })
}

func (a *Area) reportIssue() {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.OpenIssue("") }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast("Couldn't open the issue: "+err.Error(), shell.ToastError)
			return
		}
		a.s.Toast("Diagnostics copied — review the issue in your browser before submitting", shell.ToastInfo)
	})
}

func (a *Area) copyDiagnostics() {
	shell.Go(a.s, a.b.Report, func(report string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.s.CopyText(report)
		a.s.Toast("Diagnostics copied (secrets and home paths removed)", shell.ToastInfo)
	})
}

func (a *Area) showLogs() {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.RevealLogs() }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}
