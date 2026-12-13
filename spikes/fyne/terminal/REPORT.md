# Terminal spike: report

Written from the terminal agent's findings. The agent could not write this file itself.

**Verdict: no-go with the existing widget.** `fyne.io/terminal` runs full-screen programs. It fails two hard criteria, throughput (T2) and wide characters (T3). After bulk output its UI thread stays busy for seconds to minutes. Reaching parity needs a new screen model and renderer, about 3–5 person-months.

## Widget

`github.com/fyne-io/terminal` v0.0.0-20261212211132-0b02288ed32b. The repository has no tags, so this is a pseudo-version. It is BSD-3 licensed, builds against Fyne v2.8.4, and had its last commit on 2026-12-12 (73 commits in the past year). `main.go` runs bash through a pty in that widget. It also has a `-bench` mode, which times parsing and draining of a command's output.

## Results

Each benchmark ran 5 times under the shared lock; the tables give the median and the worst run.

| # | Result | Numbers / evidence |
|---|---|---|
| T1 | **PASS** | vim, less, top and htop render. Alternate screen, cursor keys and resize work (`shots/t1-*`). Faults: box-drawing lines have gaps, and the scrollbar overlays the right edge. |
| T2 | **FAIL** | `seq 1 2000000` parse: Fyne 10.2 s (worst 11.0 s), xterm.js+WebGL 2.0 s (worst 2.5 s), so 5.2×. `cat` of 50 MB: 30.9 s (worst 32.1 s) vs 3.7 s (worst 5.0 s), so 8.4×. |
| T2b | **FAIL, severe** | After parsing, the UI thread stays busy. `seq 200000` takes 20.1 s (worst 22.1 s) to go idle, against 0.21 s (worst 0.65 s) for xterm.js. `seq 2000000` took 376 s in a single run. The first keystroke after a 10k-line `seq` waited 8–10 s. |
| T3 | **FAIL** | 16-color, 256-color, truecolor and underline are correct (`shots/t3-patterns.png`). Wide characters, CJK and emoji are squeezed into one cell, because `TextGrid` holds one rune per cell. Dim and curly underline are missing. Bold and italic were not visible in this font. |
| T4 | PARTIAL | Pass: SGR click and wheel mouse, bracketed paste, selection and copy. Fail: OSC 8 is ignored, there is no drag or motion reporting, the right button is reported as middle, and there are no URL or path links. |
| T5 | **FAIL** on 10k scrollback | Scrollback is hard-coded to 1000 lines (`term.go:621`, `scrollbackMax: 1000`). Typing latency is fine: p50 about 1 ms, p95 under 4 ms. A patched copy with 10k scrollback (`term-sb10k`) types the same. |

## Limits of the baseline

- xterm.js ran in headless Chromium with software WebGL, with no pty and no IPC (`node/bench.js`). Its WebGL path was slower than the DOM renderer here, so the real gap is probably larger.
- The Fyne timings include the pty and the kernel; the xterm.js ones do not.
- The UI-drain test was run once for the 2M and 50 MB cases, because each holds the shared lock for minutes.

## Effort

- Patching the widget (configurable scrollback, OSC 8, full mouse support): about 2–3 weeks.
- Parity with Flint's terminal (wide characters and graphemes, a renderer that doesn't block the UI thread, links, search, throughput within 2× of xterm.js): a new screen model and renderer, about 3–5 person-months.

## Rerun

```sh
go build -o term . && go build -o term-sb10k .   # the second one with scrollbackMax patched
./bench.sh       # T2 parse times, Fyne
./bench-ui.sh    # T2b time until the UI is idle
./bench-lat.sh   # T5 typing latency
(cd node && npm ci && node bench.js)   # xterm.js baseline in headless Chromium
./drive*.sh      # T1/T4 xdotool scenarios, screenshots into shots/
./t3.sh          # T3 color and attribute patterns
```

Every GUI step runs under `xvfb-run -a -s "-screen 0 1920x1080x24"`; see `../README.md` for the environment. Raw outputs are in `bench-*.txt`.
