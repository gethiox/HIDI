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

// Output says where the instruments send, besides their own MIDI devices.
type Output struct {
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
		Output:  Output{RawMIDIPorts: RawAutomatic, ResetPitchBend: true},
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
		problems = append(problems, "the file does not say which schema it is written for; add \"schema = 1\"")
	case f.Schema > Schema:
		problems = append(problems, fmt.Sprintf("the file is written for schema %d, this HIDI knows up to %d", f.Schema, Schema))
	case f.Schema != Schema:
		problems = append(problems, fmt.Sprintf("the file is written for schema %d; this HIDI reads schema %d", f.Schema, Schema))
	}
	if f.Input.Toggle != nil {
		s.Input.Toggle = nil
		for _, name := range *f.Input.Toggle {
			code, err := control.ParseCode(name)
			if err != nil || code.Kind != control.KindKey {
				problems = append(problems, fmt.Sprintf("input.toggle: %q is not the name of a key", name))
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
		problems = append(problems, fmt.Sprintf("input.learn_threshold: %d is not a number of hundredths from 1 to %d", s.Input.LearnThreshold, MaxLearnThreshold))
	}
	set(&s.Devices.Mode, f.Devices.Mode)
	set(&s.Devices.List, f.Devices.List)
	set(&s.Devices.ByModel, f.Devices.ByModel)
	for _, kind := range s.Devices.ByModel {
		if !slices.Contains(ByModelKinds, kind) {
			problems = append(problems, fmt.Sprintf("devices.by_model: %q is not one of %q", kind, ByModelKinds))
		}
	}
	if s.Devices.Mode != Blacklist && s.Devices.Mode != Whitelist {
		problems = append(problems, fmt.Sprintf("devices.mode: %q is neither %q nor %q", s.Devices.Mode, Blacklist, Whitelist))
	}
	set(&s.Output.Connect, f.Output.Connect)
	set(&s.Output.RawMIDI, f.Output.RawMIDI)
	set(&s.Output.RawMIDIPorts, f.Output.RawMIDIPorts)
	if s.Output.RawMIDIPorts != RawAutomatic && s.Output.RawMIDIPorts != RawManual {
		problems = append(problems, fmt.Sprintf("output.raw_midi_ports: %q is neither %q nor %q", s.Output.RawMIDIPorts, RawAutomatic, RawManual))
	}
	set(&s.Output.ResetPitchBend, f.Output.ResetPitchBend)
	set(&s.Output.ResetControllers, f.Output.ResetControllers)
	set(&s.Input.Hysteresis, f.Input.Hysteresis)
	if s.Input.Hysteresis < 0 || s.Input.Hysteresis > 100 {
		problems = append(problems, fmt.Sprintf("input.hysteresis: %d is not a number of hundredths from 0 to 100", s.Input.Hysteresis))
	}
	set(&s.Input.VelocityStep, f.Input.VelocityStep)
	if s.Input.VelocityStep < 1 || s.Input.VelocityStep > 127 {
		problems = append(problems, fmt.Sprintf("input.velocity_step: %d is not a step from 1 to 127", s.Input.VelocityStep))
	}
	set(&s.Knobs.StepSize, f.Knobs.StepSize)
	if s.Knobs.StepSize < 1 || s.Knobs.StepSize > MaxKnobStep {
		problems = append(problems, fmt.Sprintf("vknobs.step_size: %d is not a number of steps from 1 to %d", s.Knobs.StepSize, MaxKnobStep))
	}
	set(&s.Knobs.TurnTime, f.Knobs.TurnTime)
	if s.Knobs.TurnTime < MinKnobTime || s.Knobs.TurnTime > MaxKnobTime {
		problems = append(problems, fmt.Sprintf("vknobs.turn_time: %d is not a time in milliseconds from %d to %d", s.Knobs.TurnTime, MinKnobTime, MaxKnobTime))
	}
	set(&s.Knobs.PointerTravel, f.Knobs.PointerTravel)
	if s.Knobs.PointerTravel < MinTravel || s.Knobs.PointerTravel > MaxTravel {
		problems = append(problems, fmt.Sprintf("vknobs.pointer_travel: %d is not a distance from %d to %d", s.Knobs.PointerTravel, MinTravel, MaxTravel))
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
		problems = append(problems, fmt.Sprintf("window.scale: %d is not a size in hundredths from %d to %d", s.Window.Scale, MinScale, MaxScale))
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
		return c, fmt.Errorf("%q is not a colour written as \"#rrggbb\"", text)
	}
	v, err := strconv.ParseUint(text[1:], 16, 32)
	if err != nil {
		return c, fmt.Errorf("%q is not a colour written as \"#rrggbb\"", text)
	}
	return light.RGB{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v)}, nil
}

