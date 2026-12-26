package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/output/rtpmidi"
)

// MaxLearnThreshold is the most learn_threshold may be, in hundredths: of
// the longest way from where an axis stood, three quarters can be gone
// either way by a stick that stood near its middle, which all of it
// could not quite, the middle being a step off for most sticks.
const MaxLearnThreshold = 75

// Schema is the version of the settings file this HIDI writes, and the
// only one it reads.
const Schema = 1

// Settings are HIDI's own settings.
type Settings struct {
	Input   Input
	Knobs   Knobs
	Devices Devices
	Output  Output
	Lights  Lights
	Window  Window
}

// The two ways the list of devices is read.
const (
	// Blacklist: every device plays except those listed.
	Blacklist = "blacklist"
	// Whitelist: only the listed devices play.
	Whitelist = "whitelist"
)

// Devices says which devices become instruments, by their names.
type Devices struct {
	// Mode is [Blacklist] or [Whitelist].
	Mode string
	// List holds the names of devices, as HIDI shows them.
	List []string
	// ByModel holds the kinds of device, "keyboard" and "gamepad", whose
	// own switch and lights HIDI remembers by their model alone, not by
	// the port they are plugged into: such a device keeps what was chosen
	// for it in any port, and every device of one model shares it.
	ByModel []string
}

// The kinds of device [Devices.ByModel] may name.
var ByModelKinds = []string{"keyboard", "gamepad"}

// Allowed reports whether the device with this name may be an instrument.
func (d Devices) Allowed(name string) bool {
	return slices.Contains(d.List, name) == (d.Mode == Whitelist)
}

// Lights says whether and how HIDI lights the keys of keyboards.
type Lights struct {
	// OpenRGB turns on lighting through an OpenRGB server.
	OpenRGB bool
	// Address is where that server listens.
	Address string
	// Colours are the colours of the keys.
	Colours light.Colours
}

// DefaultOpenRGBAddress is where an OpenRGB server listens unless it is
// told otherwise.
const DefaultOpenRGBAddress = "127.0.0.1:6742"

// Endpoint returns where the OpenRGB server is looked for: the address of
// the settings, or the usual one where they name none.
func (l Lights) Endpoint() string {
	if l.Address == "" {
		return DefaultOpenRGBAddress
	}
	return l.Address
}

// MinScale and MaxScale bound the size of the window's contents, in
// hundredths.
const (
	MinScale = 50
	MaxScale = 300
)

// Input says how HIDI treats input devices.
type Input struct {
	// Toggle is the keys that, pressed together on one device, turn HIDI
	// off and on, whatever the profiles say. Empty leaves it to them: each
	// device has the toggle of its profile, its hidi_global_toggle.
	Toggle []control.Code
	// GrabKeyboards keeps keyboards from typing while HIDI is on.
	GrabKeyboards bool
	// GrabGamepads also keeps game controllers from other programs.
	GrabGamepads bool
	// StartOn says whether HIDI is on when it starts.
	StartOn bool
	// StayOffAfterLock keeps HIDI off once the user is back after its
	// session was locked, had to give the screen to another session, or
	// slept. HIDI is off while the user is away, whatever this says, and
	// without it comes back on if it was on.
	StayOffAfterLock bool
	// ToggleTap passes a toggle of one key through to the system when it
	// is held: tapped, pressed and let go within half a second, it turns
	// HIDI off or on and is hidden from the system; held for longer, it
	// does what the key normally does. Without it the key turns HIDI off
	// or on as it is pressed and is HIDI's alone. Either way the key is
	// kept from the system only where keyboards are grabbed.
	ToggleTap bool
	// LearnThreshold is how far an axis has to be moved to get through
	// in learning mode, in hundredths of its range.
	LearnThreshold int
	// Hysteresis is the hysteresis of an axis that acts as a button, in
	// hundredths of its travel: the axis has to pass its trigger point
	// by half of it to count as pressed, and to come back behind the
	// point by half of it to count as let go.
	Hysteresis int
	// VelocityStep is how far velocity_up and velocity_down move the
	// velocity, from 1 to 127. The velocity moves along the values that
	// many apart from the profile's own, and stops at 1 and 127.
	VelocityStep int
}

