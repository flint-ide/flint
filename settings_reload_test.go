package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/feature"
	"flint/internal/lsp"
	"flint/internal/settings"
)

// reloadEvents records the settings events and the feature hook's calls.
type reloadEvents struct {
	mu      sync.Mutex
	views   []SettingsView // settings:changed
	issues  []SettingsView // settings:problem
	changes [][2]settings.Settings
}

func (r *reloadEvents) changed() []SettingsView {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]SettingsView(nil), r.views...)
}

func (r *reloadEvents) problems() []SettingsView {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]SettingsView(nil), r.issues...)
}

func (r *reloadEvents) hooks() [][2]settings.Settings {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][2]settings.Settings(nil), r.changes...)
}

// reloadFixture is an App on a temporary config directory whose settings.json
// holds content (none for ""), loaded as NewApp does.
func reloadFixture(t *testing.T, content string) (*App, *reloadEvents) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("FLINT_CONFIG_DIR", dir)
	if content != "" {
		writeSettingsFile(t, dir, content)
	}
	ev := &reloadEvents{}
	a := &App{configDir: dir}
	a.loadStartupSettings()
	a.emitHook = func(name string, data ...any) {
		ev.mu.Lock()
		defer ev.mu.Unlock()
		switch name {
		case eventSettingsChanged:
			ev.views = append(ev.views, data[0].(SettingsView))
		case eventSettingsProblem:
			ev.issues = append(ev.issues, data[0].(SettingsView))
		}
	}
	a.features = feature.New([]feature.Module{{ID: "reload-test", New: func(feature.Host) feature.Instance {
		return feature.Instance{SettingsChanged: func(prev, next settings.Settings) {
			ev.mu.Lock()
			defer ev.mu.Unlock()
			ev.changes = append(ev.changes, [2]settings.Settings{prev, next})
		}}
	}}}, nil)
	return a, ev
}