// FormatColour writes a colour as "#rrggbb".
func FormatColour(c light.RGB) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// Check returns what is wrong with settings that each make sense alone.
func (s Settings) Check() []string {
	var problems []string
	host, port, err := net.SplitHostPort(s.Lights.Endpoint())
	if n, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
		problems = append(problems, fmt.Sprintf("lights.address: %q is not a host and a port, such as %q", s.Lights.Address, DefaultOpenRGBAddress))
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
	fmt.Fprintf(&b, `# HIDI's own settings. The profiles, which say how a device plays, are the
# files in the directory "profiles" beside this one.
#
# HIDI reads this file when it starts. A setting that is left out keeps its
# default; options given on the command line come before what is here.

schema = %d

[input]
# What turns HIDI off and on. Left empty, every profile says it for the
# devices that play with it: a key, or several pressed together, bound to
# "hidi_global_toggle". The keyboard profile HIDI comes with uses Caps Lock.
# Keys named here are the toggle for every device instead, whatever the
# profiles say: ["KEY_SCROLLLOCK"], or several to be pressed together.
toggle = %s

# Keep keyboards from typing while HIDI is on. A keyboard that has no
# toggle, by its profile or by the line above, is left typing all the
# same: nothing on it could turn HIDI off again.
grab_keyboards = %t

# Also keep game controllers from other programs while HIDI is on.
# Windows cannot do that.
grab_gamepads = %t

# Whether HIDI is on when it starts.
start_on = %t

# HIDI is off while the session's screen is locked, another user has the
# screen, or the system sleeps, as far as the system tells: nothing plays
# then, the keyboards are the system's, and the lights show HIDI off. When
# you are back it is on again if it was on, unless this keeps it off.
stay_off_after_lock = %t

# Pass a toggle of one key, such as Caps Lock, through to the system when
# it is held. Tapped, pressed and let go within half a second, the key
# turns HIDI off or on and is hidden from the system; held for longer, it
# does not toggle and does what it normally does. Turned off, the key turns
# HIDI off or on as it is pressed, and is HIDI's alone: Caps Lock then
# never switches capitals. Either way the key is kept from the system
# only while keyboards are grabbed (grab_keyboards), on Linux by typing
# every other key again on a keyboard of HIDI's own, which needs access
# to /dev/uinput. A toggle of several keys is pressed, whatever this says.
toggle_tap = %t

# Learning mode makes every axis stand still until it is moved by this many
# hundredths of the longest way it can go from where it stands: a stick from
# the middle to an end, a trigger all its way. It is for teaching a program
# which controller or note to listen to, when the program takes the first
# one that changes at all. 1 to 75.
learn_threshold = %d

# The hysteresis of an axis that acts as a button, in hundredths of its
# travel. An axis that plays a note or runs a command does so when it
# passes a point, half of its way unless the profile says otherwise. With
# a hysteresis it has to pass the point by half of this to count as
# pressed, and to come back behind the point by half of this to count as
# let go, so that an axis that rests near the point does not trigger over
# and over. Neither goes past the ends of the travel: 100 means pressed at
# the far end and let go at rest, wherever the point is. 0 turns it off.
hysteresis = %d

# How far velocity_up and velocity_down move the velocity of the notes.
# The velocity goes along the values this far apart from the velocity the
# profile starts with, and stops at 127 and 1; the step back from either
# end goes to the value before, so the profile's velocity is always
# reached again.
velocity_step = %d

[vknobs]
# How keys and the pointer move the virtual knobs of profiles: the
# controllers and pitch bends a profile describes under [vknobs], which
# HIDI keeps and keys turn.
#
# How far a press of a stepping key moves a knob, in steps of a
# controller, 1 to 64: 8 is a sixteenth of the way.
step_size = %d

# How long a turning key that is held moves a knob all the way, in
# milliseconds, at the same speed all the way. Two keys that turn a knob
# opposite ways, held together, leave it where it is.
turn_time = %d

# While a key grips a knob, the mouse or the touchpad turns it: up and
# down, or every way for a knob of two values. This is how far the
# pointer moves to turn a knob all the way, in the counts of the mouse,
# 50 to 10000; a finger across the whole touchpad counts as 600.
pointer_travel = %d

# Keep the pointer where it is while it turns a knob, rather than moving
# it on the screen as well.
lock_pointer = %t

# Keep what the pointer moves a knob past an end while a key grips it:
# the pointer has to come back as far before the knob turns back.
# Otherwise the knob turns back at once, however far the pointer went.
anchor_pointer = %t

# A right click gives the pointer back to the system while a virtual knob
# holds it: every knob the pointer turns is let go of, a key that grips
# grips again at its next press, and a grip that toggles is off. The
# click itself goes nowhere.
right_button_releases = %t

[devices]
# Which devices become instruments, by their names as HIDI shows them.
# With "blacklist" every keyboard and game controller plays except the
# listed ones; with "whitelist" only the listed ones do.
mode = %s
list = %s

# Which kinds of device, "keyboard" and "gamepad", HIDI remembers by their
# model rather than by the port they are plugged into: whether one is
# turned off by itself, what is done with its lights, and which raw MIDI
# port you chose for it. Such a device keeps that in any port, and every
# device of one model shares it: two keyboards of one model are turned off
# and on together.
by_model = %s

[output]
# Existing MIDI ports that every instrument also sends to, by a part of
# their name or by their ID as "hidi ports" lists them.
connect = %s

# Give every instrument a Virtual Raw MIDI port of its own too, for
# programs that read raw MIDI devices only and not the ports of other
# programs, such as Bitwig Studio. Linux only; the kernel module
# snd-virmidi makes the ports, at most four on a card:
# "modprobe snd-virmidi enable=1,1 midi_devs=4,4" makes eight, on two.
raw_midi = %t

# Who chooses which of those ports an instrument has. "automatic": HIDI
# gives every instrument one, the same at every start, except where you
# chose another in the window. "manual": only the instruments you chose
# one for in the window have one.
raw_midi_ports = %s

# What turning HIDI off does to what the instruments sent, beside ending
# every note. The pitch bend goes back to no bend, so that nothing stays
# out of tune. Controllers stay as they were last sent, a volume for one,
# unless reset_controllers is true: then every controller goes back to
# its rest as well.
reset_pitch_bend = %t
reset_controllers = %t

[lights]
# Light the keys of keyboards to show what they play, through an OpenRGB
# server, which is a program of its own that has to be running.
openrgb = %t

# Where the OpenRGB server listens. Empty means the usual place,
# 127.0.0.1:6742.
address = %s

# The colours of the keys, each as "#rrggbb". Keys that change the MIDI
# channel take the colour of the channel instead, and a note another
# program sends on another channel that of its channel.
[lights.colours]
%s
[window]
# Open the window when HIDI starts. Without this HIDI starts as an icon in
# the tray, and the window is opened from there.
show_at_start = %t

# Draw the window at most this many times a second. 0 sets no limit: the
# window then keeps to the refresh rate of the monitor it is on, which is
# also the most it is ever drawn.
fps = %d

# The same limit for while the window is not the one in use: another
# window has the focus. 60 as HIDI comes; 0 sets no limit of its own.
background_fps = %d

# The size of everything the window draws, in hundredths of its ordinary
# size: 125 makes it a quarter larger.
scale = %d

# Ask GitHub now and then whether a newer HIDI has been released, and say
# so in the corner of the window. Nothing is downloaded or installed, and
# nothing about you or your devices is sent: it is one request for the
# newest release of the project. Off unless you turn it on.
check_updates = %t

# The buttons and axes of a game controller are numbered in the window,
# from 0, in an order that is the same whenever a controller of that kind
# is plugged in. With this the names profiles use for them, such as
# BTN_SOUTH and ABS_X, stand beside the numbers.
control_names = %t

# Open the window where it was last, at the size it had. Off, it opens in
# the middle of the screen at its usual size.
remember_place = %t
`, Schema, list(toggle), s.Input.GrabKeyboards, s.Input.GrabGamepads, s.Input.StartOn, s.Input.StayOffAfterLock, s.Input.ToggleTap, s.Input.LearnThreshold, s.Input.Hysteresis, s.Input.VelocityStep,
		s.Knobs.StepSize, s.Knobs.TurnTime, s.Knobs.PointerTravel, s.Knobs.LockPointer, s.Knobs.AnchorPointer, s.Knobs.RightButtonReleases,
		tomlString(s.Devices.Mode), list(s.Devices.List), list(s.Devices.ByModel),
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
