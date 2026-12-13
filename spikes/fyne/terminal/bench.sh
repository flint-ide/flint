#!/bin/bash
# Throughput of the Fyne terminal: ms until the widget has parsed all pty output.
# usage: ./bench.sh [runs]   (needs ./term built, and FILE for the cat test)
cd "$(dirname "$0")"
RUNS=${1:-5}
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
FILE=${FILE:-/tmp/claude-0/s/089423011416/scratchpad/50mb.txt}
for case in "seq 1 2000000" "cat $FILE"; do
  for i in $(seq 1 "$RUNS"); do
    echo -n "$case | "
    flock "$LOCK" timeout 600 xvfb-run -a -s "-screen 0 1920x1080x24" ./term -bench "$case" 2>&1 | grep RESULT
  done
done
