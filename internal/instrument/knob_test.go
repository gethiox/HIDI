package instrument

import (
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
)

// A key that swells a knob raises it with time, which the session moves on
// by itself while nothing else happens, and lets it back down when let go.
func TestKnobMovesWithTime(t *testing.T) {
	p, err := config.Parse([]byte(`
schema = 1
name = "Knobs"
match = { type = "keyboard" }
defaults = { axis_rate = 500 }

[knobs.expr]
cc = 11

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { knob = "expr", swell = true }
`))
	if err != nil {
		t.Fatal(err)
	}
	r := newRigWith(t, Options{Playing: Playing{Pace: enginePace(100 * time.Millisecond)}}, p)
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	keyA := control.Key(30)
	kbd.events <- control.Event{Code: keyA, Value: 1, Time: time.Now()}
	top := "ControlChange ch=1 controller=11 value=127"
	eventually(t, "the swell to reach the top", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, top)
	})
	sent, _ := e.state()
	if n := strings.Count(sent, ";"); n < 3 {
		t.Errorf("the swell went up in %d steps: %s", n+1, sent)
	}
	kbd.events <- control.Event{Code: keyA, Value: 0, Time: time.Now()}
	eventually(t, "the swell to fall back", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, "ControlChange ch=1 controller=11 value=0")
	})
}

func enginePace(swell time.Duration) engine.Pace { return engine.Pace{Swell: swell} }

// knobProfile is a keyboard whose A grips a knob for the pointer.
func knobProfile(t *testing.T) *config.Profile {
	t.Helper()
	p, err := config.Parse([]byte(`
schema = 1
name = "Knobs"
match = { type = "keyboard" }

[knobs.cutoff]
cc = 74

[knobs.pad]
x = { cc = 20 }
y = { cc = 21 }

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { knob = "cutoff" }
KEY_B = { knob = "pad", release = "rest" }
`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// While a key grips a knob, the mouse turns it, and is kept from the
// system meanwhile; let go, the mouse is the system's again and turns
// nothing.
func TestPointerTurnsGrippedKnob(t *testing.T) {
	r := newRigWith(t, Options{Playing: Playing{Travel: 1000}}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	mouse := newFakeDevice("Mouse", control.DeviceMouse)
	r.devices <- mouse
	relY := control.Relative(1)
	// Moved before a grip, the mouse turns nothing.
	mouse.set(relY, -100)
	mouse.drain(t)

	keyA := control.Key(30)
	kbd.set(keyA, 1)
	eventually(t, "the mouse to be held", mouse.isGrabbed)
	mouse.set(relY, -500) // up, by half the travel
	eventually(t, "the knob to turn", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, "ControlChange ch=1 controller=74 value=64")
	})
	mouse.set(control.Relative(0), 300) // sideways: nothing for a knob of one value
	mouse.set(relY, 1000)               // down, past the bottom
	eventually(t, "the knob to reach the bottom", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, "ControlChange ch=1 controller=74 value=0")
	})

	kbd.set(keyA, 0)
	eventually(t, "the mouse to be let go", func() bool { return !mouse.isGrabbed() })
	before, _ := e.state()
	mouse.set(relY, -500)
	mouse.drain(t)
	if after, _ := e.state(); after != before {
		t.Errorf("the mouse turned a knob no key grips: %s", strings.TrimPrefix(after, before))
	}
}

// With FreePointer the pointer moves on while it turns a knob.
func TestFreePointerIsNotHeld(t *testing.T) {
	r := newRigWith(t, Options{Playing: Playing{FreePointer: true, Travel: 500}}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	mouse := newFakeDevice("Mouse", control.DeviceMouse)
	r.devices <- mouse
	kbd.set(control.Key(30), 1)
	kbd.drain(t)
	// The mouse follows once the session saw the grip; the knob reaches
	// the top by moves that each turn it by a tenth.
	eventually(t, "the knob to reach the top", func() bool {
		mouse.events <- control.Event{Code: control.Relative(1), Value: -50}
		sent, _ := e.state()
		return strings.HasSuffix(sent, "ControlChange ch=1 controller=74 value=127")
	})
	if mouse.isGrabbed() {
		t.Error("the mouse is held though the pointer is to stay free")
	}
}

// A touchpad turns a knob by the finger moving on it: where the finger is
// put down counts for nothing.
func TestTouchpadTurnsGrippedKnob(t *testing.T) {
	r := newRigWith(t, Options{}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	pad := newFakeDevice("Touchpad", control.DeviceMouse)
	r.devices <- pad
	kbd.set(control.Key(30), 1)
	eventually(t, "the touchpad to be held", pad.isGrabbed)
	absY, touch := control.Axis(1), control.Key(0x14a)
	pad.set(touch, 1)
	pad.set(absY, 0.9) // put down near the bottom
	pad.set(absY, 0.6) // up by 0.3
	pad.set(touch, 0)
	pad.set(touch, 1)
	pad.set(absY, 0.95) // put down elsewhere: nothing
	pad.set(absY, 0.75) // up by 0.2
	eventually(t, "the knob to turn by half", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, "ControlChange ch=1 controller=74 value=64")
	})
}

// A touchpad places an XY knob where the finger is, and with the release
// "rest" returns it to rest when the finger lifts. While the finger is on
// it, the pointer's movement is the finger's, which the touchpad told
// already: the pointer of Windows reports both.
func TestTouchpadPlacesXYKnob(t *testing.T) {
	r := newRigWith(t, Options{}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	pad := newFakeDevice("Pointer", control.DeviceMouse)
	r.devices <- pad
	kbd.set(control.Key(48), 1)
	eventually(t, "the touchpad to be held", pad.isGrabbed)
	now := time.Now()
	send := func(code control.Code, v float64) {
		pad.events <- control.Event{Code: code, Value: v, Time: now}
	}
	const placed = "ControlChange ch=1 controller=20 value=64; ControlChange ch=1 controller=21 value=127"
	send(control.Key(0x14a), 1)
	send(control.Axis(0), 0.5)     // the middle
	send(control.Axis(1), 0.02)    // the top edge, within the margin
	send(control.Relative(0), 150) // a quarter of the travel, if it counted
	eventually(t, "the knob to be placed", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, placed)
	})
	if sent, _ := e.state(); strings.Contains(sent, "value=32") {
		t.Errorf("the pointer turned the knob while the finger was on the pad: %s", sent)
	}
	send(control.Key(0x14a), 0)
	eventually(t, "the knob to rest", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, placed+"; ControlChange ch=1 controller=20 value=0; ControlChange ch=1 controller=21 value=0")
	})
}

// The light of a knob's key follows the knob as the pointer turns it.
func TestKnobLightFollowsTheKnob(t *testing.T) {
	lamp := &fakeLight{}
	r := newRigWith(t, Options{Playing: Playing{Travel: 1000}, Lights: func(control.DeviceInfo, bool) Light { return lamp }}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	r.plug(kbd)
	mouse := newFakeDevice("Mouse", control.DeviceMouse)
	r.devices <- mouse
	keyA := control.Key(30)
	level := func() float64 {
		s, _ := lamp.last()
		for i, k := range s.Keys {
			if k.Code == keyA && i < len(s.Levels) {
				return s.Levels[i]
			}
		}
		return -1
	}
	eventually(t, "the knob's key to show the knob at rest", func() bool { return level() == 0 })
	kbd.set(keyA, 1)
	eventually(t, "the mouse to be held", mouse.isGrabbed)
	mouse.set(control.Relative(1), -500)
	eventually(t, "the light to follow the knob", func() bool { return level() == 0.5 })
}
