# Settings reload: settings.json edited outside Flint takes effect without a restart

Status: design for version 1. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request.

## Problem

`settings.json` (in the config directory, `FLINT_CONFIG_DIR` or the platform default; [ARCHITECTURE.md, Where Flint stores data](../ARCHITECTURE.md#where-flint-stores-data)) is read once, in `NewApp` (`app.go`: `a.settings, err = settings.Load(...)`). After that, `App.settings` changes only through `App.updateSettings` (`api_settings.go`), which `SettingsAPI.Save` (the Settings tab) and `ImportAPI` (Import from VS Code) call. The frontend applies the saved values live (`store/settings.ts`).

An edit made anywhere else is ignored until Flint restarts. That includes an editor (Flint's own editor tab on `settings.json`), a dotfiles sync and a script. Worse, the next Save from the Settings tab writes the whole document from memory and silently erases that edit.

Seen overnight while building Flint with Flint: `workflows.sandboxWritable` was added to the file by hand, the workflow runs kept failing on the same unwritable folder, and nothing said the value was not in use.

Three more things make it worse:

1. **Load is forgiving and silent.** A malformed file gives the defaults, a bad value gives that value's default, and the only trace is one log line. A typo in a hand edit looks like "Flint ignores my setting".
2. **Save overwrites a broken file.** If the file on disk does not parse, the next Save from the UI replaces it with the defaults plus whatever the UI holds. The user's text is gone.
3. **Nothing says which values need a restart.** `sessions.background` is read once in `NewApp`. `watchExclude` is read when a folder is opened. Changing either in the Settings tab looks like it worked.

## What the user sees

- **An edit in any editor takes effect within about half a second**, as if it had been made in the Settings tab. That covers Flint's own editor tab, vim, a `git pull` in a dotfiles repository (copy or symlink) and `jq … > settings.json.tmp && mv …`. The theme and fonts change, the open Settings tab shows the new values, and agents, workflows, the background host and features read them from then on. Nothing is shown when it works: the change itself is the feedback. The log gets one line, `settings: settings.json changed outside Flint; applied`.
- **An edit that is invalid changes nothing.** Flint keeps the values it had. One error shows:
  - a toast once: *settings.json was not applied: editor.fontSize: font size 40 out of range 8–32. Flint keeps the previous settings.*
  - a banner at the top of the Settings tab, for as long as the file stays invalid, with the same sentence and an **Open settings.json** button.
  
  The log gets the same sentence once per distinct problem, not on every save of the file. When the file becomes valid again, it is applied and the banner goes away. Flint never writes to a file it could not apply.
- **The error names the key and the reason.** For malformed JSON it gives the line and column (`line 12, column 5: invalid character '}' after object key`). For a value of the wrong type it gives the dotted key and both types (`editor.fontSize: expected a number, found a string`). For a value Flint refuses it gives the top-level key and the existing message (`agentTasks: branch prefix "a b" contains a space`).
- **Deleting the file** gives the defaults, as at startup, but only when the file is still missing a second later. Editors and sync tools that delete and recreate the file never show a flash of default settings.
- **A Save from the Settings tab never erases an external edit.** If the file changed since the Settings tab last loaded it, the Save is refused. The Settings tab then shows the file's values, and a toast names what was not saved: *settings.json was changed outside Flint, so your change to theme, editor was not saved. The Settings tab now shows the file; make the change again.* While the file is invalid, every Save is refused with the banner's sentence: fix the file first.
- **Values that need a restart say so.** When a restart-only value differs from the one Flint started with (changed in the file or in the Settings tab), its field in Settings shows *Takes effect after restart*. The toast after an external edit says it too: *sessions.background takes effect after restart.* The log line names the keys. In version 1 those values are:

  | Key | Why | Applied |
  | --- | --- | --- |
  | `sessions.background` | picks the terminal router in `NewApp` (`App.wireTerminals`) | after restart |
  | `watchExclude` | read when a folder's watcher starts (`api_workspace.go`) | for folders opened afterwards (Settings says *Takes effect when a folder is opened again*) |

  Everything else is already applied live by `updateSettings`'s hooks or read where it is used (agent drivers on every start, workflows on every run, `Host.Settings()` in features). The implementation step checks each key against that, and a test fixes the list (below).

## How it is built

### `internal/settings`: one strict check, used by reload and save

New file `internal/settings/check.go`:

```go
// A Problem says why settings.json cannot be applied: which key and why.
type Problem struct {
	Key     string `json:"key"`     // dotted key ("editor.fontSize"); "" for a syntax error
	Line    int    `json:"line"`    // 1-based, for syntax errors only (0 otherwise)
	Column  int    `json:"column"`
	Message string `json:"message"` // without the key
}

func (p *Problem) Error() string // "editor.fontSize: font size 40 out of range 8–32" or "line 12, column 5: …"

// Parse decodes data strictly: syntax errors, values of the wrong type and
// values Validate refuses are a *Problem; nothing is replaced by a default.
// Missing keys keep their defaults and unknown keys are ignored, as in Load.
func Parse(data []byte) (Settings, error)

// Revision is the SHA-256 (hex) of a settings file's bytes; "" for a missing file.
func Revision(data []byte, exists bool) string

// ReadFile reads path once and returns its bytes and revision (missing: nil, "").
func ReadFile(path string) (data []byte, rev string, err error)
```

- **`Parse`** first runs `json.Unmarshal` into `Default()`, as `decode` does. Then:
  - A `*json.SyntaxError` becomes a `Problem` with the line and column worked out from `Offset`.
  - A `*json.UnmarshalTypeError` (built-in key or section) becomes a `Problem` with `Field` as the key. `Settings.UnmarshalJSON` prefixes a section's errors with the section key. Today it returns the first type error without saying where it came from.
  - Otherwise the decoded value goes through `Validate` **without** `Normalize`, so an out-of-range value is a problem, not a quiet default. On success `Parse` returns `Normalize(s)`. That leaves validated values as they are, and does the trimming and filling that `Load` does, so a valid file gives exactly the same `Settings` from `Load` and from `Parse` (tested).
- **`Validate` names the key.** Today it is a sequence of checks returning bare messages (`unknown theme "x"`). It becomes a table, `[]struct{ key string; check func(Settings) error }` in file order, and wraps the first failure as `&Problem{Key: key, Message: err.Error()}`. `checkSections` does the same with the section key. Existing messages keep their text, so `SettingsAPI.Save` errors only gain the `key: ` prefix. A message that already starts with its key (`editor: …`) is not prefixed twice.
- **`Load` stays forgiving at startup.** A broken file must never keep Flint from starting. It changes in one way: `LoadFile(path) (s Settings, rev string, problem error)` returns, besides the forgiving result, the revision of the bytes it read and `Parse`'s problem. So the startup problem shows in the same banner, and a Save is refused until the file is fixed (below). `Load` keeps its signature for its other callers (the background host, tests).
- **Restart-only keys** are declared in the package that owns them, as data:

  ```go
  // RestartKeys are the values Flint reads once; a change takes effect later.
  var RestartKeys = []RestartKey{
  	{Key: "sessions.background", When: "after restart", Get: func(s Settings) any { return s.Sessions.Background }},
  	{Key: "watchExclude", When: "when a folder is opened again", Get: func(s Settings) any { return s.WatchExclude }},
  }
  func Pending(started, now Settings) []RestartKey // the keys whose value differs
  ```

  A feature section that has such a value adds `Restart []RestartKey` to its `settings.Section`. No section needs it in version 1. The field is there so a feature does not have to edit this package.

### `App`: one apply path for the UI, the import and the file

`App` keeps, next to `settings` and under `settingsMu`:

```go
settingsRev     string            // revision of the file whose values are in settings
settingsProblem *settings.Problem // non-nil while the file on disk cannot be applied
settingsStarted settings.Settings // what NewApp loaded, for settings.Pending
```

`updateSettings` is split so the file watcher reuses its side effects:

```go
// applySettings installs next (already validated) and runs every side effect a
// Save has: custom agents, usage retention, queued tasks, MCP, the background
// host, remote machines, feature sections, GitHub host, language servers, the
// native appearance. It then emits settings:changed. Called with settingsMu held
// for the install part only, exactly as updateSettings does today.
func (a *App) applySettings(prev, next settings.Settings, rev string, origin string)
```

- **`updateSettings(change)` (Save, Import)** works in one step under `settingsMu`:
  1. Read the file (`settings.ReadFile`).
  2. If its revision is not `settingsRev`, the file changed and the watcher has not got to it yet. Reload it now (next point) and refuse with `ErrSettingsChanged`.
  3. If `settingsProblem` is set, refuse with that problem.
  4. Otherwise `settings.Save` as today. The new revision is the hash of the bytes written. `settings.Save` encodes once, writes those bytes with `config.WriteFileAtomic` and returns their revision as well (`SaveRev`), so nothing is read back.
  
  `ImportAPI` gets the same refusal. Its preview was computed on the current settings, so a changed file means a stale preview.
- **`SettingsAPI.Save(next, base string)`** takes the revision the Settings tab last loaded. If `base != settingsRev`, it refuses with `ErrSettingsChanged` before step 1. This catches the case where the watcher has already applied the external edit but the tab's pending save was based on the old values. The bindings are regenerated. The UI is the only caller. It returns the view of the values it wrote, taken under `settingsMu` right after they are installed: a view taken later could carry the revision of an external edit applied in between, and the tab would then send that revision as the base of values it never saw, so its next save would pass the check and overwrite the edit.
- **Order of side effects.** Saves and reloads also hold `settingsApplyMu` (taken before `settingsMu`, never while holding it) from reading the file to the end of `applySettings`, so the side effects of two applies (feature sections, language servers, usage retention, remote machines, the events) run in the order the values were installed and end on the settings in use. `settingsMu` alone is released before the side effects, which read settings themselves.
- **`SettingsAPI.Load() SettingsView`** replaces the frontend's use of `Get`. `Get` stays for other callers.

  ```go
  type SettingsView struct {
  	Settings settings.Settings  `json:"settings"`
  	Revision string             `json:"revision"`
  	Problem  *settings.Problem  `json:"problem"`  // the file on disk cannot be applied
  	Restart  []SettingsRestart  `json:"restart"`  // values changed since start that need a restart: key and When
  	Origin   string             `json:"origin"`   // "ui", "import", "file"; "" for Load
  }
  ```

- **`reloadSettings(origin)`**, called by the watcher and by step 2. Holds `settingsMu` for its read-compare-install, like `updateSettings`.
  1. Read the file. If its revision equals `settingsRev` and there is no problem, stop. This is the common case: Flint's own Save, which the watcher also sees, and a `touch`. So no "ignore our own write for N ms" window is needed: the content decides.
  2. **Missing file:** schedule one more look in one second (`time.AfterFunc`, replaced by any newer event). If the file is still missing then, the new settings are `settings.Default()` with revision `""`. A save in that second sees a file that is not the one in use and is refused like any other change outside Flint; it never recreates the file. After `closeSettingsWatch` (quitting) a reload, from that timer or a late watcher batch, does nothing.
  3. `settings.Parse`. On a problem: keep `settings` and `settingsRev`, set `settingsProblem`, emit `settings:problem`, and log the sentence if it differs from the last problem logged. Never write.
  4. On success: clear `settingsProblem` and call `applySettings(prev, parsed, rev, "file")`. The log line names any `settings.Pending` keys.
- **Event `settings:changed`** (constant `eventSettingsChanged`) carries a `SettingsView`. It is emitted after every apply, whatever the origin, so a second window or a future second view stays in step too. **`settings:problem`** carries the same view with `Problem` set. Both are sent to the window only. Agents and extensions don't get them.
- The background host: `applySettings` calls `hostSettingsChanged()` exactly as a Save does, and the host reads the file itself as today. An invalid file is never announced to the host, so it keeps its values. A host that restarts while the file is invalid uses `settings.Load`'s forgiving result, as at any startup. The only value it reads is `sessions.replayKiB`.

### The watcher

New file `settings_watch.go` in the main package (the app's wiring, about 60 lines). It reuses `internal/watcher`; no new dependency.

- `watcher.Watch([]string{configDir, targetDir...}, onChange, watcher.Options{Skip: func(string) bool { return true }})` watches the config directory **itself**, not its subfolders. Watching the directory rather than the file is what makes it handle atomic-rename saves (vim, `jq … && mv`, Flint's own `WriteFileAtomic`, JetBrains "safe write"), delete and recreate, and a file that did not exist at startup. A watch on the file's inode would be lost on the first rename. On Linux `Skip` keeps inotify to one watch per directory. On macOS FSEvents is recursive anyway, so events under subfolders (`extensions/`, `agents/`) are dropped by the path filter.
- `onChange(paths)` ignores every path except `settings.json` (and its symlink target, below). Flint's temporary files (`.flint-*.tmp`) are skipped this way too. Then it calls `reloadSettings("file")` on a goroutine of its own, never on the watcher's goroutine.
- **Debounce:** `internal/watcher` already batches (120 ms quiet, 500 ms at most). That is the debounce. An editor's write, rename, chmod sequence gives one reload.
- **Symlinks (dotfiles):** if `settings.json` is a symlink, the directory of its resolved target is watched too. Only that directory, not its subfolders. The target is resolved again on every change, and the watcher is restarted when it moved. A `git pull` in the dotfiles repository then triggers a reload. A save from the Settings tab writes through the link (`settings.SaveRev` resolves it with `filepath.EvalSymlinks` and does the atomic temp-file-and-rename in the target's directory), so the link stays a link; a link that does not resolve is replaced by a regular file.
- **Lost events** (`Options.Lost`, an inotify overflow): call `reloadSettings`. It compares content, so an extra call costs one file read.
- **Watch limit or no watcher** (`watcher_other.go` on Windows, or `Watch` fails): log once. The window's focus event (`App.followForeground`) also calls `reloadSettings`, so an edit made in another application is picked up when the user comes back to Flint, even without file events. This costs one read and hash of a small file per focus change.
- The watcher starts after `NewApp` has loaded the settings, and is closed on quit with the folder watchers. It runs in the window process only. The background host and the headless daemon don't watch: the host is told by the window, and the daemon reads settings when a run starts (see Not yet).

### Frontend

`store/settings.ts`:

- `loadSettings` calls `SettingsAPI.Load()` and keeps `revision`, `problem` and `restart` in the store (`SettingsState` gains `revision: string`, `problem: Problem | null`, `restart: string[]`).
- `flushSettings` calls `SettingsAPI.Save(next, revision)`. On success it stores the new revision from the result. `Save` returns a `SettingsView`; its `restart` updates the store.
  - On `ErrSettingsChanged` (matched by a stable prefix in the error text, `settings-changed:`) it does not roll back to `lastSaved`. It loads again, names the top-level keys where `next` differed from `lastSaved` (pure helper `changedKeys(a, b)` in `lib/settingsFile.ts`, with the other texts) and shows the toast above.
  - On a problem refusal it shows the banner's sentence.
- On `settings:changed` from the tab's own save (`origin: "ui"`) it only takes `restart`: the save's result brings the revision. Otherwise it calls `replaceSettings(view.settings)` and stores the revision, `problem: null` and `restart`. If an edit is pending (`saveTimer` set), it does **not** drop it. The pending save then fails with `ErrSettingsChanged`, the toast names the keys, and the tab shows the file. The user's typing is never merged silently into a file they did not see.
- On `settings:problem` it stores the problem. A toast is shown when the problem text differs from the last one shown.
- `replaceSettings` already updates the theme, the CSS variables, the keymap and every view subscribed to the store, so open views follow without new code. Feature sections are filled from the same JSON (`lastRaw`).

Settings tab (`components/settings`):

- A banner above the pages while `problem` is set: the sentence, and **Open settings.json**, which opens the file in an editor tab (a new `SettingsAPI.FilePath()` returns the path; opened the same way as any file outside the open folders, as users already do today to edit it by hand).
- A `RestartNote` component (*Takes effect after restart*, or the `When` text) next to the fields whose key is in `restart`. Used by the Sessions page (`sessions.background`) and the Files page (`watchExclude`). The Go list carries the `When` text, so the UI never makes up its own list.

### Settings and stored files

- No new setting. Watching cannot be switched off. It costs one inotify watch (Linux) or one FSEvents stream (macOS), and a setting to turn off "settings work" would be an odd preference (principle 5: a choice, not a preference).
- `settings.json` is unchanged: same keys, same `0600`, same atomic write. Its revision is not stored anywhere. It is recomputed from the file's bytes.

## Security

- **Only the user's own file.** The watched path is `settings.Path(configDir)`, fixed at startup from `FLINT_CONFIG_DIR` or the platform's config directory. It is never derived from an open folder, a project file or a setting. Repository files such as `.flint/*.json` and `.vscode/settings.json` are never applied as settings. The only other path watched is the target of the user's own symlink. A symlink pointing into a repository is the user's own choice, the same as today at startup. The file is still validated strictly, and `settings.ReadFile` reads at most 1 MiB: a larger file is a problem (`settings.json is larger than 1 MiB`), never applied, at startup too.
- **Same checks as a Save.** An external edit goes through `Validate`, the same function `settings.Save` uses, plus the decode checks. So it can't install a value the Settings tab could not: a `customAgents` command, an agent `path`, a `machines` target, a language server command. The rules that guard those values at use time are unchanged. One example: the native dialog that shows a custom agent's command line before it runs the first time in a session (`SettingsAPI.ProbeCustomAgent`, `syncCustomAgents`). A command line changed by an external edit is a new command line and is asked about again.
- **No write on reload.** Reload only reads. A refused file is never overwritten, normalized or "repaired". A Save is refused while the file is invalid or changed. So Flint can lose neither an external edit nor a broken-but-precious hand edit.
- **Content, not mtime.** Revisions are SHA-256 of the bytes. That is not for secrecy (settings hold no secrets), but so that equal content means equal revision whatever the timestamps say. Coarse mtimes, `cp -p` and sync tools that keep timestamps would fool an mtime check.
- **Bounded.** The file is read at most once per watcher batch (≥ 120 ms apart) plus once per focus change. A process that rewrites the file in a loop costs reads and re-applies, nothing more. Re-applying is idempotent: `applySettings` restarts only what differs, such as a language server whose settings changed.
- **No new surface to the web view.** The events carry what `SettingsAPI.Get` already returns, plus a problem message. The message quotes at most a key and a value from the user's own file, and `Problem.Message` is cut to 300 characters. Nothing is sent to agents or to any AI provider.
- The log lines contain the key and the reason, never the whole file. The log's home-path redaction applies to the path.

## Tests

- **`internal/settings/check_test.go`** (table-driven):
  - `Parse` on: a valid file, with the result equal to `Load`'s for the same bytes, across a corpus of the existing test fixtures; malformed JSON (line and column right for multi-line input, including a trailing comma and an unclosed brace); a wrong type in a built-in key (`editor.fontSize` as a string) and in a section (`workflows.sandboxWritable` as a string, key prefixed with the section); an out-of-range value; an invalid custom agent, machine and keymap entry; unknown keys ignored; missing keys default; an empty file and `null`.
  - `Validate` errors carry the right top-level key for every entry in its table. The table order is the file order, and no message is prefixed twice.
  - `Revision`: stable, `""` for missing, differs on one byte.
  - `Pending`: no key when unchanged, each restart key when changed.
- **`api_settings_test.go`** (table-driven over `App` with a temp config dir, no window, events captured through `App.emit`):
  - Apply runs the same side effects as Save. Each origin (`ui`, `import`, `file`) calls the feature `SettingsChanged` hook with (prev, next), calls `hostSettingsChanged`, and emits one `settings:changed` with the new revision.
  - Save with a stale `base` gives `ErrSettingsChanged` and leaves the file untouched.
  - Save after the file changed but before any watcher event: `ErrSettingsChanged`, the change is applied, the file is untouched.
  - Save while the file is invalid: refused with the problem, the file byte-identical.
  - Import while the file changed: refused.
  - Startup with an invalid file: forgiving values, `Problem` set, Save refused. After the file is fixed, reload clears the problem.
  - A restart key changed through Save or the file shows in `SettingsView.Restart`, and the value in use is unchanged (`sessions.background` still the start value as far as the router is concerned).
- **`settings_watch_test.go`** (temp `FLINT_CONFIG_DIR`; skipped where `watcher.Watch` is the no-op), each case waiting on the emitted event with a 5 s deadline:
  - plain write (`os.WriteFile`) → applied;
  - atomic rename (write `settings.json.tmp`, `os.Rename`) → applied, once;
  - delete then recreate within the grace period → no defaults applied, the new content applied;
  - delete and stay deleted → defaults after the grace period;
  - a Save from the tab within the grace period → refused as a change outside Flint (the file is not recreated); after the defaults apply, a Save creates the file;
  - invalid JSON → `settings:problem` once with line and column, the values in use unchanged, the file unchanged; then a valid write → applied, problem cleared;
  - Flint's own Save → no second `settings:changed` from the watcher (the revision matches);
  - UI-save conflict: load (revision A), write the file externally (B), Save with base A → refused, the file still B, the settings in use are B;
  - a symlinked `settings.json` whose target directory gets an atomic rename → applied;
  - unrelated files in the config directory (`state.json`, `.flint-x.tmp`, a subfolder's file) → no reload.
- **`frontend/src/lib/settingsFile.test.ts`:** `changedKeys` (nested objects, arrays, sections, equal values).
- **`frontend/src/store/settings.test.ts`** (with the bindings mocked, as other store tests do):
  - `settings:changed` replaces the state and revision;
  - a pending edit is not dropped by the event, and its Save conflict shows the toast naming the keys;
  - `settings:problem` shows its toast once per distinct problem.
- **Manual check in the dev build:** edit `settings.json` in Flint's own editor tab (theme, font size) and see it change; save a typo and see the banner; fix it; change `sessions.background` and see the note.

## Documentation

- `docs/ARCHITECTURE.md`:
  - the settings row of "Where Flint stores data": *watched; an external edit is applied when valid (same checks as a save), refused with a message when not; a save never overwrites a file changed or broken since it was read*;
  - in the backend section, a bullet on `settings_watch.go`, `reloadSettings` / `applySettings` and the two events, with a link here;
  - the background host bullet: the host is told on every apply, whatever its origin.
- `docs/FEATURES.md`: under Settings, *Editing settings.json directly (in Flint or any editor, or by a sync tool) takes effect right away; an invalid edit is not applied and Settings says which key is wrong and why; values that need a restart are marked.*
- `site/guides/settings.md`: a section *Editing settings.json directly*: where the file is, that changes apply live, what an error looks like, that the Settings tab won't overwrite a newer file, the restart-only list, and that a symlinked file is followed.

## Not yet

- **Merging a Save with an external edit.** Version 1 refuses and shows the file. A per-key three-way merge (apply the keys the tab changed onto the file when the file did not change them) is possible with `changedKeys`. It is left out until refusals turn out to be common: they need an external edit and a Settings tab edit within the same second or so.
- **Applying `sessions.background` without a restart.** It would mean moving live terminals between the in-process manager and the host.
- **Re-watching open folders when `watchExclude` changes.** For now it applies to folders opened afterwards.
- **The headless daemon** (`flint daemon`) reads settings when a run starts and does not watch. Its runs are short-lived, and it has no UI to show a problem in.
- **Comments and trailing commas (JSONC)** in `settings.json`. The file stays plain JSON, and a comment is a syntax error with its line and column.
- **Showing the problem inside the editor tab** as a diagnostic on the line. The banner and the toast give the line and column. A JSON schema for the file would let the editor do this, and is a separate feature.
- **Watching on Windows.** The focus-change check covers it until `watcher_windows.go` exists.
