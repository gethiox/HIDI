#!/bin/sh
# Runs the tests that open HIDI's window and use it with the pointer and the
# keys, on a display of their own that nobody sees.
#
# Needs: Xvfb, xdotool and Mesa's software OpenGL. On Ubuntu:
#
#   apt-get install xvfb xdotool libgl1-mesa-dri libegl1 libxkbcommon0 libxcursor1 libxi6 libxrandr2
#
# Usage: scripts/window-test.sh [go test flags, such as -run TestWindowMain]
# HIDI_TEST_SECONDS says how long the window is used at random; 5 seconds
# unless it is set.
set -eu

cd "$(dirname "$0")/.."
for tool in xvfb-run xdotool; do
	if ! command -v "$tool" >/dev/null; then
		echo "window-test: $tool is not installed" >&2
		exit 1
	fi
done
# The window is part of a HIDI built without C only.
CGO_ENABLED=0 HIDI_WINDOW_TESTS=1 XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/tmp}" \
	xvfb-run -a -s "-screen 0 1600x1000x24" \
	go test -count=1 -run TestWindow "$@" ./cmd/hidi
