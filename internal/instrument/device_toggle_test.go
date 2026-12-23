package instrument

import (
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
)

// twoToggles is a keyboard profile with both toggles: Ctrl+Alt turns HIDI
// over, F12 the keyboard alone.
func twoToggles(t *testing.T) *config.Profile {
	t.Helper()
	p, err := config.Parse([]byte(`schema = 1
name = "Two toggles"
[match]
type = "keyboard"
[global]
"KEY_LEFTCTRL+KEY_LEFTALT" = "hidi_global_toggle"
KEY_F12 = "hidi_device_toggle"
[[layout]]
name = "main"
[layout.bindings]
KEY_Z = "C3"
`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const (
	c3On  = "NoteOn ch=1 note=C3 velocity=100"
	c3Off = "NoteOff ch=1 note=C3 velocity=0"
)

// statusOf returns the status of the instrument of a device.
func (r *rig) statusOf(name string) (Status, bool) {
	for _, s := range r.manager.Status() {
		if s.Device.Name == name {
			return s, true
		}
	}
	return Status{}, false
}

// isOff reports whether a device is turned off by itself.
func (r *rig) isOff(name string) bool {
	s, _ := r.statusOf(name)
	return s.Off
}

// tapF12 presses and lets go of the device toggle.
func tapF12(d *fakeDevice) {
	d.set(keyF12, 1)
	d.set(keyF12, 0)
}

// The toggle of a device turns it alone off and on: its notes end, it is
// given back to the system and plays nothing, while the other keyboard
// plays on and HIDI stays on.
func TestDeviceToggle(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards}, twoToggles(t))
	a := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	b := newFakeDevice("Keyboard B", control.DeviceKeyboard)
	ea, eb := r.plug(a), r.plug(b)
	eventually(t, "both keyboards to be grabbed", func() bool { return a.isGrabbed() && b.isGrabbed() })
	if s, _ := r.statusOf("Keyboard A"); !slices.Equal(s.DeviceToggle, []control.Code{keyF12}) || len(s.Toggle) != 2 {
		t.Errorf("the toggles in the status: %v, %v", s.Toggle, s.DeviceToggle)
	}

	a.set(keyZ, 1)
	r.expectSent(ea, c3On)
	tapF12(a)
	r.expectSent(ea, c3On+"; "+c3Off)
	eventually(t, "keyboard A to be off and given back", func() bool { return r.isOff("Keyboard A") && !a.isGrabbed() })
	if !r.manager.Active() || !b.isGrabbed() {
		t.Fatal("the toggle of keyboard A turned more than A off")
	}

	// A plays nothing, B plays on.
	a.set(keyZ, 0)
	a.set(keyZ, 1)
	a.set(keyZ, 0)
	b.set(keyZ, 1)
	r.expectSent(eb, c3On)
	a.drain(t)
	r.expectSent(ea, c3On+"; "+c3Off)

	tapF12(a)
	eventually(t, "keyboard A to be on and grabbed again", func() bool { return !r.isOff("Keyboard A") && a.isGrabbed() })
	a.set(keyZ, 1)
	r.expectSent(ea, c3On+"; "+c3Off+"; "+c3On)
}

// A device turned off by itself stays off when HIDI is turned off and on;
// its toggle works while HIDI is off and says what it does once HIDI is on.
func TestDeviceToggleWithGlobal(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards}, twoToggles(t))
	a := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	b := newFakeDevice("Keyboard B", control.DeviceKeyboard)
	ea, eb := r.plug(a), r.plug(b)
	eventually(t, "both keyboards to be grabbed", func() bool { return a.isGrabbed() && b.isGrabbed() })

	tapF12(a)
	eventually(t, "keyboard A to be off", func() bool { return r.isOff("Keyboard A") && !a.isGrabbed() })

	// HIDI off from B, and on again: A stays off.
	b.set(keyCtrl, 1)
	b.set(keyAlt, 1)
	eventually(t, "HIDI to turn off", func() bool { return !r.manager.Active() && !b.isGrabbed() })
	b.set(keyAlt, 0)
	b.set(keyCtrl, 0)
	b.set(keyCtrl, 1)
	b.set(keyAlt, 1)
	eventually(t, "HIDI to turn on, and B with it", func() bool { return r.manager.Active() && b.isGrabbed() })
	b.set(keyAlt, 0)
	b.set(keyCtrl, 0)
	a.drain(t)
	if a.isGrabbed() || !r.isOff("Keyboard A") {
		t.Fatal("HIDI turned on turned keyboard A on")
	}

	// Turned on by itself while HIDI is off, A stays off until HIDI is
	// on, and then plays.
	r.manager.SetActive(false)
	eventually(t, "B to be given back", func() bool { return !b.isGrabbed() })
	tapF12(a)
	eventually(t, "A to be on by itself", func() bool { return !r.isOff("Keyboard A") })
	a.set(keyZ, 1)
	a.set(keyZ, 0)
	a.drain(t)
	if a.isGrabbed() {
		t.Fatal("A was taken while HIDI is off")
	}
	r.manager.SetActive(true)
	eventually(t, "both keyboards to be grabbed again", func() bool { return a.isGrabbed() && b.isGrabbed() })
	a.set(keyZ, 1)
	r.expectSent(ea, c3On)
	if sent, _ := eb.state(); sent != "" {
		t.Errorf("B sent %s", sent)
	}

	// The toggle of HIDI works on a device that is off by itself.
	tapF12(a)
	eventually(t, "A to be off", func() bool { return r.isOff("Keyboard A") })
	a.set(keyCtrl, 1)
	a.set(keyAlt, 1)
	eventually(t, "HIDI to turn off from A", func() bool { return !r.manager.Active() })
}

