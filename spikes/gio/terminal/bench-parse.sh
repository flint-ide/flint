#!/bin/bash
# T2 parser only: no window, no pty (the same thing node/bench.js times for xterm.js).
cd "$(dirname "$0")"
RUNS=${1:-5}
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
FILE=${FILE:-/tmp/claude-0/s/089423011416/scratchpad/50mb.txt}
for kind in seq "cat:$FILE"; do
  for i in $(seq 1 "$RUNS"); do flock "$LOCK" ./term -parsebench "$kind"; done
done
