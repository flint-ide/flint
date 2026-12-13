#!/bin/sh
# Runs one benchmark configuration R times, each run in its own process and
# under the shared lock (other spikes measure on the same CPUs), then prints
# the median and worst across runs.
#   bench/run.sh <name> <runs> <bench flags...>
# e.g. bench/run.sh type-end 5 -mode type -pos end -n 200
set -e
cd "$(dirname "$0")/.."
NAME=$1; RUNS=$2; shift 2
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
mkdir -p bench/results
i=1
while [ "$i" -le "$RUNS" ]; do
  flock "$LOCK" timeout 600 xvfb-run -a -s "-screen 0 1920x1080x24" \
    ./editor-bench bench -file testdata/big.go "$@" > "bench/results/$NAME-$i.log" 2>&1 || true
  i=$((i+1))
done
./editor-bench stats bench/results/$NAME-*.log | tee "bench/results/$NAME.summary"