// What is chosen for a device lasts while it is away and comes back with
// it, also when it comes while HIDI is off; a device never met before plays.
func TestDevicePrefsAcrossConnections(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards}, twoToggles(t))
	a := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	r.plug(a)
	tapF12(a)
	eventually(t, "keyboard A to be off", func() bool { return r.isOff("Keyboard A") && !a.isGrabbed() })
	a.stop(errUnplugged)
	eventually(t, "keyboard A to be gone", func() bool { _, there := r.statusOf("Keyboard A"); return !there })

	// Back again: off from the start.
	again := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	ea := r.plug(again)
	again.set(keyZ, 1)
	again.drain(t)
	if again.isGrabbed() || !r.isOff("Keyboard A") {
		t.Fatal("keyboard A came back on")
	}
	if sent, _ := ea.state(); sent != "" {
		t.Errorf("keyboard A played while off: %s", sent)
	}

	// The same model in another place is another device; one that comes
	// while HIDI is off is off until HIDI is on.
	r.manager.SetActive(false)
	other := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	other.info.Location = "usb-2"
	r.devices <- other
	second := EndpointPrefix + "Keyboard A 2" // the first has the name
	eventually(t, "the other keyboard A to be an instrument", func() bool { return r.endpoint(second) != nil && len(r.manager.Status()) == 2 })
	eo := r.endpoint(second)
	other.drain(t)
	for _, s := range r.manager.Status() {
		if s.Device.Location == "usb-2" && s.Off {
			t.Error("the other keyboard A is off by itself")
		}
	}
	if other.isGrabbed() {
		t.Fatal("the other keyboard A was taken while HIDI is off")
	}
	r.manager.SetActive(true)
	eventually(t, "the other keyboard A to be grabbed", other.isGrabbed)
	other.set(keyZ, 1)
	r.expectSent(eo, c3On)
	if again.isGrabbed() {
		t.Error("the keyboard A that is off was taken with the other one")
	}
}

// A device unplugged while it is on and held comes back on; one switched
// off while it is not connected comes back off.
func TestSetDeviceOnWhileAway(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards}, twoToggles(t))
	key := DeviceKey("Keyboard C", control.DeviceKeyboard.String(), "")
	r.manager.SetDeviceOn(key, false)
	c := newFakeDevice("Keyboard C", control.DeviceKeyboard)
	r.plug(c)
	c.drain(t)
	if c.isGrabbed() || !r.isOff("Keyboard C") {
		t.Fatal("a keyboard switched off before it came is on")
	}
	r.manager.SetDeviceOn(key, true)
	eventually(t, "keyboard C to be on", func() bool { return c.isGrabbed() && !r.isOff("Keyboard C") })
	r.manager.SetDeviceOn(key, true) // again changes nothing
	c.stop(errUnplugged)
	eventually(t, "keyboard C to be gone", func() bool { _, there := r.statusOf("Keyboard C"); return !there })
	back := newFakeDevice("Keyboard C", control.DeviceKeyboard)
	r.plug(back)
	eventually(t, "keyboard C to come back on", back.isGrabbed)
}

// prefsStore keeps what the manager hands over to be saved.
type prefsStore struct {
	mu    sync.Mutex
	saved []map[string]Prefs
}

func (p *prefsStore) save(m map[string]Prefs) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saved = append(p.saved, m)
}

func (p *prefsStore) last() (map[string]Prefs, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.saved) == 0 {
		return nil, 0
	}
	return p.saved[len(p.saved)-1], len(p.saved)
}

