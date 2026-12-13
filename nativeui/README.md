# nativeui: Flint's native UI kit (Gio), work in progress

Widgets for a possible native Flint UI built with [Gio](https://gioui.org) (`gioui.org` v0.10.3). Background: the phase-0 spikes ([../spikes/gio/VERDICT.md](../spikes/gio/VERDICT.md)) left Gio as a conditional candidate, and phase 1 separated the backend from Wails ([../docs/design/ui-host.md](../docs/design/ui-host.md)).

This is its own Go module (`flint/nativeui`), so Flint's build, tests and dependencies don't change: `go build ./...` in the repository root doesn't see it. It may import Flint's `internal/…` packages (through `replace flint => ../`), never package `main`.

| Package | What |
|---|---|
| `theme` | Flint's theme variables and fonts as Go colours |
| `editor` | code editor widget |
| `terminal` | terminal widget (VT screen model + renderer) |
| `widgets/…` | file tree, split panes, tabs and other shell parts |
| `extviews` | renderers for extensions' declarative views |

Not decided yet, so not done here: where the Gio host lives (package `main` behind a build tag, which adds `gioui.org` to Flint's `go.mod`, or a package of its own after moving `App` out of `main`), and whether Gio goes ahead at all (phase 0b: IME on real macOS, Windows and Wayland, and frame times on a GPU, [../spikes/gio/phase0b](../spikes/gio/phase0b/README.md)).

Checks, in this folder: `gofmt -l . && go vet ./... && go test -race ./...`. GUI programs need Gio's system packages; see the spikes' reports.
