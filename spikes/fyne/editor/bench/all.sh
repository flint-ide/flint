#!/bin/sh
# All editor benchmarks, 5 processes each (see bench/run.sh). ~15-25 min of
# lock time on 4 vCPU with llvmpipe, more when other spikes hold the lock.
set -e
cd "$(dirname "$0")/.."
R=${RUNS:-5}
bench/run.sh open      "$R" -mode open -n 5
bench/run.sh type-end  "$R" -mode type -pos end -n 200
bench/run.sh type-mid  "$R" -mode type -pos mid -n 200
bench/run.sh xtype-mid "$R" -mode xtype -pos mid -n 150
bench/run.sh cursors   "$R" -mode cursors -pos mid -n 150
bench/run.sh scroll-wheel "$R" -mode scroll -step wheel -n 300
bench/run.sh scroll-page  "$R" -mode scroll -step page -n 300
bench/run.sh scroll-jump  "$R" -mode scroll -step jump -n 150
bench/run.sh xscroll   "$R" -mode xscroll -n 300
bench/run.sh entry     "$R" -mode entry -n 10
