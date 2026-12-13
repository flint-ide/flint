#!/bin/bash
# Like bench.sh but for the cases where waiting for the UI thread to drain is affordable:
# ms = parse done, ui_idle_ms = UI thread free again (all queued refreshes executed).
cd "$(dirname "$0")"
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
for i in 1 2 3 4 5; do
  flock "$LOCK" timeout 600 xvfb-run -a -s "-screen 0 1920x1080x24" ./term -bench "seq 1 200000" 2>&1 | grep RESULT
done