func writeSettingsFile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(settings.Path(dir), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readSettingsFile(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(settings.Path(dir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(data)
}

// Every origin applies through the same side effects: the feature hook sees
// (prev, next) and the window gets one settings:changed with the revision.
func TestSettingsApplyOrigins(t *testing.T) {
	tests := []struct {
		origin string
		apply  func(t *testing.T, a *App)
	}{
		{"ui", func(t *testing.T, a *App) {
			next := a.currentSettings()
			next.Theme = settings.ThemeLight
			view, err := (&SettingsAPI{app: a}).Save(next, a.settingsView("").Revision)
			if err != nil || view.Settings.Theme != settings.ThemeLight {
				t.Fatalf("Save() = %+v, %v", view.Settings.Theme, err)
			}
		}},
		{"import", func(t *testing.T, a *App) {
			if _, err := a.updateSettings(func(s settings.Settings) settings.Settings {
				s.Theme = settings.ThemeLight
				return s
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{"file", func(t *testing.T, a *App) {
			writeSettingsFile(t, a.configDir, `{"theme":"light"}`)
			a.reloadSettings()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.origin, func(t *testing.T) {
			a, ev := reloadFixture(t, `{"theme":"dark"}`)
			tt.apply(t, a)
			hooks := ev.hooks()
			if len(hooks) != 1 || hooks[0][0].Theme != settings.ThemeDark || hooks[0][1].Theme != settings.ThemeLight {
				t.Fatalf("SettingsChanged calls = %d, want one dark → light", len(hooks))
			}
			views := ev.changed()
			_, rev, _ := settings.ReadFile(settings.Path(a.configDir))
			if len(views) != 1 || views[0].Origin != tt.origin || views[0].Revision != rev || views[0].Settings.Theme != settings.ThemeLight {
				t.Fatalf("settings:changed = %+v, want one from %s with revision %s", views, tt.origin, rev)
			}
			if a.currentSettings().Theme != settings.ThemeLight {
				t.Errorf("theme in use = %s", a.currentSettings().Theme)
			}
			// Reading the same file again changes nothing.
			a.reloadSettings()
			if len(ev.changed()) != 1 {
				t.Errorf("a reload of the same content applied again")
			}
		})
	}
}

// A save never overwrites an edit made outside Flint or a file that cannot be
// applied.
func TestSettingsSaveRefused(t *testing.T) {
	tests := []struct {
		name    string
		start   string
		before  func(t *testing.T, a *App) // after the UI loaded (base)
		want    string                     // error prefix
		inUse   string                     // theme in use afterwards
		applied bool                       // the external edit was applied
	}{
		{
			name:  "stale base after the watcher applied",
			start: `{"theme":"dark"}`,
			before: func(t *testing.T, a *App) {
				writeSettingsFile(t, a.configDir, `{"theme":"system"}`)
				a.reloadSettings()
			},
			want: "settings-changed:", inUse: settings.ThemeSystem, applied: true,
		},
		{
			name:  "file changed before any watcher event",
			start: `{"theme":"dark"}`,
			before: func(t *testing.T, a *App) {
				writeSettingsFile(t, a.configDir, `{"theme":"system"}`)
			},
			want: "settings-changed:", inUse: settings.ThemeSystem, applied: true,
		},
		{
			name:  "file invalid",
			start: `{"theme":"dark"}`,
			before: func(t *testing.T, a *App) {
				writeSettingsFile(t, a.configDir, `{"theme":"pink"}`)
				a.reloadSettings()
			},
			want: "settings-invalid:", inUse: settings.ThemeDark,
		},
		{
			name:  "file invalid at startup",
			start: `{"theme":"dark","editor":{"fontSize":99}}`,
			want:  "settings-invalid:", inUse: settings.ThemeDark,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, _ := reloadFixture(t, tt.start)
			base := a.settingsView("").Revision
			if tt.before != nil {
				tt.before(t, a)
			}
			onDisk := readSettingsFile(t, a.configDir)
			next := a.currentSettings()
			next.Theme = settings.ThemeLight
			_, err := (&SettingsAPI{app: a}).Save(next, base)
			if err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Fatalf("Save() error = %v, want %q…", err, tt.want)
			}
			if got := readSettingsFile(t, a.configDir); got != onDisk {
				t.Errorf("the file was written: %q, was %q", got, onDisk)
			}
			if got := a.currentSettings().Theme; got != tt.inUse {
				t.Errorf("theme in use = %s, want %s", got, tt.inUse)
			}
			// Import goes through once the edit is applied, never onto a broken file.
			if _, err := a.updateSettings(func(s settings.Settings) settings.Settings { return s }); (err != nil) == tt.applied {
				t.Errorf("import afterwards = %v, want refused: %v", err, !tt.applied)
			}
		})
	}
}

// An invalid edit keeps the values in use, is told once, and a fix applies.
func TestSettingsInvalidEditThenFix(t *testing.T) {
	a, ev := reloadFixture(t, `{"theme":"dark"}`)
	writeSettingsFile(t, a.configDir, "{\n  \"theme\": \"light\",\n}")
	a.reloadSettings()
	a.reloadSettings() // the same broken file again: not told twice
	problems := ev.problems()
	if len(problems) != 1 || problems[0].Problem == nil || problems[0].Problem.Line != 3 {
		t.Fatalf("settings:problem = %+v, want one at line 3", problems)
	}
	if a.currentSettings().Theme != settings.ThemeDark || len(ev.changed()) != 0 {
		t.Fatalf("an invalid file was applied")
	}
	if v := a.settingsView(""); v.Problem == nil {
		t.Fatal("Load() has no problem")
	}
	writeSettingsFile(t, a.configDir, `{"theme":"light"}`)
	a.reloadSettings()
	if v := a.settingsView(""); v.Problem != nil || v.Settings.Theme != settings.ThemeLight {
		t.Fatalf("after the fix: problem %v, theme %s", v.Problem, v.Settings.Theme)
	}
}

// Startup with an invalid file: forgiving values, the problem kept; fixing the
// file clears it.
func TestSettingsStartupProblem(t *testing.T) {
	a, ev := reloadFixture(t, `{"theme":"light","editor":{"fontSize":99}}`)
	v := a.settingsView("")
	if v.Problem == nil || v.Problem.Key != "editor" || v.Settings.Theme != settings.ThemeLight {
		t.Fatalf("startup view = %+v", v)
	}
	writeSettingsFile(t, a.configDir, `{"theme":"light","editor":{"fontSize":20}}`)
	a.reloadSettings()
	if v := a.settingsView(""); v.Problem != nil || v.Settings.Editor.FontSize != 20 || len(ev.changed()) != 1 {
		t.Fatalf("after the fix: %+v", v)
	}
}

// A deleted file gives the defaults only when it stays deleted.
func TestSettingsDeletedFile(t *testing.T) {
	old := settingsGoneGrace
	settingsGoneGrace = 50 * time.Millisecond
	t.Cleanup(func() { settingsGoneGrace = old })
	tests := []struct {
		name     string
		recreate string
		want     string
	}{
		{"recreated", `{"theme":"system"}`, settings.ThemeSystem},
		{"stays deleted", "", settings.Default().Theme},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, ev := reloadFixture(t, `{"theme":"light"}`)
			t.Cleanup(a.closeSettingsWatch)
			if err := os.Remove(settings.Path(a.configDir)); err != nil {
				t.Fatal(err)
			}
			a.reloadSettings()
			if a.currentSettings().Theme != settings.ThemeLight {
				t.Fatal("the defaults were applied at once")
			}
			if tt.recreate != "" {
				writeSettingsFile(t, a.configDir, tt.recreate)
				a.reloadSettings()
			}
			waitUntil(t, "applied", func() bool { return a.currentSettings().Theme == tt.want && len(ev.changed()) == 1 })
			time.Sleep(3 * settingsGoneGrace)
			if n := len(ev.changed()); n != 1 || a.currentSettings().Theme != tt.want {
				t.Errorf("%d applies, theme %s; want one, %s", n, a.currentSettings().Theme, tt.want)
			}
		})
	}
}

// A value read once shows in the view's Restart, whatever changed it.
func TestSettingsRestartKeys(t *testing.T) {
	a, _ := reloadFixture(t, `{"sessions":{"background":false}}`)
	if r := a.settingsView("").Restart; len(r) != 0 {
		t.Fatalf("Restart at start = %v", r)
	}
	writeSettingsFile(t, a.configDir, `{"sessions":{"background":true},"watchExclude":["dist"]}`)
	a.reloadSettings()
	r := a.settingsView("").Restart
	if len(r) != 2 || r[0].Key != "sessions.background" || r[0].When != "after restart" || r[1].Key != "watchExclude" {
		t.Fatalf("Restart = %+v", r)
	}
	if a.settingsStarted.Sessions.Background {
		t.Errorf("the start value was replaced")
	}
}

// A UI save racing edits outside Flint: the view Save returns is the one of
// the values it wrote (never a newer revision the tab did not see), and the
// side effects of all applies run in the order they were installed: each
// feature hook call starts from where the one before ended, and the last
// hook call and event carry the settings in use.
func TestSettingsSaveRacesExternalEdit(t *testing.T) {
	a, ev := reloadFixture(t, `{"theme":"dark","editor":{"fontSize":12}}`)
	api := &SettingsAPI{app: a}
	done := make(chan struct{})
	go func() {
		defer close(done)
		path := settings.Path(a.configDir)
		for i := range 60 {
			// An editor's atomic save: a reader never sees half a file.
			tmp := path + ".tmp"
			content := fmt.Sprintf(`{"theme":"dark","editor":{"fontSize":%d}}`, 12+i%8)
			if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
				t.Error(err)
				return
			}
			if err := os.Rename(tmp, path); err != nil {
				t.Error(err)
				return
			}
			a.reloadSettings()
		}
	}()
	defer func() { <-done }()
	saved := 0
	for i := 0; ; i++ {
		select {
		case <-done:
		default:
			view := api.Load()
			next := view.Settings
			next.Theme = settings.ThemeLight
			next.Editor.FontSize = 24 + i%8
			got, err := api.Save(next, view.Revision)
			if errors.Is(err, ErrSettingsChanged) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			saved++
			if got.Settings.Theme != settings.ThemeLight || got.Settings.Editor.FontSize != next.Editor.FontSize {
				t.Fatalf("Save() returned theme %s font %d, wrote %s %d", got.Settings.Theme, got.Settings.Editor.FontSize, next.Theme, next.Editor.FontSize)
			}
			if data, _ := json.MarshalIndent(got.Settings, "", "  "); settings.Revision(data, true) != got.Revision {
				t.Fatal("Save() returned a revision other than the written file's")
			}
			continue
		}
		break
	}
	t.Logf("%d saves went through", saved)
	hooks := ev.hooks()
	for i := 1; i < len(hooks); i++ {
		if !reflect.DeepEqual(hooks[i][0], hooks[i-1][1]) {
			t.Fatalf("feature hook %d starts from other settings than hook %d ended with", i, i-1)
		}
	}
	now := a.currentSettings()
	views := ev.changed()
	if len(hooks) == 0 || !reflect.DeepEqual(hooks[len(hooks)-1][1], now) || !reflect.DeepEqual(views[len(views)-1].Settings, now) {
		t.Fatal("the last side effects do not carry the settings in use")
	}
}

// After closeSettingsWatch (quitting), a reload still on its way (the
// watcher, the deletion timer, the window's focus) applies nothing.
func TestSettingsReloadAfterClose(t *testing.T) {
	a, ev := reloadFixture(t, `{"theme":"dark"}`)
	a.closeSettingsWatch()
	writeSettingsFile(t, a.configDir, `{"theme":"light"}`)
	a.reloadSettings()
	a.reload(true)
	if a.currentSettings().Theme != settings.ThemeDark || len(ev.changed())+len(ev.problems()) != 0 {
		t.Fatal("a reload applied settings after closeSettingsWatch")
	}
}

// Saving a changed customLanguageServers hands the list to the language
// servers' registry, and removing it takes the language away again.
func TestSettingsApplyCustomLanguageServers(t *testing.T) {
	a, _ := reloadFixture(t, `{"theme":"dark"}`)
	t.Cleanup(func() { lsp.SetCustomLanguages(nil) })
	has := func() bool {
		for _, f := range lsp.FileTypes() {
			if f.Language == "flintcustomx" {
				return f.Server
			}
		}
		return false
	}
	save := func(list []settings.CustomLanguageServer) {
		t.Helper()
		next := a.currentSettings()
		next.CustomLanguageServers = list
		if _, err := (&SettingsAPI{app: a}).Save(next, a.settingsView("").Revision); err != nil {
			t.Fatalf("Save() = %v", err)
		}
	}
	save([]settings.CustomLanguageServer{{Language: "flintcustomx", Extensions: []string{".flintcx"}, Command: "flint-no-such-server"}})
	if !has() {
		t.Fatal("the saved custom server is not registered")
	}
	save(nil)
	if has() {
		t.Error("the removed custom server is still registered")
	}
}
