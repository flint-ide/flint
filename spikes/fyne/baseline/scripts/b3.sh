#!/usr/bin/env bash
# B3 driver: Fyne (tree, tree with HideSeparators, flat list) then Flint. 1 warm-up + RUNS measured runs per variant, each under the lock.
# usage: [MODES="tree nosep list"] [SKIP_FLINT=1] b3.sh FYNE_FRAMES_BIN FLINT_PROBE_BIN OUT_DIR [RUNS] [LOCK]
set -u
FY=$1; FL=$2; OUT=$3; RUNS=${4:-5}; LOCK=${5:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
HERE=$(cd "$(dirname "$0")" && pwd); mkdir -p "$OUT"
PROJ=${PROJ:-$(cd /home/user/flint && go env GOROOT)/src}; export PROJ
# wheel: 6 rows per step (Fyne row = 39.1 dp, Flint row = 22 px), 400 steps, one step per 16.7 ms; sweep: 400 steps over the whole list
for mode in ${MODES:-tree nosep list}; do
  for v in "wheel 234 400" "sweep 0 400"; do
    set -- $v; : > "$OUT/fyne-$mode-$1.jsonl"
    # one lock hold for the warm-up and all measured runs of a variant (a hold per run would starve on a shared machine)
    flock "$LOCK" bash -c 'for i in $(seq 0 "$5"); do "$1" "$2" "$3" "$4" "$6"; done >> "$7"' _ "$HERE/b3-fyne.sh" "$FY" "$mode" "$2" "$RUNS" "$3" "$OUT/fyne-$mode-$1.jsonl"
  done
done
[ -n "${SKIP_FLINT:-}" ] || B3_LOCK=$LOCK python3 "$HERE/b3-flint.py" $((RUNS+1)) 16.667 wheel:132:400 sweep:0:400 -- "$FL" "$PROJ" > "$OUT/flint.json"
