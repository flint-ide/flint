#!/bin/bash
# Dump the AT-SPI tree of a program under Xvfb + a private D-Bus session + at-spi bus.
#   tools/atspi.sh <program> [args]        e.g.  go build -o /tmp/a11y ./cmd/a11y && tools/atspi.sh /tmp/a11y
# Needs: xvfb at-spi2-core python3-pyatspi (the distro's python3.12, not a venv).
set -e
here=$(cd "$(dirname "$0")" && pwd)
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-$(mktemp -d)}; chmod 700 "$XDG_RUNTIME_DIR"
prog="$*"
exec xvfb-run -a -s "-screen 0 1920x1080x24" dbus-run-session -- bash -c "
/usr/libexec/at-spi-bus-launcher --launch-immediately & sleep 1
$prog 2>/dev/null & pid=\$!
sleep 6
/usr/bin/python3.12 -I $here/atspi_dump.py
kill \$pid"
