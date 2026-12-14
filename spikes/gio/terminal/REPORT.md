# Terminal spike (Gio): report

Written by the coordinating session from the terminal agent's findings, because the agent's Write tool refused the file. Spot-checked against the raw outputs (`bench-gio-parse.txt`, `bench-gio-ui.txt`) and `go.mod`.

**Verdict: on its own criteria, the terminal does not block a move to Gio.** No usable Gio terminal existed, so this spike built one: the VT library `charm.land/cvt` v1.0.0, a renderer written for Gio, and bash on `creack/pty`, with the parser on its own goroutine. It is about 1,650 lines of Go and passes every hard criterion. It parses at or faster than xterm.js and never falls behind the output. The open problems are resize and reflow, which live in the library, and IME and accessibility, which depend on Gio. Reaching parity with Flint's terminal is about 3–4 person-months.

**Environment.** 4 vCPU, no GPU, Xvfb 1920×1080×24 with Mesa llvmpipe, Go 1.27.4, Gio v0.10.3. All frame times are from software rendering. Other agents shared the benchmark lock. Two of the five GUI `seq` runs were about twice as slow and frame times doubled during them; they are taken as contention and kept in the worst-run column. **Run** means verified by running it in this spike; **source** means read in the library's source, not run.

## T1–T5

