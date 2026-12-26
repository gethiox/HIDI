package rawinput

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/gethiox/HIDI/internal/control"
)

// Windows marks every key a program sends, and HIDI leaves those alone, so
// no test can press a key of a keyboard. These tests take the place of
// Windows instead: they call what Windows calls, with what it passes.

// Scan codes, and the numbers of their keys, which for these are the same.
const (
	scanA, scanS, scanCapsLock = 30, 31, 58
)

// keyboards starts a watcher and adds keyboards to it that nobody plugged
// in.
func keyboards(t *testing.T, n int) (*Watcher, []*Device) {
	t.Helper()
	w, err := Watch(Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	devices := make([]*Device, n)
	for i := range devices {
		d := &Device{
			watcher: w, queue: newQueue(), down: map[uint16]bool{}, group: fmt.Sprintf("test %d", i),
			info: control.DeviceInfo{Name: fmt.Sprintf("Keyboard %d", i), Type: control.DeviceKeyboard},
		}
		w.keys.Lock()
		w.claims.add(d)
		w.keys.Unlock()
		t.Cleanup(func() { d.Close() })
		devices[i] = d
	}
	return w, devices
}

// hook tells HIDI's hook of a key, and reports whether the key is kept from
// the other programs.
func hook(scan uint32, flags uint32, down bool) (swallowed bool) {
	info := kbdLLHook{vkCode: scan + 0x100, scanCode: scan, flags: flags}
	message := uintptr(wmKeyUp)
	if down {
		message = 0x0100 // WM_KEYDOWN
	}
	r := keyboardHook(0, message, uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(&info)
	return r != 0
}

// raw tells HIDI what Raw Input reports of a keyboard.
func raw(d *Device, scan uint16, down bool) {
	k := rawKeyboard{makeCode: scan}
	if !down {
		k.flags = flagBreak
	}
	d.watcher.key(d, &k)
}

// got returns what a device reported since the last call.
func got(d *Device) string {
	var events []string
	for {
		select {
		case ev := <-d.Events():
			what := "up"
			if ev.Value != 0 {
				what = "down"
			}
			events = append(events, fmt.Sprintf("%d %s", ev.Code.Num, what))
		case <-time.After(50 * time.Millisecond):
			return strings.Join(events, ", ")
		}
	}
}

func check(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// Free, a key goes to the other programs and Raw Input reports it. Grabbed,
// it is kept from them, and the hook, the only one to hear of it, reports
// it.
func TestKeysFreeAndGrabbed(t *testing.T) {
	_, devices := keyboards(t, 1)
	d := devices[0]
	if hook(scanA, 0, true) || hook(scanA, 0, false) {
		t.Error("a key is swallowed though nothing is grabbed")
	}
	raw(d, scanA, true)
	raw(d, scanA, true) // held, it repeats
	raw(d, scanA, false)
	check(t, "free", got(d), "30 down, 30 up")

	// A key that is down as the grab begins is let go of for the others.
	hook(scanS, 0, true)
	raw(d, scanS, true)
	if err := d.Grab(); err != nil {
		t.Fatal(err)
	}
	if hook(scanS, 0, false) {
		t.Error("the release of a key pressed before the grab is swallowed")
	}
	raw(d, scanS, false)
	for _, down := range []bool{true, true, false} { // held, it repeats
		if !hook(scanA, 0, down) {
			t.Error("a key of a grabbed keyboard reaches other programs")
		}
	}
	check(t, "grabbed", got(d), "31 down, 31 up, 30 down, 30 up")

	// What programs type is theirs.
	if hook(scanA, llkhfInjected, true) || hook(scanA, llkhfInjected, false) {
		t.Error("a key typed by a program is swallowed")
	}
	check(t, "typed by a program", got(d), "")

	// A key swallowed as it went down stays so after the grab: nobody
	// is told of a release without a press.
	hook(scanA, 0, true)
	d.Release()
	if !hook(scanA, 0, false) {
		t.Error("the release of a swallowed press reaches other programs")
	}
	check(t, "let go in between", got(d), "30 down, 30 up")
	if hook(scanA, 0, true) {
		t.Error("a key is swallowed after the grab")
	}
	hook(scanA, 0, false)
}

// Keys that a grabbed keyboard opens reach the other programs, and those a
// passed keyboard hides do not.
func TestKeysSharedAndHidden(t *testing.T) {
	_, devices := keyboards(t, 1)
	d := devices[0]
	if err := d.Share([]control.Code{control.Key(scanS)}); err != nil {
		t.Fatal(err)
	}
	if !hook(scanA, 0, true) || !hook(scanA, 0, false) {
		t.Error("shared: a key that is not open reaches other programs")
	}
	if hook(scanS, 0, true) || hook(scanS, 0, false) {
		t.Error("shared: an open key is swallowed")
	}
	if err := d.Pass([]control.Code{control.Key(scanCapsLock)}); err != nil {
		t.Fatal(err)
	}
	if hook(scanA, 0, true) || hook(scanA, 0, false) {
		t.Error("passed: a key that is not hidden is swallowed")
	}
	if !hook(scanCapsLock, 0, true) || !hook(scanCapsLock, 0, false) {
		t.Error("passed: a hidden key reaches other programs")
	}
	check(t, "swallowed", got(d), "30 down, 30 up, 58 down, 58 up")
}

// With several keyboards a swallowed key goes to the one that was played
// last, and its release to the keyboard of its press.
func TestSwallowedKeysOfSeveralKeyboards(t *testing.T) {
	_, devices := keyboards(t, 2)
	for _, d := range devices {
		raw(d, scanS, true)
		raw(d, scanS, false)
		if err := d.Grab(); err != nil {
			t.Fatal(err)
		}
		got(d)
	}
	hook(scanA, 0, true)
	check(t, "first", got(devices[0]), "")
	check(t, "second", got(devices[1]), "30 down")
	raw(devices[0], scanCapsLock, true)
	raw(devices[0], scanCapsLock, false)
	hook(scanA, 0, false)
	hook(scanS, 0, true)
	hook(scanS, 0, false)
	check(t, "first", got(devices[0]), "58 down, 58 up, 31 down, 31 up")
	check(t, "second", got(devices[1]), "30 up")

	// Unplugged, a keyboard keeps nothing any more.
	for _, d := range devices {
		d.end(ErrClosed)
	}
	if hook(scanA, 0, true) || hook(scanA, 0, false) {
		t.Error("a key is swallowed with every keyboard gone")
	}
}

// Releases that Windows kept from HIDI, on the lock screen for one, are
// made up for.
func TestResyncReleasesKeys(t *testing.T) {
	_, devices := keyboards(t, 1)
	d := devices[0]
	raw(d, scanA, true)
	if err := d.Grab(); err != nil {
		t.Fatal(err)
	}
	hook(scanS, 0, true)
	got(d)
	d.Resync()
	events := got(d)
	if events != "30 up, 31 up" && events != "31 up, 30 up" {
		t.Errorf("released %q, want both keys", events)
	}
	if !hook(scanS, 0, true) {
		t.Error("the next press is taken for a repeat of the lost one")
	}
	check(t, "pressed again", got(d), "31 down")
	hook(scanS, 0, false)
}
