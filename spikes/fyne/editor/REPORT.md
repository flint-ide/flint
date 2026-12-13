# Editor spike: can a Fyne widget replace Flint's CodeMirror editor?

Phase-0 prototype for criteria E1–E8 ([../CRITERIA.md](../CRITERIA.md)). Fyne v2.8.4, Go 1.27.4, Xvfb 1920×1080, Mesa llvmpipe (no GPU), 4 vCPU shared with other spikes that were building and benchmarking at the same time. Every timing ran under the shared `flock` and in its own process, 5 processes per configuration. "Median / worst" means the median and the worst of the 5 per-run values. Builds and runs by other agents add noise. In particular, the `swap` component moves with machine load.

## Result

| # | Criterion | Result | Numbers (median / worst of 5 runs) | How measured |
|---|---|---|---|---|
| E1 | Open 50k-line file, first highlighted paint ≤ 300 ms | **pass** | cold open → first frame swapped: **40 / 47 ms**. Read 0.6 ms, split 2.9 ms, first layout + highlight of the visible lines 0.14 ms, the rest is the paint and the swap. Cold dense screens (random jumps, all-new textures): p95 43 / 47 ms, max 125 ms. CodeMirror, same machine: 50 / 58 ms | In-process, on a window that is already open: `t0` before `os.ReadFile`, `t1` = `AfterSwap` of the first frame painted after it (patched-Fyne hook, below) |
| E2 | Typing, keystroke → frame p95 ≤ 16 ms | **fail** (at 1920×1080 on llvmpipe) | Work only (handler + paint + swap), p95: end of file (sparse) **13.4 / 16.8 ms**; middle of a function (dense, ~300 text objects) **27.9 / 29.8 ms**. Real X keys via xdotool, dense: **31.2 / 33.0 ms**. End to end, including the wait for Fyne's next 60 Hz tick: p95 26.5 (sparse), 40.3 (dense). CodeMirror in Chromium, same machine, end to end: p95 27.8 (sparse), 31.9 (dense) | (a) In-process: the key is posted with `fyne.Do` at a random point in the tick, then timed to the next `AfterSwap`. (b) `xdotool type --delay 45`: from `TypedRune` entry to `AfterSwap`. 200 / 150 keystrokes per run, with an Enter every 40 |
| E3 | Scrolling p95 ≤ 16 ms, no blank lines | **fail** (borderline for the wheel) | Wheel, 3 lines per frame: work p95 **16.4 / 17.7 ms** (5.3 % of frames over 16.7 ms). Real wheel via xdotool: 14.4 / 16.1 ms. One page per frame: **27.8 / 29.2 ms**. Random jumps: 31.7 / 35.5 ms. **0 blank rows** in 155 screenshot checks. CodeMirror end to end: wheel p95 22.9, page 27.9; Fyne end to end: wheel 23.0, page 41.1 | One scroll step per frame, in-process and through `xdotool click 5`. The blank check takes an X screenshot with ImageMagick `import` every 25 steps. Every visible row whose line has text must have ink |
| E4 | Re-highlight after a one-line edit ≤ 5 ms | **pass** | Typed character: **0.6 µs / 6.6 µs** (worst of 50). Opening `/*` (cascades): 0.6 µs median, 29 µs worst. In the app, `hl` p95 is ≤ 0.01 ms in every typing run. The whole 50k-line file takes 15–20 ms | `go test -run TestE4 -v`, 5 runs. The test re-tokenizes changed lines, then lines whose start state changed, up to the end of the viewport |
| E5 | 100 cursors typing p95 ≤ 16 ms | **fail** | Work p95 **39.0 / 43.1 ms**, end to end 52 / 55 ms. Max 247 ms: Enter at 100 cursors with the naive line-slice buffer (100 × 50k-entry splices). CodeMirror end to end: p95 55.2 / 62.5 ms | Like E2 (a), with 100 cursors on consecutive lines in dense code. About half of them are on screen |
| E6 | IME preedit at the caret, commit inserted, on macOS / Linux / Windows | **fail** (read in source; the commit path was verified by running) | Fyne 2.8.4 has no preedit or composition API. GLFW 3.4, which Fyne uses, has no preedit callback on any platform (details below). Committed text does arrive: `日本語 é 👍` typed through X (xdotool keysym remapping) was inserted exactly, through `TypedRune` | Source: `fyne.io/fyne/v2@v2.8.4`, `github.com/go-gl/glfw/v3.4/glfw@v0.1.0-pre.2`. Run: `bench -mode xcommit`. No IBus or Fcitx is installed in the container |
| E7 | Tabs, CJK, emoji clusters, combining marks; caret and selection on the right cell | **pass in the prototype**, with caveats | Grapheme segmentation is correct for all 9 test lines: the ZWJ family, a skin tone, a flag and ❤️+VS16 are 1 cluster each, `é ñ ā̈` is 5, नमस्ते is 3. Caret walk = cluster boundaries. Backspace removes a whole cluster. Per-cluster x equals Fyne's whole-string measurement (0 px difference on every line). Ink lies between the caret stops for every cluster. Screenshot: `shot-e7.png`. Caveats: ❤️ is drawn as a monochrome text glyph, not the emoji, and Arabic loses joining and right-to-left order (below) | `bench -mode e7`. Measurements come from `fyne.MeasureText`; pixels from the X screenshot. Needs a CJK font: I installed `fonts-wqy-microhei` |
| E8 | Effort to parity | **~60–90 engineer-weeks**, plus forks of GLFW and Fyne's driver to maintain | See the table below | Estimate |

