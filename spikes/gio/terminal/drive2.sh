#!/bin/bash
# T4/T5 driving: mouse reporting, bracketed paste, selection+copy+paste round trip, scrollback depth, htop.
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
S=shots; mkdir -p $S
shot() { import -window root "$S/$1.png"; }
key() { xdotool key --clearmodifiers "$@"; sleep 0.4; }
typ() { xdotool type --delay 20 "$1"; sleep 0.4; }
./term -w 900 -h 500 > $S/term2.log 2>&1 &
TP=$!
sleep 4
WID=$(xdotool search --name "terminal spike" | head -1)
xdotool mousemove 450 250; xdotool windowfocus "$WID"; sleep 0.3; xdotool click 1; sleep 0.5
# mouse reporting (SGR 1006): click at pixel (200,100), then (400,300), right click, wheel up
typ "clear; printf '\\e[?1000h\\e[?1006h'; cat -v"; key Return; sleep 0.5
xdotool mousemove 200 100; xdotool click 1; sleep 0.3
xdotool mousemove 400 300; xdotool click 3; sleep 0.3
xdotool click 4; sleep 0.3
xdotool mousemove 300 200; xdotool mousedown 1; xdotool mousemove 330 220; xdotool mouseup 1; sleep 0.3   # drag
shot t4-mouse-reporting
key ctrl+c; typ "printf '\\e[?1000l\\e[?1006l'"; key Return
# bracketed paste + selection/copy: select the first line text by double click, copy, paste into cat -v
typ "clear; printf '\\e[?2004h'; cat -v"; key Return; sleep 0.3
typ "alpha-bravo charlie"; key Return; sleep 0.3
# double-click on 'bravo' (row 2, around x=100)
xdotool mousemove 100 40; xdotool click --repeat 2 --delay 80 1; sleep 0.5
shot t4-selection
key ctrl+shift+c; sleep 0.3
key ctrl+shift+v; sleep 0.5
shot t4-copy-paste
key ctrl+c; sleep 0.3
# scrollback depth: print 5000 numbered lines, then wheel to the top
typ "clear; seq 1 5000"; key Return; sleep 4
for i in $(seq 1 150); do xdotool click 4; done; sleep 1
shot t5-scrollback-top
# htop
typ "clear; htop"; key Return; sleep 3; shot t1-htop
xdotool mousemove 300 200; xdotool click 1; sleep 0.5; key Down Down; sleep 0.5; shot t1-htop-mouse-keys
key F10; sleep 0.5
kill $TP 2>/dev/null
