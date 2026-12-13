# Gio phase 0b: test kit for real machines

[../VERDICT.md](../VERDICT.md) leaves two questions open. Both need real hardware, so this kit is meant to be run by the maintainer on their own machines (macOS, Windows, a Linux Wayland desktop, and any machine with a real GPU, one of them on a HiDPI display):

1. **IME.** Does composition work with the spike's editor on real macOS (Japanese Kotoeri, Chinese Pinyin), Windows (Microsoft Japanese IME, Microsoft Pinyin) and Wayland (GNOME or KDE, IBus or Fcitx5, text-input-v3), and what breaks? Gio is a no-go if composition can't be made to work there with patches to Gio of a size Flint can maintain. The tool is an in-app test screen: [IME-TEST.md](IME-TEST.md).
2. **Frame times on a real GPU at 1× and 2×.** The editor (own glyph cache and stock text), the terminal under bulk output, the 12k-row file tree. All timings so far came from Mesa llvmpipe, without a GPU. The tool is a run script that builds, benchmarks and summarizes: `run.sh` (macOS, Linux) and `run.ps1` (Windows).

Criteria are the Fyne spike's ([../../fyne/CRITERIA.md](../../fyne/CRITERIA.md)): E2, E3, E5, E6, T2 and B3, now on a GPU.

## What is here

| File | What it is |
|---|---|
| `README.md` | this file |
| `IME-TEST.md` | what to type for each input method, what a pass looks like, what to send back |
| `run.sh`, `run.ps1` | build the three prototypes, run the GPU benchmarks at 1× and 2×, collect results and machine data in one folder, print a summary, pack a `.tar.gz` / `.zip` |
| `tools/summarize/` | the summary and the pass/fail check (Go, standard library only) |
| `../editor` | the editor prototype. New in 0b: `imetest` (the IME test screen), `bench -mode flow`, scale support, `-w`/`-h` |
| `../terminal` | the terminal prototype. New in 0b: `-synth` (built-in byte source, no shell), scale support |
| `../baseline` | the file tree shell. New in 0b: scale support, frame cost up to the present marker |

## 1. Install

All three: **Go 1.27.4 or newer** from go.dev (older Go downloads the right toolchain by itself when the first `go build` runs; that and the modules need internet once). Git.

**macOS**: Xcode Command Line Tools (`xcode-select --install`); Gio needs cgo there (Metal, Cocoa). Nothing else. Optional: `brew install coreutils` (gives `timeout`; without it runs are simply not time-limited). Apple Silicon or Intel.

**Windows**: nothing but Go. Gio on Windows is pure Go (Direct3D 11); the script builds with `CGO_ENABLED=0`, so no C compiler is needed. Windows PowerShell 5.1 (built in) or PowerShell 7.

**Linux** (Wayland or X11): a C compiler, `pkg-config` and Gio's packages.

```sh
# Debian / Ubuntu
sudo apt install gcc pkg-config libwayland-dev libx11-dev libx11-xcb-dev libxkbcommon-dev libxkbcommon-x11-dev \
  libegl1-mesa-dev libgles2-mesa-dev libffi-dev libxcursor-dev libxfixes-dev libvulkan-dev libxtst-dev
sudo apt install mesa-utils mesa-utils-extra vulkan-tools imagemagick     # optional: machine data (glxinfo, eglinfo, vulkaninfo); blank-row check on X11
# Fedora
sudo dnf install gcc pkgconf-pkg-config wayland-devel libX11-devel libxkbcommon-x11-devel mesa-libEGL-devel \
  mesa-libGLES-devel libffi-devel libXcursor-devel libXfixes-devel vulkan-headers libXtst-devel
```

`libxtst-dev` is only for the editor's X11 input injection (benchmarks of real X events, not needed on Wayland). For the IME test on Linux see [IME-TEST.md](IME-TEST.md) (input-method engines). Check that the machine really renders on the GPU (`eglinfo -B | grep -i renderer` must not say llvmpipe); on a hybrid-graphics laptop start the script with the discrete GPU selected (`DRI_PRIME=1 ./run.sh` or `__NV_PRIME_RENDER_OFFLOAD=1 __GLX_VENDOR_LIBRARY_NAME=nvidia ./run.sh`). Gio tries **Vulkan first** on Linux when a Vulkan driver exists and falls back to EGL; `TAGS=novulkan ./run.sh` forces EGL. Run both if you can and keep the two result folders.

