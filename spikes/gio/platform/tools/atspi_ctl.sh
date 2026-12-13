#!/bin/bash
# Like atspi.sh, but also lists the program's X11 windows (proof it is running and mapped)
# and, with CONTROL=1, a control client (GTK3 via python3-gi) that must show up on the bus.
here=$(cd "$(dirname "$0")" && pwd)
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-$(mktemp -d)}; chmod 700 "$XDG_RUNTIME_DIR"
prog="$*"
exec xvfb-run -a -s "-screen 0 1920x1080x24" dbus-run-session -- bash -c "
/usr/libexec/at-spi-bus-launcher --launch-immediately & sleep 1
$prog 2>/tmp/prog.err & pid=\$!
sleep 6
echo window: \$(xdotool search --name "${WIN:-a11y}" | head -1)
/usr/bin/python3.12 -I $here/atspi_dump.py
kill \$pid"
