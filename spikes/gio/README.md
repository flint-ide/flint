# Gio spike (phase 0)

The same question as [the Fyne spike](https://github.com/flint-ide/flint/blob/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/README.md), asked of [Gio](https://gioui.org) (`gioui.org`, immediate-mode, GPU-rendered, pure Go apart from the platform layer): could Flint's UI move from Wails (system WebView + React) to it without losing what an IDE needs?

The criteria are the Fyne spike's, unchanged: [CRITERIA.md](CRITERIA.md), so every number compares with Fyne's result and with Flint today ([Fyne verdict](https://github.com/flint-ide/flint/blob/335325488c51320ccd38ebcb5634fc6705609489/spikes/fyne/VERDICT.md)). The Fyne spike failed on IME (E6), terminal throughput and wide characters (T2, T3) and screen readers (P1); those are the questions to answer first here.

| Folder | Question |
|---|---|
| `editor/` | E1–E8: a code editor widget in Gio, IME through Gio's `key.EditorState` / snippet events |
| `terminal/` | T1–T5: a terminal in Gio (there is no ready widget: a VT parser library + a Gio renderer) |
| `baseline/` | B1–B3: startup, memory, binary size and a 12k-entry tree, Gio shell vs Flint |
| `platform/` | P1–P4: screen readers (`gioui.org/io/semantic`), menus, Wayland, HiDPI, the declarative extension views, Markdown |

Each folder ends with a `REPORT.md`; the verdict is in [VERDICT.md](VERDICT.md). Environment: as in the Fyne spike (Linux container, 4 vCPU, no GPU, Xvfb 1920×1080×24 with Mesa llvmpipe).
