#!/usr/bin/env bash
# B3 driver for the Gio shell. 1 warm-up + RUNS measured runs per variant; ONE lock hold per variant.
# usage: b3.sh GIO_BIN OUT_DIR [RUNS] [LOCK]
set -u
BIN=$1; OUT=$2; RUNS=${3:-5}; LOCK=${4:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
HERE=$(cd "$(dirname "$0")" && pwd); mkdir -p "$OUT"
PROJ=${PROJ:-$(cd /home/user/flint && go env GOROOT)/src}; export PROJ
# name:flags   (wheel = 6 rows per step, sweep = 400 steps over the whole list; 22 dp = Flint's row, 39.1 dp = Fyne's)
for v in \
  "wheel22:-scroll -rowsperstep 6 -rowh 22" \
  "sweep22:-scroll -rowsperstep 0 -rowh 22" \
  "wheel39:-scroll -rowsperstep 6 -rowh 39.1" \
  "sweep39:-scroll -rowsperstep 0 -rowh 39.1" \
  "control22:-scroll -rowsperstep -1 -rowh 22" \
  "control22-small:-scroll -rowsperstep -1 -rowh 22 -w 700 -h 450" \
  "wheel22-small:-scroll -rowsperstep 6 -rowh 22 -w 700 -h 450"; do
  name=${v%%:*}; flags=${v#*:}; : > "$OUT/gio-$name.jsonl"
  # shellcheck disable=SC2086
  flock "$LOCK" bash -c 'for i in $(seq 0 "$4"); do "$1" "$2" $3; done >> "$5"' _ "$HERE/b3-gio.sh" "$BIN" "$flags" "$RUNS" "$OUT/gio-$name.jsonl"
done
# real wheel events through XTEST: Gio's X11 backend scrolls 10 px on the press AND on the release of button 5,
# so 7 clicks = 140 px (6.4 rows of 22 dp) per step. (A first run with 13 clicks scrolled twice as far as intended.)
: > "$OUT/gio-xwheel22.jsonl"
flock "$LOCK" bash -c 'for i in $(seq 0 "$3"); do python3 "$1" 400 7 16.667 -- "$2" -xinput -rowh 22 "$PROJ"; done >> "$4"' _ "$HERE/xwheel.py" "$BIN" "$RUNS" "$OUT/gio-xwheel22.jsonl"
