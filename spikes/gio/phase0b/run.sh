#!/usr/bin/env bash
# Phase 0b on macOS and Linux: build the three Gio prototypes, run the GPU benchmarks at scale 1x and 2x,
# collect everything in one folder with the machine's data, and print a summary.
#
#   ./run.sh                 # everything, 5 runs per configuration (about 30-60 minutes)
#   QUICK=1 ./run.sh         # a few minutes: fewer modes, 2 runs (to check that the kit works)
#
# Environment (all optional):
#   RUNS=5            runs per configuration
#   SCALES="1 2"      scales to measure; the OS decides the real scale (see README), a scale the display
#                     does not have is emulated with SPIKE_UISCALE (window and font, not the OS pixel path)
#   SCALE_METHOD=emulate|xrdb|none   how to reach a scale the OS is not at. xrdb: Linux/X11 only, sets Xft.dpi
#                     (Gio reads it) for the run and puts it back. none: measure only what the OS gives.
#   DRAWS="atlas groups"   editor text rendering: atlas = own glyph cache, groups = Gio's stock text
#   WIN_W/WIN_H       editor window in dp (default 1440x900, the same at every scale)
#   FULLHD=1          also run the editor at 1920x1080 dp (the spike's window; 4K px at 2x)
#   SKIP="editor terminal baseline"   parts to leave out
#   REAL_INPUT=1      Linux/X11 only: also the benchmarks with real X key and wheel events (xtype, xscroll)
#   TAGS=nowayland    Go build tags (Linux: nowayland forces X11/XWayland)
#   OUT=dir           results folder (default results/<host>-<date>)
#   HEADLESS=1        Linux without a display: wrap each run in xvfb-run (smoke test of the kit, software GL)
#   BENCH_LOCK=file   take this flock around every run (shared machines)
set -u
HERE=$(cd "$(dirname "$0")" && pwd)
GIO=$(cd "$HERE/.." && pwd)
OS=$(uname -s)

if [ "$OS" = Darwin ] && [ -z "${P0B_AWAKE:-}" ] && command -v caffeinate >/dev/null; then
  P0B_AWAKE=1 exec caffeinate -dis "$0" "$@"   # keep the display and the machine awake
fi

QUICK=${QUICK:-0}
RUNS=${RUNS:-5}
[ "$QUICK" = 1 ] && RUNS=${RUNS_QUICK:-2}
SCALES=${SCALES:-"1 2"}
SCALE_METHOD=${SCALE_METHOD:-emulate}
DRAWS=${DRAWS:-"atlas groups"}
WIN_W=${WIN_W:-1440}; WIN_H=${WIN_H:-900}
TERM_W=${TERM_W:-1200}; TERM_H=${TERM_H:-700}
BASE_W=${BASE_W:-1400}; BASE_H=${BASE_H:-900}
FULLHD=${FULLHD:-0}
SKIP=${SKIP:-}
REAL_INPUT=${REAL_INPUT:-0}
HEADLESS=${HEADLESS:-0}
BENCH_LOCK=${BENCH_LOCK:-}
TAGS=${TAGS:-}
STAMP=$(date +%Y%m%d-%H%M%S)
OUT=${OUT:-$HERE/results/$(hostname -s 2>/dev/null || echo host)-$STAMP}
mkdir -p "$OUT/bin"
OUT=$(cd "$OUT" && pwd)
BIN=$OUT/bin

log() { echo "$*" | tee -a "$OUT/run.log"; }
skip() { case " $SKIP " in *" $1 "*) return 0;; esac; return 1; }

TMO=""
if command -v timeout >/dev/null; then TMO=timeout; elif command -v gtimeout >/dev/null; then TMO=gtimeout; fi
[ -z "$TMO" ] && log "note: no timeout/gtimeout (macOS: brew install coreutils); runs are not time-limited"