// Knobs says how fast keys move the knobs of profiles.
type Knobs struct {
	// StepSize is how far a press of a stepping key moves a knob, in steps of
	// a controller, from 1 to 64.
	StepSize int
	// TurnTime is how long a held turning key takes to move a knob all
	// the way, in milliseconds, at the same speed all the way.
	TurnTime int
	// PointerTravel is how far the pointer moves to turn a knob all the way
	// while a key grips it, in the counts of a mouse;
	// a finger across the whole of a touchpad counts as 600.
	PointerTravel int
	// LockPointer keeps the pointer where it is while it turns a knob.
	LockPointer bool
	// AnchorPointer keeps what the pointer moves a knob past an end while
	// a key grips it: the pointer comes back that far before the knob
	// turns back.
	AnchorPointer bool
	// RightButtonReleases has a right click let go of every knob the
	// pointer turns, and give the pointer back to the system.
	RightButtonReleases bool
}

// Limits of the knob settings.
const (
	MaxKnobStep = 64
	MinKnobTime = 50
	MaxKnobTime = 10000
	MinTravel   = 50
	MaxTravel   = 10000
	knobStepOf  = 8
	travelOf    = 600
	turnTimeOf  = 1000
)

// DefaultSerialPort is the serial port on the pins of a Raspberry Pi.
const DefaultSerialPort = "/dev/serial0"

// The speeds a serial port can be set to.
const (
	MinSerialBaud = 9600
	MaxSerialBaud = 4_000_000
)

// Output says where the instruments send.
type Output struct {
	// LocalMIDI gives every instrument a MIDI device of its own on this
	// system.
	LocalMIDI bool
	// MIDI2 has those devices send MIDI 2.0 messages.
	MIDI2 bool
	// NetworkMIDI sends to whoever connects over the network, and to the
	// addresses in NetworkConnect.
	NetworkMIDI    bool
	NetworkConnect []string
	// BluetoothMIDI makes HIDI a Bluetooth MIDI device others connect to.
	BluetoothMIDI bool
	// SerialMIDI sends to the serial port SerialPort, at SerialBaud, 0 for
	// the usual speed, and with SerialMIDI2 as MIDI 2.0.
	SerialMIDI  bool
	SerialPort  string
	SerialBaud  int
	SerialMIDI2 bool
	// Connect names existing MIDI ports every instrument also sends to.
	Connect []string
	// RawMIDI gives every instrument a Virtual Raw MIDI port of its own
	// too, of those the kernel module snd-virmidi makes, for programs that
	// read raw MIDI devices only, such as Bitwig Studio on Linux.
	RawMIDI bool
	// RawMIDIPorts says who gives out those ports: [RawAutomatic] or
	// [RawManual].
	RawMIDIPorts string
	// ResetPitchBend returns the pitch bend to rest when HIDI is turned
	// off, and ResetControllers every controller. What is not returned
	// stays as it was last sent.
	ResetPitchBend, ResetControllers bool
}

// Who gives out the Virtual Raw MIDI ports, as Output.RawMIDIPorts says.
const (
	// RawAutomatic: HIDI gives every instrument one, but for those the
	// user chose otherwise for.
	RawAutomatic = "automatic"
	// RawManual: only the instruments the user chose one for have one.
	RawManual = "manual"
)

