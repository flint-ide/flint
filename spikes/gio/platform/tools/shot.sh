#!/bin/bash
# tools/shot.sh <out.png> <viewsflags...>   (needs xvfb imagemagick); BIN=path of the built cmd/views
here=$(cd "$(dirname "$0")/.." && pwd)
out=$1; shift
BIN=${BIN:-/tmp/flint-gio-views}
[ -x "$BIN" ] || go build -o "$BIN" "$here/cmd/views" || exit 1
xvfb-run -a -s "-screen 0 1920x1080x24" bash -c "$BIN $* 2>/tmp/gio-views.err & pid=\$!; sleep 4; import -window root /tmp/gio-full.png; kill \$pid"
convert /tmp/gio-full.png -crop 900x640+0+0 +repage "$out"
