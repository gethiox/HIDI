//go:build linux

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input/evdev"
	"github.com/gethiox/HIDI/internal/input/evdev/uinput"
)

// A keyboard with a touchpad in one node, as Logitech's K400 is to Linux,
// goes on moving the pointer while HIDI has the keyboard, and turns a knob
// without moving it while a key grips one.
func TestPointerOfAPlayingKeyboard(t *testing.T) {
	binary := os.Getenv("HIDI_E2E_BINARY")
	if binary == "" {
		t.Skip("HIDI_E2E_BINARY is not set")
	}
	const (
		name       = "E2E Combined"
		key1       = 2 // grips the modulation in the built-in profile
		left       = 0x110
		relX, relY = 0, 1
	)
	keys := []uint16{left, left + 1}
	for i := range uint16(120) {
		keys = append(keys, i+1)
	}
	kbd, err := uinput.Create(uinput.Spec{
		Name: name, Phys: "hidi-e2e-combined/input0",
		Vendor: 0x1234, Product: 0x0e2f, Version: 1,
		Keys: keys, Rels: []uint16{relX, relY, 8},
	})
	if err != nil {
		t.Fatalf("creating the keyboard: %v", err)
	}
	defer kbd.Close()

	socket := filepath.Join(t.TempDir(), "control.sock")
	var log syncBuffer
	hidi := exec.Command(binary, "run", "-v", "--no-color", "--on", "--config", "", "--socket", socket)
	hidi.Stdout, hidi.Stderr = &log, &log
	if err := hidi.Start(); err != nil {
		t.Fatalf("starting %s: %v", binary, err)
	}
	defer func() {
		hidi.Process.Kill()
		hidi.Wait()
		if t.Failed() {
			t.Logf("the log of hidi run:\n%s", log.String())
		}
	}()

	// HIDI's own mouse, as the desktop would find it.
	var mouse *evdev.Node
	eventually(t, "the mouse that passes the pointer on", func() bool {
		paths, _ := filepath.Glob("/dev/input/event*")
		for _, path := range paths {
			n, err := evdev.Open(path)
			if err != nil {
				continue
			}
			if n.Info().Name == name+" pointer (through HIDI)" {
				mouse = n
				return true
			}
			n.Close()
		}
		return false
	})
	defer mouse.Close()
	events := make(chan control.Event, 256)
	go func() {
		for {
			got, err := mouse.Read(nil)
			if err != nil {
				return
			}
			for _, ev := range got {
				events <- ev
			}
		}
	}()
	status := func() string {
		out, _ := exec.Command(binary, "status", "--socket", socket).CombinedOutput()
		return string(out)
	}
	eventually(t, "HIDI to be on", func() bool { return strings.Contains(status(), "is on") })
	send := func(typ, code uint16, value int32) {
		t.Helper()
		if err := kbd.Emit(typ, code, value); err != nil {
			t.Fatal(err)
		}
	}
	// arrives moves the pointer until the movement comes through: turning
	// on is followed by the grab a moment later.
	arrives := func(what string) {
		t.Helper()
		eventually(t, what, func() bool {
			send(uinput.EvRel, relX, 5)
			select {
			case ev := <-events:
				return ev.Code == control.Relative(relX) && ev.Value == 5
			case <-time.After(50 * time.Millisecond):
				return false
			}
		})
	}
	drain := func() {
		for {
			select {
			case <-events:
			case <-time.After(200 * time.Millisecond):
				return
			}
		}
	}
	arrives("the pointer to move while the keyboard plays")
	drain()
	send(uinput.EvKey, left, 1)
	send(uinput.EvKey, left, 0)
	for _, down := range []bool{true, false} {
		select {
		case ev := <-events:
			if ev.Code != control.Key(left) || ev.Pressed() != down {
				t.Errorf("got %+v, want the click", ev)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the click did not arrive")
		}
	}

	send(uinput.EvKey, key1, 1)
	eventually(t, "the pointer to stand still while a knob is gripped", func() bool {
		drain()
		send(uinput.EvRel, relY, -5)
		select {
		case <-events:
			return false
		case <-time.After(200 * time.Millisecond):
			return true
		}
	})
	send(uinput.EvKey, key1, 0)
	arrives("the pointer to move again after the grip")
}
