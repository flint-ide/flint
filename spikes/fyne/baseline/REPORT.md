# Baseline: Flint (Wails, WebKitGTK) vs a Fyne shell of the same layout

Criteria B1 to B3 of [../CRITERIA.md](../CRITERIA.md). Linux container, 4 vCPU, no GPU, Xvfb 1920x1080x24 with Mesa llvmpipe (software GL for both), Go 1.27.4, Fyne v2.8.4, WebKitGTK 2.52.6, GTK 4.14.5. Project opened by both: the Go 1.27.4 standard library source, 12,054 files, 13,424 tree rows fully expanded. Every run is wrapped in `flock` on the shared benchmark lock; 1 warm-up run then at least 5 measured runs (7 for B1/B2); numbers are **median / worst**. Raw data: `results/`.

## Results

| # | Criterion (kind) | Flint today | Fyne shell | Verdict |
|---|---|---|---|---|
| B1 | Time to first window, mapped window of at least 300x200 (soft) | **0.383 s** / 0.507 s (n=7) | **0.201 s** / 0.213 s (n=7) | **pass** (Fyne 1.9x faster) |
| B2 | Memory after 30 s idle, all processes (soft) | **548 MiB** / 563 PSS (RSS 770 / 774), 8 processes | **136 MiB** / 137 PSS (RSS 177 / 177), 1 process | **pass** (Fyne 4.0x smaller) |
| B3 | 12k-entry sidebar tree scrolls at p95 <= 16 ms (**hard**) | see below: rAF gap p95 **65 ms** (6 rows/step) / **122 ms** (whole-list sweep) | see below: default `widget.Tree` fails; with `HideSeparators` paint p95 **12.4 / 13.7 ms** (6 rows/step) but whole-list sweep **14.7 / 16.1 ms**; flat `widget.List` **14.0 / 14.2 ms** and **21.7 / 22.7 ms** | **fail as stated**, marginal with workarounds; both fail the literal bar in this software-rendered setup, Flint by far more |

B2 detail (PSS in MiB, one Flint run): WebKitWebProcess 300, flint 228, WebKitNetworkProcess 20, bwrap and xdg-dbus-proxy 1 each. The Fyne shell is one process (136.6), most of it Mesa llvmpipe buffers and the Go runtime; with a real GPU both numbers would differ.

### B3 in detail (6 rows per step = "wheel", or 400 steps spread over the whole list = "sweep"; 400 steps, one every 16.7 ms)

Fyne, median / worst of 5 runs. "paint" is the cost of one repaint (paint of the whole canvas + SwapBuffers). "loop gap" is the time between two iterations of Fyne's main loop, which includes the scroll step's layout and the paint; it cannot go under 16.7 ms because the loop is driven by a 60 Hz ticker.

| Variant | paint p95 (ms) | paint max (ms) | paint > 16 ms | loop gap p95 (ms) | ms per scroll step (16.7 = keeping up) |
|---|---|---|---|---|---|
| `widget.Tree` default, wheel | 12.2 / 13.2 | 36 / 116 | 1.1 / 2.1 % | **49 / 50** | 36.7 / 39.4 |
| `widget.Tree` default, sweep | 14.9 / 15.4 | 30 / 51 | 3.4 / 4.6 % | **203 / 207** | **129 / 131** |
| `widget.Tree` + `HideSeparators`, wheel | 12.4 / 13.7 | 21 / 30 | 1.6 / 2.1 % | 19.6 / 20.2 | 16.7 / 16.7 |
| `widget.Tree` + `HideSeparators`, sweep | 14.7 / 16.1 | 31 / 41 | 2.9 / 5.3 % | 24.3 / 25.7 | 16.9 / 17.7 |
| flat `widget.List`, wheel | 14.0 / 14.2 | 24 / 26 | 1.3 / 2.3 % | 17.6 / 17.7 | 16.7 / 16.7 |
| flat `widget.List`, sweep | **21.7 / 22.7** | 36 / 80 | 29 / 34 % | 25.4 / 26.2 | 16.7 / 16.7 |

