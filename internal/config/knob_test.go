package config

import (
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/engine"
)

const knobProfile = `
schema = 1
name = "Knobs"

[vknobs.cutoff]
cc = 74
starts_at = 64
on_release = "returns"
glide = "150ms"

[vknobs.bend]
pitch_bend = true
channel_offset = 1

[vknobs.mod]
cc = 1
centered = true

[vknobs.enc]
cc = 20
output = "endless"
encoding = "twos"

[vknobs.pad]
x = { cc = 74 }
y = { cc = 71, starts_at = 32 }
pointer_input = "absolute"

[vknobs.mouse]
cc = 2
pointer_input = "relative"

[[layout]]
name = "Piano"

[layout.bindings]
KEY_F1 = { vknob = "cutoff" }
KEY_F2 = { vknob = "cutoff", turn = "up" }
KEY_F3 = { vknob = "cutoff", turn = "down", on_release = "stays", glide = "0s" }
KEY_F4 = { vknob = "pad", grip = "toggle" }
KEY_F5 = { vknob = "mouse", grip = "while_held" }
KEY_1 = { vknob = "cutoff", set = 127 }
KEY_2 = { vknob = "bend", set = -8192 }
KEY_3 = { vknob = "bend", set = 8191 }
KEY_4 = { vknob = "pad", set = [0, 127] }
KEY_5 = { vknob = "pad", set = 127 }
KEY_6 = { vknob = "mod", step = "down" }
KEY_7 = { vknob = "pad", turn = "left" }
KEY_8 = { vknob = "enc", turn = "down" }
KEY_SPACE = { cc = 64, latch = true }
KEY_A = { cc = 1, value = 90, glide = "1s" }
KEY_B = { pitch_bend = "down", glide = "120ms" }
`

func TestKnobs(t *testing.T) {
	p, err := Parse([]byte(knobProfile))
	if err != nil {
		t.Fatal(err)
	}
	knobs := map[string]engine.Knob{}
	for _, k := range p.Engine.Knobs {
		knobs[k.Name] = k
	}
	want := map[string]engine.Knob{
		"cutoff": {Name: "cutoff", X: engine.KnobAxis{Controller: 74, Rest: 64.0 / 127, Release: engine.ReleaseReturn, Glide: 150 * time.Millisecond}},
		"bend":   {Name: "bend", X: engine.KnobAxis{PitchBend: true, ChannelOffset: 1, Rest: 0.5}},
		"mod":    {Name: "mod", X: engine.KnobAxis{Controller: 1, Rest: 0.5}},
		"enc":    {Name: "enc", X: engine.KnobAxis{Controller: 20, Encoding: engine.EncodingTwos}},
		"pad":    {Name: "pad", XY: true, X: engine.KnobAxis{Controller: 74}, Y: engine.KnobAxis{Controller: 71, Rest: 32.0 / 127}, PointerInput: engine.PointerAbsolute},
		"mouse":  {Name: "mouse", X: engine.KnobAxis{Controller: 2}},
	}
	if len(knobs) != len(want) {
		t.Errorf("%d knobs, want %d: %+v", len(knobs), len(want), p.Engine.Knobs)
	}
	for name, w := range want {
		if knobs[name] != w {
			t.Errorf("knob %s\n got: %+v\nwant: %+v", name, knobs[name], w)
		}
	}
	// They come as the file has them.
	if got := strings.Join(knobsOf(p), " "); got != "cutoff bend mod enc pad mouse" {
		t.Errorf("the order of the knobs: %s", got)
	}

	actions := map[string]engine.Action{}
	for _, b := range p.Engine.Layouts[0].Bindings {
		actions[b.Source.Code.String()] = b.Action
	}
	for key, w := range map[string]engine.Action{
		"KEY_F1":    engine.KnobAction{Knob: "cutoff"},
		"KEY_F2":    engine.KnobAction{Knob: "cutoff", Role: engine.KnobTurn},
		"KEY_F3":    engine.KnobAction{Knob: "cutoff", Role: engine.KnobTurn, Direction: engine.DirectionDown, Release: engine.ReleaseStay, OwnGlide: true},
		"KEY_F4":    engine.KnobAction{Knob: "pad", Toggle: true},
		"KEY_F5":    engine.KnobAction{Knob: "mouse"},
		"KEY_1":     engine.KnobAction{Knob: "cutoff", Role: engine.KnobSet, Set: [2]float64{1, 0}},
		"KEY_2":     engine.KnobAction{Knob: "bend", Role: engine.KnobSet, Set: [2]float64{0, 0}},
		"KEY_3":     engine.KnobAction{Knob: "bend", Role: engine.KnobSet, Set: [2]float64{1, 0}},
		"KEY_4":     engine.KnobAction{Knob: "pad", Role: engine.KnobSet, Set: [2]float64{0, 1}},
		"KEY_5":     engine.KnobAction{Knob: "pad", Role: engine.KnobSet, Set: [2]float64{1, 1}},
		"KEY_6":     engine.KnobAction{Knob: "mod", Role: engine.KnobStep, Direction: engine.DirectionDown},
		"KEY_7":     engine.KnobAction{Knob: "pad", Role: engine.KnobTurn, Direction: engine.DirectionLeft},
		"KEY_8":     engine.KnobAction{Knob: "enc", Role: engine.KnobTurn, Direction: engine.DirectionDown},
		"KEY_SPACE": engine.ControlChange{Controller: 64, Latch: true},
		"KEY_A":     engine.ControlChange{Controller: 1, Value: 90, Glide: time.Second},
		"KEY_B":     engine.PitchBend{Down: true, Glide: 120 * time.Millisecond},
	} {
		got := actions[key]
		// A pitch bend set to 8191 is at the top; its place may differ
		// from 1 by rounding, which the comparison allows.
		if g, ok := got.(engine.KnobAction); ok && key == "KEY_3" && g.Set[0] > 0.9999 {
			g.Set[0] = 1
			got = g
		}
		if got != w {
			t.Errorf("%s\n got: %+v\nwant: %+v", key, got, w)
		}
	}
	if _, err := engine.New(p.Engine); err != nil {
		t.Errorf("engine: %v", err)
	}
}

