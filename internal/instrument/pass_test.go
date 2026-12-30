package instrument

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/light"
)

// passProfile has a layout that leaves the space bar to the system and
// one that does not.
func passProfile(t *testing.T) *config.Profile {
	t.Helper()
	p, err := config.Parse([]byte(`schema = 1
name = "With a passed key"
[match]
type = "keyboard"
[[layout]]
name = "Open"
[layout.bindings]
KEY_Z = "C3"
KEY_SPACE = "passthrough"
KEY_F12 = "layout_next"
[[layout]]
name = "Closed"
[layout.bindings]
KEY_Z = "C3"
KEY_F11 = "layout_previous"
`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var keySpace, keyF11, keyF12 = control.Key(57), control.Key(87), control.Key(88)

// A key the layout leaves to the system gets through the grab, plays
// nothing, and stops getting through in a layout that does not name it.
func TestPassedKeys(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards, Toggle: toggleKeys}, passProfile(t))
	kbd := &passingDevice{fakeDevice: newFakeDevice("Test Keyboard", control.DeviceKeyboard)}
	r.devices <- kbd
	eventually(t, "the keyboard to be grabbed with the space bar open", func() bool {
		return kbd.isGrabbed() && slices.Equal(kbd.openKeys(), []control.Code{keySpace})
	})
	e := r.endpoint(EndpointPrefix + "Test Keyboard")

	// The passed key sends nothing; the others play.
	kbd.set(keySpace, 1)
	kbd.set(keySpace, 0)
	kbd.set(keyZ, 1)
	r.expectSent(e, "NoteOn ch=1 note=C3 velocity=100")
	kbd.set(keyZ, 0)

	// The status says what the key is.
	passed := false
	for _, st := range r.manager.Status() {
		for _, key := range st.Keys {
			if _, ok := key.Action.(engine.Passthrough); ok && key.Code == keySpace {
				passed = true
			}
		}
	}
	if !passed {
		t.Error("the status does not say that the space bar is passed on")
	}

	// Another layout: the whole keyboard is held.
	kbd.set(keyF12, 1)
	kbd.set(keyF12, 0)
	eventually(t, "the grab to close", func() bool { return kbd.isGrabbed() && len(kbd.openKeys()) == 0 })
	kbd.set(keyF11, 1)
	kbd.set(keyF11, 0)
	eventually(t, "the grab to open again", func() bool { return slices.Equal(kbd.openKeys(), []control.Code{keySpace}) })

	// Off: the system has the keyboard; on again: as before.
	r.manager.SetActive(false)
	eventually(t, "the keyboard to be released", func() bool { return !kbd.isGrabbed() })
	r.manager.SetActive(true)
	eventually(t, "the grab with the open key to return", func() bool {
		return kbd.isGrabbed() && slices.Equal(kbd.openKeys(), []control.Code{keySpace})
	})
}

// A key left to the system lights up while it is held with HIDI on, as
// every key does while HIDI is off.
func TestLightsShowHeldPassedKeys(t *testing.T) {
	lamp := &fakeLight{}
	r := newRigWith(t, Options{Grab: GrabKeyboards, Toggle: toggleKeys, Lights: func(control.DeviceInfo, bool) Light { return lamp }}, passProfile(t))
	kbd := &passingDevice{fakeDevice: newFakeDevice("Test Keyboard", control.DeviceKeyboard)}
	r.devices <- kbd
	eventually(t, "the keyboard to be grabbed with the space bar open", func() bool {
		return kbd.isGrabbed() && slices.Equal(kbd.openKeys(), []control.Code{keySpace})
	})
	kbd.set(keySpace, 1)
	eventually(t, "the held passed key to reach the lights", func() bool {
		s, _ := lamp.last()
		return s.Active && slices.Equal(s.Pressed, []control.Code{keySpace})
	})
	kbd.set(keySpace, 0)
	eventually(t, "the released key to go dark", func() bool { s, _ := lamp.last(); return s.Active && len(s.Pressed) == 0 })
}

// A device that cannot let single keys through is grabbed whole.
func TestPassedKeysFallBackToAGrab(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards, Toggle: toggleKeys}, passProfile(t))
	kbd := &passingDevice{fakeDevice: newFakeDevice("Test Keyboard", control.DeviceKeyboard), shareErr: errors.New("no uinput")}
	r.devices <- kbd
	eventually(t, "the keyboard to be grabbed", kbd.isGrabbed)
	if open := kbd.openKeys(); len(open) != 0 {
		t.Errorf("open keys on a device that cannot share: %v", open)
	}
	// A plain device, which cannot share at all, is grabbed too.
	plain := newFakeDevice("Plain Keyboard", control.DeviceKeyboard)
	r.devices <- plain
	eventually(t, "the plain keyboard to be grabbed", plain.isGrabbed)
}

