# Verdict: no-go for moving Flint's UI to Fyne

Phase 0 checked whether Flint's UI could move to Fyne. It answered with four prototypes and four reports, measured against the criteria in [CRITERIA.md](CRITERIA.md), which were written before any prototype. Four hard criteria fail for reasons of **function**, not speed: IME (E6), wide characters in the terminal (T3), terminal throughput (T2) and screen readers (P1). None of them depends on the software-rendered test machine, and the editor and terminal failures need forks of GLFW and of Fyne's driver to fix.

Fyne's real advantages were confirmed too: the window appears about 1.9× sooner, the app uses about 4× less memory at idle, it links 13 shared libraries instead of 129, and it has no WebKitGTK. They do not outweigh the failures.

## Hard criteria

| # | Criterion | Result | Why | Report |
|---|---|---|---|---|
| E1 | Open 50k lines ≤ 300 ms | pass | 40 ms (CodeMirror 50 ms) | [editor](editor/REPORT.md) |
| E2 | Typing p95 ≤ 16 ms | fail* | 13 ms on sparse code, 28 ms on dense (work only). End to end Fyne is 26 / 40 ms, CodeMirror 28 / 32 ms | editor |
| E3 | Scrolling p95 ≤ 16 ms | fail* | Wheel 16.4 ms, one page per frame 27.8 ms | editor |
| **E6** | **IME composition at the caret** | **fail** | Neither Fyne 2.8.4 nor GLFW 3.4 has a preedit API. On macOS the composition isn't shown at all. Fixing it means forking GLFW and Fyne's driver | editor |
| E7 | Tabs, CJK, emoji, combining marks | pass in the prototype | Only because the prototype segments text itself. Arabic and right-to-left text break | editor |
| T1 | vim, less, htop | pass | Box-drawing lines have gaps | [terminal](terminal/REPORT.md) |
| **T2** | **Throughput ≤ 2× xterm.js** | **fail** | 5.2× (`seq`) and 8.4× (`cat` of 50 MB). Worse, the UI stays busy for about 20 s after `seq 200000` (xterm.js 0.2 s) | terminal |
| **T3** | **Colors, attributes, wide characters** | **fail** | CJK and emoji are squeezed into one cell (one rune per `TextGrid` cell) | terminal |
| B3 | File tree of 12k entries p95 ≤ 16 ms | fail* | 12–15 ms on wheel steps, 15–22 ms on a full sweep, with `HideSeparators` or a flat list. The default `widget.Tree` degrades to 129 ms per step. Flint today: 65–122 ms | [baseline](baseline/REPORT.md) |
| **P1** | **Screen readers** | **fail** | Linux: nothing, the code is a no-op (`accessibility_notdarwin.go`). macOS and Windows: opt-in with `-tags accessibility`, and only Button, Label, Hyperlink and Container. No text, list, tree or table | [platform](platform/REPORT.md) |
| P3 | Declarative extension views | pass | tree, list, table, form, chart and message render from the unchanged protocol. Production quality is about 6–8 person-weeks. `webview` has no counterpart | platform |

\* A timing criterion, measured in software rendering (Mesa llvmpipe, no GPU). CodeMirror and WebKitGTK miss the same bar on this machine, so these results compare Fyne with Flint today and say nothing absolute; a GPU run would be needed for that. The verdict does not rest on them.

## Soft criteria and other findings

- **B1 start:** first window in 0.20 s, against 0.38 s for Flint. **B2 memory:** 136 MiB in 1 process, against 548 MiB in 8. The Fyne shell has no editor, terminal or agents, so its memory is a floor.
- **Binary size:** a Fyne Flint would be about 40 MB, because the backend alone is 21.9 MB; Flint is 32.8 MB today.
- **E4** incremental re-highlighting: under 1 µs, pass. **E5** 100 cursors: 39 ms, fail; CodeMirror takes 55 ms end to end.
- **T4** partial: no OSC 8 or links. **T5**: scrollback is hard-coded to 1000 lines (`term.go`).
- **P2** partial: on Wayland windows have no decorations without libdecor; there is no custom title bar API; scaling is rounded to 0.1. **P4** partial: code blocks in Markdown have no highlighting.
- **Themes:** 19 of Flint's 36 theme variables have no counterpart in `fyne.Theme`.
- **Fyne's `widget.Entry`** needed 167 s to load the 50k-line file and 446 s for one keystroke.

## Cost to parity (estimates by the agents, not measured)

| Part | Estimate |
|---|---|
| Editor | 60–90 engineer-weeks, plus forks of GLFW and Fyne's driver to maintain |
| Terminal | 3–5 person-months (a new screen model and renderer) |
| Extension views | 6–8 person-weeks |
| Accessibility | depends on Fyne upstream; none on Linux today |
| Everything else (git, diff, database, HTTP, agent chat, settings, …) | not estimated |

That is about 2 engineer-years for the editor and terminal alone, and the result would be less accessible and worse at handling text input than what Flint has today.

## What to do instead

- **Keep Wails.** If the reason to consider Fyne was WebKitGTK on Linux (memory, dependencies, scrolling), these measurements give concrete targets on the current stack: 548 MiB across 8 processes, and the file tree at 65–122 ms per frame in software rendering.
- **Phase 1 of the plan (separating the backend from Wails) is still worth doing on its own.** It finishes the work the headless build started, and it keeps the option of swapping the webview host open.
- **A hybrid is not worth it:** a Fyne UI with the editor and terminal in an embedded web view gives up most of Fyne's advantages (WebKitGTK comes back) and keeps all of the costs.

## Caveats

- Everything was measured on one machine: 4 vCPU, Xvfb, software OpenGL. Agents built and benchmarked at the same time. The measurements were serialized with a lock, but the builds were not, so timings carry noise. The failures the verdict rests on (E6, T3, P1, and T2 at 5–8×) are not timing-sensitive.
- IME, macOS and Windows were assessed from source, not run. Nothing was tested on a GPU or on HiDPI displays.
- The platform and terminal reports were written from their agents' findings by the coordinating session.
