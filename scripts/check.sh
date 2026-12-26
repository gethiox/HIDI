#!/bin/bash
# Checks HIDI. CI runs this script too, one or two parts to a machine, so
# that what passes here passes there; only the tests on Windows and on ARM
# are CI's alone.
#
# Usage: scripts/check.sh [--quick] [part ...]
#
#   lint             format, go.mod, go vet and staticcheck, for every kind of
#                    HIDI: with the window, headless, for Linux and Windows
#   build            a build and go vet for every system there is a release for
#   test             go test, with the race detector
#   test-32bit       go test with pointers of 4 bytes, as on older Raspberry Pis
#   vm               the tests that need the kernel, see scripts/vm-test.sh
#   window           the window, see scripts/window-test.sh
#   fuzz             random data, see scripts/fuzz.sh
#   vulnerabilities  known faults in Go and the packages used, if HIDI's own
#                    calls reach them; needs the network
#
# All of them run unless some are named. With --quick, as CI does it, HIDI is
# played at random for a few seconds rather than a minute; that is for before
# a push, and the whole for before a pull request.
#
# It takes up to five minutes with four processors, and two or so more where
# the virtual machines cannot use KVM. What needs a tool that is not installed
# is left out and named in the end; it fails if that part was asked for by
# name. Nothing is left on the disk but what Go keeps in its own cache.
set -u

cd "$(dirname "$0")/.." || exit

# The same versions everywhere.
staticcheck=honnef.co/go/tools/cmd/staticcheck@v0.8.2
govulncheck=golang.org/x/vuln/cmd/govulncheck@v1.11.0

all='lint build test test-32bit vm window fuzz vulnerabilities'
seconds=60
if [ "${1:-}" = --quick ]; then
	seconds=5
	shift
fi
named=$*
for one in $named; do
	case " $all " in
	*" $one "*) ;;
	*)
		echo "check: there is no part $one; there are: $all" >&2
		exit 2
		;;
	esac
done
export HIDI_TEST_SECONDS=${HIDI_TEST_SECONDS:-$seconds}

# Whatever the parts and the tests make goes into one directory, also what a
# test leaves that is killed. Every part is a group of processes, which is
# ended as a whole when this script is.
work=$(mktemp -d /var/tmp/hidi-XXXXXX)
mkdir "$work/tmp" "$work/bin" "$work/logs"
export TMPDIR=$work/tmp
set -m
trap 'rm -rf "$work"' EXIT
stop() {
	trap '' INT TERM HUP
	for job in $(jobs -p); do kill -TERM -- "-$job" 2>/dev/null; done
	wait
	exit 130
}
trap stop INT TERM HUP
began=$SECONDS
missing=()

wanted() { [ -z "$named" ] || case " $named " in *" $1 "*) ;; *) return 1 ;; esac; }
have() { local tool; for tool; do command -v "$tool" >/dev/null || return 1; done; }
# cannot names a part, or some of its tests, that lacks something. A part
# that was asked for has to run.
cannot() {
	missing+=("$2")
	if [ -n "$named" ] && [ "$1" = part ]; then touch "$work/failed"; fi
}
# part runs a command beside the others and says how it went.
part() {
	local name=$1 start=$SECONDS
	shift
	if "$@" >"$work/logs/$name" 2>&1 </dev/null; then
		echo "ok      $name ($((SECONDS - start)) s)"
	else
		echo "FAILED  $name ($((SECONDS - start)) s)"
		grep -vE '^ok  |no test files' "$work/logs/$name" | sed 's/^/        /' | if [ -n "$named" ]; then cat; else tail -n 80; fi
		touch "$work/failed"
	fi
}