if [ "$HEADLESS" = 1 ]; then
  export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-$(mktemp -d)}; chmod 700 "$XDG_RUNTIME_DIR"
  export LIBGL_ALWAYS_SOFTWARE=1
fi

# The editor's blank-row check (screenshot of the X root window) only works without a window manager,
# i.e. under HEADLESS=1; on a real desktop it is off and E3's blank rows are checked by eye (README).
[ "$HEADLESS" = 1 ] || export SPIKE_BLANKCHECK=0

# one_run SECONDS cmd args...  (stdout and stderr to stdout)
one_run() {
  local t=$1; shift
  [ -n "$TMO" ] && set -- "$TMO" "$t" "$@"
  [ "$HEADLESS" = 1 ] && set -- xvfb-run -a -s "-screen 0 1920x1080x24" "$@"
  [ -n "$BENCH_LOCK" ] && command -v flock >/dev/null && set -- flock "$BENCH_LOCK" "$@"
  "$@" 2>&1
}

# ---------------------------------------------------------------- build
log "== build ($(go version))"
build() { # dir name
  (cd "$GIO/$1" && go build ${TAGS:+-tags "$TAGS"} -o "$BIN/$2" .) >>"$OUT/build.log" 2>&1 || { log "BUILD FAILED: $1 (see $OUT/build.log)"; cat "$OUT/build.log"; exit 1; }
  log "built $1 -> $BIN/$2"
}
build editor editor
build terminal terminal
build baseline baseline
(cd "$HERE/tools/summarize" && go build -o "$BIN/summarize" .) >>"$OUT/build.log" 2>&1 || { log "BUILD FAILED: summarize"; exit 1; }

# ---------------------------------------------------------------- test data
"$BIN/editor" gen -out "$OUT/big.go" -lines 50000 >/dev/null 2>&1 || { log "editor gen failed"; exit 1; }
GOROOT_SRC=$(go env GOROOT)/src
if ! skip terminal; then
  : >"$OUT/50mb.txt"
  while [ "$(wc -c <"$OUT/50mb.txt")" -lt 52428800 ]; do
    find "$GOROOT_SRC" -name '*.go' -type f -print0 | xargs -0 cat 2>/dev/null | head -c 52428800 >>"$OUT/50mb.txt"
  done
  head -c 52428800 "$OUT/50mb.txt" >"$OUT/50mb.tmp" && mv "$OUT/50mb.tmp" "$OUT/50mb.txt"
fi

