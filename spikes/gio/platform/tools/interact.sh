#!/bin/bash
# tools/interact.sh — drives cmd/views with xdotool under Xvfb and saves shots/*.png.
# The window has no WM, so it sits at 0,0 (900x640): coordinates are window coordinates.
here=$(cd "$(dirname "$0")/.." && pwd)
BIN=${BIN:-/tmp/flint-gio-views}
[ -x "$BIN" ] || go build -o "$BIN" "$here/cmd/views" || exit 1
export XDG_RUNTIME_DIR=$(mktemp -d); chmod 700 $XDG_RUNTIME_DIR
run() { # name view  then xdotool script on stdin
  local name=$1 view=$2
  xvfb-run -a -s "-screen 0 1920x1080x24" bash -c "
    $BIN -view $view 2>/tmp/gio-$name.err & pid=\$!
    sleep 3
    shot() { sleep 0.8; import -window root /tmp/gio-$name-\$1.png; convert /tmp/gio-$name-\$1.png -crop 900x640+0+0 +repage $here/shots/\$1.png; }
    mm() { xdotool mousemove \$1 \$2; sleep 0.3; xdotool mousemove \$((\$1+1)) \$((\$2+1)); sleep 0.3; }
    click() { mm \$1 \$2; xdotool click \${3:-1}; }
    $(cat)
    kill \$pid"
}
export -f run 2>/dev/null
case $1 in
tree) run tree tree-docker <<'X'
click 12 11
sleep 0.6
shot tree-docker-expanded
mm 400 11
sleep 0.9
shot tree-docker-tooltip
click 400 11 3
shot tree-docker-menu
click 80 100
shot tree-docker-menu-click
X
;;
table) run table table <<'X'
click 330 16
shot table-sorted-by-points
click 330 16
click 330 16
click 100 50 3
shot table-row-menu
click 150 70
shot table-row-action
click 600 400
mm 150 40
xdotool click --repeat 2 --delay 80 1
shot table-double-click
X
;;
form) run form form <<'X'
click 60 529
shot form-client-validation
click 200 407
xdotool type --delay 30 "good-label"
xdotool key Return
xdotool type --delay 30 "BAD"
click 200 323
xdotool type --delay 30 "bad host!"
click 200 259
xdotool key ctrl+a
xdotool type --delay 30 "99"
click 200 97
xdotool type --delay 30 "hi @bob"
shot form-client-validation2
click 40 194
shot form-dropdown
click 40 235
click 200 390
xdotool key ctrl+a
xdotool type --delay 30 "good-label"
click 200 306
xdotool key ctrl+a
xdotool type --delay 30 "example.com"
click 200 242
xdotool key ctrl+a
xdotool type --delay 30 "5"
click 60 529
shot form-server-errors
click 200 80
xdotool key ctrl+a
xdotool type --delay 30 "all good"
click 60 565
shot form-submitted
X
;;
esac
