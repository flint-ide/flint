#!/bin/bash
# Drives the Gio terminal spike under xdotool and takes screenshots into shots/.
# usage (inside xvfb-run): bash drive.sh
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
S=shots; mkdir -p $S
shot() { import -window root "$S/$1.png"; }
key() { xdotool key --clearmodifiers "$@"; sleep 0.4; }
typ() { xdotool type --delay 20 "$1"; sleep 0.4; }
./term -w 1000 -h 600 > $S/term.log 2>&1 &
TP=$!
sleep 4
WID=$(xdotool search --name "terminal spike" | head -1)
xdotool mousemove 500 300; xdotool windowfocus "$WID"; sleep 0.3; xdotool click 1; sleep 0.5
printf 'WID=%s\n' "$WID"
# --- vim: alternate screen, cursor keys, resize
cp /home/user/flint/spikes/gio/terminal/main.go /tmp/vimtest.go 2>/dev/null
typ "vim -u NONE -N /tmp/vimtest.go"; key Return; sleep 1.5
shot t1-vim-open
key Down Down Down Right Right; key Page_Down; sleep 0.5
shot t1-vim-cursor-keys
typ "ihello"; key Escape; typ ":set number"; key Return; sleep 0.5
shot t1-vim-edit
xdotool windowsize "$WID" 1400 800; sleep 2; shot t1-vim-resized
xdotool windowsize "$WID" 700 400; sleep 2; shot t1-vim-resized-small
typ ":q!"; key Return; sleep 1
shot t1-vim-exit-restored
# --- less
typ "less /home/user/flint/spikes/gio/terminal/render.go"; key Return; sleep 1
key Next Next; key Down Down; shot t1-less
typ "/recordRow"; key Return; sleep 0.5; shot t1-less-search
typ "q"; sleep 0.5; shot t1-less-exit
# --- top
typ "top"; key Return; sleep 2.5; shot t1-top
typ "q"; sleep 0.5
typ "htop"; key Return; sleep 2.5; shot t1-htop
key F10; sleep 0.5
# --- T3
typ "clear; bash $PWD/t3.sh"; key Return; sleep 2; shot t3-patterns
kill $TP 2>/dev/null