// What is chosen is handed over to be kept whenever it changes, with
// nothing for a device as HIDI comes, and what was kept counts from the
// start.
func TestDevicePrefsKept(t *testing.T) {
	keyA := DeviceKey("Keyboard A", control.DeviceKeyboard.String(), "")
	store := &prefsStore{}
	r := newRigWith(t, Options{Grab: GrabKeyboards, Prefs: map[string]Prefs{keyA: {Off: true}}, SavePrefs: store.save}, twoToggles(t))
	a := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	r.plug(a)
	a.drain(t)
	if a.isGrabbed() || !r.isOff("Keyboard A") {
		t.Fatal("a keyboard kept as off started on")
	}
	tapF12(a)
	eventually(t, "the change to be handed over", func() bool { m, n := store.last(); return n == 1 && len(m) == 0 })
	tapF12(a)
	eventually(t, "the next change to be handed over", func() bool {
		m, n := store.last()
		return n == 2 && maps.Equal(m, map[string]Prefs{keyA: {Off: true}})
	})
	// The map handed over is the store's: a later change does not touch it.
	tapF12(a)
	eventually(t, "a third change", func() bool { _, n := store.last(); return n == 3 })
	store.mu.Lock()
	second := store.saved[1]
	store.mu.Unlock()
	if !second[keyA].Off {
		t.Error("a map handed over earlier was changed")
	}
}

// A device toggle of one key that works by a tap: a tap turns the device
// over, a long press is passed on to the system and turns nothing over,
// and while the device is off its key is kept from the system along with
// that of HIDI's toggle.
func TestDeviceToggleTap(t *testing.T) {
	old := TapHold
	TapHold = 60 * time.Millisecond
	t.Cleanup(func() { TapHold = old })

	p, err := config.Parse([]byte(`schema = 1
name = "Tapped toggles"
[match]
type = "keyboard"
[global]
KEY_CAPSLOCK = "hidi_global_toggle"
KEY_F12 = "hidi_device_toggle"
[[layout]]
name = "main"
[layout.bindings]
KEY_Z = "C3"
`))
	if err != nil {
		t.Fatal(err)
	}
	capsLock := control.Key(58)
	r := newRigWith(t, Options{Grab: GrabKeyboards, ToggleTap: true}, p)
	kbd := &passingDevice{fakeDevice: newFakeDevice("Keyboard A", control.DeviceKeyboard)}
	r.devices <- kbd
	eventually(t, "the keyboard to be grabbed", kbd.isGrabbed)

	tapF12(kbd.fakeDevice)
	eventually(t, "the keyboard to be off and passed on", func() bool { return r.isOff("Keyboard A") && kbd.isPassing() })
	kbd.pmu.Lock()
	hidden := slices.Clone(kbd.hidden)
	kbd.pmu.Unlock()
	if !slices.Equal(hidden, []control.Code{capsLock, keyF12}) {
		t.Errorf("hidden while off: %v", hidden)
	}
	if !r.manager.Active() {
		t.Fatal("the device toggle turned HIDI off")
	}

	// Held: passed on, and nothing turns over.
	kbd.set(keyF12, 1)
	eventually(t, "the long press to be passed on", func() bool { return kbd.typedKeys() == keyF12.String()+"=true" })
	kbd.set(keyF12, 0)
	eventually(t, "its release to be passed on", func() bool { return kbd.typedKeys() == keyF12.String()+"=true "+keyF12.String()+"=false" })
	if !r.isOff("Keyboard A") {
		t.Error("a long press turned the device on")
	}

	// HIDI's toggle by a tap on the device that is off: HIDI turns
	// off, and the device stays off by itself.
	kbd.set(capsLock, 1)
	kbd.set(capsLock, 0)
	eventually(t, "HIDI to turn off", func() bool { return !r.manager.Active() })
	tapF12(kbd.fakeDevice)
	eventually(t, "the device to be on by itself", func() bool { return !r.isOff("Keyboard A") })
	kbd.set(capsLock, 1)
	kbd.set(capsLock, 0)
	eventually(t, "HIDI and the device to be on", func() bool { return r.manager.Active() && kbd.isGrabbed() })
}

