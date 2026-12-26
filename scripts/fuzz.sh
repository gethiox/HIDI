#!/bin/sh
# Feeds what HIDI reads from outside, files, reports of devices and MIDI,
# with random data: every fuzz test there is, several at a time.
#
# Usage: scripts/fuzz.sh [seconds for each]
# Unless given, that is a quarter of HIDI_TEST_SECONDS, and at least 5.
set -eu

cd "$(dirname "$0")/.."
seconds=${1:-$((${HIDI_TEST_SECONDS:-5} / 4))}
[ "$seconds" -ge 5 ] || seconds=5
logs=$(mktemp -d)
trap 'rm -rf "$logs"' EXIT
trap 'exit 130' INT TERM HUP

# Compiled before the clock runs. Go's search for a shorter input with the
# same coverage would take nearly all of the time, hence -fuzzminimizetime.
grep -rHo --include='*_test.go' '^func Fuzz[A-Za-z0-9]*' internal cmd | sort |
	sed 's|/[^/]*_test.go:func | |' |
	xargs -P "$(getconf _NPROCESSORS_ONLN)" -L 1 sh -c '
		log=$1/$(basename "$3").$4
		go test -run "^\$" -fuzz "^$4\$" -fuzztime "$2s" -fuzzminimizetime 1x -parallel 1 "./$3" > "$log" 2>&1 && exit
		echo "=== $3 $4"; cat "$log"; touch "$1/failed"
	' fuzz "$logs" "$seconds"

[ ! -e "$logs/failed" ] || exit 1
for log in "$logs"/*; do
	tried=$(sed -n 's/^fuzz: elapsed.*execs: \([0-9]*\).*/\1/p' "$log" | tail -n 1)
	echo "$(basename "$log"): ${tried:-no new} inputs"
done
