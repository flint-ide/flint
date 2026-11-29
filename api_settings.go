package main

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/lsp"
	"flint/internal/settings"
)

// Window background behind the web view per appearance (the --bg of each palette
// in style.css; alpha as in the Wails template Flint started from).
var (
	darkBackground  = application.RGBA{Red: 24, Green: 25, Blue: 28, Alpha: 255}
	lightBackground = application.RGBA{Red: 244, Green: 244, Blue: 246, Alpha: 255}
)

// SettingsAPI reads and writes settings.json; the frontend applies the values live.
type SettingsAPI struct {
	app *App
}

// Get returns the current settings (defaults for anything not configured).
func (s *SettingsAPI) Get() settings.Settings { return s.app.currentSettings() }

// Defaults returns the built-in settings, for "reset to default".
func (s *SettingsAPI) Defaults() settings.Settings { return settings.Default() }

// Save validates and stores the settings and returns the view of what was
// written. base is the revision the Settings tab last loaded: when the file
// changed since (an edit outside Flint) or cannot be applied, nothing is
// written and the error says so (ErrSettingsChanged, errSettingsInvalid). The
// native window follows a theme change right away and changed language
// servers restart; agent settings are read when a session starts, and custom
// agents are registered again (running chats keep theirs).
//
// The view is the one of the values written, taken as they were installed:
// an edit outside Flint applied right afterwards gets its own
// settings:changed, and its revision is never returned here as the base of
// values the tab did not see.
func (s *SettingsAPI) Save(next settings.Settings, base string) (SettingsView, error) {
	return s.app.saveSettings(base, true, "ui", func(cur settings.Settings) settings.Settings {
		// The Windows switches change only through AllowUnconfined: a stale
		// draft must not turn one back on (or off) through an unrelated save.
		next.Windows = cur.Windows
		return next
	})
}

// Load returns the settings in use with the file's revision, its problem if
// it cannot be applied, and the values that need a restart.
func (s *SettingsAPI) Load() SettingsView { return s.app.settingsView("") }

// FilePath is settings.json's path, for "Open settings.json".
func (s *SettingsAPI) FilePath() string { return settings.Path(s.app.configDir) }

// updateSettings saves change(current settings) through the same validation and
// side effects as Settings ▸ Save; the read and the write are one step, so a
// concurrent save is never lost. It is refused when settings.json changed
// outside Flint and was not applied yet, or cannot be applied.
func (a *App) updateSettings(change func(settings.Settings) settings.Settings) (settings.Settings, error) {
	view, err := a.saveSettings("", false, "import", change)
	return view.Settings, err
}

// saveSettings writes change(current settings) unless the file on disk is not
// the one whose values are in use (or, with checkBase, not base): an edit
// made outside Flint is applied instead and the save refused, so it is never
// overwritten. A deleted file counts as such an edit. A file that cannot be
// applied is never overwritten either. It returns the view of what was
// written, built with settingsMu held, so its revision is the written file's.
//
// settingsApplyMu is held from the read to the end of the side effects, so
// two applies (saves, reloads) run their side effects in the order they
// installed their values.
func (a *App) saveSettings(base string, checkBase bool, origin string, change func(settings.Settings) settings.Settings) (SettingsView, error) {
	a.settingsApplyMu.Lock()
	defer a.settingsApplyMu.Unlock()
	a.settingsMu.Lock()
	path := settings.Path(a.configDir)
	_, rev, readErr := settings.ReadFile(path)
	var p *settings.Problem
	switch {
	case readErr != nil && !errors.As(readErr, &p):
		a.settingsMu.Unlock()
		return SettingsView{}, fmt.Errorf("read %s: %w", settings.FileName, readErr)
	case readErr != nil || rev != a.settingsRev && (a.settingsProblem == nil || rev != a.problemRev):
		// Changed (or deleted) on disk and not seen yet: apply (or report) it now.
		after := a.reloadLocked(false)
		a.settingsMu.Unlock()
		after()
		return SettingsView{}, ErrSettingsChanged
	case checkBase && base != a.settingsRev:
		a.settingsMu.Unlock()
		return SettingsView{}, ErrSettingsChanged
	case a.settingsProblem != nil:
		problem := a.settingsProblem
		a.settingsMu.Unlock()
		return SettingsView{}, fmt.Errorf("%w: %s", errSettingsInvalid, problem.Error())
	}
	prev := a.settings
	saved, rev, err := settings.SaveRev(path, change(prev.Clone()))
	if err != nil {
		a.settingsMu.Unlock()
		return SettingsView{}, err
	}
	a.installLocked(prev, saved, rev)
	view := a.settingsViewLocked(origin)
	a.settingsMu.Unlock()
	a.settingsApplied(prev, saved, view)
	return view, nil
}

