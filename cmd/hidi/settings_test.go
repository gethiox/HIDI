package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/settings"
)

// The tests below check that the settings get to what goes by them. What
// that then does is tested where it is done.

// followSettings returns what has manager follow settings that change, and
// logs to log.
func followSettings(o runOptions, s settings.Settings, manager *instrument.Manager, log *slog.Logger) *liveSettings {
	router := output.NewRouter(func() ([]output.Port, error) { return nil, nil }, output.MatchPorts(nil), nil)
	return newLiveSettings(o, s, manager, light.NewHub(light.Options{Disabled: true}), new(atomic.Pointer[string]), router,
		newNetwork(s, func(string) *slog.Logger { return slog.New(slog.DiscardHandler) }, func() {}), log, func([]control.Code) {}, func() {})
}

// Of how the instruments play every setting changes what it is for, and
// nothing else: when HIDI starts, and while it runs.
func TestPlayingSettings(t *testing.T) {
	standard := instrument.Playing{
		Hysteresis: 0.02, VelocityStep: 16, Rest: engine.Rest{PitchBend: true},
		Pace: engine.Pace{Step: 8. / 127, Turn: time.Second}, Travel: 600, RightButtonReleases: true,
	}
	live := followSettings(runOptions{}, settings.Default(), instrument.NewManager(instrument.Options{}), slog.New(slog.DiscardHandler))
	if live.playing != standard {
		t.Fatalf("as HIDI comes: %+v", live.playing)
	}
	for name, c := range map[string]struct {
		set  func(*settings.Settings)
		want func(*instrument.Playing)
	}{
		"hysteresis":            {func(s *settings.Settings) { s.Input.Hysteresis = 25 }, func(p *instrument.Playing) { p.Hysteresis = 0.25 }},
		"velocity_step":         {func(s *settings.Settings) { s.Input.VelocityStep = 5 }, func(p *instrument.Playing) { p.VelocityStep = 5 }},
		"reset_pitch_bend":      {func(s *settings.Settings) { s.Output.ResetPitchBend = false }, func(p *instrument.Playing) { p.Rest.PitchBend = false }},
		"reset_controllers":     {func(s *settings.Settings) { s.Output.ResetControllers = true }, func(p *instrument.Playing) { p.Rest.Controllers = true }},
		"step_size":             {func(s *settings.Settings) { s.Knobs.StepSize = 1 }, func(p *instrument.Playing) { p.Pace.Step = 1. / 127 }},
		"turn_time":             {func(s *settings.Settings) { s.Knobs.TurnTime = 250 }, func(p *instrument.Playing) { p.Pace.Turn = 250 * time.Millisecond }},
		"anchor_pointer":        {func(s *settings.Settings) { s.Knobs.AnchorPointer = true }, func(p *instrument.Playing) { p.Pace.Anchored = true }},
		"pointer_travel":        {func(s *settings.Settings) { s.Knobs.PointerTravel = 90 }, func(p *instrument.Playing) { p.Travel = 90 }},
		"lock_pointer":          {func(s *settings.Settings) { s.Knobs.LockPointer = false }, func(p *instrument.Playing) { p.FreePointer = true }},
		"right_button_releases": {func(s *settings.Settings) { s.Knobs.RightButtonReleases = false }, func(p *instrument.Playing) { p.RightButtonReleases = false }},
	} {
		s, want := settings.Default(), standard
		c.set(&s)
		c.want(&want)
		live.try(s)
		if live.playing != want {
			t.Errorf("%s:\nplaying %+v\nwant    %+v", name, live.playing, want)
		}
	}
}

