package config

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/engine"
)

func knobsOf(p *Profile) []string {
	names := make([]string, len(p.Engine.Knobs))
	for i, k := range p.Engine.Knobs {
		names[i] = k.Name
	}
	return names
}

const orderProfile = `schema = 1
name = "Order"

# --- my knobs ---

# the filter
[vknobs.zulu] # zed
name = "Zed \"one\""
cc = 74 # cutoff
# a note in the table
starts_at = 3
# above alpha
[vknobs.alpha]
x = { cc = 1 }

y = { cc = 2 }

# between them

[vknobs.vknob2]
[vknobs.vknob2.x]
cc = 5
[vknobs.vknob2.y]
cc = 6

[defaults]
channel = 2

[vknobs.vknob10]
pitch_bend = true
channel = 16

[[layout]]
name = "L"
[layout.bindings]
KEY_A = { vknob = "zulu" }
KEY_B = { vknob = "alpha", set = [1, 2] }
KEY_C = { vknob = "vknob10", step = "up" }
`

// The knobs come in the order the file has them, however it writes them,
// and each exactly once.
func TestKnobOrderOfFile(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{orderProfile, "zulu alpha vknob2 vknob10"},
		{"[vknobs]\nb = { cc = 1 }\na = { cc = 2 }\n", "b a"},
		{"vknobs = { b = { cc = 1 }, a.cc = 2 }\n", "b a"},
		{"vknobs.b.cc = 1\nvknobs.a.cc = 2\nvknobs.b.starts_at = 5\n", "b a"},
		{"[vknobs]\nb.cc = 1\n[vknobs.\"a\"]\ncc = 2\n[vknobs . 'c' ]\ncc = 3\n", "b a c"},
		{"[vknobs.b.x]\ncc = 1\n[vknobs.a]\ncc = 2\n[vknobs.b.y]\ncc = 3\n", "b a"},
	} {
		text := c.text
		if !strings.HasPrefix(text, "schema") {
			text = "schema = 1\n" + text + "[[layout]]\nname = \"L\"\n"
		}
		p, err := Parse([]byte(text))
		if err != nil {
			t.Errorf("%v\n%s", err, text)
			continue
		}
		if got := strings.Join(knobsOf(p), " "); got != c.want {
			t.Errorf("got %s, want %s of\n%s", got, c.want, text)
		}
	}
}

func TestMoveKnob(t *testing.T) {
	out, err := MoveKnob([]byte(orderProfile), "alpha", 0)
	if err != nil {
		t.Fatal(err)
	}
	zulu := "# the filter\n[vknobs.zulu] # zed\nname = \"Zed \\\"one\\\"\"\ncc = 74 # cutoff\n# a note in the table\nstarts_at = 3\n"
	alpha := "# above alpha\n[vknobs.alpha]\nx = { cc = 1 }\n\ny = { cc = 2 }\n"
	if want := strings.Replace(orderProfile, zulu+alpha, alpha+zulu, 1); string(out) != want {
		t.Errorf("moved:\n%s\nwant:\n%s", out, want)
	}

	// A file that ends in a knob's table, with no line end.
	out, err = MoveKnob([]byte("schema = 1\r\n[[layout]]\r\nname = \"L\"\r\n[vknobs.a]\r\ncc = 1\r\n\r\n[vknobs.b]\r\ncc = 2"), "b", 0)
	if want := "schema = 1\r\n[[layout]]\r\nname = \"L\"\r\n[vknobs.b]\r\ncc = 2\r\n\r\n[vknobs.a]\r\ncc = 1\r\n"; err != nil || string(out) != want {
		t.Errorf("at the end of the file: %v\n%q\nwant\n%q", err, out, want)
	}

	// Past either end is the end; to where it is, is no change.
	if out, err = MoveKnob([]byte(orderProfile), "zulu", -5); err != nil || string(out) != orderProfile {
		t.Errorf("moved to where it is: %v\n%s", err, out)
	}
	if out, err = MoveKnob([]byte(orderProfile), "zulu", 99); err != nil {
		t.Error(err)
	} else if p, _ := Parse(out); strings.Join(knobsOf(p), " ") != "alpha vknob2 vknob10 zulu" {
		t.Errorf("moved to the end: %v", knobsOf(p))
	}
	if _, err := MoveKnob([]byte(orderProfile), "none", 0); err == nil {
		t.Error("a knob that is not there was moved")
	}

	// What is written in a way only a person changes is refused, not
	// changed into something else.
	for _, text := range []string{
		"schema = 1\n[vknobs]\nb = { cc = 1 }\na = { cc = 2 }\n",
		"schema = 1\nvknobs.b.cc = 1\nvknobs.a.cc = 2\n",
		"schema = 1\n[vknobs]\nb.cc = 1\n[vknobs.a]\ncc = 2\n",
		"schema = 1\n[vknobs.b.x]\ncc = 1\n[vknobs.a]\ncc = 2\n[vknobs.b.y]\ncc = 3\n",
		"schema = 1\n[vknobs.\"b\"]\ncc = 1\n[vknobs.a]\ncc = 2\n",
	} {
		text += "[[layout]]\nname = \"L\"\n"
		if out, err := MoveKnob([]byte(text), "a", 0); !errors.Is(err, ErrNotEditable) {
			t.Errorf("%v:\n%s\nmade of\n%s", err, out, text)
		}
	}
}

