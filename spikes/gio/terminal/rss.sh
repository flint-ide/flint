#!/bin/bash
# peak RSS (kB) of the terminal process tree for one -bench run. usage: ./rss.sh "seq 1 20000"
cd "$(dirname "$0")"
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/tmp/claude-0/s/089423011416/scratchpad/xdg}
LOCK=${BENCH_LOCK:-/tmp/claude-0/s/089423011416/scratchpad/bench.lock}
flock "$LOCK" xvfb-run -a -s "-screen 0 1920x1080x24" python3 -c '
import resource,subprocess,sys
p=subprocess.run(["./term","-bench",sys.argv[1]],capture_output=True,text=True)
print([l for l in p.stdout.splitlines() if "RESULT" in l][0][:70])
print("peak_rss_kb(children max)=",resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss)' "$1" 2>&1 | grep -v libEGL
