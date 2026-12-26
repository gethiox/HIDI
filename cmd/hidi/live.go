package main

import (
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/instrument"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/logging"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/output/rtpmidi"
	"github.com/gethiox/HIDI/internal/output/serialmidi"
	"github.com/gethiox/HIDI/internal/settings"
)

// grabPolicy says which devices are kept from the system while HIDI is
// on.
func grabPolicy(keyboards, gamepads bool) func(control.DeviceInfo) bool {
	return func(d control.DeviceInfo) bool {
		switch d.Type {
		case control.DeviceGamepad:
			return gamepads
		case control.DeviceMouse:
			return false // taking the pointer away is never wanted
		}
		return keyboards
	}
}

// allowed says which devices play, by the settings.
func allowed(d settings.Devices) func(control.DeviceInfo) bool {
	return func(info control.DeviceInfo) bool { return d.Allowed(logging.Printable(info.Name)) }
}

// liveSettings holds the settings the running HIDI goes by, and makes it
// follow them when they change. They change in two ways. The window
// hands over every change the user makes there, at once and without
// writing anything: saving is the window's own affair and means nothing
// here. And the file may change, by hand or by that saving.
//
// What the file says is taken over only where the file itself has
// changed: the window also writes it for things only the window cares
// about, and what the user is trying must not be undone by that. What the
// command line set stays as it was set there.
type liveSettings struct {
	started    runOptions
	manager    *instrument.Manager
	hub        *light.Hub
	address    *atomic.Pointer[string] // where the hub looks for OpenRGB
	router     *output.Router
	network    *network
	log        *slog.Logger
	showToggle func([]control.Code)
	changed    func()

	// One at a time: the file and the window may both bring some.
	mu sync.Mutex
	// current are the settings in use, and file what the settings file
	// held when it was last read.
	current, file settings.Settings
	// What was last taken over, to tell what a change is about.
	input   string // the toggle and what is grabbed, as one text
	devices settings.Devices
	lights  settings.Lights
	connect []string
	rawMode output.RawMode
	learn   int
	playing instrument.Playing
	local   bool
	midi2   bool
	remote  rtpmidi.Config
	// bluetooth says that the instruments send over Bluetooth.
	bluetooth bool
	serial    serialmidi.Config
}

func newLiveSettings(o runOptions, s settings.Settings, manager *instrument.Manager, hub *light.Hub, address *atomic.Pointer[string], router *output.Router, network *network, log *slog.Logger, showToggle func([]control.Code), changed func()) *liveSettings {
	return &liveSettings{
		started: o, manager: manager, hub: hub, address: address, router: router, network: network, log: log, showToggle: showToggle, changed: changed,
		current: s, file: s,
		input:   fmt.Sprint(o.toggle, o.grabKeyboards, o.grabGamepads, o.toggleTap),
		devices: s.Devices,
		lights:  s.Lights,
		connect: o.connect,
		rawMode: o.rawMode,
		learn:   s.Input.LearnThreshold,
		playing: playingOf(s, network.fine()),
		local:   s.Output.LocalMIDI,
		midi2:   s.Output.MIDI2,
		remote:  networkOf(s),

		bluetooth: s.Output.BluetoothMIDI,
		serial:    serialOf(s),
	}
}

// playingOf is how every instrument plays beside its profile, by the
// settings. fine says that MIDI 2.0 is sent.
func playingOf(s settings.Settings, fine bool) instrument.Playing {
	return instrument.Playing{
		FineValues:   fine,
		Hysteresis:   float64(s.Input.Hysteresis) / 100,
		VelocityStep: s.Input.VelocityStep,
		Rest:         engine.Rest{PitchBend: s.Output.ResetPitchBend, Controllers: s.Output.ResetControllers},
		Pace: engine.Pace{
			Step:     float64(s.Knobs.StepSize) / 127,
			Turn:     time.Duration(s.Knobs.TurnTime) * time.Millisecond,
			Anchored: s.Knobs.AnchorPointer,
		},
		Travel:              float64(s.Knobs.PointerTravel),
		FreePointer:         !s.Knobs.LockPointer,
		RightButtonReleases: s.Knobs.RightButtonReleases,
	}
}

// text returns the settings in use, written as the settings file is.
func (l *liveSettings) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.current.Text())
}

// stayOffAfterLock reports whether HIDI is to stay off when the user is
// back after being away from the session.
func (l *liveSettings) stayOffAfterLock() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.current.Input.StayOffAfterLock
}

// try takes over settings the window hands over.
func (l *liveSettings) try(s settings.Settings) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.apply(s)
	l.current = s
}

// fileChanged takes over the settings file after it changed, if what it
// says about HIDI changed: a file that was only written for what the
// window shows leaves the settings in use alone.
func (l *liveSettings) fileChanged(s settings.Settings) {
	l.mu.Lock()
	defer l.mu.Unlock()
	was := l.file
	l.file = s
	if reflect.DeepEqual(was, s) {
		return
	}
	l.apply(s)
	l.current = l.file
}

