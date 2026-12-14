# Go / no-go criteria

> Written for the Fyne spike, which was removed from the repository after phase 0 ([its last version](https://github.com/flint-ide/flint/tree/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne)); the Gio spike was measured against these criteria unchanged. Where a criterion says "Fyne", read the toolkit under test.

Written before any prototype. A **hard** criterion that fails means no-go for the migration, whatever else passes. A **soft** one is weighed.

Measure every number at least 5 times and report the median and the worst. Timings are taken in software rendering (see README), so where a criterion compares with Flint's current UI, measure both on this machine.

## Editor (`editor/`)

| # | Criterion | Kind |
|---|---|---|
| E1 | Open a 50,000-line Go file: first paint with highlighting of the visible part ≤ 300 ms | hard |
| E2 | Typing at the end and in the middle of that file: keystroke → frame p95 ≤ 16 ms (1920×1080 window) | hard |
| E3 | Scrolling through it: frame p95 ≤ 16 ms, no blank lines left behind | hard |
| E4 | Incremental re-highlighting after an edit: ≤ 5 ms for a one-line change | soft |
| E5 | 100 cursors typing: p95 ≤ 16 ms | soft |
| E6 | IME composition (preedit shown at the caret, committed text inserted): supported by Fyne's API on macOS, Linux (IBus/Fcitx), Windows | hard |
| E7 | Correct text: tabs, CJK wide characters, emoji (grapheme clusters), combining marks; caret and selection land on the right cell | hard |
| E8 | Effort estimate to parity with the current editor (LSP features, vim mode, search, diff/merge, decorations, folding) | soft |

## Terminal (`terminal/`)

| # | Criterion | Kind |
|---|---|---|
| T1 | `vim`, `less`, `htop` (or `top`) render and respond correctly: alternate screen, cursor keys, resize | hard |
| T2 | Throughput: `seq 1 2000000` and `cat` of a 50 MB text file complete within 2× of xterm.js (Flint's terminal) on the same machine | hard |
| T3 | Truecolor and 256 colors, bold/italic/underline, wide characters | hard |
| T4 | Mouse reporting, bracketed paste, OSC 8 links, selection and copy | soft |
| T5 | Scrollback of 10,000 lines without slowing typing | soft |

## Whole app (`baseline/`)

| # | Criterion | Kind |
|---|---|---|
| B1 | Time to first window: Fyne shell ≤ Flint today | soft |
| B2 | Memory after 30 s idle (all processes, WebKit's included): Fyne shell ≤ Flint today | soft |
| B3 | A sidebar file tree of 12,000 entries scrolls at p95 ≤ 16 ms | hard |

## Platform (`platform/`)

| # | Criterion | Kind |
|---|---|---|
| P1 | Screen reader support on macOS, Linux, Windows | soft (was hard; changed 2026-12-13 after both spikes: Flint does not require screen reader support, the maintainer's decision) |
| P2 | Native macOS menu bar, multiple windows, Wayland, HiDPI / fractional scaling | soft |
| P3 | The five declarative extension views (`tree`, `list`, `table`, `form`, `chart`) can be drawn from their view models in `site/extensions/protocol.md` without changing the protocol | hard for the extension story |
| P4 | Markdown rendering good enough for agent chat and PR descriptions (code blocks, tables, links, lists) | soft |
