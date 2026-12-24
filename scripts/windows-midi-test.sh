#!/usr/bin/env bash
# Runs the tests of HIDI's MIDI devices on Windows, with the real Windows
# MIDI Services: a device appears, an ordinary Windows program receives what
# it sends, and it goes away. From Git Bash, on Windows 11 25H2 or later:
#
#   scripts/windows-midi-test.sh
#
# While Windows does not have the API itself, the tests need Microsoft's
# Windows.Devices.Midi2.dll, which is fetched as for a release; see
# packaging/windows/midi-api.
set -euo pipefail

cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work" || true' EXIT

url=$(sed -n 's/^url *= *//p' packaging/windows/midi-api)
sum=$(sed -n 's/^sha256 *= *//p' packaging/windows/midi-api)
curl -fsSL --retry 3 -o "$work/midi2.nupkg" "$url"
echo "$sum *$work/midi2.nupkg" | sha256sum --check --quiet
case $(go env GOARCH) in
arm64) machine=win-arm64 ;;
*) machine=win-x64 ;;
esac
# Git Bash has no unzip; the tar of Windows reads zip files.
(cd "$work" && "$SYSTEMROOT/System32/tar.exe" -xf midi2.nupkg && mv "runtimes/$machine/native/"Windows.Devices.Midi2.* .)

go test -c -o "$work/winmidi.test.exe" ./internal/output/winmidi
go build -o "$work/hidi.exe" ./cmd/hidi
HIDI_REQUIRE_WINMIDI=1 "$work/winmidi.test.exe" -test.v -test.timeout 3m -test.run 'TestWindowsProgramsReceive'
cmd //c ver
timeout 20 "$work/hidi.exe" devices | cat
