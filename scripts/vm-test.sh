#!/bin/sh
# Runs the tests that need the kernel's input and MIDI interfaces (uinput
# and the ALSA sequencer) in a virtual machine, for machines and containers
# that do not have them. It boots an installed generic kernel with the host's
# file system, so nothing is copied or downloaded.
#
# Needs: virtme-ng, qemu-system-x86, a kernel in /boot with its modules
# (linux-image-generic), udev, zstd, and util-linux's script. On Ubuntu:
#
#   apt-get install virtme-ng qemu-system-x86 linux-image-generic udev zstd
#
# The tests with PipeWire and JACK are skipped unless these are there too:
#
#   apt-get install pipewire pipewire-jack wireplumber jackd2 a2jmidid
#
# so is the one with Bluetooth, which has BlueZ on both ends of an emulated
# radio, unless these are:
#
#   apt-get install bluez bluez-test-tools
#
# and the one with rtpmidid, https://github.com/davidmoreno/rtpmidid, which
# Ubuntu does not have.
#
# Usage: scripts/vm-test.sh [go test flags, such as -test.run TestName]
set -eu

cd "$(dirname "$0")/.."
kernel=$(ls /boot/vmlinuz-*-generic 2>/dev/null | sort -V | tail -n 1)
if [ -z "$kernel" ]; then
	echo "vm-test: no generic kernel in /boot; install linux-image-generic" >&2
	exit 1
fi

# The guest sees the host's files read-only and gets a fresh /tmp, so the
# binaries and the results live in a directory that is shared for writing. It
# is gone in the end, and what the tools leave behind with it.
work=$(mktemp -d /var/tmp/hidi-vm-XXXXXX)
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT TERM HUP
mkdir "$work/tmp"
export TMPDIR="$work/tmp"

# Without /dev/kvm the machine is emulated, which is slower but works. The
# race detector would make it slower still.
kvm=--disable-kvm race=
if [ -w /dev/kvm ]; then
	kvm=
	[ "$(go env CGO_ENABLED)" = 0 ] || race=-race
fi
for pkg in output/alsaseq input/evdev e2e; do
	go test $race -c -o "$work/$(basename "$pkg").test" "./internal/$pkg"
done
go build $race -o "$work/hidi" ./cmd/hidi

cat > "$work/run.sh" <<SCRIPT
#!/bin/sh
exec > "$work/output.log" 2>&1
status=0
PATH="$PATH"
unset TMPDIR # its own /tmp
modprobe snd-seq || status=1
modprobe snd-virmidi midi_devs=2 || status=1
modprobe uinput 2>/dev/null
modprobe hci_vhci 2>/dev/null
modprobe loop 2>/dev/null
for suite in alsaseq evdev e2e; do
	echo "=== \$suite"
	HIDI_REQUIRE_ALSA=1 HIDI_REQUIRE_VIRMIDI=1 HIDI_REQUIRE_UINPUT=1 HIDI_E2E_BINARY="$work/hidi" HIDI_VM=1 HIDI_TEST_SECONDS="${HIDI_TEST_SECONDS:-}" \\
		"$work/\$suite.test" -test.timeout 8m $* || status=1
done
echo "tests exited with status \$status"
SCRIPT
chmod +x "$work/run.sh"

# virtme-ng wants a terminal; script provides one where there is none. A test
# that hangs says where after its own time; a machine that hangs is ended.
ended=0
timeout --kill-after 10 20m script -qec "vng --disable-microvm $kvm --cpus 2 --memory 2G --rwdir=$work --run $kernel -- $work/run.sh" /dev/null > "$work/vm.log" 2>&1 || ended=$?

if [ ! -f "$work/output.log" ]; then
	echo "vm-test: the virtual machine did not run the tests:" >&2
	cat "$work/vm.log" >&2
	exit 1
fi
cat "$work/output.log"
if [ "$ended" -ge 124 ]; then
	echo "vm-test: the virtual machine hung; it said last:" >&2
	tail -n 40 "$work/vm.log" >&2
fi
grep -q 'tests exited with status 0' "$work/output.log"
