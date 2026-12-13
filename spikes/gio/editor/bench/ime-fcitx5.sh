#!/bin/sh
# E6 on Linux/X11 with Fcitx 5 (Hangul) through its IBus-compatible frontend,
# which is the only way Gio's X11 backend can reach Fcitx (it has no XIM).
#   xvfb-run -a -s "-screen 0 1920x1080x24" bench/ime-fcitx5.sh [shot.png]
# Needs: apt-get install fcitx5 fcitx5-hangul. Uses a throwaway HOME.
set -e
cd "$(dirname "$0")/.."
H=$(mktemp -d)
mkdir -p "$H/.config/fcitx5"
cat > "$H/.config/fcitx5/profile" <<'P'
[Groups/0]
Name=Default
Default Layout=us
DefaultIM=hangul

[Groups/0/Items/0]
Name=keyboard-us
Layout=

[Groups/0/Items/1]
Name=hangul
Layout=

[GroupOrder]
0=Default
P
cat > "$H/.config/fcitx5/config" <<'P'
[Behavior]
ActiveByDefault=True
ShareInputState=All
P
export HOME="$H" XMODIFIERS=@im=ibus
exec dbus-run-session -- sh -c '
  fcitx5 -d --verbose=*=5 --disable=wayland,waylandim,kimpanel,notificationitem,classicui 2>"$HOME/fcitx5.log"
  sleep 3
  ls "$HOME/.config/ibus/bus" >&2; echo "fcitx log: $HOME/fcitx5.log" >&2 || echo "no ibus address file" >&2
  dbus-monitor --session "interface='org.freedesktop.IBus.InputContext',member='SetCursorLocation'" > "$HOME/monitor.log" 2>&1 &
  echo "dbus monitor log: $HOME/monitor.log" >&2
  GIO_DEBUG=ime ${EDITOR_BIN:-./editor} bench -mode ime -shot "${1:-bench/results/ime-fcitx5.png}"
' sh "$@"
