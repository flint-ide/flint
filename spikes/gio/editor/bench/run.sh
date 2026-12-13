#!/bin/sh
# Runs one benchmark configuration R times, each run in its own process,
# under its own Xvfb and under the shared lock (other spikes measure on the
# same CPUs), then prints the median and worst across runs.
#   bench/run.sh <name> <runs> <bench flags...>
set -e
cd "$(dirname "$0")/.."
NAME=$1; RUNS=$2; shift 2
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
mkdir -p bench/results
i=1
while [ "$i" -le "$RUNS" ]; do
  flock "$LOCK" timeout 900 xvfb-run -a -s "-screen 0 1920x1080x24" \
    env LD_PRELOAD="$PWD/bench/swapshim.so" ${SPIKE_DRAW:+SPIKE_DRAW=$SPIKE_DRAW} \
    ./editor bench -file testdata/big.go "$@" > "bench/results/$NAME-$i.log" 2>&1 || true
  i=$((i+1))
done
./editor stats bench/results/$NAME-*.log | tee "bench/results/$NAME.summary"
