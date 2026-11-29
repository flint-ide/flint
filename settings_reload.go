package main

import (
	"errors"
	"strings"
	"time"

	"flint/internal/settings"
)

// Applying settings.json edited outside Flint (docs/design/settings-reload.md):
// the watcher (settings_watch.go) and the window's focus call reloadSettings,
// which reads the file, checks it as strictly as a save and applies it
// through the same side effects (settingsApplied).

const (
	eventSettingsChanged = "settings:changed" // a SettingsView, after every apply
	eventSettingsProblem = "settings:problem" // a SettingsView with Problem set
)

// settingsGoneGrace is how long settings.json must stay deleted before the
// defaults are applied: editors and sync tools delete and recreate it.
var settingsGoneGrace = time.Second

// ErrSettingsChanged refuses a save based on settings older than the file's;
// the frontend matches the "settings-changed:" prefix.
var ErrSettingsChanged = errors.New("settings-changed: settings.json was changed outside Flint")

// errSettingsInvalid refuses a save while the file cannot be applied (the
// "settings-invalid:" prefix).
var errSettingsInvalid = errors.New("settings-invalid: settings.json has a problem; fix the file first")

// SettingsView is the settings in use and the state of the file behind them.
type SettingsView struct {
	Settings settings.Settings `json:"settings"`
	// Revision is the SHA-256 of the file the values came from ("" for none);
	// SettingsAPI.Save takes it back as its base.
	Revision string `json:"revision"`
	// Problem says why the file on disk cannot be applied; nil when it can.
	Problem *settings.Problem `json:"problem"`
	// Restart are the values changed since start that are not in use yet.
	Restart []SettingsRestart `json:"restart"`
	// Origin is what applied the values: "ui", "import", "file" ("" for Load).
	Origin string `json:"origin"`
}

// SettingsRestart is a value saved but read once: it takes effect When.
type SettingsRestart struct {
	Key  string `json:"key"`
	When string `json:"when"`
}

// settingsView is the view of the settings in use.
func (a *App) settingsView(origin string) SettingsView {
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	return a.settingsViewLocked(origin)
}

func (a *App) settingsViewLocked(origin string) SettingsView {
	restart := []SettingsRestart{}
	for _, k := range settings.Pending(a.settingsStarted, a.settings) {
		restart = append(restart, SettingsRestart{Key: k.Key, When: k.When})
	}
	return SettingsView{
		Settings: a.settings.Clone(),
		Revision: a.settingsRev,
		Problem:  a.settingsProblem,
		Restart:  restart,
		Origin:   origin,
	}
}

// loadStartupSettings reads settings.json in NewApp: forgiving (a broken file
// never keeps Flint from starting), but its problem is kept, so the Settings
// tab shows it and a save cannot overwrite the file.
func (a *App) loadStartupSettings() {
	s, rev, problem := settings.LoadFile(settings.Path(a.configDir))
	a.settings, a.settingsStarted, a.settingsRev = s, s.Clone(), rev
	if problem != nil {
		a.settingsProblem, a.problemRev = asProblem(problem), rev
		a.loggedProblem = a.settingsProblem.Error()
		a.logf("settings.json was not applied: %s (using default settings for what it could not read)", a.loggedProblem)
	}
}

func asProblem(err error) *settings.Problem {
	var p *settings.Problem
	if errors.As(err, &p) {
		return p
	}
	return &settings.Problem{Message: err.Error()}
}

// reloadSettings applies settings.json if it changed since it was last read:
// the content decides, so Flint's own save and a touch cost one read.
func (a *App) reloadSettings() { a.reload(false) }

// reload is reloadSettings; final: the file stayed deleted (settingsGone).
// After closeSettingsWatch (quitting) it does nothing: a timer or watcher
// batch still on its way does not apply settings during teardown.
func (a *App) reload(final bool) {
	a.settingsApplyMu.Lock()
	defer a.settingsApplyMu.Unlock()
	a.settingsMu.Lock()
	if a.settingsClosed {
		a.settingsMu.Unlock()
		return
	}
	after := a.reloadLocked(final)
	a.settingsMu.Unlock()
	after()
}

// reloadLocked reads and checks the file with settingsMu (and
// settingsApplyMu) held and installs it when valid; it returns what to do
// once settingsMu is released (side effects, events, the log), to be called
// with settingsApplyMu still held. final: the file has stayed deleted for the
// grace period, so the defaults apply. It never writes the file.
func (a *App) reloadLocked(final bool) func() {
	nothing := func() {}
	data, rev, err := settings.ReadFile(settings.Path(a.configDir))
	var p *settings.Problem
	if err != nil && !errors.As(err, &p) {
		a.logf("settings: %v", err)
		return nothing
	}
	if err == nil && data == nil && !final {
		if a.settingsRev == "" && a.settingsProblem == nil {
			return nothing // missing, and the defaults are in use
		}
		if a.settingsGone == nil {
			a.settingsGone = time.AfterFunc(settingsGoneGrace, func() { a.reload(true) })
		} else {
			a.settingsGone.Reset(settingsGoneGrace)
		}
		return nothing
	}
	if a.settingsGone != nil && (data != nil || final) {
		a.settingsGone.Stop()
		a.settingsGone = nil
	}
	if err == nil && rev == a.settingsRev && a.settingsProblem == nil {
		return nothing
	}
	var next settings.Settings
	if err == nil && data != nil {
		next, err = settings.Parse(data)
	} else if err == nil {
		next = settings.Normalize(settings.Default())
	}
	if err != nil {
		if a.settingsProblem != nil && rev == a.problemRev && rev != "" {
			return nothing // the same broken file, already told
		}
		a.settingsProblem, a.problemRev = asProblem(err), rev
		view := a.settingsViewLocked("file")
		sentence := a.settingsProblem.Error()
		logIt := sentence != a.loggedProblem
		a.loggedProblem = sentence
		return func() {
			if logIt {
				a.logf("settings.json was not applied: %s. Flint keeps the previous settings.", sentence)
			}
			a.emit(eventSettingsProblem, view)
		}
	}
	prev := a.settings
	a.installLocked(prev, next, rev)
	a.loggedProblem = ""
	view := a.settingsViewLocked("file")
	var keys []string
	for _, k := range settings.Pending(a.settingsStarted, next) {
		if !restartMatches(settings.Pending(a.settingsStarted, prev), k.Key) {
			keys = append(keys, k.Key+" ("+k.When+")")
		}
	}
	return func() {
		if len(keys) > 0 {
			a.logf("settings: settings.json changed outside Flint; applied; takes effect later: %s", strings.Join(keys, ", "))
		} else {
			a.logf("settings: settings.json changed outside Flint; applied")
		}
		a.settingsApplied(prev, next, view)
	}
}

func restartMatches(list []settings.RestartKey, key string) bool {
	for _, k := range list {
		if k.Key == key {
			return true
		}
	}
	return false
}
