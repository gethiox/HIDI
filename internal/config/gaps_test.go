package config

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
)

// one is a profile with these lines before its layout and these bindings.
func one(before, bindings string) string {
	return "schema = 1\nname = \"P\"\n" + before + "\n[[layout]]\nname = \"L\"\n[layout.bindings]\n" + bindings + "\n"
}

// Every kind of binding takes every option it has.
func TestOptionsOfBindings(t *testing.T) {
	knob := "[vknobs.k]\ncc = 1\n[vknobs.xy]\nx = { cc = 2 }\ny = { cc = 3 }\n"
	for _, binding := range []string{
		`KEY_A = { note = "C3", channel = 2, velocity = 1, touch = false }`,
		`KEY_A = { note = "C3", channel_offset = 15, velocity = 127 }`,
		`ABS_X = { note = "C3", threshold = 0.5, channel = 16, centered = true, invert = true, deadzone = 0.1 }`,
		`KEY_A = { cc = 0, channel = 2, latch = true, value = 127, glide = "10s" }`,
		`ABS_X = { cc = 127, channel = 2, glide = "0s", name = "Filter" }`,
		`KEY_A = { program = 127, channel = 2 }`,
		`ABS_X = { program = 0, threshold = 0.01 }`,
		`KEY_A = { pitch_bend = "up", channel = 2, glide = "1s" }`,
		`ABS_X = { pitch_bend = true, name = "Bend" }`,
		`ABS_X = { command = "panic", threshold = 0.99 }`,
		`KEY_A = { vknob = "k", step = "up", glide = "1s" }`,
		`KEY_A = { vknob = "k", set = 64, on_release = "returns" }`,
		`ABS_X = { vknob = "k", set = 64, threshold = 0.5 }`,
		`KEY_A = { vknob = "xy", grip = "while_held" }`,
		`"Touchpad:KEY_A" = "C3"`,
	} {
		if _, err := Parse([]byte(one(knob, binding))); err != nil {
			t.Errorf("%s: %v", binding, err)
		}
	}
	for binding, want := range map[string]string{
		`KEY_A = { note = "C3", threshold = 0.5 }`:       "only supported for axes",
		`ABS_X = { note = "C3", threshold = 1.0 }`:       "threshold must be",
		`ABS_X = { note = "C3", threshold = 0.0 }`:       "threshold must be",
		`ABS_X = { cc = 1, threshold = 0.5 }`:            `unknown setting "threshold"`,
		`KEY_A = { cc = 1, glide = "10001ms" }`:          "invalid glide",
		`KEY_A = { cc = 1, glide = "-1ms" }`:             "invalid glide",
		`ABS_X = { cc = 1, latch = true }`:               "not supported for axes",
		`KEY_A = { cc = 1, name = "x" }`:                 "only supported for axes",
		`KEY_A = { vknob = "k", channel = 2 }`:           "must be set on the knob",
		`KEY_A = { command = "panic", channel = 2 }`:     `unknown setting "channel"`,
		`KEY_A = { vknob = "k", set = 1, velocity = 2 }`: `unknown setting "velocity"`,
	} {
		if _, err := Parse([]byte(one(knob, binding))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v; want it to mention %q", binding, err, want)
		}
	}
	for knob, want := range map[string]string{
		"pitch_bend = false":                    "pitch_bend must be true",
		"pitch_bend = true\ncentered = true":    "pitch bend always starts",
		"cc = 1\ncentered = true\nstarts_at= 3": "cannot be combined",
		"cc = 1\npitch_bend = true":             "either cc or pitch_bend",
	} {
		if _, err := Parse([]byte(one("[vknobs.k]\n"+knob, ""))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a knob with %q: %v; want it to mention %q", knob, err, want)
		}
	}
}

// The limits of the profile's own settings are allowed, and nothing beyond.
func TestLimitsOfDefaults(t *testing.T) {
	for setting, want := range map[string]bool{
		"axis_threshold = 0.0": true, "axis_threshold = 0.5": true, "axis_threshold = 0.51": false, "axis_threshold = -0.01": false,
		"deadzone = 0.0": true, "deadzone = 0.99": true, "deadzone = 1.0": false, "deadzone = -0.01": false,
		"axis_rate = 0": true, "axis_rate = 1000": true, "axis_rate = 1001": false, "axis_rate = -1": false,
		"channel = 16": true, "channel = 17": false, "velocity = 1": true, "velocity = 0": false, "velocity = 127": true, "velocity = 128": false,
	} {
		if _, err := Parse([]byte(one("[defaults]\n"+setting, ""))); (err == nil) != want {
			t.Errorf("%s: %v", setting, err)
		}
	}
}

