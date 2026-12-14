//go:build gio && !headless

package main

import (
	"errors"
	"log/slog"
	"os"

	updatefeature "flint/internal/features/update"
	"flint/internal/tools"
	"flint/internal/update"
	nativeapp "flint/nativeui/app"
	"flint/nativeui/platform"
	"flint/nativeui/shell"
)

// The platform area (nativeui/app): notifications and the Dock badge
// (alerts), the release check, the tool check, the Help menu's diagnostics,
// files handed to Flint from outside and the session, on
// AlertsAPI, DiagnosticsAPI, SessionAPI and the update feature's API. The
// window-level parts (single instance, focus, appearance, pickers, links)
// are in gio_main.go, gio_host.go and gio_pickers.go, with platform's.

func init() {
	registerGioArea(gioArea{name: "platform", order: 5, install: func(env *gioAreaEnv) func() {
		diagAPI, ok := gioService[*DiagnosticsAPI](env)
		if !ok {
			return nil
		}
		g := gioPlatform{app: env.host.app, diag: diagAPI}
		g.alerts, _ = gioService[*AlertsAPI](env)
		g.session, _ = gioService[*SessionAPI](env)
		var up nativeapp.Updates
		if u, ok := gioService[*updatefeature.API](env); ok {
			up = u
		}
		a := nativeapp.Install(env.shell, g, up)
		// Quitting saves the session first (store/quit.ts); this handler of
		// app:before-close runs before the shell's quit handshake, which
		// subscribes after every area.
		shell.Subscribe(env.shell.Bus, func(gioBeforeClose) { a.SaveSessionNow() })
		return a.Start
	}})
	gioEvent(eventFront, func(e FrontEvent) any { return nativeapp.Front{Front: e.Front, Seq: e.Seq} })
	gioEvent(eventQuestion, func(e QuestionEvent) any { return nativeapp.Question{ID: e.ID, Title: e.Title, Open: e.Open} })
	gioEvent(eventAlert, func(e AlertEvent) any {
		return nativeapp.Alert{Title: e.Title, Body: e.Body, Tab: e.Tab, Kind: e.Kind}
	})
	gioEvent(eventNotificationOpen, func(tab string) any { return nativeapp.NotificationOpen{Tab: tab} })
	gioEvent("update:available", func(r update.Result) any { return nativeapp.UpdateAvailable{Result: r} })
	gioEvent(eventFilesDropped, func(paths []DroppedPath) any {
		out := nativeapp.Dropped{}
		for _, p := range paths {
			out.Paths = append(out.Paths, nativeapp.DroppedPath{Path: p.Path, Dir: p.Dir})
		}
		return out
	})
	gioEventNoData(eventMenuCheckTools, nativeapp.CheckToolsRequest{})
	gioEventNoData(eventMenuCheckUpdates, nativeapp.CheckUpdatesRequest{})
	gioEventNoData(eventMenuReportIssue, nativeapp.ReportIssueRequest{})
	gioEventNoData(eventMenuShowLogs, nativeapp.ShowLogsRequest{})
	gioEventNoData(eventMenuCopyDiagnostics, nativeapp.CopyDiagnosticsRequest{})
}

// gioPlatform is the area's Backend. AlertsAPI and SessionAPI may be
// missing (nil): notifications then do nothing, no session is restored.
type gioPlatform struct {
	app     *App
	diag    *DiagnosticsAPI
	alerts  *AlertsAPI
	session *SessionAPI
}

func (g gioPlatform) Notify(title, body, tab string) error {
	if g.alerts == nil {
		return nil
	}
	return g.alerts.Notify(title, body, tab)
}

func (g gioPlatform) SetBadge(n int) error {
	if g.alerts == nil {
		return nil
	}
	return g.alerts.SetBadge(n)
}

func (g gioPlatform) InFront() nativeapp.Front {
	f := g.app.attn.Front()
	return nativeapp.Front{Front: f.Front, Seq: f.Seq}
}

func (g gioPlatform) Report() (string, error)      { return g.diag.Report(), nil }
func (g gioPlatform) OpenIssue(title string) error { return g.diag.OpenIssue(title) }
func (g gioPlatform) RevealLogs() error            { return g.diag.RevealLogs() }
func (g gioPlatform) Tools() []tools.Status        { return g.diag.Tools() }
func (g gioPlatform) ToolCheckOnFirstRun() bool    { return g.diag.ToolCheckOnFirstRun() }
func (g gioPlatform) OpenURL(link string) error    { return g.app.openURL(link) }

func (g gioPlatform) LoadSession(root string) string {
	if g.session == nil {
		return ""
	}
	return g.session.Load(root)
}

func (g gioPlatform) SaveSession(root, data string) (nativeapp.SaveResult, error) {
	if g.session == nil {
		return nativeapp.SaveResult{Saved: true}, nil
	}
	r, err := g.session.Save(root, data)
	return nativeapp.SaveResult{Saved: r.Saved, Size: r.Size, Limit: r.Limit}, err
}

func (g gioPlatform) Exists(path string) bool { return g.session != nil && g.session.Exists(path) }

func (g gioPlatform) LogSession(text string) { g.diag.LogFrontend("session", text, "") }

var (
	_ nativeapp.Backend = gioPlatform{}
	_ nativeapp.Updates = (*updatefeature.API)(nil)
)

// gioClaimInstance is the single-instance handshake (Wails'
// SingleInstanceOptions, single_instance.go): a second `flint <folder>`
// hands its command line to this Flint (secondLaunch: the folder opens, the
// files open in tabs, the window comes to the front) and exits. Instances
// with their own config directory (FLINT_CONFIG_DIR) stay separate. It
// returns nil when the handshake can't be set up: Flint then runs without
// it, as Wails did.
func gioClaimInstance(a *App) *platform.Instance {
	in, err := platform.ClaimInstance(platform.InstanceOptions{
		ID:       singleInstanceID(a.configDir),
		OnLaunch: func(l platform.Launch) { a.secondLaunch(l.Args, l.WorkingDir) },
	})
	if errors.Is(err, platform.ErrAlreadyRunning) {
		os.Exit(0) // Wails' SingleInstanceOptions.ExitCode
	}
	if err != nil {
		slog.Warn("single instance", "error", err)
		return nil
	}
	return in
}