// Whatever setting changes while HIDI runs, HIDI takes it over, or the
// setting is one of those that are for the start or for the window: one
// that was forgotten is found here.
func TestEverySettingIsFollowed(t *testing.T) {
	elsewhere := []string{"Input.StartOn", "Input.StayOffAfterLock"} // see TestStartFollowsSettings and TestStayOffAfterLock
	base := settings.Default()
	base.Output.RawMIDI = true // or it does not matter who gives out the ports
	words := map[string]string{"Devices.Mode": settings.Whitelist, "Lights.Address": "10.0.0.9:6742", "Output.RawMIDIPorts": settings.RawManual, "Output.SerialPort": "/dev/ttyACM0"}
	var each func(v reflect.Value, name string, changed func(name string))
	each = func(v reflect.Value, name string, changed func(string)) {
		was := reflect.ValueOf(v.Interface())
		switch v.Kind() {
		case reflect.Struct:
			if name == "Lights.Colours" {
				v = v.FieldByName("White")
				was = reflect.ValueOf(v.Interface())
				v.Set(reflect.ValueOf(light.RGB{R: 9}))
				break
			}
			for i := range v.NumField() {
				each(v.Field(i), strings.TrimPrefix(name+"."+v.Type().Field(i).Name, "."), changed)
			}
			return
		case reflect.Bool:
			v.SetBool(!v.Bool())
		case reflect.Int:
			v.SetInt(v.Int() + 1)
		case reflect.String:
			if words[name] == "" {
				t.Fatalf("no other value known for %s", name)
			}
			v.SetString(words[name])
		case reflect.Slice:
			if v.Type().Elem().Kind() == reflect.String {
				v.Set(reflect.ValueOf([]string{"keyboard"}))
			} else {
				v.Set(reflect.ValueOf([]control.Code{control.Key(1)}))
			}
		default:
			t.Fatalf("%s is a %v", name, v.Kind())
		}
		changed(name)
		v.Set(was)
	}
	n, s := 0, base
	each(reflect.ValueOf(&s).Elem(), "", func(name string) {
		n++
		var log strings.Builder
		live := followSettings(runOptions{grabKeyboards: true, toggleTap: true, rawMode: output.RawAutomatic}, base, instrument.NewManager(instrument.Options{}),
			slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
		live.try(s)
		followed := strings.Contains(log.String(), "settings changed")
		if want := !strings.HasPrefix(name, "Window.") && !slices.Contains(elsewhere, name); followed != want {
			t.Errorf("%s changed: followed is %v, want %v", name, followed, want)
		}
	})
	if n < 25 {
		t.Errorf("only %d settings were found", n)
	}
}

// grabbedDevice says whether it is taken from the system.
type grabbedDevice struct {
	controlledDevice
	grabbed *atomic.Bool
}

func (d grabbedDevice) Grab() error    { d.grabbed.Store(true); return nil }
func (d grabbedDevice) Release() error { d.grabbed.Store(false); return nil }

func newGrabbedDevice(name string, kind control.DeviceType, has ...control.Code) grabbedDevice {
	d := grabbedDevice{controlledDevice{stillDevice: stillDevice{control.DeviceInfo{Name: name, Type: kind, Location: name}, make(chan control.Event, 64), new(sync.Once)}}, new(atomic.Bool)}
	for _, c := range has {
		d.has = append(d.has, control.Input{Code: c})
	}
	return d
}

// What is taken from the system, the toggle keys and the devices that play
// change while HIDI runs.
func TestInputSettings(t *testing.T) {
	profiles, err := config.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s := settings.Default()
	capsLock, scrollLock := control.Key(58), control.Key(70)
	s.Input.Toggle = []control.Code{capsLock}
	o := runOptions{toggle: s.Input.Toggle, grabKeyboards: true, toggleTap: true}
	manager := instrument.NewManager(instrument.Options{Profiles: profiles, Toggle: o.toggle, ToggleTap: true, Grab: grabPolicy(true, false),
		OpenEndpoint: func(string) (output.Endpoint, error) { return patientEndpoint{}, nil }})
	live := followSettings(o, s, manager, slog.New(slog.DiscardHandler))
	var keys []control.Code
	for n := uint16(1); n < 120; n++ {
		keys = append(keys, control.Key(n))
	}
	kbd := newGrabbedDevice("Keyboard", control.DeviceKeyboard, keys...)
	pad := newGrabbedDevice("Pad", control.DeviceGamepad, control.Key(0x130), control.Axis(0), control.Axis(1))
	devices := make(chan input.Device)
	var running sync.WaitGroup
	running.Go(func() { manager.Run(t.Context(), devices) })
	defer running.Wait()
	defer close(devices)
	devices <- kbd
	devices <- pad
	grabbed := func(when string, keyboard, gamepad bool) {
		t.Helper()
		eventually(t, when, func() bool { return kbd.grabbed.Load() == keyboard && pad.grabbed.Load() == gamepad })
	}
	grabbed("only the keyboard to be taken", true, false)
	s.Input.GrabGamepads = true
	live.try(s)
	grabbed("both to be taken", true, true)
	s.Input.GrabKeyboards = false
	live.try(s)
	grabbed("only the game controller to be taken", false, true)

	press := func(c control.Code, down float64) { kbd.events <- control.Event{Code: c, Value: down} }
	s.Input.GrabKeyboards, s.Input.Toggle = true, []control.Code{scrollLock}
	live.try(s)
	grabbed("both to be taken again", true, true)
	press(capsLock, 1)
	press(capsLock, 0)
	press(scrollLock, 1)
	press(scrollLock, 0)
	eventually(t, "the new toggle to turn HIDI off", func() bool { return !manager.Active() })
	grabbed("both to be given back", false, false)
	time.Sleep(20 * time.Millisecond)
	if manager.Active() {
		t.Error("the old toggle still counts")
	}
	s.Input.ToggleTap = false
	live.try(s)
	press(scrollLock, 1)
	eventually(t, "the toggle to work as it is pressed", manager.Active)
	press(scrollLock, 0)

	playing := func() string {
		var names []string
		for _, st := range manager.Status() {
			names = append(names, st.Device.Name)
		}
		slices.Sort(names)
		return strings.Join(names, ", ")
	}
	s.Devices.List = []string{"Pad"}
	live.try(s)
	eventually(t, "all but the listed to play", func() bool { return playing() == "Keyboard" })
	s.Devices.Mode = settings.Whitelist
	live.try(s)
	eventually(t, "only the listed to play", func() bool { return playing() == "Pad" })
}

// HIDI starts by the settings file, and by the command line where that says
// something else.
func TestStartFollowsSettings(t *testing.T) {
	root := filepath.Join(t.TempDir(), "HIDI")
	findPlace(root, "", true)
	start := func(s settings.Settings, args ...string) string {
		t.Helper()
		if err := os.WriteFile(settings.PathsIn(root).Settings, s.Text(), 0o644); err != nil {
			t.Fatal(err)
		}
		o, code, ok := parseRunOptions(append([]string{"--config", root}, args...), io.Discard, false)
		if !ok || code != 0 {
			t.Fatalf("%v: code %d", args, code)
		}
		return fmt.Sprint("off ", o.startOff, ", toggle ", o.toggle, " tap ", o.toggleTap, ", grab ", o.grabKeyboards, o.grabGamepads,
			", connect ", o.connect, ", raw ", o.rawMode, ", lights ", o.lightsOn, " ", o.lightsAddress)
	}
	s := settings.Default()
	if got := start(s); got != "off true, toggle [] tap true, grab true false, connect [], raw "+fmt.Sprint(output.RawOff)+", lights false 127.0.0.1:6742" {
		t.Errorf("as HIDI comes: %s", got)
	}
	s.Input.StartOn, s.Input.Toggle, s.Input.ToggleTap = true, []control.Code{control.Key(70)}, false
	s.Input.GrabKeyboards, s.Input.GrabGamepads = false, true
	s.Output.Connect, s.Output.RawMIDI, s.Output.RawMIDIPorts = []string{"Synth"}, true, settings.RawManual
	s.Lights.OpenRGB, s.Lights.Address = true, "10.0.0.9:6742"
	if got := start(s); got != "off false, toggle [KEY_SCROLLLOCK] tap false, grab false true, connect [Synth], raw "+fmt.Sprint(output.RawManual)+", lights true 10.0.0.9:6742" {
		t.Errorf("by the settings: %s", got)
	}
	args := []string{"--off", "--toggle", "KEY_F12", "--toggle-tap", "--no-grab=false", "--grab-gamepads=false", "--connect", "Drums", "--raw-midi=false", "--openrgb", "localhost:1"}
	if got := start(s, args...); got != "off true, toggle [KEY_F12] tap true, grab true false, connect [Drums], raw "+fmt.Sprint(output.RawOff)+", lights true localhost:1" {
		t.Errorf("by the command line: %s", got)
	}
}

// Whether HIDI stays off after a locked screen is asked when the user is
// back, so the setting counts from then.
func TestStayOffAfterLock(t *testing.T) {
	s := settings.Default()
	live := followSettings(runOptions{}, s, instrument.NewManager(instrument.Options{}), slog.New(slog.DiscardHandler))
	if live.stayOffAfterLock() {
		t.Error("stays off as HIDI comes")
	}
	s.Input.StayOffAfterLock = true
	live.try(s)
	if !live.stayOffAfterLock() {
		t.Error("the setting changes nothing")
	}
}
