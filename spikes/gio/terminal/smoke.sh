#!/bin/bash
# quick look: run the terminal on a command and screenshot it. usage (inside xvfb-run): smoke.sh name cmd
cd "$(dirname "$0")"; mkdir -p shots
./term -c "$2" > shots/$1.log 2>&1 &
TP=$!; sleep ${3:-4}
import -window root shots/$1.png
kill $TP 2>/dev/null
