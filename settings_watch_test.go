package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"flint/internal/settings"
)

func TestSettingsPathChanged(t *testing.T) {
	tests := []struct {
		name   string
		paths  []string
		target string
		want   bool
	}{
		{"the file", []string{"/c/settings.json"}, "", true},
		{"temporary file", []string{"/c/.flint-123.tmp", "/c/settings.json.tmp"}, "", false},
		{"other files", []string{"/c/state.json", "/c/agents/x.md"}, "", false},
		{"symlink target", []string{"/dot/flint.json"}, "/dot/flint.json", true},
		{"next to the target", []string{"/dot/other.json"}, "/dot/flint.json", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := settingsPathChanged(tt.paths, "/c/settings.json", tt.target); got != tt.want {
				t.Errorf("settingsPathChanged() = %v, want %v", got, tt.want)
			}
		})
	}
}

// watchFixture is reloadFixture with the watcher running.
func watchFixture(t *testing.T, content string) (*App, *reloadEvents) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no file watcher on this platform")
	}
	a, ev := reloadFixture(t, content)
	a.watchSettings()
	t.Cleanup(a.closeSettingsWatch)
	return a, ev
}

// settleWatch waits long enough for a watcher batch that should not come.
func settleWatch() { time.Sleep(700 * time.Millisecond) }

func TestSettingsWatch(t *testing.T) {
	old := settingsGoneGrace
	settingsGoneGrace = 200 * time.Millisecond
	t.Cleanup(func() { settingsGoneGrace = old })
	tests := []struct {
		name    string
		edit    func(t *testing.T, dir string)
		theme   string // in use afterwards
		changes int    // settings:changed events
	}{
		{"plain write", func(t *testing.T, dir string) {
			writeSettingsFile(t, dir, `{"theme":"light"}`)
		}, settings.ThemeLight, 1},
		{"atomic rename", func(t *testing.T, dir string) {
			tmp := filepath.Join(dir, "settings.json.tmp")
			if err := os.WriteFile(tmp, []byte(`{"theme":"light"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, settings.Path(dir)); err != nil {
				t.Fatal(err)
			}
		}, settings.ThemeLight, 1},
		{"delete and recreate", func(t *testing.T, dir string) {
			if err := os.Remove(settings.Path(dir)); err != nil {
				t.Fatal(err)
			}
			time.Sleep(50 * time.Millisecond)
			writeSettingsFile(t, dir, `{"theme":"light"}`)
		}, settings.ThemeLight, 1},
		{"delete for good", func(t *testing.T, dir string) {
			if err := os.Remove(settings.Path(dir)); err != nil {
				t.Fatal(err)
			}
		}, settings.Default().Theme, 1},
		{"unrelated files", func(t *testing.T, dir string) {
			for _, name := range []string{"state.json", ".flint-x.tmp"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"theme":"light"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(filepath.Join(dir, "agents"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "agents", "settings.json"), []byte(`{}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}, settings.ThemeSystem, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, ev := watchFixture(t, `{"theme":"system"}`)
			tt.edit(t, a.configDir)
			if tt.changes > 0 {
				waitUntil(t, "applied", func() bool { return len(ev.changed()) >= tt.changes })
			}
			settleWatch()
			if n := len(ev.changed()); n != tt.changes {
				t.Errorf("settings:changed %d times, want %d", n, tt.changes)
			}
			if got := a.currentSettings().Theme; got != tt.theme {
				t.Errorf("theme in use = %s, want %s", got, tt.theme)
			}
		})
	}
}

// An invalid edit is told once with its line and the file is left as it is;
// a valid one afterwards applies and clears the problem.
func TestSettingsWatchInvalidJSON(t *testing.T) {
	a, ev := watchFixture(t, `{"theme":"system"}`)
	broken := "{\n  \"theme\": \"light\"\n  \"x\": 1\n}"
	writeSettingsFile(t, a.configDir, broken)
	waitUntil(t, "problem told", func() bool { return len(ev.problems()) > 0 })
	settleWatch()
	if p := ev.problems(); len(p) != 1 || p[0].Problem.Line != 3 {
		t.Fatalf("settings:problem = %+v, want one at line 3", p)
	}
	if readSettingsFile(t, a.configDir) != broken || a.currentSettings().Theme != settings.ThemeSystem {
		t.Fatal("the broken file was written or applied")
	}
	writeSettingsFile(t, a.configDir, `{"theme":"light"}`)
	waitUntil(t, "fix applied", func() bool { return a.currentSettings().Theme == settings.ThemeLight })
	if v := a.settingsView(""); v.Problem != nil {
		t.Errorf("problem after the fix: %v", v.Problem)
	}
}

// Flint's own save is seen by the watcher but not applied twice; a save based
// on what the tab loaded before an external edit is refused.
func TestSettingsWatchUISave(t *testing.T) {
	a, ev := watchFixture(t, `{"theme":"system"}`)
	api := &SettingsAPI{app: a}
	base := api.Load().Revision
	next := a.currentSettings()
	next.Theme = settings.ThemeLight
	view, err := api.Save(next, base)
	if err != nil {
		t.Fatal(err)
	}
	settleWatch()
	if n := len(ev.changed()); n != 1 {
		t.Fatalf("settings:changed %d times after one save, want 1", n)
	}

	// The conflict: the tab loaded view.Revision, the file changes, the tab saves.
	writeSettingsFile(t, a.configDir, `{"theme":"dark"}`)
	next.Theme = settings.ThemeSystem
	if _, err := api.Save(next, view.Revision); err == nil {
		t.Fatal("a save based on the old file went through")
	}
	if readSettingsFile(t, a.configDir) != `{"theme":"dark"}` {
		t.Fatal("the external edit was overwritten")
	}
	waitUntil(t, "external edit in use", func() bool { return a.currentSettings().Theme == settings.ThemeDark })
}

// A symlinked settings.json (dotfiles) follows edits to its target, also
// atomic renames in the target's directory.
func TestSettingsWatchSymlink(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no file watcher on this platform")
	}
	dots := t.TempDir()
	target := filepath.Join(dots, "flint.json")
	if err := os.WriteFile(target, []byte(`{"theme":"system"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a, ev := reloadFixture(t, "")
	if err := os.Symlink(target, settings.Path(a.configDir)); err != nil {
		t.Fatal(err)
	}
	a.reloadSettings()
	a.watchSettings()
	t.Cleanup(a.closeSettingsWatch)
	tmp := filepath.Join(dots, ".flint.json.new")
	if err := os.WriteFile(tmp, []byte(`{"theme":"light"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, target); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "target edit applied", func() bool { return a.currentSettings().Theme == settings.ThemeLight })
	if n := len(ev.changed()); n != 2 {
		t.Errorf("settings:changed %d times, want 2 (the link, the edit)", n)
	}
}