Each figure is the median of 5 runs, with the worst in brackets. The Fyne and xterm.js figures come from the Fyne spike ([`spikes/fyne/terminal/`](https://github.com/flint-ide/flint/tree/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/terminal)) and were not run again.

| # | Criterion | Gio | Fyne | xterm.js 6 + WebGL |
|---|---|---|---|---|
| T1 | vim, less, top and htop; alternate screen, cursor keys, resize | **PASS** (run), with one fault: shrinking the height drops the bottom lines. vim: open, edit, `:set number`, resize larger and smaller. less with search, top, htop with mouse and keys. Leaving the alternate screen restores the shell | PASS (gaps in box-drawing lines) | n/a |
| T2 | `seq 1 2000000`, parse only (no pty, no window) | **0.75 s** (1.02), 0.38× xterm.js | 10.2 s (11.0), 5.2× | 1.97 s (2.54) |
| T2 | `seq 1 2000000` through the pty and window, until the last frame is presented | **1.74 s** (3.99), 0.88× | n/a | n/a |
| T2 | `cat` of 50 MB, parse only | **3.36 s** (3.46), 0.91× | 30.9 s (32.1), 8.4× | 3.70 s (5.04) |
| T2 | `cat` of 50 MB through the pty and window, until the last frame is presented | **5.04 s** (5.20), 1.36× | n/a | n/a |
| T2b | Time until the UI is idle after `seq 1 200000` | **0.25 s** (0.29) | 20.1 s (22.1) | 0.21 s to parse; 0.23 s with 2 frames (0.65 worst) |
| T2b | Time until the UI is idle after `seq 1 2000000` | **1.76 s** (4.02) | 376 s (1 run) | n/a |
| T3 | Truecolor, 256 colors, bold, italic, underline, wide characters | **PASS** (run, `shots/t3-patterns.png`), with one fault: the ZWJ family emoji draws as a wrong grey glyph. CJK, fullwidth and Hangul take 2 cells and align; combining marks, flags and color emoji work | **FAIL**: wide characters squeezed into one cell, no dim or curly underline | n/a |
| T4 | Mouse, bracketed paste, OSC 8, selection, copy | **PASS** (run). SGR press, release, motion, drag and wheel; bracketed paste; OSC 8 cells underlined on Ctrl-hover and sending an event on Ctrl-click; selection by drag, double-click and triple-click; copy and paste round trip. Not done: actually opening the link, `file:line` links | PARTIAL: no OSC 8, no motion reporting | n/a |
| T5 | 10,000-line scrollback; typing latency | **PASS** (run). The ring buffer holds: after `seq 1 15000` it keeps lines 4972–15000. Real xdotool keystroke to presented frame, p50: 8.5 ms (24 lines), 10.0 ms (full screen, no scrollback), 12.0 ms (3,000 lines), 12.4 ms (20,000 lines); p95 13–21 ms | Scrollback capped at 1,000. p50 about 1 ms and p95 under 4 ms, but **measured until the UI thread is free, not until the paint** | not measured |

**How to read the numbers**

- **Parse only is the like-for-like comparison with xterm.js.** It leaves out the pty and the window on both sides. Even with the pty and the window, Gio stays within 2× of xterm.js.
- **The UI never falls behind the output.** The parser goroutine holds the emulator lock for one 128 KiB chunk at a time, and frames are requested at most every 8 ms. After `seq 200000` the UI is idle 12–20 ms after the parser finishes; after `seq 2000000`, 15–40 ms in the five runs. The Fyne widget was 20 s behind.
- **Frames are expensive in software rendering.** While `seq` floods the screen a frame takes 23 ms p50 (p95 about 47); while `cat` fills it with dense text, 77 ms p50 (p95 about 130). The longest gap between frame starts was 22–182 ms. No GPU was measured.
- **Typing latency is almost all frame time.** The echo is parsed in 0.4 ms p50 (p95 under 3 ms); the rest is Gio presenting a frame. Against a rough 60 Hz budget of 16 ms (not a T1–T5 criterion), p95 reached 21 ms. The 2 ms step between 45 lines (10.0 ms) and 20,000 lines (12.4 ms) was not explained: garbage collection or noise.
- **The Gio and Fyne typing numbers are not comparable.** Gio's run to the end of `Frame()`, which includes software GL and the X present. There is no xterm.js typing number on this machine.
- **Memory (one run each):** peak RSS 147 MB after `seq 20000` and 228 MB after `seq 2000000`, including Mesa's rasterizer. The binary is 12.8 MB.

## Existing Gio terminals

A GitHub search (`gio terminal emulator language:go`, `gioui terminal`) found only small projects:

| Project | Stars | License | Note |
|---|---|---|---|
| `viktomas/gritty` | 15 | MIT | last push 2023-10 |
| `sqweeet/spark` | 2 | MIT | |
| `ruzen42/gio-term` | 1 | | |
| `darrenoakey/prompt-grid` | 1 | none | |

Their source couldn't be read here (repository access was denied), so this is judged on metadata only. None is a reusable widget, and `gioui.org/x` has no terminal, so the spike built one.

## VT library

`charm.land/cvt` was chosen over `hinshun/vt10x` because, reading vt10x's source, it has no wide characters, no scrollback and no OSC 8. vt10x was not run, and no other library was looked at.

| | `charm.land/cvt` v1.0.0 (used) | `hinshun/vt10x` |
|---|---|---|
| License | Apache-2.0 | MIT |
| Maintenance | Charm. It is the renamed successor of `charmbracelet/x/vt`, whose `go.mod` says "Deprecated: use charm.land/cvt". Tagged v1.0.0, on a pseudo-version of `ultraviolet` | Last commit 2022-03, no tags |
| Wide characters, graphemes | Yes; ZWJ sequences and flags came out as 2-cell clusters (run) | No |
| Scrollback | Ring buffer, 10,000 lines by default | None |
| Alternate screen | Yes (run) | A mode flag only |
| Mouse | X10, normal, button, any-event and SGR (run). UTF-8, urxvt and SGR-pixel encodings are TODOs (source) | Flags only |
| OSC 8 | A `Link` per cell (run) | No |
| Other | Bracketed paste (run), DA and CPR replies, mode and title callbacks, a key encoder | Basic |

What in cvt shaped the design:

- `Emulator` is not safe for concurrent use, and its input pipe blocks until it is read. The prototype adds one mutex, an input goroutine, and a reply goroutine that drains `Read` into the pty.
- It has no soft-wrap flag and no reflow (source).
- `Write` has a fast path for ASCII, which is why `seq` parses in 0.75 s.

## Prototype design

Files:

- `session.go`: the pty, the goroutines, the screen snapshot, selection
- `render.go`: the renderer
- `main.go`: the window, input, benchmark modes
- `parsebench.go`: the parse benchmark without a window, and a text dump of the screen

**Goroutines.** The pty reader feeds a 32-chunk channel to the parser, which then requests a frame with a throttled `Invalidate`. The UI takes the lock only to copy the visible rows (about 40 × 141 cells) into plain structs.

**Row cache.** Each row is hashed together with its cursor, selection and link state, laid out once per distinct content, recorded as an `op.CallOp`, and replayed at its y position. **This did not help in the flood benchmarks**: during `seq` almost every row is new (about 2,700 rows laid out against 67 replayed), so every frame pays for a full layout of 10–22 ms. It helps typing and static screens only, because Gio rasterizes the whole frame every time.

**Glyphs.**
- `text.Shaper` uses system fonts: DejaVu Sans Mono, then WenQuanYi Zen Hei Mono, Noto Color Emoji and Unifont.
- A run of plain ASCII in one style is shaped as one string. Everything else is placed cell by cell, so a fallback font with a different advance can't shift the grid.
- Gio draws glyphs as vector paths, and emoji as color bitmaps.

**Box drawing.** Light and heavy box lines, blocks and shades are drawn as rectangles, so the gaps the Fyne spike saw don't appear. Double lines (U+2550–256C) are not drawn this way, and rounded corners and dashed lines come out as square corners and solid lines.

**Input.**
- Typed text comes from `key.EditEvent`; other keys go through cvt's key encoder.
- Ctrl+Shift+C and Ctrl+Shift+V copy and paste.
- Mouse events go to the program when it asked for them and Shift is not held. Otherwise a left drag selects and the wheel scrolls; on the alternate screen without mouse reporting, the wheel sends cursor keys.

## Gaps against Flint's terminal

Flint today uses xterm.js with its fit, web-links and WebGL addons, its own link provider (`frontend/src/lib/terminalLinks.ts`) and 10,000 lines of scrollback. The Windows ConPTY backend is separate Go code and would not change.

**Found by running**

1. **Resizing loses lines.** Shrinking from 28 to 13 rows with 60 lines on screen kept lines 34–47 and dropped 48–60, and growing back did not bring them back (`shots/t1-resize-*.png`). xterm.js moves the top rows into scrollback instead. A shell that redraws its prompt hides this, but a program that doesn't redraw loses output.
2. **No reflow on resize** (`Resize` reflows nothing, source); xterm.js reflows.
3. The ZWJ emoji sequence draws as a grey fallback glyph.
4. The Powerline glyph U+E0B0 draws as an empty box; there is no Nerd Font fallback.
5. SGR blink and double box lines are not drawn.
6. One X11 wheel click scrolled 6 lines on the alternate screen, which needs tuning.

**Read in source, not run**

7. There is no soft-wrap flag, so copying wrapped text as one line and matching URLs across a wrap are not possible.
8. Links other than OSC 8 (URLs in plain text, `path:line:col`) are not written. Ctrl+click on a link only logs the URL.
9. cvt has a TODO for the Kitty keyboard protocol, CSI u and modifyOtherKeys.
10. Missing: block selection (the field exists but is unused), auto-scroll while dragging, Shift+click to extend a selection, dragging the scrollbar, configurable word separators.

**Not tested**

11. IME composition in the terminal.
12. Screen readers: xterm.js has an accessibility tree; this prototype has none.
13. HiDPI, Wayland, macOS and Windows; only X11 under Xvfb was run.
14. Any GPU.
15. Font settings and zoom, theme switching, cursor blink, the bell.

## Effort to parity

The Fyne spike estimated 3–5 person-months because it needed a new screen model and renderer. Here the prototype already is that model and renderer.

| Work | Estimate |
|---|---|
| Resize fix (rows go to scrollback), soft-wrap flag and reflow: by patching or forking cvt and ultraviolet, or writing our own screen layer | 2–3 weeks |
| Link detection: URLs, `path:line:col`, hover and open, porting Flint's provider | 1–2 weeks |
| The rest of selection | 1–1.5 weeks |
| Glyphs: ZWJ and emoji fallback, Nerd Font, braille and the remaining box drawing, blink, bell, cursor blink, font settings and zoom | 2–3 weeks |
| Integration with Flint's tabs, theme, RunView, settings and shortcuts | 2–3 weeks |
| IME and accessibility, if Gio can provide them | unknown; 1–3 weeks each |
| Tests (vttest and esctest conformance, benchmark scripts in CI), other platforms, GPU profiling | 3–4 weeks |

In total about **3–4 person-months**, with IME and accessibility still open. This assumes cvt keeps its API; if it doesn't, the screen layer is the part Flint would have to own.

## Top risks

1. Correct resizing and reflow live in a library Flint doesn't control.
2. IME and accessibility in the terminal depend on Gio and are untested.
3. There is no GPU number: frames cost 23–77 ms in software rendering, and typing p95 reached 21 ms.
4. cvt is new: v1.0.0 under a new module path, on a pseudo-version of `ultraviolet`.
5. Emoji sequences and Nerd Font glyphs, and the cost of drawing text as vector paths in a large window.

## How to rerun

```sh
go build -o term .
./bench-parse.sh        # T2 parser only, no window or pty (FILE=50 MB text file)
./bench.sh              # T2 through pty + window
./bench-ui.sh           # T2b: UI idle after seq 200000
./bench-lat.sh          # T5: injected keystrokes, 24 / 3000 / 20000 lines
./bench-latx.sh         # T5: real xdotool keystrokes (LINES_LIST="45 3000" to change)
./rss.sh "seq 1 2000000"
for d in drive drive2 drive3 drive4 drive5 drive6; do xvfb-run -a -s "-screen 0 1920x1080x24" bash $d.sh; done
./term -dump 'bash t3.sh'   # screen-model text dump
gofmt -l . && go vet ./...
```

- Every GUI step runs under `xvfb-run -a -s "-screen 0 1920x1080x24"`. The scripts set a default `XDG_RUNTIME_DIR`, and the timing scripts wrap each run in `flock $BENCH_LOCK`. Under Xvfb Gio picked X11 without being forced.
- The xterm.js baseline is [`spikes/fyne/terminal/node/bench.js`](https://github.com/flint-ide/flint/blob/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/terminal/node/bench.js); its numbers are in `bench-xterm*.txt` [next to it](https://github.com/flint-ide/flint/tree/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/terminal).
- Raw outputs: `bench-gio-parse.txt`, `bench-gio.txt`, `bench-gio-ui.txt`, `bench-gio-lat.txt`, `bench-gio-latx.txt`, `bench-gio-latx2.txt`.
- apt packages added for Gio: `libx11-xcb-dev libxkbcommon-x11-dev libgles2-mesa-dev libxkbcommon-dev libx11-dev libxfixes-dev`.