// Only allowed devices become instruments, and that follows a change.
func TestAllowedDevices(t *testing.T) {
	allow := func(names ...string) func(control.DeviceInfo) bool {
		return func(info control.DeviceInfo) bool { return slices.Contains(names, info.Name) }
	}
	r := newRigWith(t, Options{Allow: allow("Test Keyboard")})
	kbd := newFakeDevice("Test Keyboard", control.DeviceKeyboard)
	pad := newFakeDevice("Test Pad", control.DeviceGamepad)
	mouse := newFakeDevice("Test Mouse", control.DeviceMouse)
	r.plug(kbd)
	r.devices <- pad
	r.devices <- mouse
	instruments := func() []string {
		var names []string
		for _, st := range r.manager.Status() {
			names = append(names, st.Device.Name)
		}
		slices.Sort(names)
		return names
	}
	devices := func() map[string]bool {
		out := map[string]bool{}
		for _, d := range r.manager.Devices() {
			out[d.Info.Name] = d.Allowed
		}
		return out
	}
	eventually(t, "both devices to be known, one of them allowed", func() bool {
		d := devices()
		return len(d) == 2 && d["Test Keyboard"] && !d["Test Pad"]
	})
	if got := instruments(); !slices.Equal(got, []string{"Test Keyboard"}) {
		t.Errorf("instruments: %v", got)
	}
	// The mouse is no instrument with any setting, so it is not offered.
	if _, listed := devices()["Test Mouse"]; listed {
		t.Error("a mouse no profile selects is listed")
	}

	r.manager.SetAllow(allow("Test Pad"))
	eventually(t, "the instruments to swap", func() bool { return slices.Equal(instruments(), []string{"Test Pad"}) })
	r.manager.SetAllow(nil)
	eventually(t, "both to play", func() bool { return len(instruments()) == 2 })
}

// While HIDI is off the lights get the keys that are down, and the status
// tells what the lights show.
func TestLightsShowPressedKeysWhileOff(t *testing.T) {
	lamp := &fakeLight{}
	r := newRigWith(t, Options{Toggle: toggleKeys, StartInactive: true, Lights: func(control.DeviceInfo, bool) Light { return lamp }})
	kbd := newFakeDevice("Test Keyboard", control.DeviceKeyboard)
	r.plug(kbd)
	kbd.set(keyZ, 1)
	eventually(t, "the held key to reach the lights", func() bool {
		s, _ := lamp.last()
		return !s.Active && slices.Equal(s.Pressed, []control.Code{keyZ})
	})
	eventually(t, "the status to tell what the lights show", func() bool {
		st := r.manager.Status()
		return len(st) == 1 && st[0].Lit && st[0].Lights[keyZ] == light.RGB{R: 255} && st[0].LightRest == light.RGB{B: 1}
	})
	kbd.set(keyZ, 0)
	eventually(t, "the released key to go dark", func() bool { s, _ := lamp.last(); return len(s.Pressed) == 0 })
}

