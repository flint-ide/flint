# Baseline: Flint vs a Fyne shell vs a Gio shell of the same layout

The baseline agent could not write this file (its Write tool refused it). The coordinating session saved it from the agent's findings.

This is the Gio half of criteria B1–B3 in [../CRITERIA.md](../CRITERIA.md).

- **Environment:** Linux, 4 vCPU, no GPU, Xvfb 1920×1080×24 with Mesa llvmpipe, Go 1.27.4, Gio v0.10.3, `golang.org/x/exp/shiny` for Material icons.
- **Project:** Go 1.27.4 stdlib source, 12,054 files, 13,424 rows when fully expanded.
- **Method:** every run under the shared `flock`; numbers are median / worst. Definitions, Flint's numbers and Fyne's come from [the Fyne baseline report](https://github.com/flint-ide/flint/blob/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/baseline/REPORT.md), and the harnesses are copied from there (`scripts/run1.py`, `b1b2.sh`) and adapted. Flint's B1 and B2 were measured again here; its B3 numbers are reused.
- **Data:** raw data in `results/`, summaries in `results/summary.txt`.

## Results

| # | Criterion | Flint | Fyne shell | Gio shell | Verdict for Gio |
|---|---|---|---|---|---|
| B1 | Window mapped, ≥ 300×200 (soft) | 0.382 / 0.414 s, measured again (n=7; earlier 0.383 / 0.507) | 0.201 / 0.213 | **0.025 / 0.029** (window still empty); **first frame presented 0.147 / 0.163** | pass. By first painted frame: 2.6× faster than Flint, 1.4× faster than Fyne's mapped window |
| B2 | PSS of all processes after 30 s idle (soft) | 557 / 565 MiB (RSS 767 / 772), 8 processes (earlier 548 / 563) | 136 / 137 (RSS 177), 1 process | **107 / 108** (RSS 136 / 137), 1 process; 2 of 7 runs gave 89 | pass. 5.2× less than Flint, 1.3× less than Fyne |
| B3 | Wheel, 6 rows per step (hard) | rAF gap p95 65 / 67 ms | `HideSeparators`: paint p95 12.4 / 13.7, loop gap 19.6 / 20.2. Default Tree: 49 / 50 | **22 dp rows (Flint's height): frame cost p95 17.7 / 18.7**, gap 18.1 / 18.8, input to present 22.2 / 30.5. **39 dp rows (Fyne's): 14.3 / 16.0**, gap 17.5 / 17.6, input to present 14.9 / 17.9 | fails as written at 22 dp, borderline at 39 dp. 398 of 400 steps drawn |
| B3 | Sweep, 33.6 rows per step (hard) | rAF gap p95 122 / 136 ms | `HideSeparators`: paint 14.7 / 16.1, loop gap 24.3 / 25.7. Default Tree: loop gap 203 / 207 | **22 dp: 22.9 / 24.1**, gap 22.9 / 24.2, input to present 34.4 / 37.7. **39 dp: 17.6 / 18.4** | fails by 1.1× to 1.5×. No slowdown deep in the list |

What the Gio columns measure:

- **Frame cost:** from receiving `FrameEvent` to `e.Frame` returning (layout, GPU frame and `eglSwapBuffers`). Fyne's "paint" leaves out layout.
- **Frame gap:** the time between two `FrameEvent`s.
- **Input to present:** from the scroll step being requested to `e.Frame` returning for the frame that applied it. When steps are coalesced into one frame, each still counts.

### B3 detail (Gio, 5 runs, 400 steps every 16.7 ms, 1400×900 window)

Times are in ms, median of runs / worst run.

| Variant | Frames drawn (of 400 steps) | Cost p50 | Cost p95 | Cost max | Frames over 16 ms | `e.Frame` alone p95 | Layout p95 | Gap p95 | Input to present p50; p95 |
|---|---|---|---|---|---|---|---|---|---|
| wheel, 22 dp | 398 / 396 | 11.1 / 11.9 | **17.7 / 18.7** | 27.8 / 43.4 | 41 / 63 | 16.9 / 17.7 | 1.4 / 1.6 | 18.1 / 18.8 | 11.3 / 12.1; 22.2 / 30.5 |
| sweep, 22 dp | 386 / 380 | 14.1 / 14.5 | **22.9 / 24.1** | 34.9 / 45.1 | 127 / 153 | 18.7 / 19.3 | 5.5 / 5.7 | 22.9 / 24.2 | 15.4 / 16.9; 34.4 / 37.7 |
| wheel, 39.1 dp | 399 / 398 | 8.9 / 9.8 | **14.3 / 16.0** | 34 / 53.7 | 13 / 20 | 13.3 / 15.1 | 1.3 / 1.4 | 17.5 / 17.6 | 9.0 / 10.0; 14.9 / 17.9 |
| sweep, 39.1 dp | 399 / 393 | 10.9 / 11.2 | **17.6 / 18.4** | 31.7 / 145 | 35 / 40 | 14.5 / 15.2 | 4.4 / 4.5 | 17.9 / 18.9 | 11.1 / 11.4; 21.4 / 21.9 |
| **control:** 22 dp, redrawn at 60 Hz, no scrolling | 397 / 394 | 13.0 / 13.9 | **19.6 / 20.8** | 35.7 / 44.5 | 58 / 93 | 19.1 / 20.5 | 0.5 / 0.5 | 20.0 / 20.9 | 13.3 / 14.9; 27.2 / 29.6 |
| wheel, 22 dp, **700×450 window** | 400 / 400 | 4.3 / 4.5 | **6.8 / 7.5** | 18.8 / 26.2 | 1 / 2 | 6.3 / 7.1 | 0.7 / 0.7 | 17.4 / 17.5 | 4.5 / 4.7; 7.1 / 8.0 |
| control, 700×450 | 400 / 400 | 4.5 / 4.8 | **7.2 / 7.9** | 16.3 / 17.1 | 1 / 1 | 6.9 / 7.8 | 0.3 / 0.4 | 17.4 / 17.5 | 4.7 / 5.0; 7.4 / 8.4 |
| wheel, **real X events** (XTEST, 7 clicks per step = 6.4 rows, 22 dp) | 515 / 499 frames (input arrives in bursts) | 11.9 / 12.6 | **18.2 / 18.5** | 32.3 / 49.8 | 65 / 76 | 17.2 / 17.8 | 1.3 / 1.5 | 18.4 / 18.9 | not measured |

How to read it:

1. **The tree is not what makes the frame expensive.** The control (same tree, nothing moving) costs 13 ms p50 and 19.6 ms p95. Scrolling 6 rows per step adds almost nothing; a sweep adds layout time (p50 2.4 ms against 0.3). A window with a quarter of the pixels takes a third of the cost, and then everything passes with a factor of 2 to spare. The cost is llvmpipe filling about 1.26 Mpixel on every whole-window redraw. The ratios carry over to a GPU; the absolute values do not.
2. **Gio keeps its frame rate.** Frame gap p95 is 18 ms, against 65 ms for Flint and 49 ms for Fyne's default Tree (203 ms in a sweep). No workaround like Fyne's `HideSeparators` is needed.
3. **Row height matters.** With Flint's 22 px rows about 39 rows are visible; with Fyne's 39 dp rows, about 22. At Flint's height Gio misses 16 ms by 10 % (wheel) and 40 % (sweep). At Fyne's height the wheel case just reaches the bar (worst run 16.0).
4. **Real X wheel events cost the same frame time as programmatic scrolling** (18.2 against 17.7 ms p95), so the driver is representative.

## Method

### B1 and B2

`run1.py` works as in the Fyne report, with two additions:
- It passes `BASELINE_T0_NS`, the wall-clock time just before `Popen`.
- The shell prints `FIRSTFRAME <s>` once its first `e.Frame` returns.

Flint and Gio alternate: 1 warm-up and 7 measured runs each.

The default build uses only Gio's embedded Go fonts, as the Fyne shell does. A second series with system fonts (`-sysfonts`) gave: window mapped 0.043 / 0.064 s, first frame 0.167 / 0.207 s, PSS 109 / 110 MiB. A real IDE needs system fonts, so that line is the more honest one.

### Where a frame ends in Gio

From the `gioui.org/app` v0.10.3 source, on X11:

- `Window.Event()` runs the event loop on the calling goroutine.
- `FrameEvent.Frame(ops)` calls `x11Window.Frame`, then `Window.ProcessFrame(frame, nil)`, then `processFrame`, then `validateAndProcess` (in `window.go`).
- `validateAndProcess`:
  - locks the GL context;
  - calls `w.frame` (`gpu.Clear` and `gpu.Frame`, which renders the op list);
  - runs `w.queue.Frame` and `signal()` (a no-op here, because the acknowledgement channel is nil);
  - calls `w.ctx.Present()`, which is `eglSwapBuffers` (`egl_x11.go` embeds `internal/egl.Context`; `Present` is in `egl.go`).

All of this is synchronous, so **when `e.Frame` returns, the frame has been rendered and swapped**. Unlike the Fyne spike, no patch to the toolkit was needed. Wayland's `Frame` also passes a nil acknowledgement channel, but Wayland was not run.

The swap interval is 1 (`EnableVSync(true)`), but llvmpipe doesn't pace frames: gaps of 12 ms occur. Gio is immediate mode, so a frame is drawn only for an event, an `Invalidate` or an animation; an idle window draws nothing.

The shell records three times per frame:
- t0: `FrameEvent` received;
- t1: layout done;
- t2: `e.Frame` returned.

For each scroll step k, the driver goroutine records `req[k] = now`, stores k in an atomic and calls `w.Invalidate()`. The next frame applies the latest step by setting `list.Position` (`First` and `Offset`). Input to present for a step is `t2 - req[k]`, so a dropped frame shows up as latency.

### B3 driver

`baseline -scroll`:
- expands the whole tree first, outside the measured window;
- waits;
- then runs 400 steps, one every 16.7 ms.

A wheel step is 6 rows; a sweep is 400 steps across all 13,424 rows.

`scripts/b3.sh` runs 1 warm-up and 5 measured runs per variant, all under one hold of the lock. The real-input variant is `scripts/xwheel.py` with `-xinput`: XTEST button-5 events sent from a second process.

## The tree widget: how much code

Gio has no tree widget. `tree.go` is **146 lines without blanks or comments** (162 with them). It contains:

- lazy directory reads, folders first and sorted;
- a flat `[]*node` of the visible rows: opening a folder inserts its children after it, closing one drops the deeper rows;
- row layout: indent, chevron, icon, elided name, hover and selection colours, a `widget.Clickable` per row;
- `ExpandAll`;
- a `widget.List` / `layout.List` with a Material scrollbar, which lays out only the rows in the viewport.

About 60 of those lines are row UI and about 45 the model.

Not included: keyboard navigation, drag and drop, rename, multiple selection, accessibility semantics (`io/semantic`, see P1), variable row height, and refreshing on file system changes.

The whole shell is about 460 lines: `tree.go` 146, `ui.go` 228, `main.go` 83. The 182-line benchmark driver `bench.go` is extra. For comparison, the Fyne shell's `main.go` has 193 lines including its benchmark flags.

Other parts of the shell:
- **Splits:** fixed ratios (20 % and 75 %) that can't be dragged. A draggable split would be about 40–60 lines with `gesture.Drag`.
- **Editor:** a plain-text `widget.Editor` capped at 200 KB, as in the Fyne shell.
- **Tabs and the bottom panel:** plain `widget.Clickable`s.

## Binary and dependencies

| | Flint | Fyne shell | Gio shell |
|---|---|---|---|
| Binary | 32,771,272 B (of which 4.6 MiB is the embedded frontend) | 24,833,232 B | **10,761,848 B** (14.7 MB unstripped; 10,518,216 B with `-tags nowayland`) |
| Shared libraries (`ldd`) | 129 (9 NEEDED) | 13 (4 NEEDED) | **20**; 16 with `nowayland` (8 NEEDED) |
| Other processes | 2 WebKit processes, bwrap, xdg-dbus-proxy | none | none |

The Gio shell's 11 NEEDED libraries are libEGL, libwayland-egl, libwayland-client, libwayland-cursor, libxkbcommon, libxkbcommon-x11, libX11-xcb, libX11, libXcursor, libXfixes and libc.

Build packages for Gio: `libx11-xcb-dev libxkbcommon-x11-dev libegl1-mesa-dev libwayland-dev libxcursor-dev`, plus `libgles2-mesa-dev libvulkan-dev libffi-dev` as Gio's docs list (all installed with apt-get).

The `ldd` counts are not like for like: Gio links EGL, X11 and Wayland when it is built, while Fyne loads X11 at run time. The shell is UI only. Adding Flint's 21.9 MB headless backend, a Flint built on Gio would be nearer 30 MB, though that is a guess.

## Surprises

1. **"First window" means something different for Gio.** The window is mapped at about 25 ms, but it stays blank until the GL context exists and the first frame is drawn (0.147 s). So the three "first window" numbers measure three different things.
2. **Frame cost depends on pixels, not content.** The control with nothing moving costs 13 ms p50 at 1400×900 and 4.5 ms at 700×450. Gio redraws the whole window on any change, so the editor and the terminal share the same frame budget. With software rendering at this size, no whole-window redraw can meet p95 ≤ 16 ms.
3. **Gio's X11 backend scrolls twice per wheel click.** `app/os_x11.go` turns both the ButtonPress and the ButtonRelease of buttons 4 and 5 into 10 px `pointer.Scroll` events, so one real notch scrolls 20 px. The first real-input run (13 clicks per step) moved 4,727 rows instead of 2,363; it is kept in `results/b3/gio-xwheel22-13clicks.jsonl`. Whether this is already reported upstream was not checked. The final run uses 7 clicks per step.
4. **Input is hit-tested against the previous frame.** If layout changes state (opening a folder, selecting a tab), it has to call `gtx.Execute(op.InvalidateCmd{})`. Otherwise the next frame isn't drawn until another event arrives, and a quick second click lands on the stale layout. This showed up when a scripted double-click opened the wrong row. It is fixed in `tree.go` and `ui.go`, and the functional test (open a folder, open a file in a tab) passes.
5. The `libEGL warning: DRI3 ...` message is harmless. `XDG_RUNTIME_DIR` must be a valid 0700 directory, or Gio prints an error; the harness sets it.
6. Memory is bimodal: 107 MiB in five of the seven runs, 89 MiB in two.
7. The embedded fonts keep B1 and B2 low. System fonts add 17 ms and 2 MiB, and a real app needs them for fallback.
8. The measured binary predates the fix in item 4 and a comment edit; both affect only click handling. The size in the table is from the final source.

## How to rerun

```sh
# packages: libx11-xcb-dev libxkbcommon-x11-dev libegl1-mesa-dev libgles2-mesa-dev libwayland-dev libxcursor-dev libvulkan-dev libffi-dev xvfb x11-utils xdotool imagemagick
cd spikes/gio/baseline
go vet ./... && go build -trimpath -ldflags="-s -w" -o /tmp/gio-baseline .
scripts/b1b2.sh /tmp/flint /tmp/gio-baseline /tmp/b1b2.jsonl 7 /tmp/bench.lock
SKIP_FLINT=1 APPNAME=gio-sysfonts scripts/b1b2.sh x /tmp/gio-baseline /tmp/b1b2-sys.jsonl 7 /tmp/bench.lock -sysfonts
scripts/b3.sh /tmp/gio-baseline /tmp/b3out 5 /tmp/bench.lock
scripts/summarize.py /tmp/b1b2.jsonl /tmp/b3out
```

By hand: `baseline [-scroll [-rowsperstep 6|0|-1] [-steps 400] [-rowh 22] [-w 1400 -h 900]] [-xinput] [-sysfonts] [project]`. `-rowsperstep 0` is a sweep; a negative value is the no-scroll control.

`PROJ` selects the project. The default is `go env GOROOT` run inside the Flint repository, which is Go 1.27.4; elsewhere it resolves to 1.24.7.

## Verdict

**B1 and B2 (soft): pass, the best of the three.**
- The Gio shell maps a window in 25 ms and shows its first frame at 0.15 s; Flint takes 0.38 s.
- It uses 107 MiB PSS in one process, against 557 MiB across 8 for Flint and 136 MiB for Fyne.
- Its binary is 10 MB with 20 shared libraries.

These numbers are a floor, not a forecast: the shell has no editor engine, terminal or extension views.

**B3 (hard): fails as written, but not because of the tree.**
- At Flint's row height the p95 frame cost is 17.7 ms (wheel) and 22.9 ms (sweep); at Fyne's row height, 14.3 and 17.6 ms.
- A frame with nothing scrolling costs 19.6 ms p95, and a quarter-size window passes at about 7 ms. So on this machine the bar is set by llvmpipe's pixel fill rate.
- On the tree itself Gio beats both Fyne's `widget.Tree` and Flint. It doesn't slow down deep in the list and needs no workaround. It holds 60 Hz, with a p95 frame gap of 18 ms against 49–203 ms for Fyne's Tree and 65–122 ms for Flint.
- The virtualized tree took 146 lines.
- The frame cost on a real GPU decides B3, and it can't be measured here.

The cost of going with Gio shows in what is missing, not in these numbers:
- there are no tree, split, tab or menu widgets;
- keyboard behaviour and accessibility have to be written by hand;
- every change redraws the whole window.

The editor, terminal and platform reports cover those questions.
