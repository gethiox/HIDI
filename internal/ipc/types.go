package ipc

import (
	"sync"
	"time"
)

// Snapshot is the state of a running HIDI at one moment.
type Snapshot struct {
	// Version is the version of the running HIDI.
	Version string `json:"version"`
	// Active says whether HIDI is turned on.
	Active bool `json:"active"`
	// Learning says that learning mode is on: axes stand still until
	// they are moved far.
	Learning bool `json:"learning,omitempty"`
	// Instruments are the running instruments, ordered by name.
	Instruments []Instrument `json:"instruments"`
	// Devices are the devices that are instruments or could be: those
	// connected, and those HIDI has seen before.
	Devices []Device `json:"devices,omitempty"`
	// HeldAsOne names the keyboards that are kept from the rest of the
	// system as one, where the system cannot tell them apart while it
	// keeps them (Windows): two or more are connected and one is kept,
	// so none of them types and every key goes to one instrument. Empty
	// otherwise.
	HeldAsOne []string `json:"held_as_one,omitempty"`
	// Touchpad says that a touchpad which tells where the finger is is
	// connected: a virtual knob that a touchpad places needs one.
	Touchpad bool `json:"touchpad,omitempty"`
	// OpenRGB is how HIDI stands with the OpenRGB server: "" while the
	// lights are off, "waiting" until a keyboard is to be lit,
	// "connected", or "failed", with OpenRGBProblem saying why.
	OpenRGB        string `json:"openrgb,omitempty"`
	OpenRGBProblem string `json:"openrgb_problem,omitempty"`
	// RawMIDI is about the Virtual Raw MIDI ports; nil while the settings
	// do not use them.
	RawMIDI *RawMIDI `json:"raw_midi,omitempty"`
	// Network is about MIDI over the network; nil while it is off.
	Network *Network `json:"network,omitempty"`
	// Bluetooth is about MIDI over Bluetooth; nil while it is off.
	Bluetooth *Bluetooth `json:"bluetooth,omitempty"`
	// Serial is about MIDI over a serial port; nil while it is off.
	Serial *Serial `json:"serial,omitempty"`
	// NoLocalMIDI says that the instruments have no MIDI devices on this
	// system, as the settings ask for.
	NoLocalMIDI bool `json:"no_local_midi,omitempty"`
	// MIDI2 says that the MIDI devices of the instruments send MIDI 2.0.
	// MIDI2Problem says why they do not, though the settings ask for it.
	MIDI2        bool   `json:"midi_2,omitempty"`
	MIDI2Problem string `json:"midi_2_problem,omitempty"`
}

// Network is how the session stands that sends MIDI over the network.
type Network struct {
	// Name is what others see it as, and Port where it is reached. Without
	// a port it does not work, and Problem says why.
	Name    string `json:"name"`
	Port    int    `json:"port,omitempty"`
	Problem string `json:"problem,omitempty"`
	// Receivers are those connected.
	Receivers []Receiver `json:"receivers"`
	// Missing are the addresses of the settings that do not answer.
	Missing []string `json:"missing,omitempty"`
}

// Receiver is a program or a device that gets MIDI over the network.
type Receiver struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	// DelayMS is how long MIDI takes to get there, in milliseconds, 0
	// until it is known.
	DelayMS float64 `json:"delay_ms,omitempty"`
}

// Bluetooth is how HIDI stands as a Bluetooth MIDI device.
type Bluetooth struct {
	// Name is what others see it as. Unless it is Ready they do not, and
	// Problem says why.
	Name    string `json:"name"`
	Ready   bool   `json:"ready,omitempty"`
	Problem string `json:"problem,omitempty"`
	// Pairing says that a new device can be paired at the moment.
	Pairing bool `json:"pairing,omitempty"`
	// Receivers are the names of the devices connected.
	Receivers []string `json:"receivers"`
}

