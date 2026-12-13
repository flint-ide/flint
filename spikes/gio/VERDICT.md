# Verdict: no-go for moving Flint's UI to Gio, but much closer than Fyne

Phase 0 asked of Gio the question it had asked of Fyne: could Flint's UI move to it from Wails? It used the same criteria ([../fyne/CRITERIA.md](../fyne/CRITERIA.md)), the same machine and the same baselines as the Fyne spike ([../fyne/VERDICT.md](../fyne/VERDICT.md)).

**Gio fixes three of Fyne's four failures:**
- The terminal passes every criterion: throughput, wide characters and responsiveness after bulk output.
- The editor is the fastest of the three, provided Flint renders its own glyphs.
- IME has a real protocol on every platform.

**One hard criterion still fails: screen readers (P1).** Gio has no desktop accessibility at all. Only Android reads its semantic tree, and it has no roles for text, lists, trees or tables. Fyne at least had four roles on macOS and Windows. An IDE has to stay usable with a screen reader, and this failure is a missing platform layer that Flint would have to write into Gio itself.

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

- **No-go as things stand.** Gio's only blocker is accessibility, but a desktop accessibility layer for three operating systems is platform work Gio upstream hasn't started. Flint would own it indefinitely, together with patches to Gio's IME code and its own text renderer. Wails gets all three from the browser engine for free.
- **What would change this:** Gio upstream gaining desktop accessibility (AT-SPI, NSAccessibility, UIA) with roles for text, lists, trees and tables, and IME fixed and tested on macOS, Windows and Wayland. Then Gio would be a real candidate. It is the fastest and leanest of the three, and its editor and terminal prototypes pass.
- **Meanwhile, keep Wails.** Separating the backend from Wails (phase 1 of the migration plan) is still worth doing, because it keeps every option open.

## Caveats

- All measurements are from one machine: 4 vCPU, Xvfb, software OpenGL. Agents ran builds at the same time; measurements were serialized with a lock, builds were not.
- IME on macOS, Windows and Wayland, and accessibility on macOS and Windows, were assessed from source, not run. Nothing ran on a GPU or a HiDPI display.
- All four reports were saved by the coordinating session from the agents' findings, because the agents' Write tool refused the files. Spot checks against source and raw outputs:
  - `io/semantic` is read only on Android;
  - the raw X keycode is passed to IBus;
  - the parse and UI-idle timings and the editor typing summary match the raw files.
