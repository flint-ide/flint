#!/usr/bin/env bash
# Runs all Go tests, like go test ./..., but the root package's in parts.
#
#   scripts/go-test.sh [build flags, such as -race]
#
# The root package has about a third of the tests' work, and go test runs a
# package's tests one after another: with the other packages done, one core
# worked while the rest waited. Here its tests are dealt out to as many
# processes as there are cores, after the other packages. Its tests share no
# files or ports; a new one must not either.
#
# FLINT_TEST_PARTS sets the number of parts.
set -euo pipefail
cd "$(dirname "$0")/.."
root=$(go list .)
parts="${FLINT_TEST_PARTS:-$(getconf _NPROCESSORS_ONLN)}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
status=0

others=$(go list ./... | grep -vx "$root")
# shellcheck disable=SC2086 # one word per package
go test "$@" $others || status=1

go test "$@" -c -o "$tmp/root.test" .
"$tmp/root.test" -test.list . >"$tmp/tests"
count=$(wc -l <"$tmp/tests" | tr -d ' ')
if [ "$count" -eq 0 ]; then
  echo "no tests found in $root" >&2
  exit 1
fi

pids=()
for ((i = 0; i < parts; i++)); do
  # Every parts-th test, so that neighbours, which cost about the same, spread.
  names=$(awk -v n="$parts" -v i="$i" 'NR % n == i' "$tmp/tests" | paste -sd '|' -)
  [ -n "$names" ] || names='-' # fewer tests than parts: matches none
  "$tmp/root.test" -test.timeout 10m -test.run "^($names)\$" >"$tmp/out.$i" 2>&1 &
  pids[i]=$!
done
for ((i = 0; i < parts; i++)); do
  if wait "${pids[i]}"; then
    echo "ok  	$root	part $((i + 1)) of $parts"
  else
    status=1
    cat "$tmp/out.$i"
    echo "FAIL	$root	part $((i + 1)) of $parts"
  fi
done
echo "$root: $count tests in $parts parts, ${SECONDS}s in all"
exit $status