**Hard criteria that fail: E2, E3 (performance, this environment) and E6 (API).** The performance failures are relative to an absolute 16 ms bar that CodeMirror also misses on this software-rendered machine. Fyne is on par with CodeMirror on sparse text and slower on dense text. E6 fails independently of hardware.

## What the prototype is

`editor.go`, `buffer.go`, `highlight.go`: about 1,300 lines. `main.go` and `e7.go` are the harness.

- **Widget**: `Editor` embeds `widget.BaseWidget` and has its own `WidgetRenderer`. It implements `Focusable`, `Tabbable`, `Shortcutable`, `Keyable`, `Scrollable`, `desktop.Mouseable` and `Draggable`. Only the visible lines get objects. There is one `canvas.Text` per highlighted token, from a pool, plus pooled rectangles for selections and carets, a gutter with line numbers, and the active line.
- **Buffer**: a `[]string` per line. Multi-edit `Apply` returns each edit's new caret, mapped through the earlier edits.
- **Highlighting**: a hand-written Go tokenizer with per-line start and end states (normal, block comment, raw string). It is incremental and lazy: dirty lines, then lines whose start state changed, only up to the viewport. I chose this over chroma because chroma lexes whole documents with regexes, which gives no incremental re-highlighting or per-line state. E4 needs that, and it is how CodeMirror behaves. The cost is one tokenizer per language, and there is no syntax tree.
- **Editing**: typing, Enter with auto-indent, Backspace and Delete by grapheme cluster, Tab, arrows with a goal column, Home (smart) and End, PageUp and PageDown, Shift-selection (through `desktop.Driver.CurrentKeyModifiers`, because `KeyEvent` carries no modifiers), select all, copy, cut and paste.
- **Multiple cursors**: Alt+click and Ctrl+Alt+Down add a cursor, Escape collapses them, overlapping cursors merge. Mouse click and drag select, and dragging past the edge autoscrolls.
- **Text**: tabs are laid out by the editor (see the hard problems). Lines that are ASCII use a fixed cell width. Other lines are split into grapheme clusters (`go-text/typesetting/segmenter`, already a Fyne dependency). Each cluster's width comes from `fyne.MeasureText` and is cached, and every non-ASCII cluster is drawn as its own `canvas.Text` at the editor's own x, so carets and glyphs agree by construction.

**Not implemented:** undo and redo, word movement, double- and triple-click, rectangular selection, line wrapping, a scrollbar, caret blink, search, folding, bracket matching, auto-closing brackets, other languages, LSP UI, decorations or widgets in the text, diff or merge views, vim, accessibility, HiDPI testing, and Wayland.

