package main

import (
	"path/filepath"
	"sync"

	"flint/internal/settings"
	"flint/internal/watcher"
)

// settingsWatcher follows settings.json for edits made outside Flint. It
// watches the config directory itself, not the file: atomic-rename saves
// (vim, `jq … && mv`, Flint's own writes), delete and recreate, and a file
// that did not exist yet all show as events in the directory. When the file
// is a symlink (dotfiles), the directory of its target is watched too. The
// watcher's batching (120 ms quiet, 500 ms at most) is the debounce.
type settingsWatcher struct {
	app  *App
	path string // settings.json in the config directory

	mu     sync.Mutex
	w      *watcher.Watcher
	target string // the resolved settings.json, when it is a symlink elsewhere
	closed bool
}

// watchSettings starts following settings.json; the window process only (the
// background host is told by the window, the headless daemon reads settings
// when a run starts). A failure is logged once: the window's focus still
// reloads the file.
func (a *App) watchSettings() {
	sw := &settingsWatcher{app: a, path: settings.Path(a.configDir)}
	if err := sw.start(); err != nil {
		a.logf("settings: not watching %s (%v); edits made outside Flint apply when Flint comes to the front", settings.FileName, err)
	}
	a.settingsMu.Lock()
	a.settingsWatch = sw
	a.settingsMu.Unlock()
}

// closeSettingsWatch stops following settings.json (quitting).
func (a *App) closeSettingsWatch() {
	a.settingsMu.Lock()
	a.settingsClosed = true
	sw := a.settingsWatch
	a.settingsWatch = nil
	if a.settingsGone != nil {
		a.settingsGone.Stop()
		a.settingsGone = nil
	}
	a.settingsMu.Unlock()
	if sw != nil {
		sw.close()
	}
}

// resolveTarget is the file settings.json points to when it is a symlink into
// another directory ("" otherwise, or when it does not resolve).
func (sw *settingsWatcher) resolveTarget() string {
	real, err := filepath.EvalSymlinks(sw.path)
	if err != nil {
		return ""
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(sw.path))
	if err != nil || filepath.Dir(real) == dir {
		return ""
	}
	return real
}

// start (re)starts the directory watch for the current symlink target.
func (sw *settingsWatcher) start() error {
	target := sw.resolveTarget()
	roots := []string{filepath.Dir(sw.path)}
	if target != "" {
		roots = append(roots, filepath.Dir(target))
	}
	w, err := watcher.Watch(roots, sw.changed, watcher.Options{
		Skip: func(string) bool { return true }, // the directories themselves, not their subfolders
		Lost: func() { go sw.app.reloadSettings() },
	})
	if err != nil {
		return err
	}
	sw.mu.Lock()
	defer sw.mu.Unlock()
	if sw.closed {
		w.Close()
		return nil
	}
	if sw.w != nil {
		sw.w.Close()
	}
	sw.w, sw.target = w, target
	return nil
}

// changed gets a batch of changed paths; only settings.json (or its target)
// reloads. Flint's temporary files and the other files of the config
// directory are ignored.
func (sw *settingsWatcher) changed(paths []string) {
	sw.mu.Lock()
	target := sw.target
	sw.mu.Unlock()
	if !settingsPathChanged(paths, sw.path, target) {
		return
	}
	go func() {
		sw.mu.Lock()
		closed := sw.closed
		sw.mu.Unlock()
		if closed {
			return
		}
		if now := sw.resolveTarget(); now != target {
			if err := sw.start(); err != nil {
				sw.app.logf("settings: follow %s: %v", settings.FileName, err)
			}
		}
		sw.app.reloadSettings()
	}()
}

// settingsPathChanged reports whether paths has settings.json or the file it
// points to (target, "" for none).
func settingsPathChanged(paths []string, path, target string) bool {
	for _, p := range paths {
		if p == path || target != "" && p == target {
			return true
		}
	}
	return false
}

func (sw *settingsWatcher) close() {
	sw.mu.Lock()
	defer sw.mu.Unlock()
	sw.closed = true
	if sw.w != nil {
		sw.w.Close()
		sw.w = nil
	}
}