// A device toggle and a toggle of HIDI that share a key: Ctrl+Caps Lock
// turns the device over and is no tap of Caps Lock, which alone turns
// HIDI over.
func TestDeviceToggleCombinationOverTap(t *testing.T) {
	old := TapHold
	TapHold = 60 * time.Millisecond
	t.Cleanup(func() { TapHold = old })

	p, err := config.Parse([]byte(`schema = 1
name = "Shared key"
[match]
type = "keyboard"
[global]
KEY_CAPSLOCK = "hidi_global_toggle"
"KEY_LEFTCTRL+KEY_CAPSLOCK" = "hidi_device_toggle"
[[layout]]
name = "main"
[layout.bindings]
KEY_Z = "C3"
`))
	if err != nil {
		t.Fatal(err)
	}
	capsLock := control.Key(58)
	r := newRigWith(t, Options{Grab: GrabKeyboards, ToggleTap: true}, p)
	kbd := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	r.plug(kbd)
	eventually(t, "the keyboard to be grabbed", kbd.isGrabbed)

	kbd.set(keyCtrl, 1)
	kbd.set(capsLock, 1)
	kbd.set(capsLock, 0)
	kbd.set(keyCtrl, 0)
	eventually(t, "the device to be off", func() bool { return r.isOff("Keyboard A") })
	kbd.drain(t)
	if !r.manager.Active() {
		t.Fatal("Ctrl+Caps Lock also turned HIDI off")
	}
	kbd.set(capsLock, 1)
	kbd.set(capsLock, 0)
	eventually(t, "Caps Lock to turn HIDI off", func() bool { return !r.manager.Active() })
	if !r.isOff("Keyboard A") {
		t.Error("Caps Lock turned the device over")
	}
}

// A game controller has its own toggle too, where its profile gives it
// one; the toggle of HIDI from a keyboard leaves its choice alone.
func TestDeviceToggleOnAPad(t *testing.T) {
	p, err := config.Parse([]byte(`schema = 1
name = "Pad with a toggle"
[match]
type = "gamepad"
[global]
BTN_MODE = "hidi_device_toggle"
[[layout]]
name = "main"
[layout.bindings]
BTN_SOUTH = "C3"
`))
	if err != nil {
		t.Fatal(err)
	}
	r := newRigWith(t, Options{Toggle: toggleKeys}, p)
	pad := newFakeDevice("Pad", control.DeviceGamepad)
	kbd := newFakeDevice("Keyboard", control.DeviceKeyboard)
	ep := r.plug(pad)
	r.plug(kbd)
	south, mode := control.Key(0x130), control.Key(0x13c)
	pad.set(mode, 1)
	pad.set(mode, 0)
	eventually(t, "the pad to be off", func() bool { return r.isOff("Pad") })
	pad.set(south, 1)
	pad.drain(t)
	if sent, _ := ep.state(); sent != "" {
		t.Fatalf("the pad played while off: %s", sent)
	}
	kbd.set(keyCtrl, 1)
	kbd.set(keyAlt, 1)
	eventually(t, "HIDI to turn off", func() bool { return !r.manager.Active() })
	kbd.set(keyAlt, 0)
	kbd.set(keyCtrl, 0)
	kbd.set(keyCtrl, 1)
	kbd.set(keyAlt, 1)
	eventually(t, "HIDI to turn on", r.manager.Active)
	pad.set(south, 0)
	pad.set(south, 1)
	pad.drain(t)
	if sent, _ := ep.state(); sent != "" || !r.isOff("Pad") {
		t.Fatalf("the pad turned on with HIDI: %q", sent)
	}
	pad.set(mode, 1)
	pad.set(mode, 0)
	pad.set(south, 0)
	pad.set(south, 1)
	r.expectSent(ep, c3On)
}

// The keyboards that are connected, playing or not, and whether one of
// them is kept from the system: what says that Windows keeps them as one.
func TestKeyboardsHeld(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards}, twoToggles(t))
	a := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	b := newFakeDevice("Keyboard B", control.DeviceKeyboard)
	pad := newFakeDevice("Pad", control.DeviceGamepad)
	r.plug(a)
	r.plug(pad)
	eventually(t, "keyboard A to be kept", func() bool { _, held := r.manager.KeyboardsHeld(); return held })
	if names, _ := r.manager.KeyboardsHeld(); !slices.Equal(names, []string{"Keyboard A"}) {
		t.Errorf("one keyboard: %v", names)
	}
	r.plug(b)
	// B off by itself is still a keyboard that is there, and A keeps it
	// from typing on Windows.
	tapF12(b)
	eventually(t, "keyboard B to be off", func() bool { return r.isOff("Keyboard B") })
	if names, held := r.manager.KeyboardsHeld(); !held || !slices.Equal(names, []string{"Keyboard A", "Keyboard B"}) {
		t.Errorf("two keyboards: %v, %v", names, held)
	}
	r.manager.SetActive(false)
	eventually(t, "no keyboard to be kept", func() bool { _, held := r.manager.KeyboardsHeld(); return !held })
}