// apply makes HIDI go by s, as far as a running HIDI can. Settings that
// cannot be used change nothing, and that is logged. The caller holds
// l.mu.
func (l *liveSettings) apply(s settings.Settings) {
	o := l.started
	toggle, keyboards, gamepads, tap := o.input(s)
	if input := fmt.Sprint(toggle, keyboards, gamepads, tap); input != l.input {
		l.input = input
		l.manager.SetToggleAndGrab(toggle, grabPolicy(keyboards, gamepads), tap)
		l.showToggle(toggle)
		l.log.Info("settings changed", "toggle", formatToggle(toggle), "grab_keyboards", keyboards, "grab_gamepads", gamepads)
	}
	if !slices.Equal(s.Devices.ByModel, l.devices.ByModel) {
		l.manager.SetByModel(byModel(s.Devices.ByModel))
		l.log.Info("settings changed", "by_model", s.Devices.ByModel)
	}
	if s.Devices.Mode != l.devices.Mode || !slices.Equal(s.Devices.List, l.devices.List) {
		l.manager.SetAllow(allowed(s.Devices))
		l.changed()
		l.log.Info("settings changed", "devices", s.Devices.Mode, "listed", len(s.Devices.List))
	}
	l.devices = s.Devices
	if s.Input.LearnThreshold != l.learn {
		l.learn = s.Input.LearnThreshold
		l.manager.SetLearnThreshold(float64(l.learn) / 100)
		l.log.Info("settings changed", "learn_threshold", l.learn)
	}
	reopen := s.Output.LocalMIDI != l.local
	if s.Output.MIDI2 != l.midi2 {
		l.midi2 = s.Output.MIDI2
		reopen = l.network.setMIDI2(l.midi2) || reopen
		l.changed()
		l.log.Info("settings changed", "midi_2", l.midi2)
	}
	serial := serialOf(s)
	if s.Output.LocalMIDI != l.local || s.Output.NetworkMIDI != l.remote.Enabled || s.Output.BluetoothMIDI != l.bluetooth || serial.Enabled != l.serial.Enabled {
		warnSilent(s, l.log)
	}
	if s.Output.LocalMIDI != l.local {
		l.local = s.Output.LocalMIDI
		l.network.local.Store(l.local)
		l.log.Info("settings changed", "local_midi", l.local)
	}
	if serial != l.serial {
		l.serial = serial
		l.network.serial.Set(serial)
		l.log.Info("settings changed", "serial_midi", serial.Enabled, "serial_port", serial.Port, "serial_baud", serial.Speed(), "serial_midi_2", serial.MIDI2)
	}
	if playing := playingOf(s, l.network.fine()); playing != l.playing {
		l.playing = playing
		l.manager.SetPlaying(playing)
		l.log.Info("settings changed", "hysteresis", s.Input.Hysteresis, "velocity_step", s.Input.VelocityStep,
			"reset_pitch_bend", s.Output.ResetPitchBend, "reset_controllers", s.Output.ResetControllers,
			"vknob_step_size", s.Knobs.StepSize, "vknob_turn_time", s.Knobs.TurnTime,
			"vknob_pointer_travel", s.Knobs.PointerTravel, "lock_pointer", s.Knobs.LockPointer, "anchor_pointer", s.Knobs.AnchorPointer,
			"right_button_releases", s.Knobs.RightButtonReleases)
	}
	// The lights follow at once, unless the command line said where the
	// server is.
	if !o.given["openrgb"] && (s.Lights.OpenRGB != l.lights.OpenRGB || s.Lights.Endpoint() != l.lights.Endpoint()) {
		if s.Lights.Endpoint() != l.lights.Endpoint() {
			to := s.Lights.Endpoint()
			l.address.Store(&to)
			l.hub.Reconnect()
		}
		l.lights.OpenRGB, l.lights.Address = s.Lights.OpenRGB, s.Lights.Address
		l.hub.SetEnabled(s.Lights.OpenRGB)
		l.log.Info("settings changed", "openrgb", s.Lights.OpenRGB, "address", s.Lights.Endpoint())
	}
	if s.Lights.Colours != l.lights.Colours {
		l.lights.Colours = s.Lights.Colours
		l.hub.SetColours(s.Lights.Colours)
		l.changed() // also where the lights are only shown
		l.log.Debug("settings changed: key colours")
	}
	if !o.given["connect"] && !slices.Equal(s.Output.Connect, l.connect) {
		l.connect = slices.Clone(s.Output.Connect)
		l.router.Choose(l.connect)
		l.log.Info("settings changed", "connect", strings.Join(l.connect, ", "))
	}
	remote := networkOf(s)
	if reopen {
		l.manager.ReopenOutputs()
		l.changed()
	}
	if remote.Enabled != l.remote.Enabled || !slices.Equal(remote.Connect, l.remote.Connect) {
		l.remote = remote
		l.network.session.Set(remote)
		l.log.Info("settings changed", "network_midi", remote.Enabled, "network_connect", strings.Join(remote.Connect, ", "))
	}
	if s.Output.BluetoothMIDI != l.bluetooth {
		l.bluetooth = s.Output.BluetoothMIDI
		l.network.bluetooth.Set(l.bluetooth)
		l.log.Info("settings changed", "bluetooth_midi", l.bluetooth)
	}
	raw := s.Output.RawMIDI
	if o.given["raw-midi"] {
		raw = o.rawMIDI
	}
	if mode := rawMode(raw, s); mode != l.rawMode {
		l.rawMode = mode
		l.router.SetRawMode(mode)
		l.changed()
		l.log.Info("settings changed", "raw_midi", raw, "raw_midi_ports", s.Output.RawMIDIPorts)
	}
}

// rawMode is how the instruments come by Virtual Raw MIDI ports: on says
// whether they are used at all, and the settings who gives them out.
func rawMode(on bool, s settings.Settings) output.RawMode {
	switch {
	case !on:
		return output.RawOff
	case s.Output.RawMIDIPorts == settings.RawManual:
		return output.RawManual
	}
	return output.RawAutomatic
}

// byModel says which kinds of device are remembered by their model, as
// the settings name them.
func byModel(kinds []string) func(control.DeviceType) bool {
	if len(kinds) == 0 {
		return nil
	}
	return func(d control.DeviceType) bool { return slices.Contains(kinds, d.String()) }
}
