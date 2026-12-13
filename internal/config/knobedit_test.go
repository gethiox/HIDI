package config

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/engine"
)

const knobEditProfile = `schema = 1
name = "Knobs"

[vknobs.cutoff]
cc = 74 # the filter
starts_at = 64
glide = "150ms"

# The first layout.
[[layout]]
name = "Default"

[layout.bindings]
KEY_A = { vknob = "cutoff" }
`

func TestPutKnob(t *testing.T) {
	// A knob that is there keeps its lines and their notes; what it no
	// longer has goes, and what it has anew goes behind the rest.
	out, err := PutKnob([]byte(knobEditProfile), engine.Knob{Name: "cutoff", X: engine.KnobAxis{Controller: 71, Release: engine.ReleaseReturn}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(knobEditProfile, "cc = 74 # the filter\nstarts_at = 64\nglide = \"150ms\"\n", "cc = 71 # the filter\non_release = \"returns\"\n", 1)
	if string(out) != want {
		t.Errorf("changed:\n%s\nwant:\n%s", out, want)
	}

	// A controller that becomes the pitch bend loses its start in the
	// same change: the two together are no knob.
	out, err = PutKnob([]byte(knobEditProfile), engine.Knob{Name: "cutoff", X: engine.KnobAxis{PitchBend: true, Rest: 0.5}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "[vknobs.cutoff]\npitch_bend = true\n\n# The first layout.") {
		t.Errorf("to the pitch bend:\n%s", out)
	}

	// A new knob goes behind the others; an XY knob writes its values on
	// a line each.
	pad := engine.Knob{Name: "pad", XY: true, X: engine.KnobAxis{Controller: 20, Rest: 0.5, Glide: time.Second}, Y: engine.KnobAxis{Controller: 21, Rest: 1, Glide: time.Second}}
	out, err = PutKnob([]byte(knobEditProfile), pad)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "glide = \"150ms\"\n\n[vknobs.pad]\nx = { cc = 20, centered = true }\ny = { cc = 21, starts_at = 127 }\nglide = \"1s\"\n\n# The first layout.") {
		t.Errorf("a new XY knob:\n%s", out)
	}
	p, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Engine.Knobs[1]; got != pad {
		t.Errorf("read back %+v, want %+v", got, pad)
	}

	// The first knob of a profile goes before its first layout, above
	// the note that stands over it.
	plain := strings.Replace(knobEditProfile, "[vknobs.cutoff]\ncc = 74 # the filter\nstarts_at = 64\nglide = \"150ms\"\n\n", "", 1)
	plain = strings.Replace(plain, "KEY_A = { vknob = \"cutoff\" }\n", "", 1)
	out, err = PutKnob([]byte(plain), engine.Knob{Name: "enc", X: engine.KnobAxis{Controller: 16, Encoding: engine.EncodingTwos}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "name = \"Knobs\"\n\n[vknobs.enc]\ncc = 16\noutput = \"endless\"\nencoding = \"twos\"\n\n# The first layout.\n[[layout]]") {
		t.Errorf("the first knob:\n%s", out)
	}

	// A knob that is no knob is not written.
	if _, err := PutKnob([]byte(knobEditProfile), engine.Knob{Name: "bad name"}); err == nil {
		t.Error("a name with a space was taken")
	}
	if _, err := PutKnob([]byte(knobEditProfile), engine.Knob{Name: "cutoff", X: engine.KnobAxis{PitchBend: true, Encoding: engine.EncodingOffset}}); err == nil {
		t.Error("an endless pitch bend was taken")
	}

	// Values written as tables of their own are changed by hand.
	sub := strings.Replace(knobEditProfile, "[vknobs.cutoff]\ncc = 74 # the filter\nstarts_at = 64\nglide = \"150ms\"\n", "[vknobs.cutoff]\n[vknobs.cutoff.x]\ncc = 1\n[vknobs.cutoff.y]\ncc = 2\n", 1)
	if _, err := Parse([]byte(sub)); err != nil {
		t.Fatal(err)
	}
	if _, err := PutKnob([]byte(sub), engine.Knob{Name: "cutoff", X: engine.KnobAxis{Controller: 5}}); !errors.Is(err, ErrNotEditable) {
		t.Errorf("tables of its values: %v", err)
	}
}

func TestRemoveKnob(t *testing.T) {
	if _, err := RemoveKnob([]byte(knobEditProfile), "cutoff"); err == nil {
		t.Error("a knob that a key is bound to was taken out")
	}
	text := strings.Replace(knobEditProfile, "KEY_A = { vknob = \"cutoff\" }\n", "", 1)
	out, err := RemoveKnob([]byte(text), "cutoff")
	if err != nil {
		t.Fatal(err)
	}
	if want := "schema = 1\nname = \"Knobs\"\n\n# The first layout.\n[[layout]]"; !strings.HasPrefix(string(out), want) {
		t.Errorf("taken out:\n%s", out)
	}
	if again, err := RemoveKnob(out, "cutoff"); err != nil || string(again) != string(out) {
		t.Errorf("a knob that is not there: %v", err)
	}
}

// A knob the touchpad places says so last, and loses the line when it
// goes back to moving as the mouse does.
func TestPutKnobTouchpad(t *testing.T) {
	pad := engine.Knob{Name: "pad", XY: true, X: engine.KnobAxis{Controller: 20}, Y: engine.KnobAxis{Controller: 21}, PointerInput: engine.PointerAbsolute}
	out, err := PutKnob([]byte(knobEditProfile), pad)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "[vknobs.pad]\nx = { cc = 20 }\ny = { cc = 21 }\npointer_input = \"absolute\"\n") {
		t.Errorf("placed by the touchpad:\n%s", out)
	}
	p, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Engine.Knobs[1]; got != pad {
		t.Errorf("read back\n got: %+v\nwant: %+v", got, pad)
	}
	pad.PointerInput = engine.PointerRelative
	if out, err = PutKnob(out, pad); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "pointer_input") {
		t.Errorf("moved as the mouse does, still says touchpad:\n%s", out)
	}
}
