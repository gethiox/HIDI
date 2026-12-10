package instrument

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
)

// While the user is away HIDI is off though it is to be on: the keyboards
// are given back, the toggle typed on a lock screen is not taken, and
// coming back HIDI is on again, or stays off if asked to.
func TestAway(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards}, twoToggles(t))
	a := newFakeDevice("Keyboard A", control.DeviceKeyboard)
	ea := r.plug(a)
	eventually(t, "the keyboard to be grabbed", a.isGrabbed)

	r.manager.SetAway(true, false)
	wait, done := context.WithTimeout(t.Context(), 5*time.Second)
	if !r.manager.Settle(wait) {
		t.Fatal("the instrument never settled")
	}
	done()
	if a.isGrabbed() {
		t.Fatal("the keyboard is kept while the user is away")
	}
	if !r.manager.Active() || !r.manager.Away() {
		t.Fatalf("active %v, away %v", r.manager.Active(), r.manager.Away())
	}
	// The toggle, typed while away, is not taken.
	a.set(keyCtrl, 1)
	a.set(keyAlt, 1)
	a.set(keyAlt, 0)
	a.set(keyCtrl, 0)
	a.drain(t)
	if !r.manager.Active() {
		t.Fatal("the toggle was taken while away")
	}
	if sent, _ := ea.state(); sent != "" {
		t.Errorf("played while away: %s", sent)
	}

	// Back: on again.
	r.manager.SetAway(false, false)
	eventually(t, "the keyboard to be grabbed again", a.isGrabbed)
	a.set(keyZ, 1)
	r.expectSent(ea, c3On)
	a.set(keyZ, 0)

	// Away and back, staying off.
	r.manager.SetAway(true, false)
	eventually(t, "the keyboard to be given back", func() bool { return !a.isGrabbed() })
	r.manager.SetAway(false, true)
	if r.manager.Active() || r.manager.Away() {
		t.Fatalf("active %v, away %v after coming back to stay off", r.manager.Active(), r.manager.Away())
	}
	a.drain(t)
	if a.isGrabbed() {
		t.Fatal("the keyboard was taken though HIDI stays off")
	}
}

// resyncDevice is a device that sets right what it reported as held when
// asked to, as a Linux keyboard does by reading the state back: here the
// release of keyZ, which it never reported, is reported then.
type resyncDevice struct {
	*fakeDevice
	resyncs atomic.Int32
}

func (d *resyncDevice) Resync() {
	d.resyncs.Add(1)
	d.set(keyZ, 0)
}

// What is typed while the user is away is not shown or taken, and a key
// whose release was missed, the L of Win+L, comes up when the devices are
// asked to set right what they hold.
func TestAwayTypingAndMissedReleases(t *testing.T) {
	lamp := &fakeLight{}
	r := newRigWith(t, Options{Toggle: toggleKeys, StartInactive: true, Lights: func(control.DeviceInfo, bool) Light { return lamp }})
	kbd := &resyncDevice{fakeDevice: newFakeDevice("Test Keyboard", control.DeviceKeyboard)}
	r.plugAs(kbd, kbd.fakeDevice)
	kbd.set(keyZ, 1)
	eventually(t, "the held key to reach the lights", func() bool {
		s, _ := lamp.last()
		return slices.Equal(s.Pressed, []control.Code{keyZ})
	})

	r.manager.SetAway(true, false)
	keyX := control.Key(45)
	kbd.set(keyX, 1) // typed into the lock screen
	kbd.drain(t)
	r.manager.Resync()
	eventually(t, "the key whose release was missed to come up", func() bool {
		s, _ := lamp.last()
		return len(s.Pressed) == 0
	})
	if kbd.resyncs.Load() != 1 {
		t.Errorf("the device was asked to resync %d times", kbd.resyncs.Load())
	}
	kbd.drain(t)
	if s, _ := lamp.last(); len(s.Pressed) != 0 {
		t.Errorf("a key typed while away is shown: %v", s.Pressed)
	}
	for _, st := range r.manager.Status() {
		for _, b := range st.Input.Buttons {
			if b.Down {
				t.Errorf("a key typed while away is shown as down: %v", b.Code)
			}
		}
	}
	kbd.set(keyX, 0)
	r.manager.SetAway(false, false)
	kbd.set(keyX, 1) // back: keys show again
	eventually(t, "a key typed after coming back to reach the lights", func() bool {
		s, _ := lamp.last()
		return slices.Equal(s.Pressed, []control.Code{keyX})
	})
}