// The key of a tapped toggle lights up while it is held with HIDI off, as
// any key does, and goes dark when it is let go of: the lights must not
// keep the state from before its release.
func TestLightsShowHeldToggleWhileOff(t *testing.T) {
	old := TapHold
	TapHold = 60 * time.Millisecond
	t.Cleanup(func() { TapHold = old })

	lamp := &fakeLight{}
	r := newRigWith(t, Options{Toggle: []control.Code{keyZ}, ToggleTap: true, StartInactive: true, Lights: func(control.DeviceInfo, bool) Light { return lamp }})
	kbd := newFakeDevice("Test Keyboard", control.DeviceKeyboard)
	r.plug(kbd)
	kbd.set(keyZ, 1)
	eventually(t, "the held toggle key to reach the lights", func() bool {
		s, _ := lamp.last()
		return !s.Active && slices.Equal(s.Pressed, []control.Code{keyZ})
	})
	time.Sleep(3 * TapHold) // held: no tap
	kbd.set(keyZ, 0)
	eventually(t, "the released toggle key to go dark", func() bool { s, _ := lamp.last(); return len(s.Pressed) == 0 })
	if r.manager.Active() {
		t.Error("the long press turned HIDI on")
	}
}

// The threshold of learning mode changes while it is on.
func TestSetLearnThreshold(t *testing.T) {
	r := newRigWith(t, Options{LearnThreshold: 0.8})
	pad := newFakeDevice("Test Pad", control.DeviceGamepad)
	e := r.plug(pad)
	trigger := control.Axis(2)
	pad.set(trigger, 0.1)
	eventually(t, "the trigger to send", func() bool { return strings.Contains(sentText(e), "ControlChange") })
	before := sentText(e)
	r.manager.SetLearning(true)
	eventually(t, "the instrument to learn", func() bool { st := r.manager.Status(); return len(st) == 1 && st[0].State.Learning })
	pad.set(trigger, 0.6)
	pad.drain(t)
	if sent := sentText(e); sent != before {
		t.Fatalf("sent within the threshold: %s", sent)
	}
	r.manager.SetLearnThreshold(0.3)
	pad.set(trigger, 0.61)
	eventually(t, "the same place to be far enough", func() bool { return sentText(e) != before })
}

// Learning mode is one for all instruments: the learn key of one turns it
// on for every one, and axes then stand still until they are moved far.
func TestLearningMode(t *testing.T) {
	r := newRigWith(t, Options{LearnThreshold: 0.2})
	kbd := newFakeDevice("Test Keyboard", control.DeviceKeyboard)
	pad := newFakeDevice("Test Pad", control.DeviceGamepad)
	r.plug(kbd)
	e := r.plug(pad)
	learning := func() int {
		n := 0
		for _, st := range r.manager.Status() {
			if st.State.Learning {
				n++
			}
		}
		return n
	}
	trigger := control.Axis(2) // ABS_Z: a controller in the general profile
	pad.set(trigger, 0.5)
	eventually(t, "the trigger to send", func() bool { return strings.Contains(sentText(e), "ControlChange") })
	before := strings.Count(sentText(e), "ControlChange")

	kbd.set(control.Key(68), 1) // F10: learn
	kbd.set(control.Key(68), 0)
	eventually(t, "both instruments to learn", func() bool { return r.manager.Learning() && learning() == 2 })

	// Trembling and a small move send nothing; a far move does.
	pad.set(trigger, 0.52)
	pad.set(trigger, 0.6)
	time.Sleep(30 * time.Millisecond)
	if got := strings.Count(sentText(e), "ControlChange"); got != before {
		t.Errorf("%d controller messages for moves within the threshold, want none", got-before)
	}
	pad.set(trigger, 0.9)
	eventually(t, "the far move to send", func() bool { return strings.Count(sentText(e), "ControlChange") == before+1 })

	// Ended from outside, the axis says where it is; here it is where
	// it was last sent, so nothing follows.
	pad.set(trigger, 0.8) // still far: sent
	eventually(t, "the next far position", func() bool { return strings.Count(sentText(e), "ControlChange") == before+2 })
	pad.set(trigger, 0.6) // back within: the place it stood at when learning began
	eventually(t, "the return to where it stood", func() bool { return strings.Count(sentText(e), "ControlChange") == before+3 })
	r.manager.SetLearning(false)
	eventually(t, "learning to end with the axis where it really is", func() bool {
		return !r.manager.Learning() && learning() == 0 && strings.Count(sentText(e), "ControlChange") == before+4
	})
}