Get the repository and nothing else is needed: `git clone https://github.com/flint-ide/flint` (the spike is in `spikes/gio`; the three prototypes and the kit are separate Go modules).

## 2. Setting up the machine

- Plug a laptop into the mains, choose the high-performance power plan or mode, close other applications, turn off the screen saver (the scripts keep the display awake: `caffeinate` on macOS, `SetThreadExecutionState` on Windows).
- Leave the windows the benchmarks open **visible and in front** (no minimizing, no other window on top, no screen locking) and do not touch the mouse or keyboard over them. A hidden window can be throttled by the OS.
- The run opens many windows one after another. That is expected.

## 3. IME (question 1)

Follow [IME-TEST.md](IME-TEST.md): build the editor, run `editor imetest`, type the script for each input method, send back the log files and screenshots. About 15 minutes per input method. The program shows the steps itself.

Smoke-tested here (Linux X11, Xvfb, IBus with ibus-hangul, unpatched Gio): the screen starts, logs every event with a timestamp, shows the composition and caret rectangles, and reproduces the two IBus bugs of the spike (key codes wrong without the one-line patch; the first preedit is dropped). It has never run on macOS, Windows or Wayland: if the screen itself misbehaves there, that is a bug in the kit; say so.

## 4. Benchmarks (question 2)

```sh
# macOS, Linux
cd spikes/gio/phase0b
QUICK=1 ./run.sh        # a few minutes: checks that everything builds and runs, and what scale the display has
./run.sh                # the full run, 5 runs per configuration, 1× and 2×: about 30-60 minutes per scale on a fast machine
```

```powershell
# Windows
cd spikes\gio\phase0b
powershell -ExecutionPolicy Bypass -File .\run.ps1 -Quick
powershell -ExecutionPolicy Bypass -File .\run.ps1
```

The script: builds the editor, terminal and baseline and the summary tool into `results\<host>-<date>\bin`; generates the 50,000-line test file (and on macOS and Linux a 50 MB text file); writes `machine.txt` (OS version, CPU, GPU, drivers, displays, the display scale, the power plan; on Linux the Gio backend and Vulkan/EGL data); asks Gio for the display's scale; runs everything at each scale in `SCALES` (1 and 2); prints a summary in the format of the spike's reports and packs the result folder.

What is measured, per scale (`<scale>x-native` or `<scale>x-emulated` folders):

| Program | Runs | Same as |
|---|---|---|
| editor `bench`, text drawn with the **own glyph cache** (`atlas`) and with **Gio's stock text** (`groups`): `open`, `type-end`, `type-mid`, `cursors` (100 cursors), `scroll-wheel`, `scroll-page`, `scroll-jump`, `flow` | 5 each | `../editor/bench/all.sh` |
| terminal under bulk output: `seq 1 2000000` and `cat` of 50 MB through a pty (macOS, Linux), and the same through the built-in byte source `-synth` (every OS) | 5 each | `../terminal/bench.sh` |
| baseline file tree, 13k rows: `wheel22` (6 rows per step), `sweep22`, `wheel39`, `control22` (nothing scrolling) | warm-up + 5 each | `../baseline/scripts/b3.sh` |

### The scale: how to get 1× and 2×

**Gio has no environment variable or flag for the scale.** It reads the system's, when it creates the window:

| Platform | Where Gio reads it | How to set it |
|---|---|---|
| Windows | `GetDpiForWindow` / 96, per monitor (`app/os_windows.go`, `configForDPI`) | Settings, System, Display, Scale: 100% for 1×, 200% for 2×. 125% and 150% work too (fractional) |
| macOS | `backingScaleFactor` of the window (`app/os_macos.go`) | A Retina display is always 2×. 1× only on a non-Retina external display |
| Linux X11 | `Xft.dpi` from the X resources / 96 (`app/os_x11.go`, `x11DetectUIScale`) | `echo "Xft.dpi: 192" \| xrdb -merge` (2×), `96` (1×), before starting the program. `SCALE_METHOD=xrdb ./run.sh` does this for you |
| Linux Wayland | the compositor's **integer** output scale, times GNOME's `text-scaling-factor` (`app/os_wayland.go`, `gio_onOutputScale`, `detectUIScale`) | GNOME: Settings, Displays, Scale 100% / 200%; KDE: `kscreen-doctor output.<name>.scale.2`. Fractional scaling is rounded up by the compositor and Gio draws at the integer scale |