Flint (WebKitGTK, its own `FileTree`: virtualized, 22 px rows, 30 rows overscan, 13,424 rows fully expanded by clicking every folder), median / worst of 5 runs, gaps between `requestAnimationFrame` callbacks while `scrollTop` is set every 16.7 ms:

| Variant | rAF gap p50 (ms) | rAF gap p95 (ms) | frames per second |
|---|---|---|---|
| wheel (132 px = 6 rows per step) | 47 / 49 | **65 / 67** | 20.8 / 20.4 |
| sweep (737 px = 33.5 rows per step) | 93 / 94 | **122 / 136** | 11.7 / 11.5 |
| idle page, no scrolling (control) | 17 / 17 | 35 / 41 | |

Reading: in software rendering Flint scrolls its tree at 12 to 21 frames per second; a Fyne list or a Tree without separators keeps the 60 Hz loop (one dropped tick at p95) and a repaint costs 12 to 15 ms. So Fyne is ahead of Flint here, but neither meets "p95 <= 16 ms" as a frame interval, and Fyne meets it as a paint cost only in the wheel case. B3 is a hard criterion: it **fails as written**; the honest statement is "Fyne's tree needs the `HideSeparators` workaround and a custom virtualized view if sweeps must stay under 16 ms". With a GPU both would be faster; the ratio is what carries over, not the absolute values.

The two metrics are not the same quantity: a Fyne "paint" excludes layout, "loop gap" includes it; a WebKit rAF gap is how often the page gets to run a frame (before painting), so it includes script, style, layout and, because WebKit throttles to what it can present, partly the compositing. They are the closest each side gives without patching the engine.

## Methods

**Window detection (B1).** `scripts/run1.py` starts a private Xvfb (no window manager), launches the program, and polls the X server's top-level windows every ~2 ms through libX11 (ctypes, no subprocesses) until one is `IsViewable` and at least 300x200. B1 is the time from `Popen` to then. Like `docs/BENCHMARK.md`, this is when the window appears, not when the content is loaded: Flint's window shows its skeleton (title bar, activity bar, sidebar placeholders) until React has rendered.

**Memory (B2).** 30 s after the window appeared: **PSS** (`Pss` of `/proc/<pid>/smaps_rollup`, so shared libraries and the shared WebKit pages are split fairly between processes) summed over the whole process tree of the program, plus any `WebKit*` process not in the tree. RSS is reported next to it; summing RSS counts shared pages several times. The WebKit processes are children of Flint on Linux (not XPC services as on macOS), so the tree covers them; `dbus-daemon` that Flint starts through `dbus-launch` is not counted (not a child, a few MiB), nor is Xvfb. Flint is started with a fresh `FLINT_CONFIG_DIR` whose `state.json` is `{"toolCheckShown": true}` (what `cmd/bench` writes), on `<GOROOT>/src`, and Flint and Fyne runs alternate.

**Frames in Fyne 2.8 (B3).** `internal/driver/glfw/loop.go`: one loop on the main thread woken by `time.NewTicker(time.Second/60)`; each tick runs `pollEvents`, `animation.TickAnimations`, then `drawSingleFrame`, which for each window whose canvas is dirty calls `repaintWindow` (`EnsureMinSize`, `FreeDirtyTextures`, `canvas.paint`, `view.SwapBuffers`). Nothing public is called after a paint. Two signals are used:
1. *Loop gap* (unmodified Fyne): a never-ending `fyne.Animation` whose callback runs once per loop iteration; the gap between two callbacks is the previous iteration's duration, scroll-step layout and paint included, floored at 16.7 ms by the ticker.
2. *Paint cost* (patched copy): `scripts/fyne-framelog.patch` and `scripts/framelog_spike.go.txt` (copied into `internal/driver/glfw/`) time `repaintWindow`'s paint and `SwapBuffers` and write `start_ns duration_us` per repaint to `$FYNE_FRAMELOG`. The shell is built against the patched copy with `go build -modfile=<copy of go.mod with a replace directive>`, so `go.mod` here stays clean. `SwapBuffers` on llvmpipe/GLX does copy the frame to the X server, so it is a fair "frame done" point.

