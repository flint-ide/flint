#!/usr/bin/env bash
# B1/B2: alternate Flint and the Gio shell, one warm-up run + RUNS measured runs each,
# every run under the shared lock. usage: b1b2.sh FLINT_BIN GIO_BIN OUT.jsonl [RUNS] [LOCK] [extra gio flags...]
set -u
FLINT=$1; GIO=$2; OUT=$3; RUNS=${4:-7}; LOCK=${5:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}; shift 5 2>/dev/null
HERE=$(cd "$(dirname "$0")" && pwd)
PROJ=${PROJ:-$(cd /home/user/flint && go env GOROOT)/src}  # the 1.27.4 toolchain's source (go env GOROOT run in the Flint repo, not elsewhere)
: > "$OUT"
for i in $(seq 0 "$RUNS"); do
  if [ -z "${SKIP_FLINT:-}" ]; then
    prof=$(mktemp -d); echo '{"toolCheckShown": true}' > "$prof/state.json"
    r=$(FLINT_CONFIG_DIR=$prof flock "$LOCK" python3 "$HERE/run1.py" --settle 30 -- "$FLINT" "$PROJ")
    echo "{\"app\":\"flint\",\"run\":$i,\"r\":$r}" >> "$OUT"; rm -rf "$prof"
  fi
  r=$(flock "$LOCK" python3 "$HERE/run1.py" --settle 30 -- "$GIO" "$@" "$PROJ")
  echo "{\"app\":\"${APPNAME:-gio}\",\"run\":$i,\"r\":$r}" >> "$OUT"
done