# ---------------------------------------------------------------- machine
{
  echo "date          $(date)"
  echo "host          $(hostname)"
  echo "go            $(go version)"
  echo "uname         $(uname -a)"
  echo "kit           run.sh RUNS=$RUNS SCALES=\"$SCALES\" SCALE_METHOD=$SCALE_METHOD DRAWS=\"$DRAWS\" HEADLESS=$HEADLESS TAGS=$TAGS"
  if [ "$OS" = Darwin ]; then
    echo "macOS         $(sw_vers -productName) $(sw_vers -productVersion) ($(sw_vers -buildVersion))"
    echo "cpu           $(sysctl -n machdep.cpu.brand_string 2>/dev/null)"
    echo "memory        $(($(sysctl -n hw.memsize 2>/dev/null || echo 0) / 1073741824)) GiB"
    echo "power         $(pmset -g batt 2>/dev/null | head -1) | $(pmset -g batt 2>/dev/null | sed -n 2p)"
    echo "---- GPU and displays (system_profiler SPDisplaysDataType)"
    system_profiler SPDisplaysDataType 2>/dev/null
    echo "---- Xcode command line tools: $(xcode-select -p 2>&1)"
  else
    . /etc/os-release 2>/dev/null && echo "distro        $PRETTY_NAME"
    echo "kernel        $(uname -r)"
    echo "cpu           $(grep -m1 'model name' /proc/cpuinfo 2>/dev/null | cut -d: -f2)"
    echo "session       XDG_SESSION_TYPE=${XDG_SESSION_TYPE:-} XDG_CURRENT_DESKTOP=${XDG_CURRENT_DESKTOP:-} WAYLAND_DISPLAY=${WAYLAND_DISPLAY:-} DISPLAY=${DISPLAY:-}"
    echo "gio backend   $([ -n "${WAYLAND_DISPLAY:-}" ] && [ "$HEADLESS" != 1 ] && case "$TAGS" in *nowayland*) echo X11;; *) echo Wayland;; esac || echo X11)"
    echo "---- GPU"
    command -v lspci >/dev/null && lspci 2>/dev/null | grep -iE 'vga|3d|display'
    echo "---- renderer (eglinfo / glxinfo)"
    if command -v eglinfo >/dev/null; then eglinfo -B 2>/dev/null | grep -iE 'renderer|vendor|version' | head -8; fi
    if command -v glxinfo >/dev/null; then glxinfo -B 2>/dev/null | grep -iE 'renderer|vendor|direct rendering|version' | head -6; fi
    echo "---- Vulkan (Gio uses Vulkan before EGL when a Vulkan driver exists; TAGS=novulkan forces EGL)"
    if command -v vulkaninfo >/dev/null; then vulkaninfo --summary 2>/dev/null | grep -iE 'deviceName|driverName|apiVersion|deviceType' | head -8; else echo "vulkaninfo not installed (apt install vulkan-tools): cannot tell"; fi
    echo "---- scale"
    command -v xrdb >/dev/null && xrdb -query 2>/dev/null | grep -i 'dpi'
    command -v gsettings >/dev/null && echo "gnome text-scaling-factor $(gsettings get org.gnome.desktop.interface text-scaling-factor 2>/dev/null)" && echo "gnome scaling-factor $(gsettings get org.gnome.desktop.interface scaling-factor 2>/dev/null)"
    command -v xrandr >/dev/null && xrandr --current 2>/dev/null | head -6
    command -v kscreen-doctor >/dev/null && kscreen-doctor -o 2>/dev/null | head -12
    command -v wlr-randr >/dev/null && wlr-randr 2>/dev/null | head -12
  fi
} >"$OUT/machine.txt" 2>&1
case "$(cat "$OUT/machine.txt")" in
  *llvmpipe*|*softpipe*|*swrast*) log "WARNING: the renderer is a software rasterizer (llvmpipe/softpipe): this is not a GPU run. See machine.txt." ;;
esac
log "machine data: $OUT/machine.txt"

# ---------------------------------------------------------------- scale
# probe prints Gio's px per dp for this display (a 1 second run of the editor).
probe() {
  one_run 120 env SPIKE_UISCALE= "$BIN/editor" bench -mode open -n 1 -file "$OUT/big.go" -w 600 -h 400 \
    | sed -n 's/^RESULT .*"px_per_dp":\([0-9.]*\).*/\1/p' | head -1
}

X11_DPI_OLD=""
set_x11_dpi() { # dpi
  command -v xrdb >/dev/null || return 1
  [ "${XDG_SESSION_TYPE:-}" = wayland ] && [ "$HEADLESS" != 1 ] && case "$TAGS" in *nowayland*) ;; *) return 1;; esac
  [ -z "$X11_DPI_OLD" ] && X11_DPI_OLD=$(xrdb -query 2>/dev/null | sed -n 's/^Xft.dpi:[[:space:]]*//p' | head -1)
  [ -z "$X11_DPI_OLD" ] && X11_DPI_OLD=96
  echo "Xft.dpi: $1" | xrdb -merge
}
restore_x11_dpi() { [ -n "$X11_DPI_OLD" ] && echo "Xft.dpi: $X11_DPI_OLD" | xrdb -merge; }
trap restore_x11_dpi EXIT

NATIVE=$(probe)
if [ -z "$NATIVE" ]; then
  log "cannot start the editor (no display, or Gio could not open a window). First lines of the output:"
  one_run 60 "$BIN/editor" bench -mode open -n 1 -file "$OUT/big.go" -w 600 -h 400 | head -20 | tee -a "$OUT/run.log"
  exit 1