// Every part of [match] is read, decides, and is shown.
func TestMatchReadsAllItsParts(t *testing.T) {
	p, err := Parse([]byte(one("[match]\ntype = \"gamepad\"\nbus = 3\nvendor = 0x054c\nproduct = 0x09cc\nversion = 0x8111\nserial = \"abc\"\n", "")))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := p.Match.String(), `type=gamepad bus=0x0003 vendor=0x054c product=0x09cc version=0x8111 serial="abc"`; got != want {
		t.Errorf("shown as %s, want %s", got, want)
	}
	if got := (Match{}).String(); got != "any device" {
		t.Errorf("no match is shown as %q", got)
	}
	right := control.DeviceInfo{Type: control.DeviceGamepad, Serial: "abc", Hardware: control.HardwareID{Bus: 3, Vendor: 0x54c, Product: 0x9cc, Version: 0x8111}}
	if Select([]*Profile{p}, right) != p {
		t.Error("the device it describes is not taken")
	}
	for name, change := range map[string]func(*control.DeviceInfo){
		"type": func(d *control.DeviceInfo) { d.Type = control.DeviceKeyboard }, "bus": func(d *control.DeviceInfo) { d.Hardware.Bus = 5 },
		"vendor": func(d *control.DeviceInfo) { d.Hardware.Vendor++ }, "product": func(d *control.DeviceInfo) { d.Hardware.Product++ },
		"version": func(d *control.DeviceInfo) { d.Hardware.Version++ }, "serial": func(d *control.DeviceInfo) { d.Serial = "abd" },
	} {
		other := right
		change(&other)
		if Select([]*Profile{p}, other) != nil {
			t.Errorf("a device with another %s is taken", name)
		}
	}
}

// Files written in ways HIDI does not write them itself are changed rightly
// or refused, and never changed in another place.
func TestEditUnusualFiles(t *testing.T) {
	// The name of a layout after its bindings' notes, in single quotes; a
	// key in quotes; comments that look like entries; brackets in strings.
	text := `schema = 1
name = 'P'
#[defaults]

[[layout]] # the first
# name = "Second"
name = 'First'
[layout.bindings] # keys
  "KEY_A" = { note = "C#3" } # a "sharp" [note]
KEY_B="D3"
[[layout]]
name = "Second"
[layout.bindings]
KEY_A = "E3"
KEY_Z = "C3"`
	out := mustEdit(t, text, func(b []byte) ([]byte, error) { return Set(b, Bindings("First"), "KEY_A", `"F3"`) })
	if want := strings.Replace(text, `{ note = "C#3" }`, `"F3"`, 1); out != want {
		t.Errorf("a key in quotes:\n%s", out)
	}
	out = mustEdit(t, text, func(b []byte) ([]byte, error) { return Set(b, Bindings("Second"), "KEY_A", `"F3"`) })
	if want := strings.Replace(text, `KEY_A = "E3"`, `KEY_A = "F3"`, 1); out != want {
		t.Errorf("the second layout:\n%s", out)
	}
	// Behind the last line, which had no end.
	out = mustEdit(t, text, func(b []byte) ([]byte, error) { return Set(b, Bindings("Second"), "KEY_0", `"G3"`) })
	if want := text + "\nKEY_0 = \"G3\"\n"; out != want {
		t.Errorf("at the end of the file:\n%q", out)
	}
	out = mustEdit(t, text, func(b []byte) ([]byte, error) { return Set(b, Bindings("First"), "KEY_LEFTSHIFT+KEY_C", `"G3"`) })
	if want := strings.Replace(text, "KEY_B=\"D3\"\n", "KEY_B=\"D3\"\n\"KEY_LEFTSHIFT+KEY_C\" = \"G3\"\n", 1); out != want {
		t.Errorf("a combination:\n%s", out)
	}
	if v, found, err := Get([]byte(text), Bindings("First"), "KEY_A"); err != nil || !found || v != `{ note = "C#3" }` {
		t.Errorf("Get = %s, %v, %v", v, found, err)
	}

	if _, err := Set([]byte(text), Bindings("First"), "", `"C3"`); err == nil {
		t.Error("a key without a name was written")
	}
	if _, err := Set([]byte(text), Bindings("First"), "KEY_C\nKEY_D", `"C3"`); err == nil {
		t.Error("a key with a line break was written")
	}
	for _, multi := range []string{"\"\"\"\nC3\"\"\"", "'''\nC3'''"} {
		m := strings.Replace(text, `"D3"`, multi, 1)
		if _, err := Parse([]byte(m)); err != nil {
			t.Fatal(err)
		}
		if _, err := Set([]byte(m), Bindings("First"), "KEY_B", `"C3"`); !errors.Is(err, ErrNotEditable) {
			t.Errorf("a value on several lines: %v", err)
		}
		if _, _, err := Get([]byte(m), Bindings("First"), "KEY_B"); !errors.Is(err, ErrNotEditable) || !strings.Contains(err.Error(), "line 10") {
			t.Errorf("reading a value on several lines: %v", err)
		}
	}
	if _, found, err := Get([]byte(text), Global, "KEY_A"); found || err != nil {
		t.Errorf("a section that is not there: %v, %v", found, err)
	}
	if _, _, err := Get([]byte(text), Bindings("Third"), "KEY_A"); !errors.Is(err, ErrNotEditable) {
		t.Errorf("a layout that is not there: %v", err)
	}
	// The bindings as dotted keys of the layout are no section.
	dotted := "schema = 1\n[[layout]]\nname = \"L\"\nbindings.KEY_A = \"C3\"\n"
	if _, err := Parse([]byte(dotted)); err != nil {
		t.Fatal(err)
	}
	if _, err := Set([]byte(dotted), Bindings("L"), "KEY_A", `"D3"`); !errors.Is(err, ErrNotEditable) {
		t.Errorf("bindings written as dotted keys: %v", err)
	}
}