## Hard problems found

1. **IME (E6) is missing at two levels: GLFW and Fyne.**
   - Fyne routes text only through `TypedRune(rune)` (`internal/driver/glfw/window.go:798` `processCharInput`, from GLFW's char callback, `window_desktop.go:892`). It has no preedit or composition interface for widgets (`grep -ri preedit` over the module finds nothing), and no way for a widget to report its caret rectangle for the candidate window.
   - GLFW 3.4 (`go-gl/glfw/v3.4`) has no preedit API on any platform:
     - X11 creates the input context with `XIMPreeditNothing | XIMStatusNothing` (`glfw/src/x11_window.c:1929`) and never sets `XNSpotLocation`. IBus and Fcitx can only show composition in their own floating window, at a default position.
     - macOS stores the marked text in `setMarkedText` (`cocoa_window.m:670`) but never passes it on. `firstRectForCharacterRange` returns the window origin with zero size (`cocoa_window.m:702`). The result: Japanese, Chinese or Korean users type without seeing their composition, and the candidate window sits in the corner.
     - Windows has no `WM_IME_*` handling (`win32_window.c` handles only `WM_CHAR` and `WM_UNICHAR`, lines 661–692), so the system's default composition window is used, not at the caret.
     - The Wayland backend has no `text-input` protocol at all.
   - Fixing this means forking GLFW (an upstream preedit patch has been proposed for years but is not in 3.4), then Fyne's driver, then adding a new widget interface in Fyne. That has to be done for three operating systems plus Wayland.

2. **Frames are quantized to a 60 Hz ticker, and every frame repaints the whole window.**
   - `runGL` polls input and paints on `time.NewTicker(time.Second / 60)` (`internal/driver/glfw/loop.go:132`, `:159` `pollEvents`, `:190` `drawSingleFrame`). A key that arrives just after a tick waits up to 16.7 ms before it is even dispatched.
   - `repaintWindow` (`loop.go:211`) clears and repaints every object of the window for any dirty canvas. There are no damage regions, so a caret move costs a full 1920×1080 paint.
   - On llvmpipe the swap (rasterization plus present) is 7–15 ms of every frame, and grows with the number of textured quads. This is why E2 and E3 fail here. On a real GPU these costs should shrink a lot, but this spike could not measure that.

3. **Text is one CPU-rasterized texture per `canvas.Text` string, with no glyph atlas.**
   - `getTexture` keys text textures by (text, color, size, style) (`internal/painter/gl/texture.go:67`). Common tokens (`err`, `return`, `:=`) are shared, but every new identifier or literal scrolled into view is shaped (`internal/painter/font.go:409`), rasterized by `go-text/render` (which has no glyph cache) and uploaded.
   - That is what makes page and jump scrolling slow: paint p95 18–22 ms, against 4–6 ms for wheel scrolling.
   - Resident memory grows with the texture cache: 186 MB after open, 223 MB after wheel scrolling, **450 MB after 300 pages**.
   - A real editor would need its own glyph atlas. Fyne does not expose GL to widgets, so the alternative is a CPU `canvas.Raster` per line, which is a renderer of its own.

4. **Canvas-object mutators have hidden per-object costs.** `canvas.Text.Resize` calls `canvas.Refresh` (texture invalidation queue), and `Move` calls `repaint`, which looks up the canvas under a lock (`canvas/text.go:56–74`). Resizing about 150 text objects per frame cost 2.2 ms of layout; dropping `Resize` brought layout to 0.06 ms. Fyne's API is built for a retained tree of widgets, not for re-laying out thousands of runs per frame.

5. **Text measurement is string-level only.**
   - `fyne.MeasureText` returns the advance of a whole string (`text.go:72`, `internal/painter/font.go:268`). There is no cluster-to-x mapping, no hit testing, and no access to the shaped runs (`shapeString` is internal).
   - Tab stops are computed from the start of each `canvas.Text` (`font.go:309` `tabStop`, from `walkString`), so per-token text cannot contain tabs.
   - The prototype segments and measures clusters itself and draws non-ASCII clusters one by one. This works for E7's cases but **breaks contextual shaping**: Arabic letters lose their joined forms and right-to-left order (line 10 of `shot-e7.png`). Doing it properly means shaping with `go-text/typesetting` yourself, including bidi. Fyne's font fallback (which face renders a rune) is internal, so the editor's shaping could choose different fonts from what Fyne draws.

6. **The reference widget is unusable for this file.** `widget.Entry` (multi-line) on the 50k-line file: `SetText` took **167 s** and the first keystroke after it took **446 s** (one run, logged in `bench/results/entry-1.log`; the run was capped, so not 5 runs). A custom widget is mandatory.

7. **Smaller issues:**
   - With the host's inotify instances exhausted, `app.Quit` panics on a nil settings watcher (`app/settings_desktop.go:84`). The harness exits with `os.Exit`.
   - `Canvas.Capture()` reads the GL front buffer, which is black under Xvfb and llvmpipe. The harness takes screenshots with ImageMagick `import` instead.
   - Fyne 2.8's accessibility interface is only a label and a role (`accessibility.go:18`). It has no text, caret or selection interface for screen readers.

## Effort to reach parity with Flint's CodeMirror editor (E8)

Flint's editor (`frontend/src/lib/editorSetup.ts` and about 50 modules) has:

- line numbers, folding, active line, selection matches, bracket matching and closing, indent on input
- autocompletion, multiple and rectangular selections, history, search and replace
- vim (`@replit/codemirror-vim`)
- Lezer languages for about 12 languages, legacy modes and extension grammars
- LSP: completion, hover, signature help, rename, code actions, diagnostics, definition, references, outline and format
- gutters: git, blame, breakpoints, tests
- extension decorations: diagnostic, gutter, inline, highlight
- ghost text and inline-edit widgets, and PR thread block widgets
- the diff view (aligned spacers, collapsed regions, word diff) and the merge view

Estimate for one experienced engineer:

| Area | Weeks |
|---|---|
| Core editor to production quality: rope or piece table, undo and redo transactions, word movement, double- and triple-click, rectangular selection, scrollbars, caret blink, clipboard edge cases, HiDPI | 6–8 |
| Rendering: own glyph atlas or per-line raster cache, damage-limited repaint where Fyne allows it, memory bounds | 4–6 |
| Complex text: own shaping with go-text (bidi, Arabic, emoji presentation), cluster hit testing | 4–6 |
| IME: fork GLFW (preedit and caret rectangle on X11/XIM, macOS, Windows IMM; Wayland text-input-v3), then Fyne's driver and a widget interface; keep both forks alive | 8–12 |
| Incremental highlighting framework and languages (tree-sitter via cgo or hand-written lexers), plus a port of the extension grammar compiler | 6–9 |
| Folding, bracket matching, auto-close, indentation rules | 2–3 |
| Search and replace panel (regex, match highlighting) | 2 |
| LSP UI: completion popup, hover and signature tooltips, squiggles, code actions, inline rename, Ctrl+click navigation (the Go side exists) | 6–8 |
| Decoration model (marks that move with edits), gutters, inline hints, ghost text, block widgets (PR threads, inline edit) in the line height map | 6–8 |
| Vim mode at the fidelity of `codemirror-vim` | 6–10 |
| Diff view (aligned editors, spacers, collapsed regions, word diff) and merge view | 4–6 |
| Accessibility for the text area (needs new Fyne interfaces upstream) | 4–8+ |
| Tests and performance hardening across macOS, Windows, Linux and Wayland | 3–4 |
| **Total** | **~60–90 weeks** (about 1.2–1.8 engineer-years) |

The two largest risks are not features: they are owning forks of GLFW and Fyne's driver (IME), and owning a text renderer. Both are platform work that CodeMirror and the WebView currently do for Flint at no cost.

## Verdict

**No-go for moving the editor to Fyne.**

- **Performance is not the main blocker.** A virtualized custom widget opens the 50k-line file in about 40 ms and re-highlights in microseconds. Typing and wheel scrolling are on par with CodeMirror on sparse text in the same software-rendered environment. Dense text and fast scrolling are slower: one full-window repaint per 60 Hz tick, and a CPU-rasterized texture per token string. Both lose to the 16 ms bar here, as CodeMirror does, so a GPU run would be needed to judge the absolute numbers.
- **The deciding failure is E6, a hard criterion that fails at the API level.** Neither Fyne 2.8.4 nor the GLFW 3.4 it is built on can show IME composition at the caret on any platform. On macOS the composition is not shown at all. Fixing it means maintaining forks of GLFW and Fyne's driver.
- **Correct text (E7) only works because the prototype did its own grapheme work**, and complex scripts still break.
- **Reaching parity with today's editor is roughly 1.5 engineer-years of work** on top of those forks. The editor is the piece that should keep a web engine (for example, CodeMirror in an embedded web view) if the rest of the UI ever moves.

## How to run

```bash
cd spikes/fyne/editor
go vet ./... && go test ./...               # unit tests, incremental-highlight check (testdata needed for some)
go run . gen -out testdata/big.go           # 50,000 lines of Go stdlib source
go build -o editor . && ./editor run -file testdata/big.go   # interactive (needs a display)

# Timing needs frame hooks: a patched copy of Fyne plus a go.work file
bench/patch-fyne.sh /tmp/fyne-patched
GOWORK=/tmp/fyne-patched.work go build -tags fynehook -o editor-bench .
BENCH_LOCK=/tmp/bench.lock bench/all.sh     # 5 processes per mode, each under flock; summaries in bench/results/*.summary
go test -count=1 -v -run TestE4 .           # E4
./editor-bench bench -mode e7 -shot shot-e7.png        # E7 checks (under xvfb-run)
./editor-bench bench -mode xcommit                     # committed non-ASCII text through X
bench/cm.sh && python3 bench/cmstats.py     # CodeMirror 6 baseline (Playwright + Chromium; see the header of bench/cm.sh)
```

**Frame timing method.** Fyne has no public frame callback. `bench/patch-fyne.sh` copies Fyne v2.8.4 from the module cache and inserts four hooks into the GLFW driver loop (`internal/driver/glfw/loop.go`), in a new package `fyne.io/fyne/v2/framehook`:

- `BeforeTick`: before `pollEvents`
- `BeforePaint`: in `repaintWindow`, before painting
- `BeforeSwap`
- `AfterSwap`: after `view.SwapBuffers()` returns. On llvmpipe this means the frame is rasterized and handed to the X server.

The build tag `fynehook` selects `hooks_patched.go`. The default build uses `hooks_plain.go` and refuses the timing modes. A sample is an action (run with `fyne.DoAndWait`, or a real X event seen in the widget's handler) paired with the first frame whose paint started after the action ended:

- `latency` = action start → `AfterSwap`
- `proc` = handler + paint + swap, without the tick wait
- `paint` = `BeforePaint` → `BeforeSwap`
- `swap` = `BeforeSwap` → `AfterSwap`

**CodeMirror baseline method.** CodeMirror 6 uses the same package versions as Flint's frontend, with a trimmed basic setup and `lang-go`, in Chromium (Playwright, headful under the same Xvfb). Latency is the `keydown` timestamp → the first task after the next `requestAnimationFrame`. This approximates frame commit, because Chromium does not expose presentation, so compare it with Fyne's end-to-end `latency`, not with `proc`.

**Files:**
- `editor.go`: the widget
- `buffer.go`: lines and multi-edit
- `highlight.go`: tokenizer and incremental state
- `main.go`: commands and harness
- `e7.go`: E7 and IME commit checks
- `editor_test.go`: tests and E4
- `hooks_*.go`: frame hooks
- `bench/`: scripts, the CodeMirror page, `results/` (raw logs and summaries)
- `shot-editor.png`: the editor with highlighting, 4 cursors and a selection
- `shot-e7.png`: tabs, CJK, emoji, combining marks, Devanagari and Arabic, with carets and a CJK selection