The script measures what the display has. For a scale the display does not have it **emulates**: `SPIKE_UISCALE=<n>` multiplies the window size and the font (editor, terminal) or every dp and sp (baseline) by *n*, so a 1× display draws the pixel count and glyph count of a 2× one. This is what the prototypes do natively too: the editor's font and metrics now follow Gio's px-per-dp (`Editor.SetScale`), the terminal and baseline size their font and rows in dp. Emulation gets the workload right but not the OS side (the compositor or Metal/DWM scaling path, the texture size of the swap chain on a Retina display), so **a real 2× run is preferred: the second run, set the OS to the other scale and run again** (results go in different folders, nothing is overwritten). The summary says `native` or `emulated` for each; `NOTE` in `meta.txt` says why.

Windows is `run.ps1 -NoEmulation` to measure only the scale Windows is at. Linux `SCALE_METHOD=none` does the same. Gio's own px-per-dp is in every result (`px_per_dp` in the editor and terminal output, `platform` in the baseline's JSON).

Window sizes (dp, the same at every scale, so 2× draws four times the pixels): editor 1440×900, terminal 1200×700 (141×40 cells), baseline 1400×900. `WIN_W`, `WIN_H` and so on change them; `FULLHD=1` (`-FullHD`) also runs the editor at 1920×1080 dp, the window of the spike's software numbers (4K at 2×). The summary prints the window in megapixels.

### How frame times are measured, and what they are worth per OS

Read this before comparing numbers across machines. The editor report says Gio acknowledges the frame before presenting it on macOS and Windows (`app/window.go:132-207`, `app/os.go:259-263`), so `e.Frame` returning does not mean "on the glass" there. What the kit measures, and what each number contains:

| Number | Definition | X11/Wayland, EGL | Windows (D3D11) | macOS (Metal) |
|---|---|---|---|---|
| `layout` | the widget builds its ops | exact | exact | exact |
| `frame` | `e.Frame` returns: GPU commands issued | includes `eglSwapBuffers` | **excludes** `Present` | **excludes** `presentDrawable` |
| `present` | a no-op `Window.Run` posted after `e.Frame` returns once the platform thread has done the present call (`frameRec.Present`) | about 0 | `Present(1, 0)` returned: can include a wait for vsync | the call returned; **the GPU may still be running** |
| `latency` | input posted (or a real key) until the `present` marker | keystroke to presented frame | the same, plus up to one refresh of vsync wait | **CPU side only**: layout, command encoding, present call |
| `gap` (`bench -mode flow`) | start of one frame to the start of the next, with each scroll step posted as soon as the previous frame was presented, no sleeps | frame rate the loop sustains | pacing of the swap chain: equals the refresh interval while the GPU keeps up, grows when it does not | the drawable pool blocks when the GPU is behind, so a slow GPU shows up as a larger gap |

Therefore:

- **Linux with EGL**: `latency` is the keystroke-to-presented time as in the spike. With the **Vulkan** backend (the default when a Vulkan driver is installed) `vkQueuePresent` can return early: treat `latency` like macOS and read `gap`.
- **Windows**: `latency` can be inflated by up to one refresh interval by the vsync wait, so a p95 of 16.7 ms at 60 Hz may be an idle GPU waiting. Use `gap` from `flow` (≤ 20 ms p95 at 60 Hz means no missed vblank) and the CPU-side `layout` and `frame`.
- **macOS**: `latency` and `frame` understate the real time because the GPU work is not included. `flow` is the honest measure of throughput: if its gap stays at the refresh interval, the GPU keeps up with the editor. A GPU that is behind by a frame or two is not visible in `latency`. Apple's Metal HUD (`MTL_HUD_ENABLED=1 ./editor ...`) gives an independent frame time.
- The criteria use p95 frame time ≤ 16 ms. The number that decides pass or fail for each criterion is marked below. When the numbers of one machine disagree (small `latency`, large `gap`), the `gap` wins.
- Real OS key and wheel events (`xtype`, `xscroll`, XTest) exist only on X11. On macOS and Windows the in-process modes post the events the same way as the spike's `type` and `scroll`: the OS's own input path is **not** in those numbers (a few ms more). The IME test screen's FRAME lines are the only real-key timing there.
- E3 also asks for **no blank rows while scrolling**. The editor checks it by screenshot of the X root window, which only works without a window manager, so `run.sh` turns it on only with `HEADLESS=1` (Xvfb) and sets `SPIKE_BLANKCHECK=0` otherwise (`blank_rows` -1 = not measured). On a real desktop, and on macOS and Windows, check it by hand: `editor run -file big.go`, drag the scroll position and use the wheel and PageDown quickly for a minute, look for rows that stay empty, and note it.

