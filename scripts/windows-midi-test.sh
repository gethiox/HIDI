#!/usr/bin/env bash
# Runs the tests of HIDI's MIDI devices on Windows, with the real Windows
# MIDI Services: a device appears, an ordinary Windows program receives what
# it sends, and it goes away. A keyboard has to be connected. From Git Bash,
# on Windows 11 25H2 or later:
#
#   scripts/windows-midi-test.sh
#
# With HIDI_KILL_MIDISRV=1, from a terminal of an administrator, it also
# kills the MIDI service while HIDI runs, which silences every program.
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

go build -o "$work/hidi.exe" ./cmd/hidi
go test -c -o "$work/e2e.test.exe" ./internal/e2e
go test -c -o "$work/winmidi.test.exe" ./internal/output/winmidi
cmd //c ver
HIDI_E2E_BINARY="$(cygpath -w "$work/hidi.exe")" "$work/e2e.test.exe" -test.v -test.timeout 3m -test.run TestWindows
# HIDI's end may have left the service stuck.
if [ -n "${HIDI_KILL_MIDISRV:-}" ]; then taskkill //F //IM midisrv.exe || true; fi
HIDI_REQUIRE_WINMIDI=1 "$work/winmidi.test.exe" -test.v -test.timeout 3m -test.run TestWindowsProgramsReceive