fi
log "== this display: Gio's px per dp = $NATIVE"

fcmp() { awk -v a="$1" -v b="$2" 'BEGIN{d=a-b; if(d<0)d=-d; exit !(d<0.06)}'; } # |a-b| < 0.06

# ---------------------------------------------------------------- series
EDITOR_MODES="open:-mode open -n 5|type-end:-mode type -pos end -n 200|type-mid:-mode type -pos mid -n 200|cursors:-mode cursors -pos mid -n 150|scroll-wheel:-mode scroll -step wheel -n 300|scroll-page:-mode scroll -step page -n 300|scroll-jump:-mode scroll -step jump -n 150|flow:-mode flow -n 400"
[ "$REAL_INPUT" = 1 ] && EDITOR_MODES="$EDITOR_MODES|xtype-mid:-mode xtype -pos mid -n 150|xscroll:-mode xscroll -n 300"
[ "$QUICK" = 1 ] && EDITOR_MODES="type-mid:-mode type -pos mid -n 100|scroll-wheel:-mode scroll -step wheel -n 100|flow:-mode flow -n 150"

BASE_VARIANTS="wheel22:-rowsperstep 6 -rowh 22|sweep22:-rowsperstep 0 -rowh 22|wheel39:-rowsperstep 6 -rowh 39.1|control22:-rowsperstep -1 -rowh 22"
[ "$QUICK" = 1 ] && BASE_VARIANTS="wheel22:-rowsperstep 6 -rowh 22|control22:-rowsperstep -1 -rowh 22"

