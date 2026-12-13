#!/bin/bash
# tools/wayland.sh <out.png> <secs> <program...>  — runs the program on Gio's native Wayland backend,
# inside weston (x11 backend, nested in Xvfb), and screenshots the Xvfb root.
out=$1; secs=$2; shift 2
export XDG_RUNTIME_DIR=$(mktemp -d); chmod 700 $XDG_RUNTIME_DIR
xvfb-run -a -s "-screen 0 1920x1080x24" dbus-run-session -- bash -c "
weston --backend=x11-backend.so --socket=wl-gio --width=1000 --height=700 --no-config $WESTON_ARGS 2>/tmp/weston.log & wp=\$!
sleep 3
WAYLAND_DISPLAY=wl-gio GIO_BACKEND= $* 2>&1 | grep -v 'libEGL' & pid=\$!
sleep $secs; 
$POST
import -window root /tmp/wl-full.png
kill \$pid \$wp 2>/dev/null; wait 2>/dev/null"
convert /tmp/wl-full.png -crop 1000x700+0+0 +repage $out