func TestKnobMistakes(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{"[vknobs.k]\ncc = 1\npitch_bend = true\n", "either cc or pitch_bend"},
		{"[vknobs.k]\nstarts_at = 3\n", "either cc or pitch_bend"},
		{"[vknobs.k]\npitch_bend = true\nstarts_at = 3\n", "rests at the centre"},
		{"[vknobs.k]\npitch_bend = true\ncentered = true\n", "rests at the centre"},
		{"[vknobs.k]\nx = { cc = 1 }\ny = { cc = 2 }\noutput = \"endless\"\non_release = \"returns\"\n", "not supported for endless output"},
		{"[vknobs.k]\ncc = 1\nstarts_at = 3\ncentered = true\n", "cannot be combined"},
		{"[vknobs.k]\ncc = 1\non_release = \"back\"\n", "unknown on_release"},
		{"[vknobs.k]\ncc = 1\nglide = \"soon\"\n", "glide \"soon\""},
		{"[vknobs.k]\ncc = 1\nglide = \"11s\"\n", "glide \"11s\""},
		{"[vknobs.k]\ncc = 1\noutput = \"sideways\"\n", "unknown output"},
		{"[vknobs.k]\ncc = 1\nencoding = \"twos\"\n", "requires output = \"endless\""},
		{"[vknobs.k]\ncc = 1\noutput = \"endless\"\nencoding = \"gray\"\n", "unknown encoding"},
		{"[vknobs.k]\ncc = 1\ncolour = 3\n", "unknown setting \"colour\""},
		{"[vknobs.k]\ncc = 1\npointer_input = \"sideways\"\n", "unknown pointer input"},
		{"[vknobs.k]\ncc = 1\npointer_input = \"absolute\"\n", "requires an XY knob"},
		{"[vknobs.k]\nx = { cc = 1, output = \"endless\" }\ny = { cc = 2 }\npointer_input = \"absolute\"\n", "requires an XY knob"},
		{"[vknobs.k]\nx = { cc = 1, pointer_input = \"absolute\" }\ny = { cc = 2 }\n", "unknown setting \"pointer_input\""},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", grip = \"latch\" }\n", "use while_held or toggle"},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", step = \"up\", grip = \"toggle\" }\n", "grip cannot be combined"},
		{"[vknobs.k]\nx = { cc = 1 }\n", "both x and y"},
		{"[vknobs.k]\nx = { cc = 1 }\ny = { cc = 2, swell = true }\n", "unknown setting \"swell\""},
		{"[vknobs.k]\nx = { cc = 1 }\ny = { cc = 2, encoding = \"twos\" }\n", "requires output = \"endless\""},
		{"[vknobs.k]\nx = { pitch_bend = true }\ny = { cc = 2 }\noutput = \"endless\"\n", "pitch bend cannot be endless"},
		{"[vknobs.k]\nx = { cc = 1, output = \"endless\", on_release = \"returns\" }\ny = { cc = 2 }\n", "does not support on_release"},
		{"[vknobs.k]\nx = { cc = 1, output = \"endless\" }\ny = { cc = 2 }\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", set = 1 }\n", "set is not supported"},
		{"[vknobs.\"a b\"]\ncc = 1\n", "letters, digits and _"},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"other\" }\n", "unknown knob \"other\""},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", set = 1, step = \"up\" }\n", "step, turn and set cannot be combined"},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", swell = true }\n", "unknown setting \"swell\""},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", step = \"left\" }\n", "left and right require an XY knob"},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", set = 200 }\n", "must be between 0 and 127, not 200"},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", set = [1, 2] }\n", "[x, y] for an XY knob"},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", turn = \"left\" }\n", "left and right require an XY knob"},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", channel_offset = 1 }\n", "channel_offset must be set on the knob"},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", channel = 1 }\n", "channel must be set on the knob"},
		{"[vknobs.k]\ncc = 1\nchannel = 0\n", "channel must be between 1 and 16, not 0"},
		{"[vknobs.k]\ncc = 1\nchannel = 2\nchannel_offset = 1\n", "cannot be combined"},
		{"[vknobs.k]\nx = { cc = 1 }\ny = { cc = 2 }\nchannel = 2\n", "unknown setting \"channel\""},
		{"[vknobs.k]\ncc = 1\nname = 7\n", "name"},
		{"[vknobs.k]\ncc = 1\nname = \"two\\nlines\"\n", "single line of up to 32"},
		{"[vknobs.k]\ncc = 1\nname = \" blank\"\n", "single line of up to 32"},
		{"[vknobs.k]\ncc = 1\nname = \"" + strings.Repeat("n", 33) + "\"\n", "single line of up to 32"},
		{"[vknobs.k]\nx = { cc = 1, name = \"n\" }\ny = { cc = 2 }\n", "unknown setting \"name\""},
		{"[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { note = \"C3\", channel = 17 }\n", "channel must be between 1 and 16, not 17"},
		{"[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { note = \"C3\", channel = 2, channel_offset = 1 }\n", "cannot be combined"},
		{"[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { command = \"panic\", channel = 2 }\n", "unknown setting \"channel\""},
		{"[vknobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { vknob = \"k\", turn = \"up\", foo = 1 }\n", "unknown setting \"foo\""},
		{"[[layout]]\nname = \"L\"\n[layout.bindings]\nABS_X = { cc = 1, latch = true }\n", "not supported for axes"},
		{"[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { cc = 1, value = 0 }\n", "value must be between 1 and 127, not 0"},
	} {
		_, err := Parse([]byte("schema = 1\n" + c.body))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q\n got: %v\nwant: an error with %q", c.body, err, c.want)
		}
	}
}