// Whatever moves are made, in whatever order, the profile stays the same
// but for the order, no line of the file is lost or made, and the moves
// back lead back to the same text.
func TestMoveKnobKeepsAll(t *testing.T) {
	sorted := func(text []byte) string {
		lines := strings.Split(string(text), "\n")
		slices.Sort(lines)
		return strings.Join(lines, "\n")
	}
	rnd := rand.New(rand.NewPCG(1, 2))
	for _, start := range []string{orderProfile, strings.ReplaceAll(orderProfile, "\n", "\r\n")} {
		first, err := Parse([]byte(start))
		if err != nil {
			t.Fatal(err)
		}
		text, order := []byte(start), knobsOf(first)
		for range 200 {
			from, to := rnd.IntN(len(order)), rnd.IntN(len(order))
			name := order[from]
			out, err := MoveKnob(text, name, to)
			if err != nil {
				t.Fatalf("%s to %d: %v\n%s", name, to, err, text)
			}
			order = slices.Insert(slices.Delete(order, from, from+1), to, name)
			p, err := Parse(out)
			if err != nil {
				t.Fatal(err)
			}
			if got := knobsOf(p); !slices.Equal(got, order) {
				t.Fatalf("got %v, want %v", got, order)
			}
			if sorted(out) != sorted([]byte(start)) {
				t.Fatalf("lines came or went:\n%s", out)
			}
			p.Engine.Knobs = byName(p.Engine.Knobs)
			was := *first
			was.Engine.Knobs = byName(first.Engine.Knobs)
			if !Same(p, &was) {
				t.Fatalf("more than the order changed:\n%s", out)
			}
			if back, err := MoveKnob(out, name, from); err != nil || string(back) != string(text) {
				t.Fatalf("moved back: %v\n%s\nwant\n%s", err, back, text)
			}
			text = out
		}
	}
}

// A profile whose knobs are in another order is another file to save, so
// that a new order is not dropped as no change.
func TestSameMindsKnobOrder(t *testing.T) {
	out, err := MoveKnob([]byte(orderProfile), "zulu", 1)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := Parse([]byte(orderProfile))
	b, _ := Parse(out)
	if Same(a, b) {
		t.Error("another order of the knobs counts as the same profile")
	}
}

// The name and the channel a knob has of its own are written and read.
func TestPutKnobNameAndChannel(t *testing.T) {
	k := engine.Knob{Name: "cutoff", Label: `Filter "\ ü 音 #]`, X: engine.KnobAxis{Controller: 74, Channel: 10}}
	out, err := PutKnob([]byte(knobEditProfile), k)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "[vknobs.cutoff]\nname = \"Filter \\\"\\\\ ü 音 #]\"\ncc = 74 # the filter\nchannel = 10\n") {
		t.Errorf("written:\n%s", out)
	}
	p, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if p.Engine.Knobs[0] != k {
		t.Errorf("read back %+v, want %+v", p.Engine.Knobs[0], k)
	}
	if got := k.Title(); got != `cutoff: "Filter "\ ü 音 #]"` {
		t.Errorf("shown as %s", got)
	}
	// Each value of an XY knob has a channel of its own.
	pad := engine.Knob{Name: "pad", XY: true, X: engine.KnobAxis{Controller: 1, Channel: 3}, Y: engine.KnobAxis{PitchBend: true, Rest: 0.5, Channel: 16}}
	if out, err = PutKnob(out, pad); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "x = { cc = 1, channel = 3 }\ny = { pitch_bend = true, channel = 16 }\n") {
		t.Errorf("the channels of an XY knob:\n%s", out)
	}
	// Taken away again, the lines go.
	k.Label, k.X.Channel = "", 0
	if out, err = PutKnob(out, k); err != nil || !strings.Contains(string(out), "[vknobs.cutoff]\ncc = 74 # the filter\n\n[vknobs.pad]") {
		t.Errorf("without a name: %v\n%s", err, out)
	}
	k.Label = "a\nb"
	if _, err = PutKnob(out, k); err == nil {
		t.Error("a name of two lines was written")
	}
}