func sentText(e *fakeEndpoint) string {
	sent, _ := e.state()
	return sent
}

// A toggle of one key that is not passed through when held is HIDI's
// alone: it turns HIDI off and on as it is pressed, and the system never
// sees it, while HIDI is off as well.
func TestOwnToggle(t *testing.T) {
	r := newRigWith(t, Options{Grab: GrabKeyboards, Toggle: []control.Code{keyZ}, StartInactive: true})
	kbd := &passingDevice{fakeDevice: newFakeDevice("Test Keyboard", control.DeviceKeyboard)}
	r.devices <- kbd
	eventually(t, "the keyboard to be passed on without the toggle key", func() bool {
		kbd.pmu.Lock()
		defer kbd.pmu.Unlock()
		return kbd.passing && len(kbd.hidden) == 1 && kbd.hidden[0] == keyZ
	})
	kbd.set(keyZ, 1)
	eventually(t, "the key to turn HIDI on", r.manager.Active)
	kbd.set(keyZ, 0)
	eventually(t, "the keyboard to be grabbed", kbd.isGrabbed)
	kbd.set(keyZ, 1)
	eventually(t, "the key to turn HIDI off again", func() bool { return !r.manager.Active() })
	kbd.set(keyZ, 0)
	eventually(t, "the keyboard to be passed on again", kbd.isPassing)
	if got := kbd.typedKeys(); got != "" {
		t.Errorf("the toggle key was typed for the system: %s", got)
	}

	// A combination of keys is never kept from the system, and the
	// device follows a change of the toggle.
	r.manager.SetInput(toggleKeys, GrabKeyboards)
	eventually(t, "the keyboard to be released", func() bool { return !kbd.isPassing() && !kbd.isGrabbed() })
}

// What is done with the lights of a keyboard: its own while on, as HIDI
// comes, with a word of why they stay dark; none while off; lights that
// only say what they would show while simulated. The choice is kept while
// the keyboard is away, and handed over to be saved.
func TestLightModes(t *testing.T) {
	var mu sync.Mutex
	var made []*fakeLight
	var previews []bool
	store := &prefsStore{}
	r := newRigWith(t, Options{Toggle: toggleKeys, SavePrefs: store.save, Lights: func(_ control.DeviceInfo, preview bool) Light {
		mu.Lock()
		defer mu.Unlock()
		l := &fakeLight{dark: true}
		made, previews = append(made, l), append(previews, preview)
		return l
	}})
	lamps := func() ([]*fakeLight, []bool) {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(made), slices.Clone(previews)
	}
	kbd := newFakeDevice("Test Keyboard", control.DeviceKeyboard)
	r.plug(kbd)
	one := func() Status { s, _ := r.statusOf("Test Keyboard"); return s }
	if s := one(); s.Lit || s.Simulated || s.Lights != nil || s.LightMode != LightsOn || s.LightNote != "unsupported device" {
		t.Fatalf("as HIDI comes: %+v", s)
	}
	if got, preview := lamps(); len(got) != 1 || preview[0] {
		t.Fatalf("the keyboard's own lights were not taken: %v", preview)
	}
	key := DeviceKey("Test Keyboard", "keyboard", "")

	// Another device is not meant.
	r.manager.SetLights(DeviceKey("Test Keyboard", "gamepad", ""), LightsSimulated)
	if one().Simulated {
		t.Fatal("a device of another kind was meant, and this one shows lights")
	}

	r.manager.SetLights(key, LightsSimulated)
	eventually(t, "lights that only show", func() bool { got, _ := lamps(); return len(got) == 2 })
	got, preview := lamps()
	if !preview[1] || !got[0].isClosed() {
		t.Fatalf("simulated: preview %v, the keyboard's own given back %v", preview, got[0].isClosed())
	}
	if s := one(); !s.Simulated || s.Lit || len(s.Lights) != 1 || s.LightRest != (light.RGB{R: 9}) || s.LightMode != LightsSimulated {
		t.Fatalf("simulated: %+v", s)
	}

	r.manager.SetLights(key, LightsOff)
	eventually(t, "no lights at all", func() bool { got, _ := lamps(); return got[1].isClosed() })
	if s := one(); s.Simulated || s.Lit || s.Lights != nil || s.LightMode != LightsOff || s.LightNote != "" {
		t.Fatalf("off: %+v", s)
	}
	if got, _ := lamps(); len(got) != 2 {
		t.Fatalf("lights were taken while off: %d", len(got))
	}
	if m, _ := store.last(); m[key].Lights != LightsOff {
		t.Errorf("handed over to be saved: %+v", m)
	}

	// Away and back: still off.
	kbd.stop(errUnplugged)
	eventually(t, "the keyboard to be gone", func() bool { _, there := r.statusOf("Test Keyboard"); return !there })
	r.plug(newFakeDevice("Test Keyboard", control.DeviceKeyboard))
	if s := one(); s.LightMode != LightsOff {
		t.Fatalf("back again: %+v", s)
	}
	r.manager.SetLights(key, LightsOn)
	eventually(t, "the keyboard's own lights again", func() bool {
		got, preview := lamps()
		return len(got) == 3 && !preview[2] && one().LightMode == LightsOn
	})
}