// Each value of an XY knob moves and lets go as it says, and otherwise as
// the knob says for both.
func TestKnobSendsOfTheirOwn(t *testing.T) {
	p, err := Parse([]byte(`schema = 1
[vknobs.pad]
x = { pitch_bend = true }
y = { cc = 1, output = "endless", encoding = "twos", on_release = "stays", glide = "0s" }
on_release = "returns"
glide = "50ms"

[vknobs.both]
x = { cc = 2 }
y = { cc = 3, output = "absolute" }
output = "endless"

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { vknob = "pad" }
KEY_B = { vknob = "pad", on_release = "returns" }
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []engine.Knob{
		{Name: "both", XY: true, X: engine.KnobAxis{Controller: 2, Encoding: engine.EncodingOffset}, Y: engine.KnobAxis{Controller: 3}},
		{Name: "pad", XY: true,
			X: engine.KnobAxis{PitchBend: true, Rest: 0.5, Release: engine.ReleaseReturn, Glide: 50 * time.Millisecond},
			Y: engine.KnobAxis{Controller: 1, Release: engine.ReleaseStay, Encoding: engine.EncodingTwos}},
	}
	for i, w := range want {
		if got := byName(p.Engine.Knobs)[i]; got != w {
			t.Errorf("knob %s\n got: %+v\nwant: %+v", w.Name, got, w)
		}
	}
	if _, err := engine.New(p.Engine); err != nil {
		t.Errorf("engine: %v", err)
	}

	// Written back, what is alike stays with the knob, and what is not
	// goes with each value; read again, it is the same knob.
	text := []byte("schema = 1\n\n[[layout]]\nname = \"L\"\n")
	for _, k := range want {
		if text, err = PutKnob(text, k); err != nil {
			t.Fatal(err)
		}
	}
	for _, line := range []string{
		"x = { cc = 2, output = \"endless\" }\ny = { cc = 3 }\n",
		"x = { pitch_bend = true, on_release = \"returns\", glide = \"50ms\" }\ny = { cc = 1, output = \"endless\", encoding = \"twos\" }\n",
	} {
		if !strings.Contains(string(text), line) {
			t.Errorf("written without %q:\n%s", line, text)
		}
	}
	alike := engine.Knob{Name: "alike", XY: true, X: engine.KnobAxis{Controller: 5, Release: engine.ReleaseReturn}, Y: engine.KnobAxis{Controller: 6, Release: engine.ReleaseReturn}}
	if text, err = PutKnob(text, alike); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(text), "[vknobs.alike]\nx = { cc = 5 }\ny = { cc = 6 }\non_release = \"returns\"\n") {
		t.Errorf("values alike:\n%s", text)
	}
	back, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	read := map[string]engine.Knob{}
	for _, k := range back.Engine.Knobs {
		read[k.Name] = k
	}
	// A release that stays is as one not said.
	want[1].Y.Release = engine.ReleaseUnset
	for _, w := range append(want, alike) {
		if read[w.Name] != w {
			t.Errorf("read back %s\n got: %+v\nwant: %+v", w.Name, read[w.Name], w)
		}
	}
}

// What an XY knob says for both values of letting go and gliding is for
// the value that is not endless: the endless one has neither, unless it
// says so itself. centered = false is no start for a pitch bend, but no
// mistake either.
func TestKnobWideSendsSkipEndless(t *testing.T) {
	p, err := Parse([]byte(`schema = 1
[vknobs.pad]
x = { cc = 1 }
y = { cc = 2, output = "endless" }
on_release = "returns"
glide = "50ms"

[vknobs.bend]
pitch_bend = true
centered = false

[[layout]]
name = "L"
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []engine.Knob{
		{Name: "bend", X: engine.KnobAxis{PitchBend: true, Rest: 0.5}},
		{Name: "pad", XY: true,
			X: engine.KnobAxis{Controller: 1, Release: engine.ReleaseReturn, Glide: 50 * time.Millisecond},
			Y: engine.KnobAxis{Controller: 2, Encoding: engine.EncodingOffset}},
	}
	for i, w := range want {
		if got := byName(p.Engine.Knobs)[i]; got != w {
			t.Errorf("knob %s\n got: %+v\nwant: %+v", w.Name, got, w)
		}
	}
	if _, err := engine.New(p.Engine); err != nil {
		t.Errorf("engine: %v", err)
	}
}

// What an axis sends can have a name; nothing else can.
func TestAxisName(t *testing.T) {
	const head = "schema = 1\nname = \"Pad\"\n[[layout]]\nname = \"Default\"\n[layout.bindings]\n"
	p, err := Parse([]byte(head + `
ABS_X = { cc = 16, name = "Filter" }
"ABS_Y+" = { pitch_bend = true, name = "Bend" }
"ABS_Y-" = { pitch_bend = "down", name = "" }
ABS_Z = { cc = 17 }
`))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, b := range p.Engine.Layouts[0].Bindings {
		got[SourceKey(b.Source)] = b.Label
	}
	for key, want := range map[string]string{"ABS_X": "Filter", "ABS_Y+": "Bend", "ABS_Y-": "", "ABS_Z": ""} {
		if label, there := got[key]; !there || label != want {
			t.Errorf("%s is called %q, want %q", key, label, want)
		}
	}
	for line, want := range map[string]string{
		`KEY_A = { cc = 16, name = "Filter" }`:                          "only supported for axes",
		`ABS_X = { cc = 16, name = " Filter" }`:                         "single line",
		`ABS_X = { cc = 16, name = "` + strings.Repeat("x", 33) + `" }`: "single line",
		`ABS_X = { cc = 16, name = 5 }`:                                 "name",
		`ABS_X = { note = "C1", name = "Filter" }`:                      "name",
		`ABS_X = { command = "panic", name = "Filter" }`:                "name",
	} {
		if _, err := Parse([]byte(head + line)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error %v, want one with %q", line, err, want)
		}
	}
}
