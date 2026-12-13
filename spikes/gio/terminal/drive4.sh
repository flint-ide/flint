#!/bin/bash
# htop (mouse + keys) and scrollback depth.
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
S=shots
shot() { import -window root "$S/$1.png"; }
key() { xdotool key --clearmodifiers "$@"; sleep 0.4; }
typ() { xdotool type --delay 20 "$1"; sleep 0.4; }
./term -w 900 -h 400 > $S/term4.log 2>&1 &
TP=$!
sleep 4
WID=$(xdotool search --name "terminal spike" | head -1)
xdotool mousemove 450 200; xdotool windowfocus "$WID"; sleep 0.3; xdotool click 1; sleep 0.5
typ "seq 1 5000"; key Return; sleep 25     # UI backlog drains
for i in $(seq 1 400); do xdotool click 4; done; sleep 3
shot t5-scrollback-top
typ "clear"; key Return; sleep 1
typ "htop"; key Return; sleep 3; shot t1-htop
xdotool mousemove 300 150; xdotool click 1; sleep 0.5; key Down Down; sleep 0.5; shot t1-htop-mouse-keys
key F10; sleep 0.5
kill $TP 2>/dev/null