// Window holds what the window remembers.
type Window struct {
	// ShowAtStart opens the window when HIDI starts as an application.
	// Without it HIDI starts as an icon in the tray only.
	ShowAtStart bool
	// FPS limits how often the window is drawn; 0 keeps to the monitor's
	// refresh rate, which is also the most it is ever drawn.
	FPS int
	// BackgroundFPS limits how often the window is drawn while it is not
	// in front: 60 as HIDI comes; 0 sets no limit of its own, and FPS
	// holds then as it does in front.
	BackgroundFPS int
	// Scale is the size of everything the window draws, in hundredths
	// of its ordinary size.
	Scale int
	// ControlNames shows the buttons and axes of game controllers by
	// the names of their codes, such as BTN_SOUTH, where the window
	// would otherwise number them.
	ControlNames bool
	// CheckUpdates lets the window ask GitHub whether a newer HIDI has
	// been released. It is off unless the user turns it on.
	CheckUpdates bool
	// RememberPlace opens the window where it was last, at the size it
	// had, and maximized if it was.
	RememberPlace bool
}

// Default returns the settings of a HIDI nobody has changed.
func Default() Settings {
	return Settings{
		Input: Input{
			// Caps Lock, tapped, and passed through to the system
			// when held. HIDI starts turned off, with its window open,
			// so that a keyboard types until it is asked to play.
			ToggleTap:      true,
			GrabKeyboards:  true,
			StartOn:        false,
			LearnThreshold: 50,
			Hysteresis:     2,
			VelocityStep:   16,
		},
		Knobs:   Knobs{StepSize: knobStepOf, TurnTime: turnTimeOf, PointerTravel: travelOf, LockPointer: true, RightButtonReleases: true},
		Output:  Output{LocalMIDI: true, SerialPort: DefaultSerialPort, RawMIDIPorts: RawAutomatic, ResetPitchBend: true},
		Devices: Devices{Mode: Blacklist},
		Lights:  Lights{Colours: light.DefaultColours()},
		Window:  Window{Scale: 100, ShowAtStart: true, BackgroundFPS: 60, RememberPlace: true},
	}
}

// file is the settings as they are written. Pointers tell a setting that
// is absent, which keeps its default, from one that is set to nothing.
type file struct {
	Schema int `toml:"schema"`
	Input  struct {
		Toggle           *[]string `toml:"toggle"`
		GrabKeyboards    *bool     `toml:"grab_keyboards"`
		GrabGamepads     *bool     `toml:"grab_gamepads"`
		StartOn          *bool     `toml:"start_on"`
		StayOffAfterLock *bool     `toml:"stay_off_after_lock"`
		ToggleTap        *bool     `toml:"toggle_tap"`
		LearnThreshold   *int      `toml:"learn_threshold"`
		Hysteresis       *int      `toml:"hysteresis"`
		VelocityStep     *int      `toml:"velocity_step"`
	} `toml:"input"`
	Knobs struct {
		StepSize      *int  `toml:"step_size"`
		TurnTime      *int  `toml:"turn_time"`
		PointerTravel *int  `toml:"pointer_travel"`
		LockPointer   *bool `toml:"lock_pointer"`
		AnchorPointer *bool `toml:"anchor_pointer"`
		// RightButtonReleases is right_button_releases.
		RightButtonReleases *bool `toml:"right_button_releases"`
	} `toml:"vknobs"`
	Devices struct {
		Mode    *string   `toml:"mode"`
		List    *[]string `toml:"list"`
		ByModel *[]string `toml:"by_model"`
	} `toml:"devices"`
	Output struct {
		LocalMIDI        *bool     `toml:"local_midi"`
		MIDI2            *bool     `toml:"midi_2"`
		NetworkMIDI      *bool     `toml:"network_midi"`
		NetworkConnect   *[]string `toml:"network_connect"`
		BluetoothMIDI    *bool     `toml:"bluetooth_midi"`
		SerialMIDI       *bool     `toml:"serial_midi"`
		SerialPort       *string   `toml:"serial_port"`
		SerialBaud       *int      `toml:"serial_baud"`
		SerialMIDI2      *bool     `toml:"serial_midi_2"`
		Connect          *[]string `toml:"connect"`
		RawMIDI          *bool     `toml:"raw_midi"`
		RawMIDIPorts     *string   `toml:"raw_midi_ports"`
		ResetPitchBend   *bool     `toml:"reset_pitch_bend"`
		ResetControllers *bool     `toml:"reset_controllers"`
	} `toml:"output"`
	Lights struct {
		OpenRGB *bool             `toml:"openrgb"`
		Address *string           `toml:"address"`
		Colours map[string]string `toml:"colours"`
	} `toml:"lights"`
	Window struct {
		ShowAtStart   *bool `toml:"show_at_start"`
		FPS           *int  `toml:"fps"`
		BackgroundFPS *int  `toml:"background_fps"`
		Scale         *int  `toml:"scale"`
		CheckUpdates  *bool `toml:"check_updates"`
		ControlNames  *bool `toml:"control_names"`
		RememberPlace *bool `toml:"remember_place"`
	} `toml:"window"`
}

