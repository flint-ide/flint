#!/bin/sh
# CodeMirror 6 baseline in Chromium (Playwright) under the same Xvfb, 5 runs
# per mode, each under the shared lock. Needs: (cd bench/cm && npm install &&
# npx esbuild entry.js --bundle --minify --outfile=bundle.js); playwright is
# resolved from NODE_PATH (preinstalled globally here).
set -e
cd "$(dirname "$0")/cm"
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
export NODE_PATH=${NODE_PATH:-$(npm root -g)}
mkdir -p ../results
for mode in open type-end type-mid cursors scroll-wheel scroll-page; do
  for i in 1 2 3 4 5; do
    flock "$LOCK" timeout 300 xvfb-run -a -s "-screen 0 1920x1080x24" node run.js ../../testdata/big.go "$mode" 2>/dev/null | grep CMRESULT > "../results/cm-$mode-$i.log" || true
  done
done