Scrolling: `baseline -scroll` expands every branch (`OpenAllBranches`), then calls `ScrollToOffset` (inside `fyne.DoAndWait`) every 16.7 ms. Only the scroll window is analysed.

**Flint's tree (B3).** Flint's own tree, in the same conditions, was driven by a probe: `scripts/flint-b3.js` is put into the *scratch copy* of the built frontend (`dist/`, loaded by an extra `<script>` in `index.html`), and a 30-line wrapper around the asset handler (`scripts/flint-b3-probe.go.txt`, added to the scratch copy's `main.go`) gives it a config and takes its result; the probe expands every folder by clicking it (~3 minutes, not measured, outside the lock), then sets `.tree`'s `scrollTop` every 16.7 ms while recording `requestAnimationFrame` timestamps. Flint's source under `/home/user/flint` is untouched; the probe build is a different binary from the one measured for B1/B2. The five measured repetitions of a variant share one Flint process (the first is a warm-up).

## Binary size and dependencies

| | Flint (`-tags production -trimpath -ldflags "-w -s"`) | Fyne shell (`-trimpath -ldflags "-s -w"`) |
|---|---|---|
| Binary | 32,771,272 B (31.3 MiB), with 4.6 MiB of embedded frontend | 24,833,232 B (23.7 MiB) |
| Shared libraries, `ldd` (resolved) | 129 (9 `NEEDED`: libwebkitgtk-6.0, libgtk-4, libjavascriptcoregtk-6.0, libsoup-3.0, glib, gio, gobject, libX11, libc) | 13 (4 `NEEDED`: libGL, libwayland-client, libm, libc; X11 is loaded at run time) |
| Other processes at run time | WebKitWebProcess, WebKitNetworkProcess, bwrap, xdg-dbus-proxy | none |

Not like for like: the shell is UI only, Flint's size includes its whole backend (LSP, git, agents, terminals, database, extensions). Flint's backend alone, the headless build (`CGO_ENABLED=0 -tags server,headless`), is 21,946,528 B (20.9 MiB), so a Fyne-based Flint would be roughly that plus the Fyne UI, i.e. nearer 40 MiB than 24 MiB (the sum, 46.8 MB, is an upper bound; the Go runtime and stdlib overlap). The Fyne shell was measured with the binary built before the `-list`, `-nosep` and `-maxsteps` flags were added (same layout code, 4 KB smaller than the final source).

## Build notes

**Flint on Linux** needed no source tweak. Packages: `libgtk-4-dev libwebkitgtk-6.0-dev libx11-dev build-essential pkg-config` (Ubuntu 24.04), plus `x11-utils` and **`dbus-x11`** for running. The build is `cd frontend && npm ci --ignore-scripts && go run ../cmd/webbuild --typecheck`, then `go build -tags production -trimpath -ldflags="-w -s -X main.version=dev"` (the `wails3` CLI is not needed for that: the bindings are committed; installing it was unnecessary). Built from a copy in the scratch directory. Cold build 57 s on 4 vCPU.

## Surprises

1. **Fyne's `widget.Tree` gets slower the further down you scroll.** `treeContentRenderer.layout` counts a separator for every row it walks past and allocates separator objects up to that index (`r.separators` only grows; unused ones are hidden, not dropped), and `Refresh` then refreshes all of them. Each `canvas.Refresh` calls `async.EnsureMain`, which finds the goroutine id with `runtime.Stack`. A CPU profile of a sweep (120 steps over the list) is 64 % `runtime.Stack` called from `Tree`'s refresh, about half of it through `separatorRenderer.Refresh`. At 13k rows one scroll step costs 129 ms instead of 17 ms. `Tree.HideSeparators = true` removes it (`-nosep`). A real file tree would also want to avoid `OpenAllBranches`; this test does it because the criterion asks for the expanded 12k.
2. A paint at 1400x900 in llvmpipe costs 9 to 10 ms even for an idle-looking scroll, so a 16 ms budget leaves little room for anything else (syntax highlighting of a visible editor, a terminal) in this environment.
3. Flint on Linux aborts at start without `dbus-launch` ("failed to initialize single instance manager"), and prints "Failed to connect to system bus" warnings (harmless).
4. `go env GOROOT` depends on the directory: in the Flint repository (`go 1.27.4`) it is the downloaded 1.27.4 toolchain (12,054 files), elsewhere the machine's 1.24.7 (10,703 files). A first B1/B2 attempt ran with the 1.24.7 tree because of that; it was discarded and everything here uses 1.27.4. `scripts/b1b2.sh` resolves it from the Flint repository.
5. Another agent's wrapper cooperating on the same lock made each locked run wait up to 15 minutes; the B3 drivers therefore hold the lock once per variant (warm-up and all measured runs together).
6. Fyne's first window is the layout with empty content; Flint's is a skeleton. Neither number includes content readiness; Flint then needs another moment for React and the project's file list.

## How to rerun

```sh
# system packages (Ubuntu 24.04): libgtk-4-dev libwebkitgtk-6.0-dev libx11-dev x11-utils dbus-x11 xvfb build-essential pkg-config
cd spikes/fyne/baseline
go vet ./... && go build -trimpath -ldflags="-s -w" -o /tmp/baseline .

# Flint: build as in "Build notes" into a scratch copy of the repository -> /tmp/flint
# B1/B2: 1 warm-up + 7 runs each, alternating, every run under the lock
scripts/b1b2.sh /tmp/flint /tmp/baseline /tmp/b1b2.jsonl 7 /tmp/bench.lock

# B3 Fyne: copy $(go env GOMODCACHE)/fyne.io/fyne/v2@v2.8.4 to /tmp/fyne, `patch -p1` scripts/fyne-framelog.patch,
# add scripts/framelog_spike.go.txt as internal/driver/glfw/framelog_spike.go, then
cp go.mod /tmp/bl.mod; cp go.sum /tmp/bl.sum; echo 'replace fyne.io/fyne/v2 => /tmp/fyne' >> /tmp/bl.mod
go build -modfile=/tmp/bl.mod -trimpath -ldflags="-s -w" -o /tmp/baseline-frames .
# B3 Flint: in the scratch copy add the probe (REPORT "Flint's tree"), build it as /tmp/flint-b3, then
SKIP_FLINT= scripts/b3.sh /tmp/baseline-frames /tmp/flint-b3 /tmp/b3out 5 /tmp/bench.lock
scripts/summarize.py /tmp/b1b2.jsonl /tmp/b3out
```

`BASELINE_CPUPROFILE=<file>` writes a CPU profile of the scroll phase. Run the shell by hand with `baseline [-list] [-nosep] [project]`.

## Verdict

On startup and memory the Fyne shell is clearly ahead of Flint on Linux in this environment: first window 0.20 s against 0.38 s, 136 MiB against 548 MiB PSS across all processes (WebKit's two helpers are over half of Flint's), 13 shared libraries against 129, and a single process; B1 and B2 pass, with the caveat that the shell has no editor, terminal, agents or extension views, so its memory is a floor, not a forecast, and a Fyne-based Flint would be about 40 MiB of binary rather than 24. B3, the hard one, does not pass as written: the stock `widget.Tree` collapses on a 12k tree (129 ms per scroll step in a sweep, from a separator-handling flaw in Fyne), and even with `HideSeparators` or a flat list a repaint takes 12 to 15 ms in wheel scrolling and 15 to 22 ms in a sweep, so p95 <= 16 ms is borderline at best here; Flint's own tree, which is virtualized and also uses 22 px rows, does worse in the same conditions (12 to 21 frames per second). So the baseline does not by itself rule Fyne out on the file tree, but it shows the tree must be a custom virtualized widget rather than `widget.Tree`, and that the frame budget is tight for the editor and terminal views on top.