// Parse reads settings. What the text does not mention keeps its default.
// Every mistake is reported, one to a line.
func Parse(data []byte) (Settings, error) {
	s := Default()
	var f file
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		if strict, ok := errors.AsType[*toml.StrictMissingError](err); ok {
			var lines []string
			for _, e := range strict.Errors {
				lines = append(lines, fmt.Sprintf("unknown setting %q", strings.Join(e.Key(), ".")))
			}
			return s, errors.New(strings.Join(lines, "\n"))
		}
		return s, err
	}
	var problems []string
	switch {
	case f.Schema == 0:
		problems = append(problems, "missing \"schema\"; add \"schema = 1\"")
	case f.Schema > Schema:
		problems = append(problems, fmt.Sprintf("file requires a newer HIDI version (schema %d; supported: %d)", f.Schema, Schema))
	case f.Schema != Schema:
		problems = append(problems, fmt.Sprintf("unsupported schema %d; supported: %d", f.Schema, Schema))
	}
	if f.Input.Toggle != nil {
		s.Input.Toggle = nil
		for _, name := range *f.Input.Toggle {
			code, err := control.ParseCode(name)
			if err != nil || code.Kind != control.KindKey {
				problems = append(problems, fmt.Sprintf("input.toggle: unknown key %q", name))
				continue
			}
			s.Input.Toggle = append(s.Input.Toggle, code)
		}
	}
	set(&s.Input.GrabKeyboards, f.Input.GrabKeyboards)
	set(&s.Input.GrabGamepads, f.Input.GrabGamepads)
	set(&s.Input.StartOn, f.Input.StartOn)
	set(&s.Input.StayOffAfterLock, f.Input.StayOffAfterLock)
	set(&s.Input.ToggleTap, f.Input.ToggleTap)
	set(&s.Input.LearnThreshold, f.Input.LearnThreshold)
	if s.Input.LearnThreshold < 1 || s.Input.LearnThreshold > MaxLearnThreshold {
		problems = append(problems, fmt.Sprintf("input.learn_threshold must be between 1 and %d, not %d", MaxLearnThreshold, s.Input.LearnThreshold))
	}
	set(&s.Devices.Mode, f.Devices.Mode)
	set(&s.Devices.List, f.Devices.List)
	set(&s.Devices.ByModel, f.Devices.ByModel)
	for _, kind := range s.Devices.ByModel {
		if !slices.Contains(ByModelKinds, kind) {
			problems = append(problems, fmt.Sprintf("devices.by_model: unknown type %q; use one of %q", kind, ByModelKinds))
		}
	}
	if s.Devices.Mode != Blacklist && s.Devices.Mode != Whitelist {
		problems = append(problems, fmt.Sprintf("devices.mode: unknown mode %q; use %q or %q", s.Devices.Mode, Blacklist, Whitelist))
	}
	set(&s.Output.LocalMIDI, f.Output.LocalMIDI)
	set(&s.Output.NetworkMIDI, f.Output.NetworkMIDI)
	set(&s.Output.NetworkConnect, f.Output.NetworkConnect)
	set(&s.Output.MIDI2, f.Output.MIDI2)
	set(&s.Output.BluetoothMIDI, f.Output.BluetoothMIDI)
	set(&s.Output.SerialMIDI, f.Output.SerialMIDI)
	set(&s.Output.SerialPort, f.Output.SerialPort)
	set(&s.Output.SerialMIDI2, f.Output.SerialMIDI2)
	set(&s.Output.SerialBaud, f.Output.SerialBaud)
	if baud := s.Output.SerialBaud; baud != 0 && (baud < MinSerialBaud || baud > MaxSerialBaud) {
		problems = append(problems, fmt.Sprintf("output.serial_baud must be 0 (automatic) or between %d and %d, not %d", MinSerialBaud, MaxSerialBaud, baud))
		s.Output.SerialBaud = 0
	}
	set(&s.Output.Connect, f.Output.Connect)
	set(&s.Output.RawMIDI, f.Output.RawMIDI)
	set(&s.Output.RawMIDIPorts, f.Output.RawMIDIPorts)
	if s.Output.RawMIDIPorts != RawAutomatic && s.Output.RawMIDIPorts != RawManual {
		problems = append(problems, fmt.Sprintf("output.raw_midi_ports: unknown mode %q; use %q or %q", s.Output.RawMIDIPorts, RawAutomatic, RawManual))
	}
	set(&s.Output.ResetPitchBend, f.Output.ResetPitchBend)
	set(&s.Output.ResetControllers, f.Output.ResetControllers)
	set(&s.Input.Hysteresis, f.Input.Hysteresis)
	if s.Input.Hysteresis < 0 || s.Input.Hysteresis > 100 {
		problems = append(problems, fmt.Sprintf("input.hysteresis must be between 0 and 100, not %d", s.Input.Hysteresis))
	}
	set(&s.Input.VelocityStep, f.Input.VelocityStep)
	if s.Input.VelocityStep < 1 || s.Input.VelocityStep > 127 {
		problems = append(problems, fmt.Sprintf("input.velocity_step must be between 1 and 127, not %d", s.Input.VelocityStep))
	}
	set(&s.Knobs.StepSize, f.Knobs.StepSize)
	if s.Knobs.StepSize < 1 || s.Knobs.StepSize > MaxKnobStep {
		problems = append(problems, fmt.Sprintf("vknobs.step_size must be between 1 and %d, not %d", MaxKnobStep, s.Knobs.StepSize))
	}
	set(&s.Knobs.TurnTime, f.Knobs.TurnTime)
	if s.Knobs.TurnTime < MinKnobTime || s.Knobs.TurnTime > MaxKnobTime {
		problems = append(problems, fmt.Sprintf("vknobs.turn_time must be between %d and %d ms, not %d", MinKnobTime, MaxKnobTime, s.Knobs.TurnTime))
	}
	set(&s.Knobs.PointerTravel, f.Knobs.PointerTravel)
	if s.Knobs.PointerTravel < MinTravel || s.Knobs.PointerTravel > MaxTravel {
		problems = append(problems, fmt.Sprintf("vknobs.pointer_travel must be between %d and %d, not %d", MinTravel, MaxTravel, s.Knobs.PointerTravel))
	}
	set(&s.Knobs.LockPointer, f.Knobs.LockPointer)
	set(&s.Knobs.AnchorPointer, f.Knobs.AnchorPointer)
	set(&s.Knobs.RightButtonReleases, f.Knobs.RightButtonReleases)
	set(&s.Lights.OpenRGB, f.Lights.OpenRGB)
	set(&s.Lights.Address, f.Lights.Address)
	named := map[string]*light.RGB{}
	for _, n := range s.Lights.Colours.Named() {
		named[n.Name] = n.Colour
	}
	for _, name := range slices.Sorted(maps.Keys(f.Lights.Colours)) {
		target, known := named[name]
		if !known {
			problems = append(problems, fmt.Sprintf("unknown setting %q", "lights.colours."+name))
			continue
		}
		colour, err := ParseColour(f.Lights.Colours[name])
		if err != nil {
			problems = append(problems, fmt.Sprintf("lights.colours.%s: %v", name, err))
			continue
		}
		*target = colour
	}
	set(&s.Window.ShowAtStart, f.Window.ShowAtStart)
	set(&s.Window.FPS, f.Window.FPS)
	set(&s.Window.BackgroundFPS, f.Window.BackgroundFPS)
	set(&s.Window.Scale, f.Window.Scale)
	if s.Window.Scale < MinScale || s.Window.Scale > MaxScale {
		problems = append(problems, fmt.Sprintf("window.scale must be between %d and %d, not %d", MinScale, MaxScale, s.Window.Scale))
	}
	set(&s.Window.CheckUpdates, f.Window.CheckUpdates)
	set(&s.Window.ControlNames, f.Window.ControlNames)
	set(&s.Window.RememberPlace, f.Window.RememberPlace)
	if s.Window.FPS < 0 || s.Window.BackgroundFPS < 0 {
		problems = append(problems, "window: fps and background_fps cannot be negative")
	}
	if len(problems) == 0 {
		problems = append(problems, s.Check()...)
	}
	if len(problems) > 0 {
		return Default(), errors.New(strings.Join(problems, "\n"))
	}
	return s, nil
}

