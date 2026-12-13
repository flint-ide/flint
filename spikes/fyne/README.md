# Fyne spike (phase 0)

Throwaway prototypes that answer one question: could Flint's UI move from Wails (system WebView + React) to Fyne without losing what an IDE needs? Nothing here is linked into Flint. Each folder is its own Go module.

| Folder | Question |
|---|---|
| `editor/` | Can a code editor widget in Fyne match CodeMirror for large files, typing, highlighting, multi-cursor and IME? |
| `terminal/` | Can a Fyne terminal match xterm.js for throughput and full-screen programs? |
| `baseline/` | Startup, memory and binary size: Flint (Wails, WebKitGTK) vs a Fyne shell of the same layout, on the same machine |
| `platform/` | What Fyne 2.8 offers for accessibility, IME, Wayland, HiDPI, menus, rich text; can Flint's declarative extension views (tree, list, table, form, chart) be drawn with it |

Criteria: [CRITERIA.md](CRITERIA.md). Each folder ends with a `REPORT.md`; the verdict is in [VERDICT.md](VERDICT.md).

## Environment the measurements were taken in

Linux container, 4 vCPU, 15 GB, no GPU: Xvfb 1920×1080×24 with Mesa llvmpipe (software OpenGL). WebKitGTK renders in software there too, so the two are compared on equal terms, but absolute frame times are pessimistic against a real GPU. Fyne v2.8.4, Go 1.27.4.

System packages: `libgl1-mesa-dev xorg-dev libxkbcommon-dev libwayland-dev wayland-protocols mesa-utils xdotool`. Run a program with `xvfb-run -a -s "-screen 0 1920x1080x24" ./prog`; the `XDG_RUNTIME_DIR` and `dbus-launch` warnings are harmless.