run_editor() { # tagdir uiscale w h
  local td=$1 uis=$2 w=$3 h=$4 d spec name flags i
  local -a specs
  IFS='|' read -r -a specs <<<"$EDITOR_MODES"
  mkdir -p "$td/editor"
  for d in $DRAWS; do
    for spec in "${specs[@]}"; do
      name=${spec%%:*}; flags=${spec#*:}
      i=1
      while [ "$i" -le "$RUNS" ]; do
        log "   editor $d $name run $i/$RUNS"
        # shellcheck disable=SC2086
        one_run 900 env SPIKE_UISCALE="$uis" SPIKE_DRAW="$d" "$BIN/editor" bench -file "$OUT/big.go" -w "$w" -h "$h" $flags >"$td/editor/$d-$name-$i.log"
        i=$((i + 1))
      done
    done
  done
}

run_terminal() { # tagdir uiscale
  local td=$1 uis=$2 i name flags
  local -a cs
  mkdir -p "$td/terminal"
  # real programs on a pty (macOS, Linux) and the built-in source (every OS, the only one on Windows)
  local cases="pty-seq2M|-bench seq 1 2000000|pty-cat50|-bench cat $OUT/50mb.txt|synth-seq2M|-synth seq:2000000|synth-dense50|-synth dense:50"
  [ "$QUICK" = 1 ] && cases="pty-seq2M|-bench seq 1 200000|synth-seq2M|-synth seq:200000"
  IFS='|' read -r -a cs <<<"$cases"
  local n=0
  while [ $n -lt ${#cs[@]} ]; do
    name=${cs[$n]}; flags=${cs[$((n + 1))]}; n=$((n + 2))
    i=1
    while [ "$i" -le "$RUNS" ]; do
      log "   terminal $name run $i/$RUNS"
      case "$flags" in
        -bench*) one_run 900 env SPIKE_UISCALE="$uis" "$BIN/terminal" -w "$TERM_W" -h "$TERM_H" -bench "${flags#-bench }" >"$td/terminal/$name-$i.log" ;;
        -synth*) one_run 900 env SPIKE_UISCALE="$uis" "$BIN/terminal" -w "$TERM_W" -h "$TERM_H" -synth "${flags#-synth }" >"$td/terminal/$name-$i.log" ;;
      esac
      i=$((i + 1))
    done
  done
}

run_baseline() { # tagdir uiscale
  local td=$1 uis=$2 spec name flags i
  local -a specs
  IFS='|' read -r -a specs <<<"$BASE_VARIANTS"
  mkdir -p "$td/baseline"
  for spec in "${specs[@]}"; do
    name=${spec%%:*}; flags=${spec#*:}
    : >"$td/baseline/$name.jsonl"
    i=0
    while [ "$i" -le "$RUNS" ]; do # run 0 is the warm-up
      log "   baseline $name run $i/$RUNS"
      # shellcheck disable=SC2086
      one_run 300 env SPIKE_UISCALE="$uis" "$BIN/baseline" -scroll $flags -w "$BASE_W" -h "$BASE_H" "$GOROOT_SRC" | grep '^{' >>"$td/baseline/$name.jsonl"
      i=$((i + 1))
    done
  done
}

for S in $SCALES; do
  UIS=1; NOTE="the display's own scale"
  if fcmp "$S" "$NATIVE"; then
    TAG="${S}x-native"
  else
    TAG=""
    if [ "$SCALE_METHOD" = xrdb ] && set_x11_dpi "$(awk -v s="$S" 'BEGIN{printf "%d", 96*s}')"; then
      sleep 1
      N2=$(probe)
      if [ -n "$N2" ] && fcmp "$S" "$N2"; then TAG="${S}x-native"; NOTE="Xft.dpi set for this run"; fi
    fi
    if [ -z "$TAG" ]; then
      restore_x11_dpi
      if [ "$SCALE_METHOD" = none ]; then log "== scale ${S}x skipped (SCALE_METHOD=none, the display is at ${NATIVE}x)"; continue; fi
      UIS=$(awk -v s="$S" -v n="$NATIVE" 'BEGIN{printf "%.4f", s/n}')
      TAG="${S}x-emulated"; NOTE="emulated with SPIKE_UISCALE=$UIS on a display at ${NATIVE}x: font and window scaled, not the OS pixel path"
    fi
  fi
  log "== scale ${S}x: $TAG ($NOTE)"
  TD=$OUT/$TAG
  mkdir -p "$TD"
  printf 'tag=%s\nscale=%s\nnative=%s\nuiscale=%s\nnote=%s\neditor_window_dp=%sx%s\nterminal_window_dp=%sx%s\nbaseline_window_dp=%sx%s\nruns=%s\n' \
    "$TAG" "$S" "$NATIVE" "$UIS" "$NOTE" "$WIN_W" "$WIN_H" "$TERM_W" "$TERM_H" "$BASE_W" "$BASE_H" "$RUNS" >"$TD/meta.txt"
  skip editor || run_editor "$TD" "$UIS" "$WIN_W" "$WIN_H"
  skip terminal || run_terminal "$TD" "$UIS"
  skip baseline || run_baseline "$TD" "$UIS"
  if [ "$FULLHD" = 1 ] && ! skip editor; then
    TDF=$OUT/$TAG-fullhd
    mkdir -p "$TDF"
    sed 's/^tag=.*/tag='"$TAG"'-fullhd/; s/^editor_window_dp=.*/editor_window_dp=1920x1080/' "$TD/meta.txt" >"$TDF/meta.txt"
    log "== scale ${S}x, editor at 1920x1080 dp"
    run_editor "$TDF" "$UIS" 1920 1080
  fi
  restore_x11_dpi
done

# ---------------------------------------------------------------- summary
"$BIN/summarize" "$OUT" >"$OUT/summary.txt" 2>&1
cat "$OUT/summary.txt"
( cd "$(dirname "$OUT")" && tar czf "$OUT.tar.gz" --exclude=bin --exclude=big.go --exclude=50mb.txt "$(basename "$OUT")" ) && log "== send back: $OUT.tar.gz (and the IME log files and screenshots, README)"