// Keyboards remembered by their model share what is chosen for them: two of
// one model in two ports are turned off together, and one of them comes
// back off in another port. Remembered by port again, each goes by its own.
func TestDevicesByModel(t *testing.T) {
	keyboards := func(d control.DeviceType) bool { return d == control.DeviceKeyboard }
	r := newRigWith(t, Options{Grab: GrabKeyboards, ByModel: keyboards}, twoToggles(t))
	a := newFakeDevice("Twin", control.DeviceKeyboard)
	a.info.Location = "usb-1"
	b := newFakeDevice("Twin", control.DeviceKeyboard)
	b.info.Location = "usb-2"
	r.plug(a)
	r.devices <- b
	eventually(t, "both twins to be grabbed", func() bool { return a.isGrabbed() && b.isGrabbed() })
	tapF12(a)
	eventually(t, "both twins to be off", func() bool { return !a.isGrabbed() && !b.isGrabbed() })
	for _, s := range r.manager.Status() {
		if !s.Off || s.Key != DeviceKey("Twin", "keyboard", "") {
			t.Errorf("%s: off %v, key %q", s.Device.Location, s.Off, s.Key)
		}
	}
	// By port again: neither port was turned off by itself.
	r.manager.SetByModel(nil)
	eventually(t, "both twins to be on again", func() bool { return a.isGrabbed() && b.isGrabbed() })
	tapF12(a)
	eventually(t, "the first twin alone to be off", func() bool { return !a.isGrabbed() })
	b.drain(t)
	if !b.isGrabbed() {
		t.Error("the second twin went off with the first")
	}
	// By model once more: what was chosen for the model counts.
	r.manager.SetByModel(keyboards)
	eventually(t, "both twins off by their model", func() bool { return !a.isGrabbed() && !b.isGrabbed() })
}

// A command for a device moves what its instrument plays, and one for a
// device that does not play is dropped rather than kept for later.
func TestDeviceCommand(t *testing.T) {
	key := DeviceKey("Keyboard A", control.DeviceKeyboard.String(), "")
	r := newRigWith(t, Options{Grab: GrabKeyboards}, twoToggles(t))
	a := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	ea := r.plug(a)
	eventually(t, "the keyboard to play", func() bool { return a.isGrabbed() })
	if r.manager.Command("nobody", engine.CommandOctaveUp) {
		t.Error("a command for no device was taken")
	}
	if !r.manager.Command(key, engine.CommandOctaveUp) {
		t.Fatal("the command was not taken")
	}
	eventually(t, "the octave to go up", func() bool { s, _ := r.statusOf("Keyboard A"); return s.State.Octave == 1 })
	a.set(keyZ, 1)
	r.expectSent(ea, "NoteOn ch=1 note=C4 velocity=100")
	a.set(keyZ, 0)
	r.expectSent(ea, "NoteOn ch=1 note=C4 velocity=100; NoteOff ch=1 note=C4 velocity=0")

	tapF12(a)
	eventually(t, "the keyboard to be off", func() bool { return r.isOff("Keyboard A") })
	r.manager.Command(key, engine.CommandOctaveDown)
	r.manager.Settle(t.Context())
	tapF12(a)
	eventually(t, "the keyboard to be on", func() bool { return !r.isOff("Keyboard A") })
	if s, _ := r.statusOf("Keyboard A"); s.State.Octave != 1 {
		t.Errorf("octave after a command while off: got %d, want 1", s.State.Octave)
	}
}

// The layouts a device has are told by name, and a command goes from one to
// the next, up to the last.
func TestLayoutCommand(t *testing.T) {
	r := newRigWith(t, Options{Grab: grabAll}, combinedProfile(t))
	dev := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	r.plug(dev)
	eventually(t, "the keyboard to play", dev.isGrabbed)
	if s, _ := r.statusOf("Keyboard A"); !slices.Equal(s.Layouts, []string{"One", "Two"}) || s.State.Layout != "One" {
		t.Errorf("layouts %q, on %q", s.Layouts, s.State.Layout)
	}
	key := DeviceKey("Keyboard A", control.DeviceKeyboard.String(), "")
	for _, step := range []struct {
		command engine.Command
		want    string
	}{{engine.CommandLayoutNext, "Two"}, {engine.CommandLayoutNext, "Two"}, {engine.CommandLayoutPrevious, "One"}} {
		r.manager.Command(key, step.command)
		r.manager.Settle(t.Context())
		eventually(t, "layout "+step.want, func() bool { s, _ := r.statusOf("Keyboard A"); return s.State.Layout == step.want })
	}
}
