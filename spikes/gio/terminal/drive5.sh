#!/bin/bash
# OSC 8 hover + ctrl+click, and what a height resize does to the content. usage (inside xvfb-run): bash drive5.sh
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
S=shots; mkdir -p $S
shot() { import -window root "$S/$1.png"; }
# --- OSC 8
./term -w 700 -h 200 -c 'printf "plain \e]8;;https://example.com/a\e\\\\LINK-ONE\e]8;;\e\\\\ and \e]8;id=2;file:///etc/hosts\e\\\\LINK-TWO\e]8;;\e\\\\ end\n"; sleep 100' > $S/term5.log 2>&1 &
TP=$!; sleep 4
WID=$(xdotool search --name "terminal spike" | head -1)
xdotool mousemove 350 100; xdotool windowfocus "$WID"; sleep 0.3; xdotool click 1; sleep 0.3
shot t4-osc8-nohover
xdotool keydown ctrl; xdotool mousemove 80 12; sleep 0.3; xdotool mousemove 85 12; sleep 0.5
shot t4-osc8-hover
xdotool click 1; sleep 0.5
xdotool mousemove 215 12; sleep 0.2; xdotool click 1; sleep 0.5
xdotool keyup ctrl
kill $TP 2>/dev/null; sleep 0.5
echo "--- app log (OPEN LINK lines):"; grep "OPEN LINK" $S/term5.log
# --- resize: 60 lines, shrink to half the height, grow back
./term -w 700 -h 500 -c 'seq 1 60; sleep 100' > $S/term6.log 2>&1 &
TP=$!; sleep 4
WID=$(xdotool search --name "terminal spike" | head -1)
shot t1-resize-0-full
xdotool windowsize "$WID" 700 250; sleep 2; shot t1-resize-1-shrunk
xdotool windowsize "$WID" 700 500; sleep 2; shot t1-resize-2-regrown
kill $TP 2>/dev/null
