#!/bin/bash
# T5 with real keystrokes: xdotool types 200 chars (50 ms apart) into cat after N lines of output.
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
for n in ${LINES_LIST:-24 20000}; do
  for i in 1 2 3 4 5; do
    echo -n "lines=$n | "
    flock "$LOCK" timeout 300 xvfb-run -a -s "-screen 0 1920x1080x24" bash -c "
      ./term -latx $n > /tmp/claude-0/s/089423011416/scratchpad/latx.out 2>&1 &
      TP=\$!; sleep 5
      WID=\$(xdotool search --name 'terminal spike' | head -1)
      xdotool mousemove 500 300; xdotool windowfocus \$WID; sleep 0.3; xdotool click 1; sleep 0.5
      for k in \$(seq 1 20); do xdotool type --delay 50 'abcdefghij'; done
      wait \$TP; grep LATX /tmp/claude-0/s/089423011416/scratchpad/latx.out"
  done
done
