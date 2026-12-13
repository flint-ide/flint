#!/usr/bin/env bash
# B3 for the Fyne shell: ONE run (use b3.sh for warm-up + repetitions under the lock).
# usage: b3-fyne.sh FYNE_FRAMES_BIN tree|nosep|list STEP_DP MAXSTEPS [INTERVAL]
# FYNE_FRAMES_BIN is the shell built against the instrumented Fyne (REPORT.md, "How to rerun").
# STEP_DP 0 spreads MAXSTEPS steps over the whole list.
set -u
BIN=$1; MODE=$2; STEP=$3; MAX=$4; INT=${5:-16.666ms}
HERE=$(cd "$(dirname "$0")" && pwd)
LOG=$(mktemp)
export XDG_RUNTIME_DIR=$(mktemp -d); chmod 700 "$XDG_RUNTIME_DIR"
PROJ=${PROJ:-$(cd /home/user/flint && go env GOROOT)/src}
EXTRA=; [ "$MODE" = list ] && EXTRA=-list; [ "$MODE" = nosep ] && EXTRA=-nosep
FYNE_FRAMELOG=$LOG xvfb-run -a -s "-screen 0 1920x1080x24" "$BIN" -scroll $EXTRA -step "$STEP" -maxsteps "$MAX" -interval "$INT" "$PROJ" > "$LOG.out" 2>/dev/null
sleep 1
J=$(grep '^{' "$LOG.out")
S0=$(echo "$J" | python3 -c 'import json,sys; print(json.load(sys.stdin)["start_ns"])'); S1=$(echo "$J" | python3 -c 'import json,sys; print(json.load(sys.stdin)["end_ns"])')
echo "{\"mode\":\"$MODE\",\"scroll\": $J, \"frames\": $(python3 "$HERE/framestats.py" "$LOG" "$S0" "$S1")}"
rm -f "$LOG" "$LOG.out"; rm -rf "$XDG_RUNTIME_DIR" 2>/dev/null
