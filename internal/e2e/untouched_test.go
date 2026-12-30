//go:build linux

package e2e

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/input/evdev/uinput"
)

// A game controller nobody has touched bends no pitch, however often HIDI
// is turned on and off; the kernel has its sticks at 0, one end of their
// travel, until they move. Bent by hand, the pitch goes back to rest when
// HIDI is turned off.
func TestUntouchedPadBendsNoPitch(t *testing.T) {
	const name = "HIDI E2E Untouched"
	binary := binaryOf(t)
	pad, err := uinput.Create(uinput.Spec{Name: name, Phys: "hidi-untouched/input0", Vendor: 0x1234, Product: 0x0e55, Version: 1,
		Keys: []uint16{0x130, 0x131, 0x133, 0x134}, Axes: map[uint16]uinput.Range{0: {Min: 0, Max: 255}, 1: {Min: 0, Max: 255}}})
	if err != nil {
		t.Fatal(err)
	}
	defer pad.Close()
	socket := filepath.Join(t.TempDir(), "control.sock")
	var log syncBuffer
	hidi := exec.Command(binary, "run", "--log-midi", "--off", "--no-color", "--config", "", "--socket", socket)
	hidi.Stdout, hidi.Stderr = &log, &log
	if err := hidi.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		hidi.Process.Kill()
		hidi.Wait()
		if t.Failed() {
			t.Logf("the log of hidi run:\n%s", log.String())
		}
	}()
	eventually(t, "the MIDI device", func() bool { _, found := findSource(t, "HIDI "+name); return found })
	turn := func(to string) {
		t.Helper()
		if out, err := exec.Command(binary, to, "--socket", socket).CombinedOutput(); err != nil {
			t.Fatalf("hidi %s: %v\n%s", to, err, out)
		}
	}
	// bends are the values of the pitch bend that were sent.
	bends := func() string {
		var sent []string
		for _, part := range strings.Split(log.String(), "bend=")[1:] {
			sent = append(sent, strings.TrimRight(strings.Fields(part)[0], `;'`))
		}
		return strings.Join(sent, " ")
	}
	for range 2 {
		turn("on")
		turn("off")
	}
	turn("on")
	// The stick is pushed all the way up, which says that all before it
	// was sent.
	const evAbs, absY = 3, 1
	pad.Emit(evAbs, absY, 1) // the kernel tells of changes only
	pad.Emit(evAbs, absY, 0)
	eventually(t, "the pitch to be bent", func() bool { return strings.HasSuffix(bends(), "+8191") })
	for _, bend := range strings.Fields(bends()) {
		if strings.HasPrefix(bend, "-") {
			t.Errorf("bent down: %s", bends())
		}
	}
	if n := strings.Count(bends(), "+8191"); n != 1 {
		t.Errorf("bent %d times, want once: %s", n, bends())
	}
	turn("off")
	eventually(t, "the pitch to go back", func() bool { return strings.HasSuffix(bends(), " +0") })
}