// Serial is how the serial port stands that HIDI sends MIDI to.
type Serial struct {
	Port string `json:"port"`
	Baud int    `json:"baud"`
	// MIDI2 says that it carries MIDI 2.0.
	MIDI2 bool `json:"midi_2,omitempty"`
	// Ready says that the port is open. Otherwise Problem says why not.
	Ready   bool   `json:"ready,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// RawMIDI is how the instruments come by Virtual Raw MIDI ports.
type RawMIDI struct {
	// Manual says that only instruments the user chose a port for have
	// one. Otherwise HIDI gives one to the others.
	Manual bool `json:"manual,omitempty"`
	// Ports names the ports there are, in the order that numbers them.
	Ports []string `json:"ports"`
}

// Device is a keyboard, a game controller or another device that a
// profile selects.
type Device struct {
	Name string `json:"name"`
	// Type is the kind of device, as in [Instrument].
	Type string `json:"type"`
	// Connected says that the device is there now.
	Connected bool `json:"connected"`
	// Allowed says that the settings let the device be an instrument.
	Allowed bool `json:"allowed"`
}

// Trail is how busy an instrument was, step by step: the events of each
// step alone, as a rate per second, the newest step last.
type Trail struct {
	// Seq counts the steps; it grows by one with each that is added.
	Seq uint64 `json:"seq"`
	// StepMS is the time one value covers, in milliseconds, and AgeMS
	// how long before this snapshot the newest value was added.
	StepMS int     `json:"step_ms"`
	AgeMS  float64 `json:"age_ms"`
	// Input is what came in from the device, and MIDI what went out.
	Input []int `json:"input"`
	MIDI  []int `json:"midi"`
}

// Key is what a key of the device does in the selected layout.
type Key struct {
	// Name is the key's name, such as "KEY_A".
	Name string `json:"name"`
	// Role is "note", "command", "passthrough", "controller", "bend",
	// "knob" or "program".
	Role string `json:"role"`
	// Note, for a note, is its number before the instrument's octave and
	// transposition are added.
	Note int `json:"note,omitempty"`
}

// Controller is a controller, or the pitch bend, that an instrument
// sends by the position of a control, and the value it last sent.
type Controller struct {
	// Bend says that it is the pitch bend; otherwise Number is the
	// number of the controller, 0 to 127.
	Bend   bool `json:"bend,omitempty"`
	Number int  `json:"number"`
	// Channel is the MIDI channel it is sent on, 1 to 16.
	Channel int `json:"channel"`
	// Value is what was last sent, if Known: 0 to 127 for a controller,
	// -8192 to 8191 for the pitch bend, 0 being no bend.
	Value int  `json:"value"`
	Known bool `json:"known,omitempty"`
	// Source names the control that drives it, as profiles do, with the
	// part of the device where it is not the main one. Empty for a knob.
	Source string `json:"source,omitempty"`
	// Knob is the name of the knob of the profile that sends it, for one
	// that a knob sends, whose Value is where the knob stands also while
	// it sent nothing yet. Label is what the user calls the knob; empty
	// where it has no such name. Y says that it is the second value of an
	// XY knob. Held says that a key holds the knob.
	Knob  string `json:"knob,omitempty"`
	Label string `json:"label,omitempty"`
	Y     bool   `json:"y,omitempty"`
	Held  bool   `json:"held,omitempty"`
}

// KeyLight is the colour of the light under a key.
type KeyLight struct {
	Name string `json:"name"`
	// Colour is written as "#rrggbb".
	Colour string `json:"colour"`
}

// Instrument is one running instrument.
type Instrument struct {
	// ID names the device for the requests about it alone, such as
	// "device_toggle": it is what HIDI knows the device by, not to be
	// shown.
	ID string `json:"id"`
	// MIDIName is the name of the instrument's MIDI device, which no two
	// instruments share. Devices of one model may share the ID, where
	// HIDI remembers them by their model or nothing tells them apart.
	MIDIName string `json:"midi_name,omitempty"`
	// Twin counts the instruments listed before this one whose devices
	// agree with this one's in name, type and location: 0 but for devices
	// nothing tells apart.
	Twin int `json:"twin,omitempty"`
	// Name is the name of the input device, which is also the name of the
	// instrument's MIDI device without its prefix, and without the number
	// behind it where there are several of the name.
	Name string `json:"name"`
	// RawMIDI names the Virtual Raw MIDI port the instrument also sends
	// to, where the settings give each one (output.raw_midi); empty
	// otherwise.
	RawMIDI string `json:"raw_midi,omitempty"`
	// RawPort is the port the user chose for the instrument, as its
	// number in [RawMIDI.Ports], from 1; 0 where nothing is chosen, and
	// -1 where it is to have none.
	RawPort int `json:"raw_midi_port,omitempty"`
	// Type is the kind of device: "keyboard", "gamepad" and so on.
	Type string `json:"type"`
	// Hardware is the device's identifier as bus:vendor:product:version.
	Hardware string `json:"hardware"`
	// Location says where the device is plugged in.
	Location string `json:"location,omitempty"`
	// Profile is the name of the profile in use.
	Profile string `json:"profile"`
	// ProfileFile is the file the profile is read from; empty for a
	// profile that is inside HIDI.
	ProfileFile string `json:"profile_file,omitempty"`
	// ProfileKind is "factory" for a profile HIDI comes with and "user"
	// for one of the user's own.
	ProfileKind string `json:"profile_kind,omitempty"`
	// Generated says that the profile is a factory profile that gives
	// most controls their parts by a rule, for this device.
	Generated bool `json:"generated,omitempty"`
	// ProfileForDevice says that the profile is one of the user's made
	// for this device's model, or this device, rather than for every
	// device of its type.
	ProfileForDevice bool `json:"profile_for_device,omitempty"`

	Octave    int `json:"octave"`
	Transpose int `json:"transpose"`
	// Channel is the MIDI channel, 1 to 16.
	Channel  int `json:"channel"`
	Velocity int `json:"velocity"`
	// Layout is the name of the selected layout, and Layouts are those of
	// all layouts of the profile, in their order.
	Layout  string   `json:"layout"`
	Layouts []string `json:"layouts,omitempty"`
	// Chord is the remembered chord as its intervals above the note
	// played, such as "+4 +7"; empty when there is none.
	Chord string `json:"chord,omitempty"`
	// Toggle names the key, or the keys pressed together, that turn
	// HIDI off and on from this device; none if it has no way to.
	// DeviceToggle names those that turn this device alone off and on.
	Toggle       []string `json:"toggle,omitempty"`
	DeviceToggle []string `json:"device_toggle,omitempty"`
	// Off says that the device is turned off by itself: it plays only
	// while HIDI is on and it is not off.
	Off bool `json:"off,omitempty"`
	// Typing says that the device is a keyboard that keeps typing while
	// it plays, although keyboards are kept from that: nothing on it
	// turns HIDI off, so HIDI does not take it.
	Typing bool `json:"typing,omitempty"`
	// Learning says that the learn command is held: axes get through
	// only when moved far.
	Learning bool `json:"learning,omitempty"`
	// Sounding is the number of notes that are on.
	Sounding int `json:"sounding"`
	// Notes are the numbers of the notes that are on, lowest first; note
	// 60 is middle C.
	Notes []int `json:"notes"`
	// Controllers is what the instrument sends by the position of its
	// controls in the layout that is selected: the controllers and the
	// pitch bend, in the order of the controls that drive them.
	Controllers []Controller `json:"controllers,omitempty"`
	// InputRate is how many events the device reported in the last
	// second, and MIDIRate how many MIDI messages the instrument sent.
	InputRate int `json:"input_rate"`
	MIDIRate  int `json:"midi_rate"`
	// Trail is how busy the instrument was over the last seconds.
	Trail *Trail `json:"trail,omitempty"`
	// Keys is what the bound keys do in the selected layout.
	Keys []Key `json:"keys,omitempty"`
	// Lit says that HIDI controls the lights of the keyboard. Lights are
	// then the colours of the keys that have one of their own, and
	// LightRest is the colour of every other key.
	Lit       bool       `json:"lit,omitempty"`
	Lights    []KeyLight `json:"lights,omitempty"`
	LightRest string     `json:"light_rest,omitempty"`
	// Simulated says that HIDI does not control the lights and that
	// Lights and LightRest are what they would show, as LightMode
	// "simulated" asks for.
	Simulated bool `json:"simulated,omitempty"`
	// LightMode is what HIDI does with the lights of a keyboard: empty
	// to light them where OpenRGB has the keyboard, "off" or
	// "simulated"; see the "device_lights" request. LightNote says why
	// they are not lit where they are to be, such as "unsupported
	// device".
	LightMode string `json:"light_mode,omitempty"`
	LightNote string `json:"light_note,omitempty"`
	// Complete says that Buttons and Axes list every control the device
	// has; the place of a control in its list is then its number. They
	// are in the order of their codes, and after them, unlisted, those the
	// device used beside them, in the order they first came.
	Complete bool `json:"complete,omitempty"`
	// Buttons and Axes are the controls of the device, all of them or
	// those it has reported so far, and where each stands: its raw
	// input, before the profile.
	Buttons []Button `json:"buttons"`
	Axes    []Axis   `json:"axes"`
}

// Button is a key or button of an input device, as the device reports it.
type Button struct {
	// Name is the control's name, such as "KEY_A" or "BTN_SOUTH".
	Name string `json:"name"`
	// Part names the part of the device the control belongs to, for a
	// device with several, such as "Touchpad"; empty for the main part.
	Part string `json:"part,omitempty"`
	Down bool   `json:"down"`
	// Unlisted says that the device did not say it has the control; it
	// came with an event, and has no number.
	Unlisted bool `json:"unlisted,omitempty"`
}

// Axis is an axis of an input device, as the device reports it.
type Axis struct {
	// Name is the control's name, such as "ABS_X".
	Name string `json:"name"`
	Part string `json:"part,omitempty"`
	// Value is the position, from 0 to 1.
	Value float64 `json:"value"`
	// Hat says that the device calls the axis one of a hat: it rests in
	// the middle or at an end.
	Hat bool `json:"hat,omitempty"`
	// Known says that the device has reported where the axis stands. An
	// axis the device only listed has not, and its Value means nothing.
	Known bool `json:"known,omitempty"`
	// Bound says that the layout that is selected reads the axis, and
	// Rest where it then rests, from 0 to 1: in the middle for a stick,
	// at an end for a lever.
	Bound bool    `json:"bound,omitempty"`
	Rest  float64 `json:"rest,omitempty"`
	// Unlisted is as for [Button].
	Unlisted bool `json:"unlisted,omitempty"`
}

// LogLine is one line of the running HIDI's log.
type LogLine struct {
	// Seq numbers the lines in the order they were logged.
	Seq   int       `json:"seq"`
	Time  time.Time `json:"time"`
	Level string    `json:"level"`
	// Component is the part of HIDI the line comes from.
	Component string `json:"component,omitempty"`
	// Text is the whole line as HIDI writes it, with ANSI colour codes.
	Text string `json:"text"`
	// Brief is the line up to its message, without the attributes, in
	// the same colours. Empty from a HIDI that does not say.
	Brief string `json:"brief,omitempty"`
}

// request is what a client sends.
type request struct {
	Op string `json:"op"`
	// Logs, for "watch", asks for the log: this many of the lines already
	// logged, then every new one. Zero asks for no log.
	Logs int `json:"logs,omitempty"`
	// EveryMS, for "watch", is the least time between two snapshots, in
	// milliseconds. Zero leaves it to HIDI.
	EveryMS int `json:"every_ms,omitempty"`
	// File and Text, for "preview", are a profile file and the text HIDI
	// is to use in its place until the file changes on disk; an empty
	// Text ends that.
	File string `json:"file,omitempty"`
	Text string `json:"text,omitempty"`
	// ID, for the requests about one device, is its [Instrument.ID], and
	// Mode, for "device_lights", what is to be done with its lights:
	// "on", "off" or "simulated".
	ID   string `json:"id,omitempty"`
	Mode string `json:"mode,omitempty"`
	// Command, for "device_command", is what the device named by ID is
	// to do, named as in a profile: "octave_up" and so on.
	Command string `json:"command,omitempty"`
	// Port, for "device_raw_midi", is the Virtual Raw MIDI port the
	// device is to have, as in [Instrument.RawPort].
	Port int `json:"port,omitempty"`
}

// previewHead is how a preview request begins, byte for byte: such a
// request may be longer than any other, and the server tells by this.
const previewHead = `{"op":"preview"`

// settingsHead begins a request that carries settings, which may be long
// as well.
const settingsHead = `{"op":"settings"`

// response is one answer. Exactly one field is set.
type response struct {
	Snapshot *Snapshot `json:"snapshot,omitempty"`
	// Settings, for "current_settings", are the settings HIDI goes by.
	Settings string   `json:"settings,omitempty"`
	Log      *LogLine `json:"log,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// Host is what the server needs from the running HIDI.
type Host struct {
	// Snapshot returns the current state.
	Snapshot func() Snapshot
	// SetActive turns HIDI on or off.
	SetActive func(active bool)
	// SetLearning turns learning mode on or off. Nil for a host that
	// has none.
	SetLearning func(on bool)
	// Toggle and ToggleLearning turn HIDI, and learning mode, over in
	// one step, so that a toggle from here and one from a device at the
	// same moment both count. Nil for a host that cannot: the state is
	// then read and set the other way.
	Toggle, ToggleLearning func()
	// SetLights sets what is done with the lights of one keyboard,
	// named by its [Instrument.ID]: "on", "off" or "simulated". Nil for
	// a host that cannot.
	SetLights func(id, mode string) error
	// SetRawPort chooses the Virtual Raw MIDI port of one device, named
	// by its [Instrument.ID], as [Instrument.RawPort] has it. Nil for a
	// host that cannot.
	SetRawPort func(id string, port int) error
	// ToggleDevice turns one device over by itself, named by its
	// [Instrument.ID], in one step like Toggle. Nil for a host that
	// cannot.
	ToggleDevice func(id string)
	// Pair lets a new Bluetooth device be paired for a few minutes. It may
	// be nil.
	Pair func() error
	// DeviceCommand makes one device, named by its [Instrument.MIDIName],
	// carry out a command named as in a profile, as a key of its own
	// would; the [Instrument.ID] names every device that shares it. A
	// device that does not play ignores it. Nil for a host that cannot.
	DeviceCommand func(id, command string) error
	// Reload makes HIDI look at its profile files now, where it would
	// otherwise notice a change within a second or two. Whoever wrote
	// one asks for it. Nil for a host that does not follow its files.
	Reload func()
	// TrySettings makes HIDI go by the settings in text, written as the
	// settings file is, without anything being saved: the window hands
	// over what the user changes there. Settings returns the settings
	// HIDI goes by, written the same way. Nil for a host that has none.
	TrySettings func(text string) error
	Settings    func() string
	// Changes tells when a snapshot would be different from the last.
	Changes *Notifier
	// LogLines returns the kept log lines numbered from to to-1, and
	// LogTotal the number of the next line. Both may be nil for a host
	// without a log.
	LogLines func(from, to int) []LogLine
	LogTotal func() int
	// Preview makes HIDI use text in place of a profile file, without
	// the file being written, until the file changes on disk or Preview
	// is called with an empty text. Nil for a host that cannot.
	Preview func(file, text string) error
}

// Notifier tells any number of listeners that something changed, without
// saying what. Signals that arrive faster than a listener looks merge into
// one. The zero value is ready to use.
type Notifier struct {
	mu        sync.Mutex
	listeners map[chan struct{}]struct{}
}

// Notify signals every listener. It never blocks.
func (n *Notifier) Notify() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for ch := range n.listeners {
		select {
		case ch <- struct{}{}:
		default: // a signal is waiting already
		}
	}
}

// Listen returns a channel that receives after each change, and a function
// that ends the listening.
func (n *Notifier) Listen() (changes <-chan struct{}, stop func()) {
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	if n.listeners == nil {
		n.listeners = map[chan struct{}]struct{}{}
	}
	n.listeners[ch] = struct{}{}
	n.mu.Unlock()
	return ch, func() {
		n.mu.Lock()
		delete(n.listeners, ch)
		n.mu.Unlock()
	}
}