// installLocked makes next (valid) the settings in use, read from the file of
// revision rev. Called with settingsMu held, so two applies register custom
// agents in the order they were written.
func (a *App) installLocked(prev, next settings.Settings, rev string) {
	a.settings = next
	a.settingsRev = rev
	a.settingsProblem, a.problemRev = nil, ""
	syncCustomAgents(a.agentMgr, prev.CustomAgents, next.CustomAgents, a.untrusted, a.offerMCP)
}

// settingsApplied runs every side effect of new settings, whatever their
// origin ("ui", "import", "file"): agents, usage, queued tasks, MCP, the
// background host, remote machines, feature sections, the GitHub host,
// language servers, the native appearance. It then tells the window with
// view, the view taken when saved was installed. Called with settingsApplyMu
// held (and settingsMu not), so the side effects of two applies never
// interleave or run out of order.
func (a *App) settingsApplied(prev, saved settings.Settings, view SettingsView) {
	if a.usage != nil {
		a.usage.SetRetention(saved.Usage.RetentionDays)
	}
	if !reflect.DeepEqual(prev.Agents, saved.Agents) || !reflect.DeepEqual(prev.CustomAgents, saved.CustomAgents) {
		a.agentUp("") // an agent that did not start may start now
	}
	a.startQueuedTasks() // a higher agentTasks.maxParallel or budget frees slots
	a.mcpSettingsChanged(prev.MCPServer, saved.MCPServer)
	a.applyTerminalShell(saved.Terminal)
	a.applyUnconfined(saved) // before the host rereads settings.json and the confirmation
	a.hostSettingsChanged()  // the background host reads settings.json itself
	if a.remote != nil {
		a.remote.SetMachines(saved.Machines) // a removed or changed machine loses its connection
	}
	a.features.SettingsChanged(prev, saved)
	if prev.GitHub.Host != saved.GitHub.Host && a.github != nil {
		a.github.Reset() // another host: other repositories, another account
		a.emit(eventAccountsChanged)
	}
	if !reflect.DeepEqual(prev.CustomLanguageServers, saved.CustomLanguageServers) {
		lsp.SetCustomLanguages(saved.CustomLanguages()) // restarts what changed
	}
	if a.lsp != nil {
		for _, language := range settings.ChangedLanguageServers(prev, saved) {
			a.lsp.Reconfigure(language)
		}
	}
	if appearance := settings.Appearance(saved); appearance != settings.Appearance(prev) && a.ctx != nil {
		dark := setNativeAppearance(appearance)
		bg := lightBackground
		if dark {
			bg = darkBackground
		}
		a.setWindowBackground(bg)
	}
	a.emit(eventSettingsChanged, view)
}

// CheckAgent reports why an agent's settings would not be saved ("" when they
// would), so Settings can show the error next to the field.
func (s *SettingsAPI) CheckAgent(name string, a settings.AgentSettings) string {
	return errorText(settings.CheckAgent(name, a))
}

// CheckCustomAgents reports why a list of custom agents would not be saved
// ("" when it would).
func (s *SettingsAPI) CheckCustomAgents(list []settings.CustomAgent) string {
	return errorText(settings.CheckCustomAgents(list))
}

// CheckCustomLanguageServers checks each custom language server, in list
// order, as Save would: an error refuses the save, a note says the entry is
// partly or wholly not used. Nothing runs.
func (s *SettingsAPI) CheckCustomLanguageServers(list []settings.CustomLanguageServer) []settings.CustomLanguageCheck {
	return settings.CheckCustomLanguageServers(list)
}

// CheckLanguageServer reports why a language server's settings would not be
// saved ("" when they would).
func (s *SettingsAPI) CheckLanguageServer(language string, l settings.LanguageServerSettings) string {
	return errorText(settings.CheckLanguageServer(language, l))
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// currentSettings returns a copy safe to hand out (maps and lists are cloned).
func (a *App) currentSettings() settings.Settings {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	return a.settings.Clone()
}

// startupAppearance picks the native appearance and window background for the
// configured theme before the window exists, so a light theme opens without a
// dark flash.
func (a *App) startupAppearance() (application.MacAppearanceType, application.RGBA) {
	switch settings.Appearance(a.currentSettings()) {
	case settings.ThemeLight:
		bg := lightBackground
		return application.NSAppearanceNameAqua, bg
	case settings.ThemeSystem:
		bg := darkBackground
		if !systemPrefersDark() {
			bg = lightBackground
		}
		return application.DefaultAppearance, bg
	default:
		bg := darkBackground
		return application.NSAppearanceNameDarkAqua, bg
	}
}
