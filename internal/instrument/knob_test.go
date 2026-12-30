package instrument

import (
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/midi"
)

// A key that turns a knob moves it with time, which the session moves on
// by itself while nothing else happens, and stops when it is let go.
func TestKnobMovesWithTime(t *testing.T) {
	p, err := config.Parse([]byte(`
schema = 1
name = "Knobs"
match = { type = "keyboard" }
defaults = { axis_rate = 500 }

[vknobs.expr]
cc = 11

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { vknob = "expr", turn = "up" }
`))
	if err != nil {
		t.Fatal(err)
	}
	r := newRigWith(t, Options{Playing: Playing{Pace: engine.Pace{Turn: 100 * time.Millisecond}}}, p)
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	keyA := control.Key(30)
	kbd.events <- control.Event{Code: keyA, Value: 1, Time: time.Now()}
	top := "ControlChange ch=1 controller=11 value=127"
	eventually(t, "the turn to reach the top", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, top)
	})
	sent, _ := e.state()
	if n := strings.Count(sent, ";"); n < 3 {
		t.Errorf("the turn went up in %d steps: %s", n+1, sent)
	}
}

// knobProfile is a keyboard whose A grips a knob for the pointer.
func knobProfile(t *testing.T) *config.Profile {
	t.Helper()
	p, err := config.Parse([]byte(`
schema = 1
name = "Knobs"
match = { type = "keyboard" }

[vknobs.cutoff]
cc = 74

[vknobs.pad]
x = { cc = 20 }
y = { cc = 21 }
pointer_input = "absolute"

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { vknob = "cutoff" }
KEY_B = { vknob = "pad", on_release = "returns" }
KEY_C = { vknob = "cutoff", grip = "toggle" }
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

// A touchpad places an XY knob where the finger is, and with on_release
// "returns" returns it to rest when the finger lifts. While the finger is on
// it, the pointer's movement is the finger's, which the touchpad told
// already: the pointer of Windows reports both.
func TestTouchpadPlacesXYKnob(t *testing.T) {
	r := newRigWith(t, Options{}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	pad := newFakeDevice("Pointer", control.DeviceMouse)
	pad.has = touchpadControls()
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

// touchpadControls is what a touchpad of the tests says it has.
func touchpadControls() []control.Input {
	return []control.Input{{Code: control.Key(0x110)}, {Code: btnTouch}, {Code: control.Axis(0)}, {Code: control.Axis(1)}}
}

// A knob that a touchpad places takes only the touchpads: a mouse stays
// the system's, and turns nothing.
func TestOnlyTouchpadsPlace(t *testing.T) {
	r := newRigWith(t, Options{}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	mouse := newFakeDevice("Mouse", control.DeviceMouse)
	pad := newFakeDevice("Touchpad", control.DeviceMouse)
	pad.has = touchpadControls()
	r.devices <- mouse
	r.devices <- pad
	kbd.set(control.Key(48), 1)
	eventually(t, "the touchpad to be held", pad.isGrabbed)
	if !r.manager.Touchpad() {
		t.Error("the touchpad is not reported")
	}
	before, _ := e.state()
	mouse.set(control.Relative(1), -300)
	mouse.drain(t)
	if mouse.isGrabbed() {
		t.Error("the mouse is held for a knob only a touchpad places")
	}
	if after, _ := e.state(); after != before {
		t.Errorf("the mouse moved a knob only a touchpad places: %s", strings.TrimPrefix(after, before))
	}
	// A knob the pointer moves takes the mouse too.
	kbd.set(control.Key(30), 1)
	eventually(t, "the mouse to be held", mouse.isGrabbed)
	kbd.set(control.Key(30), 0)
	eventually(t, "the mouse to be let go", func() bool { return !mouse.isGrabbed() })
	if !pad.isGrabbed() {
		t.Error("the touchpad was let go of while its knob is held")
	}
}

// The right button lets go of every knob the pointer holds, and keeps the
// mouse until it is up: a key that grips grips again at its next press,
// and a grip that toggles is off.
func TestRightButtonLetsGo(t *testing.T) {
	r := newRigWith(t, Options{Playing: Playing{Travel: 1000, RightButtonReleases: true}}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	mouse := newFakeDevice("Mouse", control.DeviceMouse)
	r.devices <- mouse
	relY := control.Relative(1)
	keyA, keyC := control.Key(30), control.Key(46)

	kbd.set(keyA, 1)
	eventually(t, "the mouse to be held", mouse.isGrabbed)
	mouse.set(btnRight, 1)
	mouse.set(relY, -500)
	mouse.drain(t)
	time.Sleep(20 * time.Millisecond)
	if sent, _ := e.state(); sent != "" {
		t.Errorf("the mouse turned a knob the right button let go of: %s", sent)
	}
	if !mouse.isGrabbed() {
		t.Error("the mouse was let go of while its right button is down")
	}
	mouse.set(btnRight, 0)
	eventually(t, "the mouse to be let go", func() bool { return !mouse.isGrabbed() })
	kbd.set(keyA, 0) // let go of already: nothing
	kbd.set(keyA, 1) // grips again
	eventually(t, "the mouse to be held again", mouse.isGrabbed)
	mouse.set(relY, -500)
	eventually(t, "the knob to turn", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, "ControlChange ch=1 controller=74 value=64")
	})
	kbd.set(keyA, 0)
	eventually(t, "the mouse to be let go", func() bool { return !mouse.isGrabbed() })

	// A grip that toggles stays on after its key is up, until the right
	// button turns it off.
	kbd.set(keyC, 1)
	kbd.set(keyC, 0)
	eventually(t, "the mouse to be held by the toggle", mouse.isGrabbed)
	mouse.set(btnRight, 1)
	mouse.set(btnRight, 0)
	eventually(t, "the mouse to be let go", func() bool { return !mouse.isGrabbed() })
	kbd.set(keyC, 1)
	kbd.set(keyC, 0)
	eventually(t, "the toggle to grip again", mouse.isGrabbed)
	kbd.set(keyC, 1)
	kbd.set(keyC, 0)
	eventually(t, "the toggle to let go", func() bool { return !mouse.isGrabbed() })
}

// Without the setting the right button lets go of nothing.
func TestRightButtonLetsGoOfNothing(t *testing.T) {
	r := newRigWith(t, Options{Playing: Playing{Travel: 1000}}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	mouse := newFakeDevice("Mouse", control.DeviceMouse)
	r.devices <- mouse
	kbd.set(control.Key(30), 1)
	eventually(t, "the mouse to be held", mouse.isGrabbed)
	mouse.set(btnRight, 1)
	mouse.set(btnRight, 0)
	mouse.set(control.Relative(1), -500)
	r.expectSent(e, "ControlChange ch=1 controller=74 value=64")
	if !mouse.isGrabbed() {
		t.Error("the mouse was let go of")
	}
}

// A knob the right button let go of is reported as held no longer at once,
// as when its key lets go of it, though nothing is sent and no key follows.
func TestRightButtonReportsLetGo(t *testing.T) {
	r := newRigWith(t, Options{Playing: Playing{Travel: 1000, RightButtonReleases: true}}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	r.plug(kbd)
	mouse := newFakeDevice("Mouse", control.DeviceMouse)
	r.devices <- mouse
	held := func(want bool) func() bool {
		return func() bool {
			for _, st := range r.manager.Status() {
				for _, c := range st.Controllers {
					if c.Knob == "cutoff" {
						return c.Held == want
					}
				}
			}
			return false
		}
	}
	keyA, keyC := control.Key(30), control.Key(46)

	kbd.set(keyC, 1)
	kbd.set(keyC, 0)
	eventually(t, "the mouse to be held by the toggle", mouse.isGrabbed)
	eventually(t, "the toggled knob to be reported held", held(true))
	mouse.set(btnRight, 1)
	eventually(t, "the toggled knob to be reported let go of", held(false))
	mouse.set(btnRight, 0)
	eventually(t, "the mouse to be let go", func() bool { return !mouse.isGrabbed() })

	kbd.set(keyA, 1)
	eventually(t, "the mouse to be held by the key", mouse.isGrabbed)
	eventually(t, "the held knob to be reported held", held(true))
	mouse.set(btnRight, 1)
	eventually(t, "the held knob to be reported let go of while its key is down", held(false))
}

// Without the setting the right button is the mouse's own, and lets go of
// nothing.
func TestRightButtonWithoutTheSetting(t *testing.T) {
	r := newRigWith(t, Options{Playing: Playing{Travel: 1000}}, knobProfile(t))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	r.plug(kbd)
	mouse := newFakeDevice("Mouse", control.DeviceMouse)
	r.devices <- mouse
	kbd.set(control.Key(30), 1)
	eventually(t, "the mouse to be held", mouse.isGrabbed)
	mouse.set(btnRight, 1)
	mouse.set(btnRight, 0)
	mouse.drain(t)
	time.Sleep(20 * time.Millisecond)
	if !mouse.isGrabbed() {
		t.Error("the right button let go of the knob without the setting")
	}
	if r.manager.Touchpad() {
		t.Error("a mouse is reported as a touchpad")
	}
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

// A profile changed in the window takes over where the knobs stand: what
// was sent is not sent again, every status shows the knobs, and the next
// move goes on from where they were.
func TestProfileChangeKeepsKnobs(t *testing.T) {
	parse := func(name, glide string) *config.Profile {
		t.Helper()
		p, err := config.Parse([]byte(`
schema = 1
name = "` + name + `"
match = { type = "keyboard" }

[vknobs.mod]
cc = 1
glide = "` + glide + `"

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { vknob = "mod", set = 100 }
KEY_B = { vknob = "mod", step = "up" }
`))
		if err != nil {
			t.Fatal(err)
		}
		p.Source = "/profiles/knobs.toml"
		return p
	}
	r := newRig(t, parse("Knobs", "0s"))
	kbd := newFakeDevice("Knob Keyboard", control.DeviceKeyboard)
	e := r.plug(kbd)
	keyA, keyB := control.Key(30), control.Key(48)
	kbd.set(keyA, 1)
	kbd.set(keyA, 0)
	r.expectSent(e, "ControlChange ch=1 controller=1 value=100")

	r.manager.SetProfiles(append(builtin(t), parse("Knobs changed", "0s")))
	for {
		status := r.manager.Status()
		if len(status) != 1 {
			t.Fatalf("Status = %+v", status)
		}
		if len(status[0].Controllers) != 1 {
			t.Fatalf("a status without the knob: %+v", status[0])
		}
		if c := status[0].Controllers[0]; status[0].Profile == "Knobs changed" {
			if !c.Known || midi.To7(c.Value) != 100 {
				t.Errorf("the knob after the change: %+v", c)
			}
			break
		}
	}
	kbd.set(keyB, 1)
	r.expectSent(e, "ControlChange ch=1 controller=1 value=100; ControlChange ch=1 controller=1 value=108")
}
