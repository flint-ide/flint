#!/bin/bash
# tools/shot.sh <view> <out.png> [flags of cmd/views]   (needs xvfb imagemagick)
here=$(cd "$(dirname "$0")/.." && pwd)
v=$1; out=$2; shift 2
go build -o /tmp/flint-views "$here/cmd/views" || exit 1
xvfb-run -a -s "-screen 0 1920x1080x24" bash -c "/tmp/flint-views -view $v $* 2>/dev/null & pid=\$!; sleep 4; import -window root /tmp/flint-full.png; kill \$pid"
convert /tmp/flint-full.png -crop 900x640+0+0 +repage "$out"
