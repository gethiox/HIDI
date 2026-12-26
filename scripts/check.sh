#!/bin/bash
# Checks HIDI thoroughly, for before a pull request is opened. CI runs the
# same tests, the long ones only for a few seconds. Here HIDI is played at
# random for a minute, in a virtual machine and through its window, and is
# fed random data.
#
# It takes up to five minutes on a machine with four processors, and a minute
# or so more where the virtual machines cannot use KVM. What needs a tool that
# is not installed is left out, and named in the end; see scripts/vm-test.sh
# and scripts/window-test.sh for what they need.
#
# Usage: scripts/check.sh
set -u

cd "$(dirname "$0")/.."
logs=$(mktemp -d)
trap 'rm -rf "$logs"' EXIT
began=$SECONDS
missing=()

# part runs a command beside the others and says how it went.
part() {
	local name=$1 start=$SECONDS
	shift
	if "$@" > "$logs/$name" 2>&1; then
		echo "ok      $name ($((SECONDS - start)) s)"
	else
		echo "FAILED  $name ($((SECONDS - start)) s)"
		sed 's/^/        /' "$logs/$name" | tail -n 60
		touch "$logs/failed"
	fi
}

formatted() { local files; files=$(gofmt -l .) && [ -z "$files" ] || { echo "to be formatted: $files"; return 1; }; }
windows() { GOOS=windows CGO_ENABLED=0 go vet ./... && GOOS=windows CGO_ENABLED=0 go build -o /dev/null ./cmd/hidi; }
headless() { CGO_ENABLED=0 go vet -tags headless ./...; }
vet() { CGO_ENABLED=0 go vet ./...; }
vm() { HIDI_VM_DIR=/var/tmp/hidi-check-$1 HIDI_TEST_SECONDS=60 scripts/vm-test.sh -test.run "'$2'" -test.skip "'${3:-none}'"; }

part format formatted &
part vet vet &
part windows windows &
part headless headless &
if command -v staticcheck > /dev/null; then
	CGO_ENABLED=0 part staticcheck staticcheck ./... &
else
	missing+=("staticcheck")
fi
wait
part test go test -race ./...

if command -v vng > /dev/null && ls /boot/vmlinuz-*-generic > /dev/null 2>&1; then
	others='^Test(PipeWire|JACK|Bluetooth)$' # these take long
	part vm-1 vm 1 '^Test([A-K]|R[a-z]|S[a-s])' "$others" &
	sleep 3 # two at the very same moment get in each other's way
	part vm-2 vm 2 '^Test([L-Q]|R[A-Z]|S[t-z]|[T-Z])' "$others" &
	sleep 3
	part vm-3 vm 3 "$others" &
else
	missing+=("the tests in a virtual machine")
fi
command -v wireplumber > /dev/null && command -v pw-jack > /dev/null && command -v jackd > /dev/null && command -v a2jmidid > /dev/null || missing+=("the tests with PipeWire and JACK")
command -v btvirt > /dev/null && [ -x /usr/libexec/bluetooth/bluetoothd ] || missing+=("the test with Bluetooth")
command -v rtpmidid > /dev/null || missing+=("the test with rtpmidid")
if command -v xvfb-run > /dev/null && command -v xdotool > /dev/null; then
	HIDI_TEST_SECONDS=60 part window scripts/window-test.sh &
else
	missing+=("the tests of the window")
fi
part fuzz scripts/fuzz.sh 15 &
wait

for what in "${missing[@]+"${missing[@]}"}"; do
	echo "NOT RUN $what: tools are missing"
done
echo "$(((SECONDS - began) / 60)) min $(((SECONDS - began) % 60)) s"
[ ! -e "$logs/failed" ]
