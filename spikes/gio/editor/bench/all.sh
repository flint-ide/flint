#!/bin/sh
# All editor benchmarks, 5 processes each (bench/run.sh), for Gio's own text
# rendering (paths, the default) and for the glyph/line-image cache
# (SPIKE_DRAW=atlas). Needs bench/swapshim.so (see its header).
set -e
cd "$(dirname "$0")/.."
R=${RUNS:-5}
for mode in ${MODES:-groups atlas}; do
  export SPIKE_DRAW=$mode
  bench/run.sh $mode-open         "$R" -mode open -n 5
  bench/run.sh $mode-type-end     "$R" -mode type -pos end -n 200
  bench/run.sh $mode-type-mid     "$R" -mode type -pos mid -n 200
  bench/run.sh $mode-xtype-mid    "$R" -mode xtype -pos mid -n 150
  bench/run.sh $mode-cursors      "$R" -mode cursors -pos mid -n 150
  bench/run.sh $mode-scroll-wheel "$R" -mode scroll -step wheel -n 300
  bench/run.sh $mode-scroll-page  "$R" -mode scroll -step page -n 300
  bench/run.sh $mode-scroll-jump  "$R" -mode scroll -step jump -n 150
  bench/run.sh $mode-xscroll      "$R" -mode xscroll -n 300
done