func set[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

// ParseColour reads a colour written as "#rrggbb".
func ParseColour(text string) (light.RGB, error) {
	var c light.RGB
	if len(text) != 7 || text[0] != '#' {
		return c, fmt.Errorf("invalid colour %q; use \"#rrggbb\"", text)
	}
	v, err := strconv.ParseUint(text[1:], 16, 32)
	if err != nil {
		return c, fmt.Errorf("invalid colour %q; use \"#rrggbb\"", text)
	}
	return light.RGB{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v)}, nil
}

// FormatColour writes a colour as "#rrggbb".
func FormatColour(c light.RGB) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// Check returns what is wrong with settings that each make sense alone.
func (s Settings) Check() []string {
	var problems []string
	for _, address := range s.Output.NetworkConnect {
		if _, _, err := rtpmidi.SplitAddress(address); err != nil {
			problems = append(problems, fmt.Sprintf("output.network_connect: %v; use a host name or an IP address, optionally with a port, e.g. \"studio.local\" or \"192.168.1.20:5004\"", err))
		}
	}
	if !strings.HasPrefix(s.Output.SerialPort, "/") {
		problems = append(problems, fmt.Sprintf("output.serial_port: invalid port %q; use the path of a serial port, e.g. %q", s.Output.SerialPort, DefaultSerialPort))
	}
	host, port, err := net.SplitHostPort(s.Lights.Endpoint())
	if n, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
		problems = append(problems, fmt.Sprintf("lights.address: invalid address %q; use host:port, e.g. %q", s.Lights.Address, DefaultOpenRGBAddress))
	}
	return problems
}