`SPIKE_DRAW` (`atlas`, `groups`) selects the text path as in the spike: `atlas` is the 220-line glyph cache (main font only, grayscale, no hinting), `groups` is Gio's stock text.

## 5. Pass / fail for 0b

Derived from the Fyne spike's criteria, now measured on a GPU. All limits are p95, median of the runs (the summary also prints the worst run); "scale" means each of the two scales, native if you could set it. A hard criterion that fails on a GPU is still a fail; the 2× rows are the HiDPI question the verdict could not answer.

| # | Criterion | Measured by | Pass | Kind |
|---|---|---|---|---|
| E2 | Typing p95 ≤ 16 ms in a 50,000-line file, end and middle | editor `type-end`, `type-mid`, `atlas`; on X11 also `xtype-mid` with `REAL_INPUT=1` | p95 `latency` ≤ 16 ms at each scale. (Windows and macOS: see the table above; `gap` of `flow` ≤ 20 ms as a second check) | hard |
| E3 | Scrolling p95 ≤ 16 ms, no blank rows | editor `scroll-wheel`, `scroll-page`, `scroll-jump`, `atlas`; blank rows by screenshot (X11) or by eye | p95 `latency` ≤ 16 ms, no blank rows. The spike had the jump case borderline (19.6 worst) | hard |
| E5 | 100 cursors typing p95 ≤ 16 ms | editor `cursors`, `atlas` | p95 `latency` ≤ 16 ms | soft |
| E6 | IME composition at the caret | `editor imetest`, [IME-TEST.md](IME-TEST.md) | on each of macOS (Japanese, Chinese), Windows (Japanese, Chinese; with and without the previous-version setting), Wayland: preedit visible at the caret, candidate window next to the caret, commit inserts exactly the chosen text, no lost first character, Escape cancels; anything that fails is understood well enough to say how big the patch to Gio would be. **No composition events at all on a platform, or a fault that needs more than a small, maintainable patch, is a no-go for Gio** | hard |
| T2 | Terminal throughput within 2× of xterm.js | terminal `seq 1 2000000` and `cat` of 50 MB, through the pty (macOS, Linux) and `-synth` (every OS): `UI idle` | `UI idle` ≤ **3.9 s** (seq) and ≤ **7.4 s** (50 MB): twice the xterm.js parse times of the spike's machine (1.97 s, 3.70 s), which is a slower machine than yours; if you are within 1.5× of a limit, time xterm.js (Flint's terminal) on the same machine before deciding. The UI must never freeze: `max frame gap` ≤ 250 ms (informational). The p50 and p95 frame time under flood are reported, not judged | hard |
| B3 | 12k-row tree p95 ≤ 16 ms | baseline `wheel22` and `sweep22` (Flint's 22 dp rows), `frame_cost_presented_ms` | p95 ≤ 16 ms at each scale. `control22` (nothing scrolling) shows the cost of a plain whole-window redraw at that size, informational | hard |

Also reported, not judged: `groups` (stock text) numbers for E2, E3 and E5 (the spike's stock text failed at 39-73 ms on llvmpipe; a GPU may change that, and if it does the glyph cache is not needed for performance, only for Flint's text quality), `flow` gaps, `open` (E1, cold 21 ms with the glyph cache in the spike), RSS (`rss_mb`).

How to read the result:

- **Everything passes at both scales and E6 passes (or fails only in ways a small patch fixes)**: Gio stays a candidate; the migration decision rests on the cost.
- **IME fails in a way that needs more than a maintainable patch on any of the three platforms**: Gio is a no-go (VERDICT.md).
- **Timing passes at 1× and fails at 2×**: say by how much, and whether `layout` or `frame` or `gap` grows. HiDPI work (one shared glyph atlas at physical pixel size, which the spike's cache does not have) might fix it, but that is a finding, not a pass.
- **Timing fails on a real GPU**: VERDICT.md's caveat that the software numbers were pessimistic is gone; report it.

## 6. What to send back

One message per machine, with:

1. The result archive: `results\<host>-<date>.tar.gz` (macOS, Linux) or `.zip` (Windows). It holds `machine.txt`, `summary.txt`, every raw log and `run.log`, not the binaries. Also the summary text if the archive is too big to send.
2. The IME logs (`ime-log-*.txt`, one per input method and setting) and the screenshots listed in [IME-TEST.md](IME-TEST.md), with a few lines on OS, input method and version, desktop (GNOME/KDE), IBus/Fcitx5 version.
3. Anything odd in words: a scale that was not what you set (compare `px_per_dp` in the summary with the setting), a window that was clamped to the screen (the summary prints the window in px), flicker or tearing, blank rows, a crash, a machine that went to sleep, a hybrid-graphics machine and which GPU ran it.
4. If you ran several machines or configurations (macOS Retina, a 1× external monitor, Windows at 100% and 200%, Linux Vulkan and `TAGS=novulkan`), keep each in its own `OUT` folder and name them in the message.

## What this kit changes in the prototypes

Edits are small and keep their Linux behavior; `go vet` is clean on Linux and `GOOS=windows`.

- **Portability, no behavior change on Linux.** The editor's X11 input injection (`xtest_linux.go`) and the `LD_PRELOAD` swap timer (`swapns_linux.go`) were already Linux files; macOS and Windows now get stubs (`xtest_other.go`, `swapns_other.go`: "not measured"). `/proc` reading (`rss`) and ImageMagick screenshots (`grab`) moved out of `main.go` into per-OS files (Linux as before, `ps` on macOS, `GetProcessMemoryInfo` on Windows, no screenshot outside X11). The terminal's pty (`creack/pty`) moved into `pty_unix.go`; `pty_windows.go` reports that there is no ConPTY, on purpose: a ConPTY layer would test the Windows pipe, not Gio, and Flint's own terminal already has a ConPTY backend that does not change with the toolkit. On Windows the terminal is driven by `-synth` (`synth.go`: `seq:N`, `dense:MB`, `file:PATH`), which also runs on macOS and Linux. The baseline needed nothing.
- **Scale.** `SPIKE_UISCALE` in all three; the editor's font, line height and padding follow Gio's px-per-dp (`Editor.SetScale`); the terminal and baseline size their font in dp. At scale 1 the result is identical to before.
- **Timing.** A present marker (`Window.Run` after `e.Frame`) in the editor's measure mode (it was already there), in the terminal's `-bench` and in the baseline's `-scroll`; `frame_ms` of the terminal and `input_to_present_ms` of the baseline now include it (about 0.01 ms on X11). New: editor `bench -mode flow`, `bench -w -h`, a `gap` field, `PLATFORM` line of the terminal, `frame_cost_presented_ms` and `platform` in the baseline's JSON.
- **IME test screen**: `editor imetest` (`imetest.go`), with hooks in `editor.go` and `ime.go` (`IMELog`, `KeyHook`, `DebugIME`; unused outside the test screen).
- **Cross-compiling**: `GOOS=windows CGO_ENABLED=0 go vet ./...` and `go build` pass for all three. A darwin cgo build cannot link outside macOS; the darwin sources of the three prototypes were type-checked with `go/types` against the Linux build of Gio (the editor's, terminal's and baseline's own files; the darwin-only files are `rss_darwin.go` and `xtest_other.go`) but never compiled with Gio's Objective-C layer, so the first `go build` on a Mac is the real test.

## Known limits of the kit (nothing here ran on macOS, Windows, Wayland or a GPU)

- The macOS and Windows paths were cross-compiled or type-checked only. The PowerShell script was not run at all (no PowerShell here). If a script fails, the first lines of `run.log` and `build.log` say where; the benchmarks can also be run by hand: `editor bench -mode scroll -step wheel -n 300 -file big.go -w 1440 -h 900` (`SPIKE_DRAW=atlas`), `terminal -synth seq:2000000`, `baseline -scroll -rowsperstep 6 -rowh 22 "<GOROOT>/src"`.
- The macOS and Windows font lists (`Apple Color Emoji, PingFang SC, Hiragino Sans`; `Segoe UI Emoji, Microsoft YaHei, Yu Gothic`) are guesses; `SPIKE_FONT` overrides them. The glyph cache covers only the main font, and at 2× it renders at the physical size (no hinting, grayscale): glyph quality at 2× is not judged by this kit.
- The terminal's pty benchmark needs `bash`, `seq` and `cat` (present on macOS and Linux). Shrinking the window loses lines (a known terminal fault, not part of 0b).
- Timings from the GPU are only as honest as the table in section 4 says. If the machine runs Vulkan or Metal, prefer `flow`'s `gap`.
