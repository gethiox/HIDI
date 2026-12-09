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
start = 64
release = "rest"
glide = "150ms"

[knobs.bend]
pitch_bend = true
channel_offset = 1

[knobs.mod]
cc = 1
centered = true

[knobs.enc]
cc = 20
output = "relative"
encoding = "twos"

[knobs.pad]
x = { cc = 74 }
y = { cc = 71, start = 32 }

[[layout]]
name = "Piano"

[layout.bindings]
KEY_F1 = { knob = "cutoff" }
KEY_F2 = { knob = "cutoff", turn = "up" }
KEY_F3 = { knob = "cutoff", turn = "down", release = "stay", glide = "0s" }
KEY_1 = { knob = "cutoff", set = 127 }
KEY_2 = { knob = "bend", set = -8192 }
KEY_3 = { knob = "bend", set = 8191 }
KEY_4 = { knob = "pad", set = [0, 127] }
KEY_5 = { knob = "pad", set = 127 }
KEY_6 = { knob = "mod", swell = true }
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
		"cutoff": {Name: "cutoff", X: engine.KnobAxis{Controller: 74, Rest: 64.0 / 127}, Release: engine.ReleaseRest, Glide: 150 * time.Millisecond},
		"bend":   {Name: "bend", X: engine.KnobAxis{PitchBend: true, ChannelOffset: 1, Rest: 0.5}},
		"mod":    {Name: "mod", X: engine.KnobAxis{Controller: 1, Rest: 0.5}},
		"enc":    {Name: "enc", X: engine.KnobAxis{Controller: 20}, Encoding: engine.EncodingTwos},
		"pad":    {Name: "pad", XY: true, X: engine.KnobAxis{Controller: 74}, Y: engine.KnobAxis{Controller: 71, Rest: 32.0 / 127}},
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
		"KEY_1":     engine.KnobAction{Knob: "cutoff", Role: engine.KnobSet, Set: [2]float64{1, 0}},
		"KEY_2":     engine.KnobAction{Knob: "bend", Role: engine.KnobSet, Set: [2]float64{0, 0}},
		"KEY_3":     engine.KnobAction{Knob: "bend", Role: engine.KnobSet, Set: [2]float64{1, 0}},
		"KEY_4":     engine.KnobAction{Knob: "pad", Role: engine.KnobSet, Set: [2]float64{0, 1}},
		"KEY_5":     engine.KnobAction{Knob: "pad", Role: engine.KnobSet, Set: [2]float64{1, 1}},
		"KEY_6":     engine.KnobAction{Knob: "mod", Role: engine.KnobSwell},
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
		{"[knobs.k]\nstart = 3\n", "either cc or pitch_bend"},
		{"[knobs.k]\npitch_bend = true\nstart = 3\n", "rests in the middle"},
		{"[knobs.k]\ncc = 1\nstart = 3\ncentered = true\n", "not both"},
		{"[knobs.k]\ncc = 1\nrelease = \"back\"\n", "unknown release"},
		{"[knobs.k]\ncc = 1\nglide = \"soon\"\n", "glide \"soon\""},
		{"[knobs.k]\ncc = 1\nglide = \"11s\"\n", "glide \"11s\""},
		{"[knobs.k]\ncc = 1\noutput = \"sideways\"\n", "unknown output"},
		{"[knobs.k]\ncc = 1\nencoding = \"twos\"\n", "for output = \"relative\""},
		{"[knobs.k]\ncc = 1\noutput = \"relative\"\nencoding = \"gray\"\n", "unknown encoding"},
		{"[knobs.k]\ncc = 1\ncolour = 3\n", "unknown setting \"colour\""},
		{"[knobs.k]\nx = { cc = 1 }\n", "both x and y"},
		{"[knobs.k]\nx = { cc = 1 }\ny = { cc = 2, glide = \"1s\" }\n", "unknown setting \"glide\""},
		{"[knobs.\"a b\"]\ncc = 1\n", "letters, digits and _"},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"other\" }\n", "no knob \"other\""},
		{"[knobs.k]\ncc = 1\n[[layout]]\nname = \"L\"\n[layout.bindings]\nKEY_A = { knob = \"k\", set = 1, swell = true }\n", "either turns, sets or swells"},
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
