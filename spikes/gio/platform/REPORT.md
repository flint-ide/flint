# Platform and extension views: report (Gio)

The platform agent could not write this file (its Write tool refused it). The coordinating session saved it from the agent's findings, after checking the P1 claims in source (`io/semantic/semantic.go`; `LookupSemantic`/`SemanticRoot` only in `app/window.go` and `app/os_android.go`; no AT-SPI, NSAccessibility or UIA anywhere in the module).

Gio `gioui.org` v0.10.3 and `gioui.org/x` v0.10.3 (both tagged 2026-09-28), Go 1.27.4, Linux, no GPU (llvmpipe). Evidence kinds: **run** (executed here), **src** (module cache `/root/go/pkg/mod/gioui.org@v0.10.3/…`, paths relative to it), **url**. gioui.org, todo.sr.ht and lists.sr.ht were blocked by the sandbox proxy (403), so no Gio issue is cited. The Fyne column is from [the Fyne platform report](https://github.com/flint-ide/flint/blob/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/platform/REPORT.md).

**Verdict: no-go on P1, as for Fyne.** Gio has no desktop screen-reader backend at all, and no role for lists, trees, tables or a text caret. The extension views (P3) work, with better charts, menus and tooltips than Fyne, at an estimated 8–10 person-weeks. P2 and P4 are partial. There is no webview on Linux.

## P1–P4

| # | Gio v0.10.3 | Evidence | Fyne |
|---|---|---|---|
| P1 Screen readers | **FAIL, worse than Fyne** | Run: AT-SPI under Xvfb lists **0 applications** while the Gio window is mapped; a WebKitGTK page in the same harness shows `document web`, `heading`, `tree` (`shots/a11y-atspi.txt`). Src: only Android reads the semantic tree (`app/os_android.go:611,757`). Its accessors sit on an internal callbacks interface (`app/window.go:411-420`), so apps cannot read the tree either. | FAIL: Linux nothing; macOS and Windows 4 roles behind a build tag |
| P2 Windows, menus, Wayland, HiDPI | PARTIAL | Run and src; see [P2](#p2) | PARTIAL |
| P3 Declarative extension views | **PASS** for tree, list, table, form, chart and message; **FAIL** for webview on Linux | Run: xdotool, 25 screenshots | PASS with gaps |
| P4 Markdown | PARTIAL, weaker than Fyne | Run | PARTIAL |

### P1 notes

- `io/semantic` defines 5 classes: Button, CheckBox, Editor, RadioButton, Switch (`io/semantic/semantic.go:34-40`). Nodes also carry a label, a description, selected and enabled.
- `widget.Editor` only adds the `Editor` class (`widget/editor.go:782`). There is no role for a list, tree or table, and no caret or selection.
- The harness `cmd/a11y` shows a button, a check box, an editor and a list under Xvfb with dbus and the at-spi bus.
- Windows and macOS were not run, because there are no such machines here. Their absence is shown by grep.

## P2

| Item | Result | Evidence |
|---|---|---|
| macOS menu bar | No API, only a fixed Hide/Quit menu (`app/os_macos.m:444-458`). Flint's menus would have to be drawn in the window (`x/component` Menu and ContextArea) or need a patch | src |
| Multiple windows | Work | run |
| Wayland | The native backend works in weston 13. Weston lacks xdg-decoration, so Gio draws its own Material title bar with minimize, maximize and close (`window.go:800-845`, `widget/material/decorations.go`). Fyne had no title bar there (`shots/wayland-nested-weston.png`). xdotool pointer input never reached the client, so the Wayland clipboard and drop are unverified | run + src |
| HiDPI | Wayland: integer `wl_surface_set_buffer_scale` only (`os_wayland.go:348-369`; no hits for "fractional"). Text scale comes from running `gsettings`, so GNOME only (`:2112`). X11: `Xft.dpi`/96 (`os_x11.go:951`). Run: Xvfb `-dpi 192` gives PxPerDp 1.0. RESOURCE_MANAGER could not be set under Xvfb, so the Xft path is unverified. A `weston --scale=2` run printed nothing and was not diagnosed | run (negative) + src |
| Custom title bar | `Decorated(false)` works on Wayland, macOS and Windows. It is ignored on X11 (`os_x11.go:175`; confirmed by running, decorated stays true) | run + src |
| Drag and drop | Inside the app only. No file drop from the OS: the Wayland drop handler is empty (`os_wayland.go:771`), and there is no XDND, `WM_DROPFILES` or `performDragOperation` | src |
| Clipboard | Text only (`application/text`; Wayland text MIME types, `os_wayland.go:253`). An X11 round trip of `flint-clip-ß-日本語` worked | run + src |
| Tray | None | src |
| Notifications | `x/notify` (D-Bus, macOS, Windows). A stub server received `Notify summary='Flint' body='agent finished'` (`tools/notifyd.py`); the app name was empty | run |
| File dialogs, following the system theme | `x/explorer` uses XDG portals on Linux. `x/pref/theme` has no Linux implementation | src |

## P3: extension views

The view-model types and fixtures are copied from the Fyne module, with one `Host.Invalidate` added. The renderers (`ext/items.go`, `table.go`, `form.go`, `chart.go`, `ui.go`) are about 1,500 lines, plus 210 lines of tests.

| Kind | Gio widgets | Evidence |
|---|---|---|
| tree (lazy resolve) | Virtualized `layout.List` over flattened rows, `Clickable`, `x/component` ContextArea and Menu, TipArea | `tree-docker*.png`: expand, tooltip, 6-action menu, `view/action` logged |
| list | The same row | `list.png` |
| table | `x/component.Table` (outlay.Grid with a locked header), sortable header, badge pills, context menu at table level | `table*.png`: ascending, descending and original order, empties last, double-click command, row action |
| form | `widget.Editor` (Mask, MaxLen), `CheckBox`, a hand-built drop-down | `form*.png`: required, min, max, pattern and hostname checks, live re-validation, the server's `errors` and `error`, success message |
| chart (line, bar, area) | `clip.Path` with `Stroke`/`Outline`, `op.Affine` for the rotated axis title, legend, list of values | `chart-*.png` |
| message | Label and buttons | `message.png` |
| webview | None | see [Webview](#webview) |

One fix was needed during the spike: inside a grid cell the ContextArea menu was clipped to the cell. The menu now lives at table level, and the row comes from the grid's scroll offset.

**What is not faithful**

- **Icons:** of 14, 10 are faithful (`files search updown database pencil checkbox ship cloud sum puzzle`), 2 are poor (`terminal`, `helm`) and 2 have none (`branch`, `fork`). Fyne: 5, 3 and 6.
- **Menus:** mouse only, with no keyboard navigation and no submenus.
- **Tooltips:** not kept inside the window's edges.
- **Tree and table:** no keyboard navigation and no Enter-to-run. Table column widths are estimated from content and cannot be resized.
- **Form:** the enum drop-down has no keyboard support, `array` fields take one value per line, and typed values are lost when the form resolves again. IME was not tested.
- **Chart:** no hover. The values are a plain list, not a table. Not stress-tested.
- **Every view:** nothing is exposed to screen readers.
- **Text:** CJK renders; colour emoji render as tofu.

**Effort to production (estimated, not measured):** 8–10 person-weeks (Fyne: 6–8).
- keyboard and focus: about 2 weeks
- table sizing and selection: 1.5
- form widgets: 1.5
- chart: 1.5
- icon pipeline: 0.5
- theme: 0.5
- golden tests and contract wiring: 1.5

Accessibility is not included; it cannot be fixed at this layer.

## Theme

Gio themes are code. `material.Theme` has a palette of 4 colours (`widget/material/theme.go:38-53`).

| Count | Variables |
|---|---|
| 4 map directly to the palette | `--bg-editor`→Bg, `--fg`→Fg, `--accent`→ContrastBg, `--accent-fg`→ContrastFg |
| 18 through per-widget overrides | `--bg --bg-sidebar --bg-raised --bg-hover --bg-active --border --fg-muted --fg-faint --danger --warn --info --ok --selection`; `--git-added/modified/deleted`; `--syn-keyword/string` (chart series) |
| 14 used by no generic widget | `--fg-name --accent-dim --selection-match --search-match --active-line --diff-ins-bg --diff-del-bg --syn-number/comment/function/type/property/definition/punct`: Flint's own editor, diff and tree widgets would read them |

Fyne's split was 12, 5 and 19. In Gio nothing is unmappable in principle, because every widget is Flint's own. The cost is hand-written overrides, since the stock material widgets derive all their colours from the 4 in the palette.

## P4: Markdown

`x/markdown` turns a goldmark AST into `richtext` spans. `NewRenderer()` builds goldmark with no extensions and takes no options (`markdown.go:374-386`). Screenshots: `markdown.png`, `markdown-bottom.png`.

- **Renders:** headings, bold, italic, inline code, clickable links.
- **Broken:**
  - The autolink becomes the text `[https://example.org.](…)`.
  - Nested lists are not indented.
  - Blockquotes have no bar (`renderBlockquote` is empty).
  - Code blocks are plain monospace, with no background, no scrolling and no highlighting; a tab renders as tofu.
- **Missing:**
  - Tables show raw pipes.
  - `~~x~~` and `[x]` stay raw.
  - Images are dropped.
  - Horizontal rules and hard breaks are lost.
  - Raw HTML is dropped and swallows a space (`andraw html`).
  - Emoji are tofu (CJK is fine).

Fyne rendered every construct in the same fixture. A production renderer is about 3–4 person-weeks (estimated).

## Webview

- Gio's core has none.
- `github.com/gioui-plugins/gio-plugins/webviewer` v0.9.2 (tagged 2025-12-19, MIT, "not maintained by the Gio core team"):
  - Platforms: Android, iOS, macOS (WKWebView), Windows (WebView2, with bundled DLLs) and WASM. Linux and FreeBSD are "Ignored" in its README, and `webview_unsupported.go` is an empty stub.
  - It targets Gio v0.9.1 and needs a forked `gogio` ("requires some patches to work").
  - It overlays the web view at absolute pixel positions instead of compositing it.
- `inkeliz/gio-plugins` is a pseudo-version from 2022-10 of the older fork.
- A separate WebKitGTK window could not be embedded (analysis, not run).
- **Consequences:** rewriting the Kubernetes panel as data needs a contract change, and keeping CodeMirror inside Gio is not possible, so the editor would have to be a native widget.

## How to run

```sh
cd spikes/gio/platform
go vet ./... && go test -race ./ext
xvfb-run -a -s "-screen 0 1920x1080x24" go run ./cmd/views     # all views as tabs; -view table -theme light
go run ./cmd/markdown
tools/atspi_ctl.sh ./a11y-binary        # after: go build -o a11y-binary ./cmd/a11y
tools/interact.sh tree|table|form       # xdotool-driven screenshots; BIN=built cmd/views
tools/wayland.sh out.png 5 ./winprobe -secs 9   # Gio on Wayland in a nested weston
```

`cmd/winprobe` prints facts about windows, scaling, the clipboard, notifications and decorations. `tools/notifyd.py` is the stub notification server. `tools/setxft.c` is the Xft.dpi setter that did not take effect under Xvfb.

Packages needed: libwayland-dev, libx11-dev, libxkbcommon-x11-dev, libegl1-mesa-dev, libgles2-mesa-dev, libvulkan-dev, libxcursor-dev.
