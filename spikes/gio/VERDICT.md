# Verdict: Gio is a conditional candidate; IME on real machines and a GPU run decide

Phase 0 asked of Gio the question it had asked of Fyne: could Flint's UI move to it from Wails? It used the same criteria ([CRITERIA.md](CRITERIA.md)), the same machine and the same baselines as the Fyne spike ([Fyne verdict](https://github.com/flint-ide/flint/blob/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/VERDICT.md)).

**Gio fixes three of Fyne's four failures:**
- The terminal passes every criterion: throughput, wide characters and responsiveness after bulk output.
- The editor is the fastest of the three, provided Flint renders its own glyphs.
- IME has a real protocol on every platform.

**Screen readers (P1) fail, but P1 is no longer a hard criterion.** Gio has no desktop accessibility at all: only Android reads its semantic tree, and it has no roles for text, lists, trees or tables. This was first written up as the deciding no-go. On 2026-12-13 the maintainer decided that Flint does not require screen reader support, so P1 became a soft criterion ([CRITERIA.md](CRITERIA.md)). Moving to Gio would still take away what Flint has today (ARIA labels and roles in the React UI, CodeMirror's screen reader support), and that is a cost to weigh, not a blocker.

**No hard criterion fails outright now.** What remains open is IME (E6, partial: verified only on X11, with a Gio patch) and the timing criteria, which were measured without a GPU.

## Hard criteria: Gio, Fyne and Flint today

| # | Criterion | Gio | Fyne | Flint (Wails) | Report |
|---|---|---|---|---|---|
| E1 | Open 50k lines ≤ 300 ms | **pass**: 21 ms (own glyph cache), 84 ms (stock text) | pass: 40 | 50 | [editor](editor/REPORT.md) |
| E2 | Typing p95 ≤ 16 ms | **pass**: 6–9 ms with own glyph cache; fails at 39–50 ms with stock text | fail* | 28–32* | editor |
| E3 | Scrolling p95 ≤ 16 ms | **pass**: 12–15 ms with own glyph cache (one worst run 19.6); fails at 54–73 ms with stock text | fail* | 23–28* | editor |
| E6 | IME composition at the caret | **partial**. API on every platform. X11 works with a one-line patch to Gio (the raw keycode goes to IBus) and still drops the first preedit. Wayland, macOS and Windows read in source only, each with gaps | **fail**: no API | pass | editor |
| E7 | Tabs, CJK, emoji, combining marks, RTL | **pass**, Arabic and color emoji included, given an explicit list of fallback fonts | pass, with caveats | pass | editor |
| T1 | vim, less, htop | **pass**. Shrinking the window drops bottom lines | pass | pass | [terminal](terminal/REPORT.md) |
| T2 | Throughput ≤ 2× xterm.js | **pass**: parsing 0.38× and 0.91×; with pty and window 0.88× and 1.36×. UI idle 0.25 s after `seq 200000` | fail: 5–8×, UI busy 20 s | baseline | terminal |
| T3 | Colors, attributes, wide characters | **pass**. Only the ZWJ family emoji draws wrong | fail | pass | terminal |
| B3 | 12k-entry tree p95 ≤ 16 ms | fail*: 14–23 ms. A frame with nothing moving already costs 19.6 ms at this window size in software rendering; it holds 60 Hz without workarounds | fail* | 65–122 | [baseline](baseline/REPORT.md) |
| **P1** | **Screen readers** | **fail**: nothing on desktop; 5 classes, no list, tree, table or text roles | fail | pass | [platform](platform/REPORT.md) |
| P3 | Declarative extension views | **pass**. Charts, menus and tooltips better than Fyne's, icons 10 of 14. About 8–10 person-weeks | pass | pass | platform |

\* These are timing criteria measured with software rendering (Mesa llvmpipe, no GPU), so the absolute numbers are pessimistic. With the tree and the editor's stock text rendering, the frame cost comes mostly from filling pixels in software (see the baseline report). The verdict does not rest on them.

## Soft criteria and other findings

**Start and memory.** The first frame is shown after 0.15 s (Flint 0.38 s, Fyne 0.20 s). Memory after 30 s idle is 107 MiB in one process (Flint 557 MiB across 8, Fyne 136 MiB). The binary is 10.8 MB with 20 shared libraries. These are the best numbers of the three, but they are a floor: the shell had no editor, terminal or agents.

**Editor (E4, E5).** E4 passes at 0.78 µs. E5 (100 cursors) takes 12 ms with the own glyph cache, against 55 ms for CodeMirror.

**Terminal (T4, T5).** T4 (mouse, OSC 8, selection) and T5 (10k scrollback, typing p50 8.5–12.4 ms to the presented frame) pass.

**Platform (P2) is partial.**
- On Wayland Gio draws its own title bars.
- There is no macOS menu API.
- Wayland scaling is integers only.
- There is no file drop from the OS and no tray.
- `Decorated(false)` is ignored on X11.

**Markdown (P4)** is weaker than Fyne's. `x/markdown` has no tables, task lists, strikethrough or images, and no highlighting in code blocks.

**Webview.** There is no webview on Linux. The unofficial plugin covers macOS, Windows and mobile only.

**Gio's own `widget.Editor`** takes 5.7 s per keystroke on the 50k-line file, so a custom editor is required, as with Fyne.

**Text rendering would be Flint's own code.** Gio has no glyph cache: it encodes and rasterizes every glyph path on every frame. The spike's 220-line cache fixed that, but it covers only the main font, untested at HiDPI.

## What the gap would cost

All of these are the agents' estimates; none were measured.

| Part | Gio | Fyne |
|---|---|---|
| Editor | 57–87 engineer-weeks, including 3–5 weeks of IME patches to Gio and 8–16+ weeks for a desktop accessibility layer in Gio | 60–90, plus forks of GLFW and Fyne's driver |
| Terminal | 3–4 person-months, starting from a prototype that already passes | 3–5, starting over |
| Extension views | 8–10 person-weeks | 6–8 |
| Accessibility for the whole UI (tree, lists, tables, forms, terminal) | Flint writes AT-SPI, NSAccessibility and UIA backends for Gio: not estimated, and the largest risk | depends on Fyne upstream |
| Everything else (git, diff, database, HTTP, agent chat, settings, Markdown, …) | not estimated | not estimated |

## Decision

- **Gio is a conditional candidate; Fyne stays a no-go.** Fyne fails IME, terminal throughput and wide characters regardless of accessibility.
- **Two open questions decide Gio, and both are cheap compared with a migration (phase 0b, about 1–2 weeks):**
  1. IME on real machines: macOS (Japanese, Chinese), Windows (Japanese, Chinese, IMM32 without TSF) and Wayland (text-input-v3), with the spike's editor. If composition can't be made to work there with patches to Gio of a size Flint can maintain, Gio is a no-go.
  2. Frame cost on a real GPU at 1× and 2× (HiDPI): the editor with the own glyph cache, the terminal under bulk output, the file tree. All timings so far are from software rendering.
- **The price of going ahead is unchanged:** about 57–87 engineer-weeks for the editor, 3–4 person-months for the terminal, 8–10 weeks for the extension views, a Markdown renderer, everything not yet estimated (git, diff, database, HTTP, agent chat, settings), and maintaining a text renderer and IME patches to Gio. Roughly two years of work to reach today's Flint. What the move buys: start in 0.15 s instead of 0.38 s, 107 MiB in 1 process instead of 557 MiB in 8, no WebKitGTK, one language.
- **Either way, do phase 1 first:** separate the backend from Wails. It is needed for any new UI and is worth doing on its own.

## Caveats

- All measurements are from one machine: 4 vCPU, Xvfb, software OpenGL. Agents ran builds at the same time; measurements were serialized with a lock, builds were not.
- IME on macOS, Windows and Wayland, and accessibility on macOS and Windows, were assessed from source, not run. Nothing ran on a GPU or a HiDPI display.
- All four reports were saved by the coordinating session from the agents' findings, because the agents' Write tool refused the files. Spot checks against source and raw outputs:
  - `io/semantic` is read only on Android;
  - the raw X keycode is passed to IBus;
  - the parse and UI-idle timings and the editor typing summary match the raw files.
