package instrument

import (
	"errors"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
)

// Another kind of output takes the place of the one in use: what sounds is
// ended there, the keyboard stays HIDI's, and it plays on the new one.
func TestReopenOutputs(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards})
	kbd := newFakeDevice("Test Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	kbd.set(keyF2, 1)
	kbd.set(keyF2, 0)
	kbd.set(keyZ, 1)
	r.expectSent(e, "NoteOn ch=1 note=C1 velocity=64")

	r.manager.ReopenOutputs()
	eventually(t, "the other output", func() bool { return r.endpoint(e.name) != e })
	r.expectSent(e, "NoteOn ch=1 note=C1 velocity=64; NoteOff ch=1 note=C1 velocity=0")
	eventually(t, "the old output to close", func() bool { _, closed := e.state(); return closed })
	eventually(t, "the keyboard to be grabbed", kbd.isGrabbed)
	kbd.set(keyZ, 0)
	kbd.set(keyZ, 1)
	// The octave the player chose stays.
	r.expectSent(r.endpoint(e.name), "NoteOn ch=1 note=C1 velocity=64")
}

// Where the new output cannot be had, it is tried for like one that broke.
func TestReopenOutputsFails(t *testing.T) {
	old := RetryOutput
	RetryOutput = 20 * time.Millisecond
	t.Cleanup(func() { RetryOutput = old })
	r := newRig(t)
	kbd := newFakeDevice("Test Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	fail := func(err error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.openErr = err
	}
	fail(errors.New("no MIDI here"))
	r.manager.ReopenOutputs()
	eventually(t, "tries", func() bool { return r.openFailures() > 1 })
	fail(nil)
	eventually(t, "the other output", func() bool { return r.endpoint(e.name) != e })
	kbd.set(keyZ, 1)
	r.expectSent(r.endpoint(e.name), "NoteOn ch=1 note=C0 velocity=64")
}
