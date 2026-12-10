package instrument

import (
	"context"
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