// The file of a device's profile has a name every system takes.
func TestDeviceFile(t *testing.T) {
	id := control.HardwareID{Vendor: 0x54c, Product: 0x9cc}
	for name, want := range map[string]string{
		"Wireless Controller":          "wireless-controller-054c-09cc.toml",
		" (R) Zz 09!":                  "r-zz-09-054c-09cc.toml",
		"Клавиатура":                   "device-054c-09cc.toml",
		"":                             "device-054c-09cc.toml",
		strings.Repeat("a", 48):        strings.Repeat("a", 48) + "-054c-09cc.toml",
		strings.Repeat("a", 49):        strings.Repeat("a", 48) + "-054c-09cc.toml",
		strings.Repeat("a", 47) + " b": strings.Repeat("a", 47) + "-054c-09cc.toml",
	} {
		if got := DeviceFile(name, id); got != want {
			t.Errorf("DeviceFile(%q) = %s, want %s", name, got, want)
		}
	}
	if _, err := ForDevice([]byte(one("", "")), "x", control.DeviceGamepad, control.HardwareID{}); err == nil {
		t.Error("a profile for a device that does not say what it is")
	}
	if _, err := ForDevice([]byte(one("", "")), "x", control.DeviceGamepad, control.HardwareID{Vendor: 1}); err != nil {
		t.Errorf("a device with a vendor alone: %v", err)
	}
	if _, err := ForDevice([]byte(one("", "")), "x", control.DeviceUnknown, id); err == nil {
		t.Error("a profile for a device of no kind")
	}
	out, err := ForDevice([]byte(one("", "")), "Tab\there\nand \"there\"\uFFFD", control.DeviceGamepad, id)
	if err != nil {
		t.Fatal(err)
	}
	if p, err := Parse(out); err != nil || p.Name != `Tabhereand "there"` {
		t.Errorf("a name with control characters: %v, %v", p, err)
	}
}

