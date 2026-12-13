#!/bin/sh
# E6 on Linux/X11: a real IBus session with the Hangul engine under Xvfb.
#   xvfb-run -a -s "-screen 0 1920x1080x24" bench/ime.sh [shot.png]
# Needs: apt-get install ibus ibus-hangul (dbus-daemon is already there).
set -e
cd "$(dirname "$0")/.."
export GSETTINGS_BACKEND=keyfile   # shared by gsettings and the engine (no dconf here)
gsettings set org.freedesktop.ibus.engine.hangul initial-input-mode 'hangul'
gsettings set org.freedesktop.ibus.engine.hangul disable-latin-mode true
export XMODIFIERS=@im=ibus         # Gio's X11 backend only starts IBus with this
exec dbus-run-session -- sh -c '
  ibus-daemon --daemonize --replace --xim --panel=disable
  sleep 3
  ibus engine hangul; echo "engine: $(ibus engine)" >&2
  GIO_DEBUG=ime ${EDITOR_BIN:-./editor} bench -mode ime -shot "${1:-bench/results/ime.png}"
' sh "$@"
