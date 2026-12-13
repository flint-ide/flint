#!/bin/bash
# T4 second pass, clean state each step: selection (double click), copy, bracketed paste, wheel in less (alt screen).
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
S=shots
shot() { import -window root "$S/$1.png"; }
key() { xdotool key --clearmodifiers "$@"; sleep 0.4; }
typ() { xdotool type --delay 20 "$1"; sleep 0.4; }
./term -w 900 -h 300 > $S/term3.log 2>&1 &
TP=$!
sleep 4
WID=$(xdotool search --name "terminal spike" | head -1)
xdotool mousemove 450 150; xdotool windowfocus "$WID"; sleep 0.3; xdotool click 1; sleep 0.5
typ "clear; printf '\\e[?2004h'; cat -v"; key Return; sleep 0.3
typ "alpha-bravo charlie"; key Return; sleep 0.3
xdotool mousemove 60 28; xdotool click --repeat 2 --delay 80 1; sleep 0.6
shot t4-selection
key ctrl+shift+c; sleep 0.3
shot t4-after-copy
key ctrl+shift+v; sleep 0.6; key Return; sleep 0.5
shot t4-bracketed-paste
key ctrl+d
# wheel over less (alt screen, no mouse tracking): should become cursor keys
typ "clear; seq 1 300 | less"; key Return; sleep 1
for i in 1 2 3 4 5; do xdotool click 5; done; sleep 0.8
shot t4-wheel-in-less
key q
kill $TP 2>/dev/null