formatted() { local files; files=$(gofmt -l .) && [ -z "$files" ] || { echo "to be formatted: $files"; return 1; }; }
tidy() { go mod tidy -diff; }
# Everything is vetted with C, as "go test -race" builds it, and without, as
# a release does: the window is there only then.
vet() {
	go vet ./... &&
		CGO_ENABLED=0 go vet ./... &&
		CGO_ENABLED=0 go vet -tags headless ./...
}
static() {
	GOBIN=$work/bin GOTOOLCHAIN=local go install "$staticcheck" &&
		"$work/bin/staticcheck" ./... &&
		CGO_ENABLED=0 "$work/bin/staticcheck" ./... &&
		CGO_ENABLED=0 "$work/bin/staticcheck" -tags headless ./... &&
		GOOS=windows CGO_ENABLED=0 "$work/bin/staticcheck" -checks inherit,-ST1005 ./... # an error may begin with "Windows"
}
build() {
	local target kind
	export CGO_ENABLED=0 GOARM=6 # as in release.sh
	for target in linux/amd64 linux/arm64 linux/arm windows/amd64 windows/arm64; do
		export GOOS=${target%/*} GOARCH=${target#*/}
		echo "== $target"
		kind=
		[ "$GOOS" = windows ] && kind='-H windowsgui' # as a release is built
		go build -trimpath -ldflags "$kind" -o "$work/hidi" ./cmd/hidi && go vet ./... || return 1
	done
	echo "== headless"
	unset GOOS GOARCH
	go build -tags headless -o "$work/hidi" ./cmd/hidi || return 1
	if go version -m "$work/hidi" | grep -E 'raylib|purego|jupiterrider/ffi'; then
		echo "the headless build links the window's libraries"
		return 1
	fi
	rm -f "$work/hidi"
}
vulnerabilities() {
	local system
	GOBIN=$work/bin go install "$govulncheck" || return 1
	for system in linux windows; do
		GOOS=$system CGO_ENABLED=0 "$work/bin/govulncheck" ./... || return 1
	done
}
vm() { scripts/vm-test.sh -test.run "'$1'" -test.skip "'${2:-none}'"; }

if wanted lint; then
	part format formatted &
	part go.mod tidy &
	part vet vet &
	part staticcheck static &
fi
wanted build && part build build &
wait
# Not from the cache: a test that passes now and then would stay passed.
if wanted test; then
	part test go test -race -count=1 ./... &
	wait
fi
if wanted test-32bit; then
	if [ "$(go env GOHOSTARCH)" = amd64 ]; then
		GOARCH=386 part test-32bit go test -count=1 ./... &
		wait
	else
		cannot part "the 32-bit tests: they need an amd64 processor"
	fi
fi

if wanted vm; then
	if have vng qemu-system-x86_64 && ls /boot/vmlinuz-*-generic >/dev/null 2>&1; then
		long='^Test(PipeWire|JACK|Bluetooth)$'
		part vm-1 vm '^Test([A-K]|R[a-z]|S[a-s])' "$long" &
		sleep 3 # two at the very same moment get in each other's way
		part vm-2 vm '^Test([L-Q]|R[A-Z]|S[t-z]|[T-Z])' "$long" &
		any=
		if have wireplumber pw-jack jackd a2jmidid; then any=1; else cannot test "the tests with PipeWire and JACK: tools are missing"; fi
		if have btvirt && [ -x /usr/libexec/bluetooth/bluetoothd ]; then any=1; else cannot test "the test with Bluetooth: tools are missing"; fi
		have rtpmidid || cannot test "the test with rtpmidid: it is not installed"
		if [ -n "$any" ]; then
			sleep 3
			part vm-3 vm "$long" &
		fi
	else
		cannot part "the tests in a virtual machine: tools are missing, see scripts/vm-test.sh"
	fi
fi
if wanted window; then
	if have xvfb-run xdotool; then
		part window scripts/window-test.sh &
	else
		cannot part "the tests of the window: tools are missing, see scripts/window-test.sh"
	fi
fi
wanted fuzz && part fuzz scripts/fuzz.sh &
if wanted vulnerabilities; then
	if [ -n "$named" ] || curl -fsS -m 10 -o /dev/null https://vuln.go.dev/index/db.json 2>/dev/null; then
		part vulnerabilities vulnerabilities &
	else
		cannot part "the search for known vulnerabilities: vuln.go.dev is not reached"
	fi
fi
wait

for what in "${missing[@]+"${missing[@]}"}"; do
	echo "NOT RUN $what"
done
echo "$(((SECONDS - began) / 60)) min $(((SECONDS - began) % 60)) s"
[ ! -e "$work/failed" ]
