# nativeui: Flint's native UI kit (Gio), work in progress

Widgets for a possible native Flint UI built with [Gio](https://gioui.org) (`gioui.org` v0.10.3). Background: the phase-0 spikes ([../spikes/gio/VERDICT.md](../spikes/gio/VERDICT.md)) left Gio as a conditional candidate, and phase 1 separated the backend from Wails ([../docs/design/ui-host.md](../docs/design/ui-host.md)).

This is its own Go module (`flint/nativeui`), so Flint's build, tests and dependencies don't change: `go build ./...` in the repository root doesn't see it. It may import Flint's `internal/…` packages (through `replace flint => ../`), never package `main`.

| Package | Status |
|---|---|
| `theme` | done: dark/light palettes and terminal colours read from `frontend/src/style.css` and `lib/terminalTheme.ts`; `FromCustom` validates with `settings.ValidateCustomTheme` |
| `widgets/tree`, `split`, `tabs` | done, logic tested headless; looked at under Xvfb (`widgets/internal/demo`) |
| `terminal`, `terminal/vt` | done: cvt screen model, selection, links (ported with tests from `terminalLinks.ts`), keys (from `terminalKeys.ts`); fed by `internal/terminal`'s Manager in a test; looked at under Xvfb (`terminal/internal/demo`) |
| `extviews` | done: tree, list, table, form, chart and message views over `internal/extensions/host` types, with extension contract 2's toolbar (filter run locally), banners, inline tree children, severity, badges, inline/danger actions and form save. `extviews/internal/demo <ext folder> [project]` installs an extension into a temporary folder through Flint's real host and draws its views; checked with `examples/extensions/stats` (tree with lazy children, sortable table, bar chart) and the contract-2 `notes` example (toolbar, filter, form tab saved with Ctrl+S) |
| `shell`, `shell/shelltest` | wave 0 of the native window ([../docs/design/native-ui.md](../docs/design/native-ui.md)): activity bar and side panels, editor tabs, status and title bars, commands and keymap, palette and pickers, menus, dialogs, toasts, event bus; tested headless |
| `files`, `terminals`, `extensions` | the first areas on the shell: Files panel and file tabs, terminal tabs, extension panels as side panels |
| `internal/shelldemo` | demo window: tree, tabs of editors and a shell, put together on the dark palette (`go run ./internal/shelldemo [dir]`, Linux/macOS); files are never saved |
| `editor`, `editor/buffer`, `editor/syntax` | done: chunked line buffer with undo groups and multi-cursor (fuzz-tested), pluggable highlighting mapped to `--syn-*`, shared bounded glyph cache, IME ported from the spike; widget tested headless |

Not decided yet, so not done here: where the Gio host lives (package `main` behind a build tag, which adds `gioui.org` to Flint's `go.mod`, or a package of its own after moving `App` out of `main`), and whether Gio goes ahead at all (phase 0b: IME on real macOS, Windows and Wayland, and frame times on a GPU, [../spikes/gio/phase0b](../spikes/gio/phase0b/README.md)).

Checks, in this folder: `gofmt -l . && go vet ./... && go test -race ./...`. GUI programs need Gio's system packages; see the spikes' reports.

![Demo window under Xvfb: file tree, a Go file edited at three cursors, a shell](docs/img/shell-demo.png)

![Flint's example stats extension through the real host: tree, table, chart](docs/img/extviews-stats.png)

## Open for the morning

Things found while building this that need a decision or a real machine; nothing here was guessed.

- **Webviews:** decided: removed from extension contract 2 (`docs/design/extension-views-without-webviews.md`).
- **extviews, contract 2:** the native window doesn't yet open extension tab views (so tab titles and the form's unsaved dot aren't shown there) and its global Ctrl+S isn't routed to a focused form's `Panel.Save`; the select menu has no keyboard navigation; its chevron glyph is missing from the Go font (shows a box); a 255,000-character multiline field costs about 200 ms a frame (Gio's editor shapes the whole text).
- **Terminal reflow.** cvt v1.0.0 keeps no soft-wrap flag, so lines aren't rewrapped on resize, copying joins wrapped rows with a newline and links can't span rows. Needs an upstream change in cvt or our own wrap tracking.
- **Terminal scrollback.** Once the scrollback is full, a scrolled-up view and the selection drift (cvt doesn't count dropped lines).
- **Theme.** CSS `rgba()` alphas are rounded to 8 bits as browsers do; CSS px are taken as Gio dp (not checked against Gio docs). Variables outside `ThemeVariables` (`--flash`, `--badge-*`, `--run`, …) aren't in the palette; widgets that need them need theme additions.
- **Fonts.** Font families are kept as CSS lists; mapping `sans-serif`/`monospace`/`-apple-system` to real fonts is the host's job and not done.
- **Dirty state.** The demo marks a tab dirty on any edit, even after undoing back to the saved text: nothing tracks the saved version yet (an undo-history mark in `editor/buffer` would).
- **Badges** in extension tables: the web UI uses `--ok-bg`/`--info-bg`/`--danger-bg`, which aren't theme variables; here the severity colour at alpha 60.
- **Not checked anywhere but Xvfb on Linux:** IME, macOS, Windows, Wayland, a real GPU. Phase 0b ([../spikes/gio/phase0b](../spikes/gio/phase0b/README.md)) covers this.
- **From the code review** (three bugs found and fixed in extviews; two minor points left, since the right behaviour isn't clear to me): `editor/buffer` `Apply` accepts an insert at a deletion's start or not depending on the order the edits are given; in extviews tables, rows without an `id` all show as selected when one is (does the protocol allow rows without an id?).
- **CI.** This module isn't built in CI (it needs Gio's X11/Wayland headers on the runner). Adding a job is a decision for the maintainer.
- From phase 1 (see `docs/design/ui-host.md`): keep one `wailsService` line per new service? drop `-tags server` for headless? typed events instead of `Emit(name, data ...any)`? move `App` and `api_*.go` out of `main`? where does the Gio host live?
