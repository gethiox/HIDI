#!/bin/bash
# Lists what working on HIDI has left on the disk, and removes it when asked
# to. The other scripts clean up after themselves; this is for what a killed
# test or a power cut left, and for what Go keeps.
#
# Usage: scripts/clean.sh [--remove] [--go-cache]
#
#   --remove    removes what is listed
#   --go-cache  counts in the whole build cache of Go. All Go projects share
#               it, and the next build of each takes longer without. Go itself
#               removes from it what was not used for some days.
set -eu

cd "$(dirname "$0")/.."
remove=""
cache=""
for arg; do
	case $arg in
	--remove) remove=1 ;;
	--go-cache) cache=1 ;;
	*)
		echo "Usage: scripts/clean.sh [--remove] [--go-cache]" >&2
		exit 2
		;;
	esac
done

if [ -n "$remove" ] && pgrep -f '^([^ ]*/)?(sh|bash) ([^ ]*/)?scripts/(check|vm-test|window-test|fuzz|release)\.sh|^[^ ]*/mutate ' >/dev/null; then
	echo "clean: one of HIDI's scripts is running; try again when it is done" >&2
	exit 1
fi

temp=${TMPDIR:-/tmp}
temp=${temp%/}
# The directories of tests carry the name of the test, and a number.
tests=$(grep -rhoE --include='*_test.go' '^func (Test|Fuzz)[A-Za-z0-9_]+' . | sed 's/^func //' | paste -sd '|')
found=()
while IFS= read -r -d '' path; do found+=("$path"); done < <(
	find "$temp" -maxdepth 1 -user "$(id -u)" -type d -regextype posix-extended \
		\( -regex "$temp/($tests)[^0-9]*[0-9]+" -o -name 'mutate-*' -o -name 'virtme_ret*' \) -print0
	find /var/tmp -maxdepth 1 -user "$(id -u)" -type d -name 'hidi-*' -print0
)
# Inputs that fuzzing found worth keeping. Go never removes them.
corpus=$(go env GOCACHE)/fuzz/$(go list -m)
[ ! -d "$corpus" ] || found+=("$corpus")

if [ ${#found[@]} -gt 0 ]; then
	echo "directories of HIDI's tests and scripts, $(du -shc -- "${found[@]}" | tail -n 1 | cut -f 1):"
	printf '%s\n' "${found[@]}" | sed -E 's/[0-9]+$/*/' | sort | uniq -c
	[ -z "$remove" ] || rm -rf -- "${found[@]}"
else
	echo "nothing is left of HIDI's tests and scripts"
fi
if [ -n "$cache" ]; then
	echo "the build cache of Go: $(du -sh -- "$(go env GOCACHE)")"
	[ -z "$remove" ] || go clean -cache
fi
if [ -n "$remove" ]; then
	echo "removed"
elif [ -n "$cache" ] || [ ${#found[@]} -gt 0 ]; then
	echo "nothing was removed; --remove does it"
fi
