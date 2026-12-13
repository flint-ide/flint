#!/bin/bash
# T5: keystroke latency after N lines of output. ./term has the widget's own 1000-line scrollback cap;
# ./term-sb10k is the same widget with scrollbackMax patched to 10000 (see REPORT.md, how to rerun).
cd "$(dirname "$0")"
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
for bin in term term-sb10k; do
  for n in 24 3000; do
    for i in 1 2 3 4 5; do
      echo -n "$bin lines=$n | "
      flock "$LOCK" timeout 300 xvfb-run -a -s "-screen 0 1920x1080x24" ./$bin -lat $n 2>&1 | grep "LAT" | tr '\n' ' '; echo
    done
  done
done