// Load reads the settings file. A file that does not exist gives the
// defaults and no error. A file with mistakes gives the defaults and says
// what is wrong.
func Load(path string) (Settings, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), err
	}
	return Parse(data)
}

// Text writes settings as a file, with a note on every setting.
func (s Settings) Text() []byte {
	list := func(items []string) string {
		quoted := make([]string, len(items))
		for i, item := range items {
			quoted[i] = tomlString(item)
		}
		return "[" + strings.Join(quoted, ", ") + "]"
	}
	toggle := make([]string, len(s.Input.Toggle))
	for i, code := range s.Input.Toggle {
		toggle[i] = code.String()
	}
	var colours strings.Builder
	for _, n := range s.Lights.Colours.Named() {
		fmt.Fprintf(&colours, "# %s\n%s = %s\n", n.About, n.Name, tomlString(FormatColour(*n.Colour)))
	}
	var b strings.Builder
	fmt.Fprintf(&b, `# HIDI settings. Device profiles are stored in the "profiles" directory next
# to this file.
#
# Read at startup. Missing settings use their defaults. Command line options
# override the values in this file.

schema = %d

[input]
# Global toggle key, or a key combination, that turns HIDI on and off from
# every device: ["KEY_SCROLLLOCK"]. Leave empty to use the key bound to
# "hidi_global_toggle" in each profile (default keyboard profile: Caps Lock).
toggle = %s

# Block keyboard typing while HIDI is on. Not applied to keyboards without a
# toggle key, because they could not turn HIDI off again.
grab_keyboards = %t

# Block game controller input for other applications while HIDI is on.
# Linux only.
grab_gamepads = %t

# Turn HIDI on at startup.
start_on = %t

# HIDI is suspended while the screen is locked, another user session is
# active or the system is asleep, and turns on again afterwards if it was on.
# Set to true to keep it off instead.
stay_off_after_lock = %t

# Tap the toggle key to turn HIDI on or off; hold it for more than half a
# second to pass it through to the system. If false, HIDI toggles as soon as
# the key is pressed and the key is never passed through. Not used for key
# combinations. If grab_keyboards is false, the system always receives the
# key. Requires access to /dev/uinput on Linux.
toggle_tap = %t

# Learning mode threshold: how far an axis must move from its current
# position before it sends anything, in percent of the available travel.
# Range: 1 to 75.
learn_threshold = %d

# Hysteresis for axes used as buttons, in percent of the axis travel. The axis
# must pass the trigger point by half of this value to press or release the
# button, which prevents repeated triggering near that point. 0 disables it.
hysteresis = %d

# Step size of the velocity_up and velocity_down commands, 1 to 127.
velocity_step = %d

[vknobs]
# Virtual knobs are controllers or pitch bends defined in the [vknobs] section
# of a profile and operated by keys or by the mouse/touchpad.
#
# Change per key press when stepping a knob, in controller steps, 1 to 64.
step_size = %d

# Time to turn a knob over its full range while a key is held, in
# milliseconds.
turn_time = %d

# Pointer distance for the full range of a knob, in mouse counts, 50 to 10000.
# The full width of a touchpad equals 600.
pointer_travel = %d

# Lock the pointer position while it turns a knob.
lock_pointer = %t

# If true, pointer movement past the end of a knob must be reversed before the
# knob turns back. If false, the knob turns back immediately.
anchor_pointer = %t

# Right-click releases the pointer from all virtual knobs. The click is not
# passed to the system.
right_button_releases = %t

[devices]
# Active devices, by the names shown in HIDI. "blacklist" enables all
# keyboards and game controllers except the listed ones; "whitelist" enables
# only the listed ones.
mode = %s
list = %s

# Device types ("keyboard", "gamepad") whose on/off state, key lighting and
# raw MIDI port are stored per model instead of per USB port. All devices of
# the same model then share these settings.
by_model = %s

[output]
# Create a MIDI device on this system for every instrument. If false,
# instruments only send to the network, over Bluetooth and to the serial port.
local_midi = %t

# Send MIDI 2.0 messages on these devices: controllers and pitch bend in full
# resolution. Applications without MIDI 2.0 support still receive MIDI 1.0. On
# Linux, this requires kernel 6.5 or newer, built with MIDI 2.0 support.
# Network and Bluetooth MIDI always use MIDI 1.0.
midi_2 = %t

# Send to the network as RTP-MIDI (AppleMIDI). All instruments share one
# session, which other devices find under the name "HIDI" followed by the host
# name. Anyone on the network can connect; there is no password.
network_midi = %t

# Receivers to connect to, by host name or IP address, with an optional port
# (default: 5004): ["studio.local", "192.168.1.20:5004"]. Unavailable
# receivers are retried. Others can still connect to HIDI.
network_connect = %s

# Act as a Bluetooth MIDI device, under the same name as on the network. New
# devices can pair for three minutes after "hidi pair" or a click on "Pair new
# device" in the settings window. Linux only.
bluetooth_midi = %t

# Send to a serial port: to the MIDI input of a synthesizer, or to a
# microcontroller, for example one that passes it on over USB. All instruments
# share the port. Linux only.
serial_midi = %t

# The serial port. "/dev/serial0" is the one on the pins of a Raspberry Pi; USB
# adapters and boards are listed in /dev/serial/by-id.
serial_port = %s

# Speed of the serial port in baud. 0 selects it automatically: 31250 for MIDI
# 1.0, as MIDI cables require, and 1000000 for MIDI 2.0.
serial_baud = %d

# Send MIDI 2.0 to the serial port, in full resolution. Only for a
# microcontroller that expects it (see "Serial MIDI" in the guide).
serial_midi_2 = %t

# Additional MIDI outputs for all instruments: part of the port name, or the
# port ID as listed by "hidi ports".
connect = %s

# Also connect every instrument to a virtual raw MIDI port, for applications
# that require raw MIDI (e.g. Bitwig Studio). Linux only. Requires the
# snd-virmidi kernel module, which supports up to 4 ports per card (for 8
# ports: "modprobe snd-virmidi enable=1,1 midi_devs=4,4").
raw_midi = %t

# Raw MIDI port assignment. "automatic": a port is assigned to every
# instrument, unless one is selected in the window. "manual": only ports
# selected in the window are used.
raw_midi_ports = %s

# Reset pitch bend or controllers to their rest position when HIDI is turned
# off. Notes are always stopped.
reset_pitch_bend = %t
reset_controllers = %t

[lights]
# Key lighting through OpenRGB. Requires a running OpenRGB SDK server.
openrgb = %t

# Address of the OpenRGB server. Empty uses the default, 127.0.0.1:6742.
address = %s

# Key colours as "#rrggbb". Channel keys and notes received on another channel
# use the colour of that channel.
[lights.colours]
%s
[window]
# Open the window at startup. If false, HIDI starts in the tray.
show_at_start = %t

# Frame rate limit of the window. 0 uses the refresh rate of the monitor.
fps = %d

# Frame rate limit while the window is not focused. 0 disables this limit.
background_fps = %d

# Interface scale in percent.
scale = %d

# Check GitHub for new releases once a day. Nothing is downloaded, and no
# information about you or your devices is sent.
check_updates = %t

# Show control names such as BTN_SOUTH and ABS_X next to the numbers of game
# controller buttons and axes.
control_names = %t

# Remember the window position and size.
remember_place = %t
`, Schema, list(toggle), s.Input.GrabKeyboards, s.Input.GrabGamepads, s.Input.StartOn, s.Input.StayOffAfterLock, s.Input.ToggleTap, s.Input.LearnThreshold, s.Input.Hysteresis, s.Input.VelocityStep,
		s.Knobs.StepSize, s.Knobs.TurnTime, s.Knobs.PointerTravel, s.Knobs.LockPointer, s.Knobs.AnchorPointer, s.Knobs.RightButtonReleases,
		tomlString(s.Devices.Mode), list(s.Devices.List), list(s.Devices.ByModel),
		s.Output.LocalMIDI, s.Output.MIDI2, s.Output.NetworkMIDI, list(s.Output.NetworkConnect), s.Output.BluetoothMIDI,
		s.Output.SerialMIDI, tomlString(s.Output.SerialPort), s.Output.SerialBaud, s.Output.SerialMIDI2,
		list(s.Output.Connect), s.Output.RawMIDI, tomlString(s.Output.RawMIDIPorts), s.Output.ResetPitchBend, s.Output.ResetControllers, s.Lights.OpenRGB, tomlString(s.Lights.Address), colours.String(),
		s.Window.ShowAtStart, s.Window.FPS, s.Window.BackgroundFPS, s.Window.Scale,
		s.Window.CheckUpdates, s.Window.ControlNames, s.Window.RememberPlace)
	return []byte(b.String())
}

// Save writes the settings to their file, whole or not at all.
func Save(path string, s Settings) error {
	if problems := s.Check(); len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return writeFile(path, s.Text(), 0o644)
}

// tomlString writes text as a TOML string. Go's own quoting is close and
// not the same: it writes a bell as \a, which TOML does not know, and a
// file with that in it would not be read again. The name of a MIDI port
// can hold anything.
func tomlString(text string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range strings.ToValidUTF8(text, "\uFFFD") {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, "\\u%04X", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