func TestSeededControls(t *testing.T) {
	var tr inputTracker
	if tr.snapshot().Complete {
		t.Fatal("a tracker that was told nothing claims to know every control")
	}
	// A controller says what it has, in no order; the lists are in the
	// order of the codes, and nothing is down.
	b0, b1, b2 := control.Key(0x130), control.Key(0x131), control.Key(0x133)
	x, y := control.Axis(0), control.Axis(1)
	tr.seed([]control.Input{{Code: y}, {Code: b2}, {Code: b0}, {Code: x}, {Code: b1}, {Code: b0}})
	in := tr.snapshot()
	if !in.Complete || len(in.Buttons) != 3 || len(in.Axes) != 2 {
		t.Fatalf("seeded: %+v", in)
	}
	if in.Buttons[0].Code != b0 || in.Buttons[2].Code != b2 || in.Axes[0].Code != x || in.Buttons[1].Down {
		t.Errorf("seeded: %+v", in)
	}
	// Using one changes it where it stands, and adds nothing.
	if !tr.record(control.Event{Code: b1, Value: 1}) || !tr.record(control.Event{Code: y, Value: 0.25}) {
		t.Error("a press and a moved axis changed nothing")
	}
	in = tr.snapshot()
	if len(in.Buttons) != 3 || !in.Buttons[1].Down || in.Axes[1].Value != 0.25 {
		t.Errorf("after use: %+v", in)
	}
	// A control the device did not announce comes after those it did,
	// where it stays, and has no number: the listed ones keep theirs.
	tr.record(control.Event{Code: control.Key(0x132), Value: 1})
	tr.record(control.Event{Code: control.Key(0x12f), Value: 1})
	in = tr.snapshot()
	if len(in.Buttons) != 5 || in.Buttons[2].Code != b2 || in.Buttons[3].Code != control.Key(0x132) || in.Buttons[4].Code != control.Key(0x12f) ||
		!in.Buttons[3].Unlisted || in.Buttons[2].Unlisted {
		t.Errorf("unannounced controls: %+v", in.Buttons)
	}
	// Told again what the device has, the listed ones are in order and
	// the others stay after them as they came.
	tr.seed([]control.Input{{Code: b0}, {Code: b1}, {Code: b2}, {Code: x}, {Code: y}})
	if again := tr.snapshot(); !slices.Equal(again.Buttons, in.Buttons) {
		t.Errorf("seeded again: %+v", again.Buttons)
	}
}
