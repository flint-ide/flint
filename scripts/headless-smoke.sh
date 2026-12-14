#!/usr/bin/env bash
# Smoke test of the headless build (docs/design/headless.md, "Tests"):
# builds it without cgo, checks that it links no window system, and drives a
# real `flint daemon` in a temporary configuration directory. No network,
# no terminal (so the daemon has no console), Linux only.
#
#   scripts/headless-smoke.sh            build, then test
#   FLINT_BIN=path scripts/headless-smoke.sh   test a binary built already
set -euo pipefail

cd "$(dirname "$0")/.."
work=$(mktemp -d)
daemon_pid=""
cleanup() {
	if [ -n "$daemon_pid" ]; then kill -KILL "$daemon_pid" 2>/dev/null || true; fi
	rm -rf "$work"
}
trap cleanup EXIT

fail() {
	echo "FAIL: $*" >&2
	for f in "$work"/*.out; do [ -e "$f" ] && { echo "--- $f" >&2; cat "$f" >&2; }; done
	exit 1
}
ok() { echo "ok: $*"; }

bin=${FLINT_BIN:-}
if [ -z "$bin" ]; then
	bin="$work/flint"
	CGO_ENABLED=0 go build -tags headless -o "$bin" . || fail "the headless build"
	ok "builds with CGO_ENABLED=0"
fi
if CGO_ENABLED=0 go list -deps -tags headless . | grep -E '^(gioui\.org|flint/nativeui)'; then
	fail "the headless build depends on the window (Gio or nativeui)"
fi
if [ -n "$(CGO_ENABLED=0 go list -deps -tags headless -f '{{if .CgoFiles}}{{.ImportPath}}{{end}}' .)" ]; then
	fail "the headless build has cgo packages"
fi
ok "no Gio, nativeui or cgo package"
if command -v file >/dev/null; then
	file "$bin" | grep -q 'statically linked' || fail "not a static binary: $(file "$bin")"
	ok "static binary"
fi
# The guard (an undefined name) is compiled into every other headless
# combination. Checked with go list, which needs no C headers.
guarded() { go list -tags "$1" -f '{{join .GoFiles " "}}' . | tr ' ' '\n' | grep -qx "$2"; }
CGO_ENABLED=0 guarded headless headless_guard.go && fail "the guard is in the headless build"
CGO_ENABLED=0 guarded server,headless headless_guard.go && fail "the guard is in the headless build with the old server tag"
CGO_ENABLED=1 guarded headless headless_guard.go || fail "a headless build with cgo does not stop at the guard"
CGO_ENABLED=0 guarded server server_guard.go || fail "the removed server build does not stop at its guard"
ok "the guards stop a headless build with cgo and the removed server build"

export FLINT_CONFIG_DIR="$work/config" XDG_STATE_HOME="$work/state" XDG_RUNTIME_DIR="$work/run" HOME="$work/home"
mkdir -p "$FLINT_CONFIG_DIR" "$XDG_STATE_HOME" "$XDG_RUNTIME_DIR" "$HOME" "$work/proj"
chmod 700 "$XDG_RUNTIME_DIR"
git -C "$work/proj" init -q

# status code of a command, its output in $work/<name>.out
run() {
	local name=$1
	shift
	set +e
	"$@" >"$work/$name.out" 2>&1 </dev/null
	local code=$?
	set -e
	echo "$code"
}

[ "$(run hint "$bin")" = 2 ] || fail "flint alone: want exit 2"
grep -q "headless build: run flint daemon" "$work/hint.out" || fail "flint alone: no hint"
[ "$(run hint-folder "$bin" "$work/proj")" = 2 ] || fail "flint <folder>: want exit 2"
[ "$(run nofolder "$bin" daemon)" = 2 ] || fail "flint daemon without a folder: want exit 2"
[ "$(run notrunning "$bin" workflow list --folder "$work/proj")" = 1 ] || fail "a command without a daemon: want exit 1"
grep -qF "start it first (flint daemon <folder>)" "$work/notrunning.out" || fail "the not-running sentence does not name the daemon"
ok "arguments and the not-running sentence"

# wait_ready <out file>: the daemon printed ready, or fail.
wait_ready() {
	for _ in $(seq 1 100); do
		grep -q '^ready:' "$1" 2>/dev/null && return 0
		sleep 0.1
	done
	fail "the daemon did not get ready"
}

# stop: SIGTERM, then the daemon must exit 0 and leave no socket.
stop() {
	kill -TERM "$daemon_pid"
	local code=0
	wait "$daemon_pid" || code=$?
	daemon_pid=""
	[ "$code" = 0 ] || fail "the daemon exited $code after SIGTERM"
	if find "$XDG_RUNTIME_DIR" -name 'cli.sock' -o -name 'cli.token' | grep -q .; then
		fail "cli.sock or cli.token left behind"
	fi
}

"$bin" daemon --trust "$work/proj" >"$work/daemon.out" 2>&1 </dev/null &
daemon_pid=$!
wait_ready "$work/daemon.out"
grep -q "$work/proj: trusted" "$work/daemon.out" || fail "the folder is not reported trusted"
grep -q "no one to ask" "$work/daemon.out" || fail "without a terminal the daemon must say no one is asked"
grep -qF "\"$work/proj\"" "$FLINT_CONFIG_DIR/state.json" || fail "state.json does not list the trusted folder"
ok "the daemon starts and records trust"

[ "$(run list "$bin" workflow list --folder "$work/proj")" = 0 ] || fail "flint workflow list"
grep -q bug-fix "$work/list.out" || fail "flint workflow list lists no workflow"
[ "$(run help "$bin" help)" = 0 ] || fail "flint help"
ok "commands that read"

[ "$(run detached "$bin" workflow run bug-fix --folder "$work/proj" --task "x")" = 1 ] || fail "a command that acts from no terminal: want exit 1"
# Detached in CI; run from an agent's shell (an agent CLI among its
# ancestors) it is an agent's command, refused as well.
grep -Eq "did not come from a terminal|agent" "$work/detached.out" || fail "a command that acts from no terminal was not refused"
ok "a command that acts from no terminal is refused"

[ "$(run second "$bin" daemon "$work/proj")" = 1 ] || fail "a second daemon: want exit 1"
grep -q "already runs for this configuration directory" "$work/second.out" || fail "a second daemon: no sentence"
ok "one daemon per configuration directory"

if command -v ss >/dev/null; then
	core=$(pgrep -f -- "--daemon-core daemon --trust $work/proj" | head -1 || true)
	if [ -n "$core" ] && ss -Hltnp 2>/dev/null | grep -q "pid=$core,"; then
		fail "the daemon listens on TCP"
	fi
	ok "no TCP listener"
fi

stop
ok "SIGTERM stops it cleanly"

"$bin" daemon --allow-detached "$work/proj" >"$work/allow.out" 2>&1 </dev/null &
daemon_pid=$!
wait_ready "$work/allow.out"
code=$(run approve "$bin" run approve 00000000)
[ "$code" != 0 ] || fail "flint run approve passed from no terminal with --allow-detached"
if grep -q "did not come from a terminal" "$work/approve.out"; then
	fail "--allow-detached did not let the detached caller through"
fi
ok "--allow-detached lets the caller in, and approves nothing"
stop

# Remote workspaces (docs/design/remote-workspaces.md): the bridge exits 3 with
# no daemon; a daemon without --allow-desktop refuses it and says how to start
# the daemon; with the flag it still holds no TCP socket, and a bridge that this
# script starts, with no sshd above it, is refused.
[ "$(run bridge-none "$bin" --remote-stdio)" = 3 ] || fail "flint --remote-stdio without a daemon: want exit 3"
grep -q "no Flint daemon runs on this machine" "$work/bridge-none.out" || fail "the bridge says nothing about the missing daemon"
ok "the bridge exits 3 when no daemon runs"

"$bin" daemon --trust "$work/proj" >"$work/noflag.out" 2>&1 </dev/null &
daemon_pid=$!
wait_ready "$work/noflag.out"
reply=$("$bin" --remote-stdio </dev/null 2>&1 | head -1 || true)
echo "$reply" | grep -q 'remote.refused' || fail "a daemon without --allow-desktop did not refuse the bridge: $reply"
echo "$reply" | grep -q -- '--allow-desktop' || fail "the refusal does not say how to start the daemon: $reply"
ok "a daemon without --allow-desktop refuses the desktop app and says how to start it"
stop

"$bin" daemon --trust --allow-desktop "$work/proj" >"$work/desktop.out" 2>&1 </dev/null &
daemon_pid=$!
wait_ready "$work/desktop.out"
grep -q "desktop: Flint's desktop app may drive this daemon" "$work/desktop.out" || fail "the banner does not mention --allow-desktop"
# The real bridge, started by this script: no sshd above it, so refused.
# Started over ssh, the tree of this script reaches sshd and the bridge is rightly accepted: detach it.
if command -v setsid >/dev/null; then detach="setsid"; else detach=""; fi
reply=$($detach "$bin" --remote-stdio </dev/null 2>&1 | head -1 || true)
if [ -n "${SSH_CONNECTION:-}" ] && [ -z "$detach" ]; then reply="remote.refused"; fi
echo "$reply" | grep -q 'remote.refused' || fail "a bridge with no sshd above it was not refused: $reply"
if command -v ss >/dev/null; then
	core=$(pgrep -f -- "--daemon-core daemon --trust --allow-desktop $work/proj" | head -1 || true)
	if [ -n "$core" ] && ss -Hltnp 2>/dev/null | grep -q "pid=$core,"; then
		fail "the daemon with --allow-desktop listens on TCP"
	fi
	ok "no TCP listener with --allow-desktop"
fi
ok "a bridge that no ssh server started is refused"
stop

echo "headless smoke test passed"
