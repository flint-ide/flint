#!/usr/bin/env bash
# B3 for the Gio shell: ONE run (b3.sh does warm-up + repetitions under the lock).
# usage: b3-gio.sh GIO_BIN [shell flags...]   (project from $PROJ); prints the shell's JSON line
set -u
BIN=$1; shift
export XDG_RUNTIME_DIR=$(mktemp -d); chmod 700 "$XDG_RUNTIME_DIR"
PROJ=${PROJ:-$(cd /home/user/flint && go env GOROOT)/src}
LIBGL_ALWAYS_SOFTWARE=1 xvfb-run -a -s "-screen 0 1920x1080x24" "$BIN" "$@" "$PROJ" 2>/dev/null | grep '^{'
rm -rf "$XDG_RUNTIME_DIR"
