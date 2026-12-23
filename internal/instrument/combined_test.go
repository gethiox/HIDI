package instrument

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
)

// combinedDevice is a fake keyboard that is a mouse as well.
type combinedDevice struct {
	*passingDevice
	prepared int
	keep     bool
	buttons  []control.Code
}

func newCombinedDevice(name string) *combinedDevice {
	d := &combinedDevice{passingDevice: &passingDevice{fakeDevice: newFakeDevice(name, control.DeviceKeyboard)}}
	for _, n := range []uint16{30, 48, 46, 58, 0x110, 0x111} {
		d.has = append(d.has, control.Input{Code: control.Key(n)})
	}
	return d
}

func (d *combinedDevice) HasPointer() bool { return true }

func (d *combinedDevice) PreparePointer() error {
	d.pmu.Lock()
	defer d.pmu.Unlock()
	d.prepared++
	return nil
}

func (d *combinedDevice) KeepPointer(keep bool, buttons []control.Code) {
	d.pmu.Lock()
	defer d.pmu.Unlock()
	d.keep, d.buttons = keep, buttons
}

func (d *combinedDevice) keeps() bool {
	d.pmu.Lock()
	defer d.pmu.Unlock()
	return d.keep
}

func (d *combinedDevice) kept() []control.Code {
	d.pmu.Lock()
	defer d.pmu.Unlock()
	return d.buttons
}

// combinedProfile grips a knob with A, and binds the right mouse button in
// its first layout.
func combinedProfile(t *testing.T) *config.Profile {
	t.Helper()
	p, err := config.Parse([]byte(`
schema = 1
name = "Combined"
match = { type = "keyboard" }

[global]
KEY_CAPSLOCK = "hidi_global_toggle"

[vknobs.cutoff]
cc = 74

[[layout]]
name = "One"
[layout.bindings]
KEY_A = { vknob = "cutoff" }
KEY_B = "layout_next"
BTN_RIGHT = "C4"

[[layout]]
name = "Two"
[layout.bindings]
KEY_A = { vknob = "cutoff" }
`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var (
	testA     = control.Key(30)
	testB     = control.Key(48)
	testRight = control.Key(0x111)
	testRelY  = control.Relative(1)
)

func grabAll(control.DeviceInfo) bool { return true }

// A keyboard that is a mouse as well is held while it plays with its
// pointer going on to the system, but for the buttons the layout binds;
// only while a knob is gripped is the pointer kept, and turns it.
func TestCombinedPointerGoesOn(t *testing.T) {
	r := newRigWith(t, Options{Grab: grabAll, Playing: Playing{Travel: 1000}}, combinedProfile(t))
	dev := newCombinedDevice("Wireless Keyboard")
	e := r.plugAs(dev, dev.fakeDevice)
	eventually(t, "the keyboard to be held", dev.isGrabbed)
	if dev.keeps() {
		t.Error("the pointer is kept while nothing is gripped")
	}
	if dev.prepared != 1 {
		t.Errorf("the pointer was prepared %d times, want once", dev.prepared)
	}
	if got := dev.kept(); !slices.Equal(got, []control.Code{testRight}) {
		t.Errorf("kept buttons %v, want the right one, which the layout binds", got)
	}
	dev.set(testRelY, -300) // nothing gripped: this turns nothing

	dev.set(testA, 1)
	eventually(t, "the pointer to be kept", dev.keeps)
	dev.set(testRelY, -500)
	eventually(t, "the knob to turn by half", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, "ControlChange ch=1 controller=74 value=64")
	})
	dev.set(testA, 0)
	eventually(t, "the pointer to go on again", func() bool { return !dev.keeps() })
	if !dev.isGrabbed() {
		t.Error("the keyboard was given back with the pointer")
	}

	// Another layout, which does not bind the button.
	dev.set(testB, 1)
	dev.set(testB, 0)
	eventually(t, "the button to go on", func() bool { return len(dev.kept()) == 0 })
}

// With a free pointer nothing is ever kept of it.
func TestCombinedFreePointer(t *testing.T) {
	r := newRigWith(t, Options{Grab: grabAll, Playing: Playing{Travel: 1000, FreePointer: true}}, combinedProfile(t))
	dev := newCombinedDevice("Wireless Keyboard")
	e := r.plugAs(dev, dev.fakeDevice)
	eventually(t, "the keyboard to be held", dev.isGrabbed)
	dev.set(testA, 1)
	dev.set(testRelY, -1000)
	eventually(t, "the knob to turn", func() bool {
		sent, _ := e.state()
		return strings.HasSuffix(sent, "controller=74 value=127")
	})
	if dev.keeps() {
		t.Error("a free pointer is kept")
	}
}

// The pointer of a keyboard that plays nothing turns a knob another one
// grips: only the pointer is kept meanwhile, and the keyboard types on.
// Where that cannot be, the keyboard is left alone.
func TestCombinedPointerOfAnIdleKeyboard(t *testing.T) {
	for _, fails := range []bool{false, true} {
		r := newRigWith(t, Options{
			Playing: Playing{Travel: 1000},
			Allow:   func(info control.DeviceInfo) bool { return info.Name != "Idle" },
		}, combinedProfile(t))
		idle := newCombinedDevice("Idle")
		if fails {
			idle.shareErr = errors.New("no uinput")
		}
		r.devices <- idle
		kbd := newFakeDevice("Keyboard", control.DeviceKeyboard)
		e := r.plug(kbd)
		kbd.set(testA, 1)
		if fails {
			kbd.drain(t)
			if idle.isGrabbed() || idle.keeps() {
				t.Error("a keyboard whose keys cannot be passed on was taken from its owner")
			}
		} else {
			eventually(t, "the pointer to be kept", func() bool { return idle.isGrabbed() && idle.keeps() })
			if keys := idle.openKeys(); !slices.Contains(keys, testA) {
				t.Errorf("the keyboard types only %v meanwhile", keys)
			}
		}
		idle.set(testRelY, -1000)
		eventually(t, "the knob to turn", func() bool {
			sent, _ := e.state()
			return strings.HasSuffix(sent, "controller=74 value=127")
		})
		kbd.set(testA, 0)
		eventually(t, "the keyboard to be given back", func() bool { return !idle.isGrabbed() && !idle.keeps() })
	}
}
