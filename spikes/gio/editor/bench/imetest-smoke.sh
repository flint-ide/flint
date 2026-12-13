#!/bin/sh
# Smoke test of the phase 0b IME test screen on Linux/X11: IBus + ibus-hangul under Xvfb,
# keys sent with xdotool. Prints the event log; the screenshot shows the screen.
#   xvfb-run -a -s "-screen 0 1920x1080x24" bench/imetest-smoke.sh [shot.png]
# (same setup as bench/ime.sh; needs ibus, ibus-hangul, xdotool, imagemagick)
set -e
cd "$(dirname "$0")/.."
export GSETTINGS_BACKEND=keyfile
gsettings set org.freedesktop.ibus.engine.hangul initial-input-mode 'hangul'
gsettings set org.freedesktop.ibus.engine.hangul disable-latin-mode true
export XMODIFIERS=@im=ibus
exec dbus-run-session -- sh -c '
  ibus-daemon --daemonize --replace --xim --panel=disable
  sleep 3
  ibus engine hangul
  LOG=${TMPDIR:-/tmp}/imetest-smoke.log
  ${EDITOR_BIN:-./editor} imetest -log "$LOG" &
  PID=$!
  sleep 4
  xdotool mousemove 400 300 click 1; sleep 0.5
  for k in g k s; do xdotool key $k; sleep 0.4; done
  import -window root "${1:-bench/results/imetest-smoke.png}"
  xdotool key space; sleep 0.5
  xdotool key F3; sleep 0.5
  kill $PID 2>/dev/null || true
  cat "$LOG"
' sh "$@"
