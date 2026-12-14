# Gio spike: code editor (E1–E8)

The editor agent's Write tool refused this file, so the coordinating session saved it from the agent's findings. It spot-checked two points: the raw X keycode passed to IBus (`app/os_x11.go:612` in `gioui.org@v0.10.3`) and `bench/results/atlas-type-mid.summary` (p95 7.63 ms).

**Verdict: feasible for performance, but only if Flint owns text rendering and patches Gio's platform layer.**

- With Gio's stock text rendering, typing (E2), scrolling (E3) and 100 cursors (E5) all fail, slower than both Fyne and CodeMirror.
- With a ~220-line glyph cache written for the spike, Gio is the fastest of the three: typing p95 6–9 ms, scrolling 12–16 ms, 100 cursors 12 ms, cold open 21 ms.
- E7 passes, including color emoji and Arabic.
- IME is the decisive difference from Fyne: Gio has a real IME protocol on every platform. It was verified only on X11, where it needed a one-line upstream fix and still drops the first preedit.
- Effort is about the same as with Fyne, and accessibility is worse.

## Setup

- Gio v0.10.3 (`gioui.org@v0.10.3`), go-text/typesetting v0.3.5, Go 1.27.4.
- Linux, Xvfb 1920×1080×24, Mesa llvmpipe (EGL/GLES, software rendering), 4 vCPU shared with other agents.
- Every timing ran under `flock …/bench.lock`: 5 processes per configuration, each in its own Xvfb. Numbers are **median / worst of the 5 per-run values** unless noted.
- The CodeMirror 6 and Fyne figures come from [the Fyne editor report](https://github.com/flint-ide/flint/blob/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/editor/REPORT.md): same machine, same file, same generator.

Two ways of drawing text were measured in the same prototype:

- **Stock text ("groups").** Gio's own path renderer (`text.Shaper.Shape` → `clip.Outline` → `paint`), one path per run of same-colored glyphs. This is how every Gio widget draws text.
- **Own glyph cache ("atlas", `glyphcache.go`).** Glyphs of the main font are rasterized once on the CPU with `x/image/vector`, composited into one RGBA image per visible line, and drawn as a `paint.ImageOp` with `FilterNearest`. Glyphs from fallback fonts (emoji, CJK) still go through Gio's paths.

## Result

| # | Criterion | Gio, stock text | Gio, own glyph cache | Fyne | CodeMirror 6 | How measured (Gio) |
|---|---|---|---|---|---|---|
| E1 | Open 50k lines, first highlighted paint ≤ 300 ms | **pass**: cold 84 / 89 ms | **pass**: cold **21 / 30 ms** | pass: 40 / 47 | 50 / 58 | From before `os.ReadFile` until `eglSwapBuffers` returns for the first frame showing the file. Read 0.9 ms, split 3.7 ms, layout and highlighting of the visible part about 4 ms |
| E2 | Typing p95 ≤ 16 ms | **fail**: end of file 39.1 / 40.0, middle 50.1 / 60.2, real X keys in the middle 39.1 / 40.3 | **pass**: end **6.3 / 6.6**, middle **7.6 / 8.8**, real X keys **7.9 / 9.3** | fail: 13.4 / 27.9 (work only), 31.2 (X keys), 26.5 / 40.3 (end to end) | 27.8 / 31.9 (end to end) | Keystroke until the swap returns (see below). 200 keys per run (150 with XTest), an Enter every 40 |
| E3 | Scrolling p95 ≤ 16 ms, no blank rows | **fail**: wheel 54.4 / 56.9, page 56.8 / 59.1, jump 72.9 / 89.7, real wheel 62.3 / 68.0; 0 blank rows | **pass**: wheel **12.2 / 12.9**, page **13.9 / 16.0**, jump **15.4 / 19.6** (borderline), real wheel **13.1 / 13.7**; **0 blank rows** in 210 checks | fail: wheel 16.4, page 27.8, jump 31.7 | wheel 22.9, page 27.9 | One scroll step per frame. Every 25 steps an ImageMagick `import` screenshot checks that each visible row with text has ink |
| E4 | Re-highlighting ≤ 5 ms | **pass**: a typed character 0.78 µs median, 1.3 µs worst. Opening `/*`: 0.78 µs median, 20 µs worst. Whole file 16–19 ms | same tokenizer | pass: 0.6 / 6.6 µs | – | `go test -run TestE4 -v`, 5 runs under flock (`bench/results/e4.out`) |
| E5 | 100 cursors, p95 ≤ 16 ms | **fail**: 95.6 / 96.6 | **pass**: **12.2 / 12.4**. Max 124 ms: Enter at 100 cursors with the simple line-slice buffer | fail: 39 (work only) / 52 (end to end) | 55.2 / 62.5 | As E2, with 100 cursors on consecutive lines of dense code |
| E6 | IME: preedit at the caret and commit, on macOS, Linux and Windows | **partial**: the API exists on every platform. X11 was run and has two upstream bugs; Wayland, macOS and Windows were read in source only | same | fail: no preedit API | pass | `bench/ime.sh` (IBus with ibus-hangul), `bench/ime-fcitx5.sh`, `ime_test.go` |
| E7 | Tabs, CJK, emoji clusters, combining marks, RTL | **pass**, given an explicit list of fallback fonts | same | pass with caveats: no color ❤️, Arabic broken | pass | `bench -mode e7`, `shot-e7.png` |
| E8 | Effort to parity | **~57–87 engineer-weeks**, plus upstream Gio work on IME and accessibility | | ~60–90 | – | Table below |

**The filter fix.** The first run of the glyph cache used Gio's default `ImageOp` filter, which is linear. With it, every new line image gets a mipmapped texture and a `glGenerateMipmap` call (`gpu/gpu.go:450-486`, `gpu/internal/opengl/opengl.go:707-726,1262`). That run gave page scroll p95 84 ms and a cold open of 82 ms. With `FilterNearest`, page scroll is 13.9 ms. The table shows the `FilterNearest` runs.

### How keystroke → frame presented is timed

On X11 and Wayland, Gio runs the window on the calling goroutine: `Run` calls the function directly, and `FrameEvent.Frame` calls `ProcessFrame`, which renders **and** presents synchronously (`app/os_x11.go:426-432`, `app/os_wayland.go:1475-1481`). So once `e.Frame` returns, `eglSwapBuffers` has returned too.

- **Start time `t0`:** when the input is posted (followed by `Invalidate`), or when the XTest call returns.
- **Also recorded:** the start of the frame, the end of Layout, and the end of Frame.
- **Swap alone:** an `LD_PRELOAD` shim (`bench/swapshim.c`) times it at 0.3–3 ms.
- **Vsync:** the EGL swap interval is 1 (`egl_x11.go:36`), but Xvfb doesn't throttle it. On a real display, add up to one refresh interval; the CodeMirror numbers already include that wait.
- **Where the work happens:** llvmpipe rasterizes inside `gpu.Frame`, because Gio samples the stencil atlas in the same frame, which forces a sync. So frame time is real raster work, not work deferred to later.

On macOS and Windows, Gio acknowledges the frame **before** presenting it (`app/window.go:132-207`, `app/os.go:259-263`). Timing there would need a `w.Run` marker. Not tested.

### `widget.Editor` for reference

One run, 10 samples (`bench/results/gioeditor.summary`): `SetText` 6,684 ms, first frame 6,751 ms, RSS 930 MB. Each keystroke takes **5.6–5.8 s**, because Layout reshapes the whole document. Unusable here; as with Fyne, a custom widget is required.

## What the prototype does

About 3,500 lines of Go, in its own module `flint/spikes/gio/editor`.

- **`buffer.go`, `highlight.go` and the file generator:** copied from the Fyne spike. A line-slice buffer that applies several edits at once, and an incremental Go tokenizer.
- **`textlayout.go`:** shapes each line with Gio's `text.Shaper` (go-text: shaping, bidi, fallback), and caches shaped lines. It provides:
  - tab stops every 4 cells;
  - per-cluster byte ranges and x extents, in logical order, with right-to-left flags;
  - grapheme boundaries from go-text's segmenter;
  - mapping between x and column (with right-to-left affinity), and hit testing.
- **`editor.go`:** the widget.
  - Virtualized: only visible lines are laid out.
  - Gutter, active line, selections, multiple cursors (Alt+click, add cursor below).
  - Typing, Enter with auto-indent, Backspace and Delete by grapheme, arrows, Home/End, PgUp/PgDn.
  - Ctrl+A/C/V/X, selection and dragging with the mouse, wheel scrolling, `semantic.Editor`.
- **`ime.go`:** Gio's text-input contract.
  - Handles `EditEvent`, `SelectionEvent`, `SnippetEvent` and `CompositionEvent`.
  - Sends `SelectionCmd` with the caret rectangle and `CompositionBounds`, and `SnippetCmd`.
  - Keeps a lazy table from line to rune offset.
  - Typing through the IME keeps multiple cursors; a composition collapses them to the primary one.
- **`glyphcache.go`:** the own glyph cache.
- **Tests (`go test -race` passes):**
  - the copied buffer and tokenizer tests, including E4;
  - `TestLineRunes`;
  - three IME tests through Gio's real `input.Router`: multi-cursor typing, a stale range sent by the platform, and a composition.

**Screenshots:**
- `shot-editor.png`
- `shot-e7.png`
- `shot-e7-gomono-only.png`: tofu without the fallback list
- `shot-ime-preedit.png`
- `shot-ime-fcitx5.png`
- `shot-ime-ibus-stock.png`: broken input with unpatched Gio

## Hard problems

### 1. Gio's text rendering is too slow for a full screen of code

Gio has no cache of rasterized glyphs. Every frame, every text path is encoded again, packed into the stencil atlas and rasterized (`gpu/gpu.go:398-441`; `packStencils` at line 788, `stencilClips` at line 667).

On a dense 1920×1080 screen (about 100 lines and 200–400 color runs), a frame takes 22–45 ms on llvmpipe; layout is only 0.3–1 ms of that. Two other ways of drawing didn't help: one path per line was no faster, and drawing only the line numbers as paths still took 8.7 ms. A real GPU would be faster, but llvmpipe is the yardstick all three toolkits were measured with.

The own glyph cache passes every timing criterion, with about 6× headroom on typing. Its limits:
- It covers the main font only.
- Antialiasing is grayscale, with no hinting.
- HiDPI is untested.
- It evicts after 1,500 line images; RSS is 160–260 MB.

For production it needs one shared glyph atlas, color glyphs, and invalidation when the theme or zoom changes.

### 2. IME: the API is right, the X11 implementation has bugs

The preedit lives in the document (an `EditEvent` with a composing range), and the widget reports the caret and the composition bounds.

**X11 (verified by running).** Gio talks to IBus over D-Bus only when `XMODIFIERS` contains `@im=ibus` (`os_x11.go:939-942`); it has no XIM.

- **Bug 1:** `ProcessKey` gets the raw X keycode instead of keycode − 8 (`os_x11.go:612`). With ibus-hangul, typing g, k, s gives `gㅌs`. With a one-line patch, the preedit ㅎ→하→한 appears underlined at the caret and 한글 is committed.
- **Bug 2:** the first preedit of every composition is dropped. `DeliverSignal` ignores signals until `compositing` is set (`ibus.go:250`), but that flag is only set after the `ProcessKeyEvent` reply arrives (`ibus.go:309`), and IBus sends the preedit before the reply.
- **Candidate window:** its position is sent with `SetCursorLocation` (`os_x11.go:636`, `ibus.go:283-287`), confirmed with dbus-monitor. It uses the caret, not the composition bounds, from the previous frame, so it lags one key behind.
- **Cost on the UI thread:** every key press makes a synchronous D-Bus call there.
- **Lost keys:** the dispatch queue holds 20 entries and drops the rest (`os_x11.go:1036-1040`).

**Fcitx5 (verified by running).** Through Fcitx5's IBus frontend unpatched Gio works, because Fcitx ignores the keycode. The first preedit is still dropped, and it needs `XMODIFIERS=@im=ibus`, which Fcitx users don't normally set.

**Wayland (source only).** Gio has full text-input-v3: surrounding text (`os_wayland.go:1621`) and the cursor rectangle, caret only (`os_wayland.go:1661`). It is enabled only after the widget sends `key.SoftKeyboardCmd` (`window.go:248-252`).

**macOS (source only).** Gio implements `NSTextInputClient` (`os_macos.m:150-210`, `os_macos.go:760-920`). Gaps:
- `firstRectForCharacterRange` ignores the range and returns the caret (`os_macos.go:898`).
- `characterIndexForPoint` returns `NSNotFound` (`os_macos.go:893`).
- Marked text is discarded when the editor state changes (`os_macos.go:549-557`).

**Windows (source only).** IMM32 only (`os_windows.go:440-515`). It positions the composition and candidate windows (`os_windows.go:554-580`) and cancels compositions through `ImmNotifyIME` (`os_windows.go:740-755`). There is no TSF and no handling of `WM_IME_REQUEST`.

**What the widget must do.** Gio's protocol uses rune offsets from the start of the document, so the widget needs an index from line to rune offset. The platform also sends stale ranges, and the widget has to recognize the echo of its own edits; `TestIMEStaleRange` covers that.

### 3. Font fallback goes by script, not by which font covers the character

With Go Mono alone, emoji and 释 come out as tofu. The list `Go Mono, Noto Color Emoji, WenQuanYi Micro Hei` fixes this:
- The ZWJ family, the skin-tone emoji, the flag and ❤️ each draw as one color glyph.
- Arabic is joined and right-to-left.
- Clusters for combining marks and Devanagari are correct, and Backspace removes a whole cluster.
- Hit testing round-trips, except at one position on the Arabic bidi boundary, which is expected.

Remaining problems:
- A space next to fallback text takes the fallback font's width: 17.4 px after an emoji and 3.6 px after CJK, against an 8.4 px cell. Runs have to be split to keep columns monospaced.
- The fallback list has to be set per platform.

The shaper exposes what an editor needs: `X`, `Advance`, `Runes`, and the flags `ClusterBreak`, `RunBreak` and `TowardOrigin`, with glyphs in logical order (`text/shaper.go:602-632`).

### 4. No desktop accessibility

`io/semantic` has only Label, Description, Class, Selected and Enabled, and only `os_android.go` reads it. There is no AT-SPI, NSAccessibility or UIA, and no interface for text, the caret or a selection. See [../platform/REPORT.md](../platform/REPORT.md).

## Effort to parity (E8)

| Area | Weeks | Fyne |
|---|---|---|
| Core editor: rope, undo, word movement, double- and triple-click, rectangular selection, scrollbars, clipboard, HiDPI | 6–8 | same |
| Rendering: shared atlas, color glyphs, invalidation, memory bounds | 3–5 | 4–6 |
| Complex text: run splitting, polishing the caret in bidi text | 2–3 | 4–6 |
| IME: upstream both IBus fixes, add XIM, test and fix Wayland, macOS and Windows | 3–5 | 8–12 |
| Highlighting framework and a port of the grammar compiler | 6–9 | same |
| Folding, bracket matching, auto-closing, indentation rules | 2–3 | same |
| Search and replace | 2 | same |
| LSP UI | 6–8 | same |
| Decorations and block widgets | 6–8 | same |
| Vim mode | 6–10 | same |
| Diff and merge views | 4–6 | same |
| Accessibility: a desktop layer in Gio (AT-SPI, NSAccessibility, UIA), then the editor's part | 8–16+ | 4–8+ |
| Tests and hardening on 4 platforms | 3–4 | same |
| **Total** | **~57–87** | ~60–90 |

## Recommendation

Go further only if Flint accepts maintaining its own text renderer and patches to Gio's platform layer: IME now, accessibility later. Before committing, test IME on real machines: macOS, Windows (Japanese and Chinese) and Wayland.

## How to run

```bash
cd spikes/gio/editor
go run . gen
go vet ./... && go test -race ./...
go build -o editor .
gcc -shared -fPIC -O2 -o bench/swapshim.so bench/swapshim.c -ldl
./editor run -file testdata/big.go     # SPIKE_DRAW=atlas|groups|line|none, SPIKE_FONT="family list"
bench/all.sh                           # 5 runs per configuration; MODES="atlas" runs one mode; results in bench/results/*.summary
bench/run.sh NAME 5 -mode type -pos mid -n 200
go test -run TestE4 -v
xvfb-run -a -s "-screen 0 1920x1080x24" ./editor bench -mode e7 -shot shot-e7.png
xvfb-run -a -s "-screen 0 1920x1080x24" bench/ime.sh          # ibus, ibus-hangul
xvfb-run -a -s "-screen 0 1920x1080x24" bench/ime-fcitx5.sh   # fcitx5, fcitx5-hangul
```

**Patched IBus run.** Copy `gioui.org@v0.10.3`, change `app/os_x11.go:612` to `uint32(kevt.keycode)-8`, build with a `go.work` that uses the copy, then run `EDITOR_BIN=<binary> bench/ime.sh`.

## Files

| File | Contents |
|---|---|
| `main.go` | host, frame loop, timing, statistics |
| `bench.go` | benchmark modes |
| `e7.go` | E7 checks, screenshots, IME test |
| `editor.go` | the widget |
| `textlayout.go` | shaping and clusters |
| `glyphcache.go` | the own glyph cache |
| `ime.go` | the IME protocol |
| `buffer.go`, `highlight.go` | copied from the Fyne spike |
| `xtest_linux.go`, `swapns_linux.go` | XTest input and the swap timer |
| `editor_test.go`, `ime_test.go` | tests |
| `bench/` | scripts, the swap shim, results |
| `shot-*.png` | screenshots |
