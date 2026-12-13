#!/bin/bash
# T4: drag selection, triple click, copy (ctrl+shift+c) and paste (ctrl+shift+v) round trip. usage (inside xvfb-run)
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
S=shots; shot() { import -window root "$S/$1.png"; }
key() { xdotool key --clearmodifiers "$@"; sleep 0.4; }
typ() { xdotool type --delay 20 "$1"; sleep 0.4; }
./term -w 700 -h 200 -c 'printf "one two three\nfour five six\nseven eight nine\n"; cat' > $S/term7.log 2>&1 &
TP=$!; sleep 4
WID=$(xdotool search --name "terminal spike" | head -1)
xdotool mousemove 350 150; xdotool windowfocus "$WID"; sleep 0.3; xdotool click 1; sleep 0.3
# drag from "two" (row 0, col 4) to "five" (row 1, col 9): x = 4 + col*8.43
xdotool mousemove 40 12; xdotool mousedown 1; xdotool mousemove 70 20; xdotool mousemove 100 30; xdotool mousemove 120 30; xdotool mouseup 1; sleep 0.4
shot t4-drag-selection
key ctrl+shift+c; xdotool mousemove 40 80; key ctrl+shift+v; key Return; sleep 0.5
shot t4-drag-copy-paste
# triple click on row 2
xdotool mousemove 60 46; xdotool click --repeat 3 --delay 80 1; sleep 0.4
shot t4-triple-click
kill $TP 2>/dev/null
