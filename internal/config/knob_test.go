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

[knobs.cutoff]
cc = 74
starts_at = 64
on_release = "returns"
glide = "150ms"

[knobs.bend]
pitch_bend = true
channel_offset = 1

[knobs.mod]
cc = 1
centered = true

[knobs.enc]
cc = 20
output = "endless"
encoding = "twos"

[knobs.pad]
x = { cc = 74 }
y = { cc = 71, starts_at = 32 }
pointer_input = "absolute"

[knobs.mouse]
cc = 2
pointer_input = "relative"

[[layout]]
name = "Piano"

[layout.bindings]
KEY_F1 = { knob = "cutoff" }
KEY_F2 = { knob = "cutoff", turn = "up" }
KEY_F3 = { knob = "cutoff", turn = "down", on_release = "stays", glide = "0s" }
KEY_F4 = { knob = "pad", grip = "toggle" }
KEY_F5 = { knob = "mouse", grip = "while_held" }
KEY_1 = { knob = "cutoff", set = 127 }
KEY_2 = { knob = "bend", set = -8192 }
KEY_3 = { knob = "bend", set = 8191 }
KEY_4 = { knob = "pad", set = [0, 127] }
KEY_5 = { knob = "pad", set = 127 }
KEY_6 = { knob = "mod", step = "down" }
KEY_7 = { knob = "pad", turn = "left" }
KEY_8 = { knob = "enc", turn = "down" }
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
	if p.Engine.Knobs[0].Name != "bend" {
		t.Errorf("knobs are not in order of their names: %+v", p.Engine.Knobs)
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
		{"[knobs.k]\ncc = 1\npitch_bend = true\n", "either cc or pitch_bend"},
		{"[knobs.k]\nstarts_at = 3\n", "either cc or pitch_bend"},
		{"[knobs.k]\npitch_bend = true\nstarts_at = 3\n", "rests in the middle"},
		{"[knobs.k]\ncc = 1\nstarts_at = 3\ncentered = true\n", "not both"},
		{"[knobs.k]\ncc = 1\non_release = \"back\"\n", "on_release: unknown"},
		{"[knobs.k]\ncc = 1\nglide = \"soon\"\n", "glide \"soon\""},
		{"[knobs.k]\ncc = 1\nglide = \"11s\"\n", "glide \"11s\""},
		{"[knobs.k]\ncc = 1\noutput = \"sideways\"\n", "unknown output"},
		{"[knobs.k]\ncc = 1\nencoding = \"twos\"\n", "for output = \"endless\""},
		{"[knobs.k]\ncc = 1\noutput = \"endless\"\nencoding = \"gray\"\n", "unknown encoding"},
		{"[knobs.k]\ncc = 1\ncolour = 3\n", "unknown setting \"colour\""},
		{"[knobs.k]\ncc = 1\npointer_input = \"sideways\"\n", "unknown pointer input"},
		{"[knobs.k]\ncc = 1\npointer_input = \"absolute\"\n", "neither is endless"},
		{"[knobs.k]\nx = { cc = 1, output = \"endless\" }\ny = { cc = 2 }\npointer_input = \"absolute\"\n", "neither is endless"},
		{"[knobs.k]\nx = { cc = 1, pointer_input = \"absolute\" }\ny = { cc = 2 }\n", "unknown setting \"pointer_input\""},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", grip = \"latch\" }\n", "use while_held or toggle"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", step = \"up\", grip = \"toggle\" }\n", "grip is for a key that hands"},
		{"[knobs.k]\nx = { cc = 1 }\n", "both x and y"},
		{"[knobs.k]\nx = { cc = 1 }\ny = { cc = 2, swell = true }\n", "unknown setting \"swell\""},
		{"[knobs.k]\nx = { cc = 1 }\ny = { cc = 2, encoding = \"twos\" }\n", "for output = \"endless\""},
		{"[knobs.k]\nx = { pitch_bend = true }\ny = { cc = 2 }\noutput = \"endless\"\n", "pitch bend cannot be endless"},
		{"[knobs.k]\nx = { cc = 1, output = \"endless\", on_release = \"returns\" }\ny = { cc = 2 }\n", "no place to rest at"},
		{"[knobs.k]\nx = { cc = 1, output = \"endless\" }\ny = { cc = 2 }\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", set = 1 }\n", "no value to be set to"},
		{"[knobs.\"a b\"]\ncc = 1\n", "letters, digits and _"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"other\" }\n", "no knob \"other\""},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", set = 1, step = \"up\" }\n", "either steps, turns or sets"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", swell = true }\n", "unknown setting \"swell\""},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", step = \"left\" }\n", "left and right are for an XY knob"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", set = 200 }\n", "outside 0 to 127"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", set = [1, 2] }\n", "[x, y] for an XY knob"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", turn = \"left\" }\n", "left and right are for an XY knob"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", channel_offset = 1 }\n", "belongs to the knob"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", turn = \"up\", foo = 1 }\n", "unknown setting \"foo\""},
		{"[[layout]]\nname = \"L\"\n[layout.bindings]\nABS_X = { cc = 1, latch = true }\n", "latch and value are for a key"},
		{"[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { cc = 1, value = 0 }\n", "value is 0"},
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
[knobs.pad]
x = { pitch_bend = true }
y = { cc = 1, output = "endless", encoding = "twos", on_release = "stays", glide = "0s" }
on_release = "returns"
glide = "50ms"

[knobs.both]
x = { cc = 2 }
y = { cc = 3, output = "absolute" }
output = "endless"

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { knob = "pad" }
KEY_B = { knob = "pad", on_release = "returns" }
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
		if got := p.Engine.Knobs[i]; got != w {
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
	if !strings.Contains(string(text), "[knobs.alike]\nx = { cc = 5 }\ny = { cc = 6 }\non_release = \"returns\"\n") {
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
