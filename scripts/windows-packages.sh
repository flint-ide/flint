#!/usr/bin/env bash
# Classifies every Go package for the Windows CI job (docs/design/windows.md).
#
#   scripts/windows-packages.sh check   fail if a package is missing from
#                                       .github/windows-packages.txt or listed
#                                       but gone, or a skip line has no reason
#   scripts/windows-packages.sh test    print the packages to test on Windows
#
# A package is skipped as a whole, never a single test; every skip line says
# from which stage (a letter, or "-") and why.
set -euo pipefail
cd "$(dirname "$0")/.."
file=.github/windows-packages.txt
mode="${1:-}"

listed() { awk '$1 == "test" || $1 == "skip" { print $2 }' "$file" | sort; }

case "$mode" in
test)
  awk '$1 == "test" { print $2 }' "$file"
  ;;
check)
  actual=$(GOOS=windows go list ./... | sort)
  missing=$(comm -13 <(listed) <(echo "$actual"))
  stale=$(comm -23 <(listed) <(echo "$actual"))
  bad=$(awk '$1 == "skip" && (NF < 4 || $3 !~ /^([a-d]|-)$/) { print $2 }' "$file")
  unknown=$(awk '!/^#/ && NF && $1 != "test" && $1 != "skip" { print $0 }' "$file")
  status=0
  if [ -n "$missing" ]; then
    echo "not classified in $file (add a 'test' or 'skip' line):"
    echo "$missing" | sed 's/^/  /'
    status=1
  fi
  if [ -n "$stale" ]; then
    echo "listed in $file but not a package any more:"
    echo "$stale" | sed 's/^/  /'
    status=1
  fi
  if [ -n "$bad" ]; then
    echo "skip lines need a stage (a-d or -) and a reason:"
    echo "$bad" | sed 's/^/  /'
    status=1
  fi
  if [ -n "$unknown" ]; then
    echo "unknown lines in $file:"
    echo "$unknown" | sed 's/^/  /'
    status=1
  fi
  exit $status
  ;;
*)
  echo "usage: $0 check|test" >&2
  exit 2
  ;;
esac
