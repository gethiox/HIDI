package instrument

import (
	"testing"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/output"
)

// The raw MIDI port chosen for a device is kept like the rest that is
// chosen for it, and handed to the router with what the device is, by the
// name of its MIDI device.
func TestRawPortChosen(t *testing.T) {
	store := &prefsStore{}
	r := newRigWith(t, Options{SavePrefs: store.save})
	r.plug(newFakeDevice("Test Keyboard", control.DeviceKeyboard))
	key := DeviceKey("Test Keyboard", "keyboard", "")
	wish := func() output.RawWish { return r.manager.RawWishes()["Test Keyboard"] }
	device := output.RawDevice{Name: "Test Keyboard", Type: "keyboard"}
	if got := wish(); got != (output.RawWish{Device: device}) {
		t.Fatalf("as HIDI comes: %+v", got)
	}
	r.manager.SetRawPort(DeviceKey("Test Keyboard", "gamepad", ""), 1) // another
	r.manager.SetRawPort(key, 3)
	if got := wish(); got != (output.RawWish{Device: device, Port: 3}) {
		t.Errorf("chosen: %+v", got)
	}
	if s, _ := r.statusOf("Test Keyboard"); s.RawPort != 3 {
		t.Errorf("the status says %d", s.RawPort)
	}
	if m, _ := store.last(); m[key].RawPort != 3 {
		t.Errorf("handed over to be saved: %+v", m)
	}
	r.manager.SetRawPort(key, output.RawByMode)
	if m, _ := store.last(); m[key] != (Prefs{}) || wish().Port != output.RawByMode {
		t.Errorf("left to HIDI again: %+v, %+v", m, wish())
	}
}
