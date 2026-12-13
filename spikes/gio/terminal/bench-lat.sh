#!/bin/bash
# T5: keystroke latency after N lines of output (scrollback 10,000 lines in the emulator).
# LAT: text injected into the session (same method as the Fyne spike); LATX: real xdotool keystrokes
# through X11 and Gio's event loop.
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
for n in 24 3000 20000; do
  for i in 1 2 3 4 5; do
    echo -n "lines=$n | "
    flock "$LOCK" timeout 300 xvfb-run -a -s "-screen 0 1920x1080x24" ./term -lat $n 2>&1 | grep "LAT" | tr '\n' ' '; echo
  done
done
