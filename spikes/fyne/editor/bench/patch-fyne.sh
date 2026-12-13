#!/bin/sh
# Makes a copy of Fyne v2.8.4 with three frame hooks (fyne.io/fyne/v2/framehook)
# and a go.work that points the editor module at it. Fyne has no public
# "frame presented" callback; the hooks are called by the GLFW driver's loop:
#   BeforeTick  - start of each 60 Hz tick, before input events are polled
#   BeforePaint - in repaintWindow, before the canvas is painted
#   BeforeSwap  - after painting, before SwapBuffers
#   AfterSwap   - after SwapBuffers returned (llvmpipe has rasterized and the
#                 image was handed to the X server)
# Usage: bench/patch-fyne.sh <outdir>   then: GOWORK=<outdir>.work go build -tags fynehook
set -e
OUT=${1:?usage: patch-fyne.sh <outdir>}
EDITOR=$(cd "$(dirname "$0")/.." && pwd)
SRC=$(cd "$EDITOR" && go env GOMODCACHE)/fyne.io/fyne/v2@v2.8.4
rm -rf "$OUT"
cp -r "$SRC" "$OUT"
chmod -R u+w "$OUT"
mkdir -p "$OUT/framehook"
cat > "$OUT/framehook/framehook.go" <<'GO'
// Package framehook is a spike-only patch: driver loop callbacks for timing.
package framehook

var BeforeTick, BeforePaint, BeforeSwap, AfterSwap func()
GO
L="$OUT/internal/driver/glfw/loop.go"
sed -i 's|^import (|import (\n\t"fyne.io/fyne/v2/framehook"|' "$L"
sed -i 's|^\t\tview.SwapBuffers()$|\t\tif framehook.BeforeSwap != nil {\n\t\t\tframehook.BeforeSwap()\n\t\t}\n\t\tview.SwapBuffers()\n\t\tif framehook.AfterSwap != nil {\n\t\t\tframehook.AfterSwap()\n\t\t}|' "$L"
sed -i 's|^\t\t\td.pollEvents()$|\t\t\tif framehook.BeforeTick != nil {\n\t\t\t\tframehook.BeforeTick()\n\t\t\t}\n\t\t\td.pollEvents()|' "$L"
sed -i 's|^\tupdateGLContext(w)$|\tif framehook.BeforePaint != nil {\n\t\tframehook.BeforePaint()\n\t}\n\tupdateGLContext(w)|' "$L"
test "$(grep -c framehook "$L")" -ge 9 || { echo "patch did not apply" >&2; exit 1; }
cat > "$OUT.work" <<WORK
go 1.27.4

use $EDITOR

replace fyne.io/fyne/v2 v2.8.4 => $OUT
WORK
echo "patched Fyne in $OUT; build with: GOWORK=$OUT.work go build -tags fynehook"