// A file with one layout after another, without blank lines or an end of
// the last line, is changed as well as a tidy one.
func TestLayoutsWithoutBlankLines(t *testing.T) {
	text := "schema = 1\n[[layout]]\nname = \"A\"\n[layout.bindings]\nKEY_A = \"C3\"\n[[layout]]\nname = \"B\"\n[layout.bindings]\nKEY_A = \"D3\""
	out, err := MoveLayout([]byte(text), "B", -1)
	if err != nil {
		t.Fatal(err)
	}
	if want := "schema = 1\n[[layout]]\nname = \"B\"\n[layout.bindings]\nKEY_A = \"D3\"\n\n[[layout]]\nname = \"A\"\n[layout.bindings]\nKEY_A = \"C3\"\n"; string(out) != want {
		t.Errorf("moved:\n%s\nwant:\n%s", out, want)
	}
	if out, err := MoveLayout([]byte(text), "B", 1); err != nil || string(out) != text {
		t.Errorf("the last moved down: %v\n%s", err, out)
	}
	if out, err := MoveLayout([]byte(text), "A", 2); err != nil || string(out) != text {
		t.Errorf("moved by two: %v\n%s", err, out)
	}
	// What stands between two layouts stays where it is.
	between := strings.Replace(text, "[[layout]]\nname = \"B\"", "[defaults]\nvelocity = 5\n[[layout]]\nname = \"B\"", 1)
	out, err = MoveLayout([]byte(between), "B", -1)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(out)
	if err != nil || p.Engine.Defaults.Velocity != 5 || p.Engine.Layouts[0].Name != "B" || !strings.Contains(string(out), "[defaults]\nvelocity = 5\n[[layout]]\nname = \"A\"") {
		t.Errorf("with a table between: %v\n%s", err, out)
	}
}

// Whatever a knob is set to is in the file afterwards, for a new knob and
// for one that was something else before.
func TestPutKnobKeepsEverySetting(t *testing.T) {
	var axes []engine.KnobAxis
	for _, release := range []engine.Release{engine.ReleaseUnset, engine.ReleaseReturn} {
		for _, glide := range []time.Duration{0, time.Millisecond, engine.MaxGlide} {
			axes = append(axes,
				engine.KnobAxis{Controller: 127, Release: release, Glide: glide, ChannelOffset: 15, Rest: 1.0 / 127},
				engine.KnobAxis{Release: release, Glide: glide, Channel: 16, Rest: 0.5},
				engine.KnobAxis{PitchBend: true, Release: release, Glide: glide, Rest: 0.5, ChannelOffset: 1})
		}
	}
	for _, e := range []engine.Encoding{engine.EncodingOffset, engine.EncodingTwos, engine.EncodingSigned} {
		axes = append(axes, engine.KnobAxis{Controller: 3, Encoding: e, Channel: 1})
	}
	text := []byte(one("[vknobs.other] # stays\ncc = 1", ""))
	for i, x := range axes {
		for _, k := range []engine.Knob{{Name: "k", X: x}, {Name: "k", Label: `The "one"`, XY: true, X: x, Y: axes[(i+1)%len(axes)]}} {
			out, err := PutKnob(text, k)
			if err != nil {
				t.Fatalf("%+v: %v", k, err)
			}
			p, err := Parse(out)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Engine.Knobs) != 2 || p.Engine.Knobs[1] != k {
				t.Fatalf("read back:\n%+v\nwritten:\n%+v\n%s", p.Engine.Knobs, k, out)
			}
			if again, err := PutKnob(out, k); err != nil || string(again) != string(out) {
				t.Errorf("written again, %v:\n%s\nwas\n%s", err, again, out)
			}
			text = out // the next one takes its place
		}
	}
}

// A mistake is found, and said where it is.
func TestMistakesAreFound(t *testing.T) {
	for text, want := range map[string]string{
		one("[match]\nvendorr = 1", ""):               `unknown setting "vendorr"`,
		one("[vknobs.k]\ncc = 1\nglyde = \"1s\"", ""): `unknown setting "glyde"`,
		one("", "\"KEY_LEFTSHIFT+KEY_LEFTCTRL+KEY_A\" = \"C3\"\n\"KEY_LEFTCTRL+KEY_LEFTSHIFT+KEY_A\" = \"D3\""): "names the same control as",
		one("", "KEY_NOPE = \"C3\"\nKEY_ZZZ = \"C3\""):                                                          "KEY_ZZZ",
		one("[global]\nKEY_A = \"C3\"", ""):                                                                     "global",
		"schema = 1\n[[layout]]\nname = \"L\"\n[[layout]]\nname = \"\"\n":                                       "layout 2",
	} {
		if _, err := Parse([]byte(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v; want it to mention %q in\n%s", err, want, text)
		}
	}
}
