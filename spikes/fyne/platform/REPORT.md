# Platform and extension views: report

Written from the platform agent's findings. The agent could not write this file itself.

Kinds of evidence: **run** means executed here; **src** means read in Fyne v2.8.4's source in the module cache; **issue** means taken from Fyne's tracker or changelog.

**Verdict: no-go on accessibility (P1, a hard criterion).** Linux exposes nothing to screen readers. macOS and Windows expose only buttons, labels, links and containers, and only behind a build tag. Nothing exposes editor text, lists, trees or tables. The declarative extension views can be drawn without changing the protocol, but that takes roughly 6–8 person-weeks, and the result would not be accessible. Fyne has no answer for `webview`, so keeping that kind needs a contract change.

## P1–P4

| # | Result | Evidence |
|---|---|---|
| P1 Screen readers | **FAIL** (hard) | Run: on Linux a Fyne app never registers on the AT-SPI bus, with or without `-tags accessibility`; a WebKitGTK page does. Src: `internal/driver/glfw/accessibility_notdarwin.go` (`//go:build !accessibility \|\| (!darwin && !windows)`) is a no-op. macOS and Windows support is opt-in (`CHANGELOG.md:134`: "currently off by default, use -tags accessibility"). It has 4 roles, implemented only by Button, Label, Hyperlink and Container; Entry, List, Tree, Table, Check and Select have none. On Windows `GetPatternProvider` returns NULL (`accessibility_windows.c:257`). Issue: open PRs #6295 and #6598, and #6491 (Card content missing from the macOS tree). Linux appears only as a wish, in #6105. |
| P2 Windows, menus, Wayland, HiDPI | PARTIAL | Run: two windows work. Wayland works nested in weston, but without a libdecor plugin the windows have no decorations (`shots/wayland-nested-weston.png`). `FYNE_SCALE=1.25` becomes 1.3, because the scale is rounded to 0.1. DPI auto-detection did not work under Xvfb `-dpi 192`. The clipboard holds text only. Tray and notification calls ran; delivery was not verified. Src: macOS gets a native NSMenu (`menu_darwin.go`, not run); Linux gets a menu bar inside the window. There is no custom title bar API, only splash windows and the `NSWindow` handle through `RunNative`. Drag and drop is `SetOnDropped`, not run, because xdotool can't synthesize XDND. |
| P3 Declarative extension views | **PASS** for tree, list, table, form, chart and message, with the gaps below; **FAIL** for webview | Run: every view renders from the protocol's view models, unchanged (`shots/`, 14 screenshots). Verified with xdotool: lazy expansion, context menus, sorting, the double-click command, client-side validation, and the server's `errors` and `error`. |
| P4 Markdown | PARTIAL | Run: every requested construct renders (`shots/markdown.png`). Missing: syntax highlighting in code blocks (the language is discarded, `markdown.go:160`), the blockquote bar, and raw HTML. Spacing is tight. |

## Extension views: gaps

| Area | Gap |
|---|---|
| Icons | Of 14 icon names used by manifests, 5 have a Fyne theme icon, 3 have only a poor stand-in, 6 have none. |
| Tooltips | Fyne has none. The hand-built one overlaps an open menu (`shots/tree-docker-interact-menu.png`). |
| Tree | Draws nothing unless `IsBranch("")` is true for the root. |
| Table | No row selection and no Enter-to-run. A `DoubleTappable` cell swallows `Table.Tapped` (`window.go:513`). |
| Form | `array` fields are one value per line, not a list editor. `maxLength` is checked only on submit, because Entry has no maximum length. Typed values are lost when the form resolves again unchanged. |
| Chart | Drawn with canvas primitives. No rotated axis title, seams in the area fill (16-vertex polygons), crude date ticks. A production chart needs a raster or a shader: about 2–3 person-weeks, estimated, not measured. |
| Whole renderer set | About 6–8 person-weeks to production quality, estimated. |

## Theme variables

Of Flint's 36 theme variables (`THEME_VARIABLES`), 12 map directly to `fyne.Theme` colors and 5 approximately. 19 have no counterpart: `--info`, `--git-*`, `--diff-*`, `--syn-*`, `--fg-name` and others. Flint's own widgets would have to read those.

## Webview

Fyne has no webview: a `grep` of the module finds none, and issue #116 was closed as wontfix in 2019. Options for Flint's `webview` view kind (used by the Kubernetes extension), analysed but not run:

1. A native child view over the Fyne window: no route on Wayland, and it brings WebKitGTK back.
2. A separate native window with a webview: works, but again needs WebKitGTK on Linux.
3. An offscreen browser rendering into a Fyne image: heavy, with poor input and IME handling.
4. Widen the declarative views so Kubernetes can be rewritten as data: needs a contract change (contract 2).
5. Drop the kind.

## Run

```sh
cd spikes/fyne/platform
go vet ./... && go test ./ext
# cmd/views (extension views from fixtures/), cmd/markdown, cmd/a11y (AT-SPI probe), cmd/winprobe (windows, scaling, Wayland)
xvfb-run -a -s "-screen 0 1920x1080x24" go run ./cmd/views
```
