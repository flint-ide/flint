#!/bin/bash
# T2b: time until the UI is idle after seq 200000 (the Fyne widget's worst failure: 20 s).
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
for i in 1 2 3 4 5; do
  flock "$LOCK" timeout 600 xvfb-run -a -s "-screen 0 1920x1080x24" ./term -bench "seq 1 200000" 2>&1 | grep RESULT
done
