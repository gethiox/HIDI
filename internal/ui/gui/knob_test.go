package gui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/ipc"
)

// A controller or a pitch bend changed in the window keeps the options the
// window does not show: a latch, a value of its own and a glide; a key of
// a knob keeps how it lets go and glides when it turns the other way.
func TestProfileDocKeepsWhatItDoesNotShow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knobs.toml")
	if err := os.WriteFile(path, []byte(`schema = 1
name = "Knobs"

[vknobs.cutoff]
cc = 74

[[layout]]
name = "Default"

[layout.bindings]
KEY_SPACE = { cc = 64, latch = true, value = 100, glide = "150ms" }
KEY_B = { pitch_bend = true, glide = "1s" }
KEY_C = { vknob = "cutoff", turn = "up" }
KEY_D = { vknob = "cutoff", turn = "down", on_release = "returns", glide = "0s" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	layout := doc.Layouts()[0]
	space, b, c, d := control.Key(57), control.Key(48), control.Key(46), control.Key(32)
	if err := doc.SetController(layout, space, 65, Shape{}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetBend(layout, b, Shape{}); err != nil {
		t.Fatal(err)
	}
	if r := doc.Role(layout, c); r.Kind != RoleKnob || r.Text != "cutoff↑" {
		t.Errorf("the knob's key: %+v", r)
	}
	if err := doc.SetKnobAt(layout, Whole(d), KnobKey{Name: "cutoff", Role: engine.KnobTurn, Direction: engine.DirectionUp}); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetController(layout, c, 1, Shape{}); err != nil {
		t.Fatalf("a knob's key cannot become a controller: %v", err)
	}
	if err := doc.Save(); err != nil {
		t.Fatal(err)
	}
	again, err := OpenProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := map[control.Code]engine.Action{}
	for _, bd := range again.Profile.Engine.Layouts[0].Bindings {
		got[bd.Source.Code] = bd.Action
	}
	if want := (engine.ControlChange{Controller: 65, Latch: true, Value: 100, Glide: 150 * time.Millisecond}); got[space] != want {
		t.Errorf("KEY_SPACE = %+v, want %+v", got[space], want)
	}
	if want := (engine.PitchBend{Glide: time.Second}); got[b] != want {
		t.Errorf("KEY_B = %+v, want %+v", got[b], want)
	}
	if want := (engine.ControlChange{Controller: 1}); got[c] != want {
		t.Errorf("KEY_C = %+v, want %+v", got[c], want)
	}
	if want := (engine.KnobAction{Knob: "cutoff", Role: engine.KnobTurn, Direction: engine.DirectionUp, Release: engine.ReleaseReturn, OwnGlide: true}); got[d] != want {
		t.Errorf("KEY_D = %+v, want %+v", got[d], want)
	}
}

// Knobs are made, changed and taken out in the window, and keys bound to
// them in every way a key moves one.
func TestProfileDocKnobs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knobs.toml")
	if err := os.WriteFile(path, []byte(`schema = 1
name = "Knobs"

[[layout]]
name = "Default"

[layout.bindings]
KEY_A = { cc = 1 }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	layout := doc.Layouts()[0]
	name, err := doc.NewKnob()
	if err != nil {
		t.Fatal(err)
	}
	// The modulation wheel is taken by KEY_A: the knob has the next.
	if k, _ := doc.knob(name); name != "vknob1" || k.X.Controller != 2 || k.XY {
		t.Fatalf("new knob %q: %+v", name, k)
	}
	if again, _ := doc.NewKnob(); again != "vknob2" {
		t.Errorf("the second new knob is %q", again)
	}
	keyB, keyC, keyD := control.Key(48), control.Key(46), control.Key(32)
	for _, step := range []struct {
		code control.Code
		key  KnobKey
		text string
	}{
		{keyB, KnobKey{Name: name}, "vknob1"},
		{keyC, KnobKey{Name: name, Role: engine.KnobTurn, Direction: engine.DirectionLeft}, "vknob1↑"}, // no left on one value
		{keyD, KnobKey{Name: name, Role: engine.KnobSet, Set: [2]int{100, 5}}, "vknob1=100"},
	} {
		if err := doc.SetKnobAt(layout, Whole(step.code), step.key); err != nil {
			t.Fatal(err)
		}
		if r := doc.Role(layout, step.code); r.Kind != RoleKnob || r.Short() != step.text {
			t.Errorf("%v: %+v, want %q", step.code, r, step.text)
		}
	}
	// The knob becomes an XY knob on the pitch bend and a controller:
	// a key that sets it by one number sets both values to it.
	xy := engine.Knob{Name: name, XY: true, X: engine.KnobAxis{PitchBend: true, Rest: 0.5, Release: engine.ReleaseReturn}, Y: engine.KnobAxis{Controller: 3, Rest: 0.5, Release: engine.ReleaseReturn}}
	if err := doc.PutKnob(xy); err != nil {
		t.Fatal(err)
	}
	if err := doc.SetKnobAt(layout, Whole(keyD), KnobKey{Name: name, Role: engine.KnobSet, Set: [2]int{-8192, 127}}); err != nil {
		t.Fatal(err)
	}
	if r := doc.Role(layout, keyD); r.Short() != "vknob1=-8192,127" {
		t.Errorf("set on the XY knob: %q", r.Short())
	}
	if err := doc.SetKnobAt(layout, Whole(keyC), KnobKey{Name: name, Role: engine.KnobStep, Direction: engine.DirectionRight}); err != nil {
		t.Fatal(err)
	}
	if r := doc.Role(layout, keyC); r.Short() != "vknob1▶" {
		t.Errorf("a step right on the XY knob: %q", r.Short())
	}
	uses := doc.KnobUses(name)
	if len(uses) != 3 || uses[0].At != Whole(keyB) || uses[2].Role.Short() != "vknob1=-8192,127" {
		t.Errorf("uses: %+v", uses)
	}
	// Taking the knob out takes its keys' lines with it.
	if err := doc.RemoveKnob(name); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.knob(name); ok || len(doc.KnobUses(name)) != 0 || doc.Role(layout, keyB).Kind != RoleNone {
		t.Errorf("after taking it out:\n%s", doc.Text())
	}
	if doc.Role(layout, control.Key(30)).Kind != RoleController {
		t.Error("KEY_A lost its controller")
	}
}

// A knob changed in the window takes the controls bound to it along: what
// they do is fitted to the knob as it is now, in the same change.
func TestPutKnobFitsItsControls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knobs.toml")
	if err := os.WriteFile(path, []byte(`schema = 1
name = "Knobs"

[vknobs.pad]
x = { cc = 20 }
y = { cc = 21 }

[vknobs.bend]
pitch_bend = true

[[layout]]
name = "Default"

[layout.bindings]
KEY_A = { vknob = "pad", set = [0, 127] } # the corner
KEY_B = { vknob = "pad", turn = "left" }
KEY_C = { vknob = "pad", turn = "up", on_release = "returns", glide = "0s" }
KEY_D = { vknob = "bend", set = -8192 }
KEY_E = { vknob = "bend", step = "down" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	layout := doc.Layouts()[0]
	// To one value: the corner is the X's place, left is up.
	if err := doc.PutKnob(engine.Knob{Name: "pad", X: engine.KnobAxis{Controller: 20}}); err != nil {
		t.Fatal(err)
	}
	for code, want := range map[control.Code]string{control.Key(30): "pad=0", control.Key(48): "pad↑", control.Key(46): "pad↑"} {
		if got := doc.Role(layout, code).Short(); got != want {
			t.Errorf("%v: %q, want %q", code, got, want)
		}
	}
	if !strings.Contains(string(doc.Text()), `KEY_A = { vknob = "pad", set = 0 } # the corner`) {
		t.Errorf("KEY_A lost its place or its note:\n%s", doc.Text())
	}
	// Endless: what lets go and glides of a key goes.
	if err := doc.PutKnob(engine.Knob{Name: "pad", X: engine.KnobAxis{Controller: 20, Encoding: engine.EncodingOffset}}); err != nil {
		t.Fatal(err)
	}
	if r := doc.Role(layout, control.Key(46)); r.More != "" || r.Short() != "pad↑" {
		t.Errorf("the turning key of an endless knob: %+v", r)
	}
	if r := doc.Role(layout, control.Key(30)); r.Short() != "pad" {
		t.Errorf("the setting key of an endless knob: %q", r.Short())
	}
	// The pitch bend becomes a controller: its bottom stays the bottom,
	// and the step stays.
	if err := doc.PutKnob(engine.Knob{Name: "bend", X: engine.KnobAxis{Controller: 1}}); err != nil {
		t.Fatal(err)
	}
	if got := doc.Role(layout, control.Key(32)).Short(); got != "bend=0" {
		t.Errorf("KEY_D: %q", got)
	}
	if got := doc.Role(layout, control.Key(18)).Short(); got != "bend▼" {
		t.Errorf("KEY_E: %q", got)
	}
	// One change, taken back at once.
	if !doc.Undo() || doc.Role(layout, control.Key(32)).Short() != "bend=-8192" {
		t.Error("the change is not one step of undo")
	}
}

// A control that grips a knob does so while held, or from one press to
// the next; a knob a touchpad places goes back to moving as a mouse moves
// it when it can no longer be placed.
func TestToggledGripAndTouchpad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "knobs.toml")
	if err := os.WriteFile(path, []byte(`schema = 1
name = "Knobs"

[vknobs.pad]
x = { cc = 20 }
y = { cc = 21 }
pointer_input = "absolute"

[[layout]]
name = "Default"

[layout.bindings]
KEY_A = { vknob = "pad", grip = "toggle" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	layout := doc.Layouts()[0]
	keyA := control.Key(30)
	if r := doc.Role(layout, keyA); !r.Knob.Toggle || r.Short() != "pad•" {
		t.Errorf("a toggled grip: %+v", r)
	}
	// A step does not toggle.
	if err := doc.SetKnobAt(layout, Whole(keyA), KnobKey{Name: "pad", Role: engine.KnobStep, Toggle: true}); err != nil {
		t.Fatal(err)
	}
	if r := doc.Role(layout, keyA); r.Knob.Toggle {
		t.Errorf("a step toggles: %+v", r)
	}
	if err := doc.SetKnobAt(layout, Whole(keyA), KnobKey{Name: "pad", Toggle: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc.Text()), `KEY_A = { vknob = "pad", grip = "toggle" }`) {
		t.Errorf("the toggle written:\n%s", doc.Text())
	}
	// One value: no touchpad places it.
	if err := doc.PutKnob(engine.Knob{Name: "pad", X: engine.KnobAxis{Controller: 20}, PointerInput: engine.PointerAbsolute}); err != nil {
		t.Fatal(err)
	}
	if k, _ := doc.knob("pad"); k.PointerInput != engine.PointerRelative || strings.Contains(string(doc.Text()), "pointer_input") {
		t.Errorf("a knob of one value placed by the touchpad: %+v\n%s", k, doc.Text())
	}
}

// A control made a controller by the first click is given one no knob
// sends; a new knob one that nothing sends.
func TestFreeController(t *testing.T) {
	path := filepath.Join(t.TempDir(), "free.toml")
	if err := os.WriteFile(path, []byte(`schema = 1
name = "Free"

[vknobs.k]
cc = 1

[[layout]]
name = "Default"

[layout.bindings]
KEY_A = { cc = 2 }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenProfile(path)
	if err != nil {
		t.Fatal(err)
	}
	if c := doc.FreeController(true); c != 2 {
		t.Errorf("for a control: %d, want 2", c)
	}
	if c := doc.FreeController(false); c != 3 {
		t.Errorf("for a knob: %d, want 3", c)
	}
}

// A knob shows where it stands as the device that plays with the profile
// says, and else where it starts.
func TestKnobNow(t *testing.T) {
	cutoff := engine.Knob{Name: "cutoff", X: engine.KnobAxis{Controller: 74, Rest: 0.5}}
	pad := engine.Knob{Name: "pad", XY: true, X: engine.KnobAxis{Controller: 20}, Y: engine.KnobAxis{PitchBend: true, Rest: 0.5}}
	device := &ipc.Instrument{ProfileFile: "/p.toml", Controllers: []ipc.Controller{
		{Number: 74, Value: 90, Known: true, Knob: "cutoff"},
		{Number: 20, Value: 3, Known: true, Knob: "pad"},
		{Bend: true, Value: -100, Known: true, Knob: "pad", Y: true},
	}}
	if now, live := KnobNow(cutoff, device, "/p.toml"); !live || len(now) != 1 || now[0].Value != 90 {
		t.Errorf("cutoff, live: %+v, %v", now, live)
	}
	if now, live := KnobNow(pad, device, "/p.toml"); !live || len(now) != 2 || now[0].Value != 3 || now[1].Value != -100 {
		t.Errorf("pad, live: %+v, %v", now, live)
	}
	// Another profile's device, and none: where it starts.
	if now, live := KnobNow(cutoff, device, "/other.toml"); live || len(now) != 1 || now[0].Value != 64 || now[0].Known {
		t.Errorf("cutoff, another profile: %+v, %v", now, live)
	}
	if now, live := KnobNow(pad, nil, "/p.toml"); live || len(now) != 2 || now[1].Value != 0 || !now[1].Bend || !now[1].Y {
		t.Errorf("pad, no device: %+v, %v", now, live)
	}
	// A knob the page has just made XY, before the device has its Y: it
	// still plays, and the Y is not known yet.
	xy := cutoff
	xy.XY, xy.Y = true, engine.KnobAxis{Controller: 75}
	if now, live := KnobNow(xy, device, "/p.toml"); !live || len(now) != 2 || now[0].Value != 90 || now[1].Known || now[1].Number != 75 || !now[1].Y {
		t.Errorf("cutoff made XY: %+v, %v", now, live)
	}
	// Endless: it stands nowhere, and is never known.
	if now, _ := KnobNow(engine.Knob{Name: "enc", X: engine.KnobAxis{Encoding: engine.EncodingTwos}}, device, "/p.toml"); len(now) != 1 || now[0].Known {
		t.Errorf("endless: %+v", now)
	}
}

// knobsText is a profile with knobs in an order of its own, comments and a
// key for each.
const knobsText = `schema = 1
name = "Knobs"

# the filter
[vknobs.zeta]
cc = 20

[vknobs.alpha]
cc = 21

[vknobs.mid]
name = "Middle"
x = { cc = 22 }
y = { cc = 23, channel = 4 }

[[layout]]
name = "Default"

[layout.bindings]
KEY_A = { vknob = "zeta" }
KEY_B = { vknob = "alpha", turn = "up" }
KEY_C = { vknob = "mid" }
`

func knobNamesOf(doc *ProfileDoc) string {
	var names []string
	for _, k := range doc.Knobs() {
		names = append(names, k.Name)
	}
	return strings.Join(names, " ")
}

// Knobs are listed in the order of the file and moved within it: what
// every key does stays, and taking it back gives the very same text.
func TestMoveKnob(t *testing.T) {
	doc := openText(t, knobsText)
	if got := knobNamesOf(doc); got != "zeta alpha mid" {
		t.Fatalf("knobs %q, want the order of the file", got)
	}
	before := doc.Layouts()
	roles := func() (out []Role) {
		for _, n := range []uint16{30, 48, 46} {
			out = append(out, doc.Role(before[0], control.Key(n)))
		}
		return out
	}
	was := roles()
	for _, step := range []struct {
		name string
		by   int
		want string
	}{
		{"zeta", 1, "alpha zeta mid"},
		{"mid", -1, "alpha mid zeta"},
		{"mid", -1, "mid alpha zeta"},
		{"mid", 1, "alpha mid zeta"},
		{"zeta", -2, "zeta alpha mid"},
	} {
		if err := doc.MoveKnob(step.name, step.by); err != nil {
			t.Fatal(err)
		}
		if got := knobNamesOf(doc); got != step.want {
			t.Fatalf("%s moved by %d: %q, want %q", step.name, step.by, got, step.want)
		}
		if now := roles(); !slices.Equal(now, was) {
			t.Fatalf("%s moved by %d changed the keys: %+v, were %+v", step.name, step.by, now, was)
		}
	}
	if err := doc.MoveKnob("nobody", 1); err == nil {
		t.Error("a knob that is not there was moved")
	}
	for doc.Undo() {
	}
	if string(doc.Text()) != knobsText || doc.Dirty() {
		t.Errorf("after taking it all back:\n%s", doc.Text())
	}
}

// A knob is given a name beside the one its keys go by, keeps it through
// other changes, and loses it again.
func TestLabelKnob(t *testing.T) {
	doc := openText(t, knobsText)
	if k, _ := doc.knob("mid"); k.Title() != `mid: "Middle"` {
		t.Errorf("title %q", k.Title())
	}
	if err := doc.LabelKnob("zeta", "Filter"); err != nil {
		t.Fatal(err)
	}
	k, _ := doc.knob("zeta")
	if k.Title() != `zeta: "Filter"` {
		t.Errorf("title %q", k.Title())
	}
	k.X.Controller, k.X.Channel = 74, 10
	if err := doc.PutKnob(k); err != nil {
		t.Fatal(err)
	}
	if now, _ := doc.knob("zeta"); now.Label != "Filter" || now.X.Controller != 74 || now.X.Channel != 10 {
		t.Errorf("after another change: %+v", now)
	}
	if r := doc.Role(doc.Layouts()[0], control.Key(30)); r.Kind != RoleKnob || r.Knob.Name != "zeta" {
		t.Errorf("KEY_A = %+v, want the knob by its own name", r)
	}
	if err := doc.LabelKnob("zeta", ""); err != nil {
		t.Fatal(err)
	}
	if now, _ := doc.knob("zeta"); now.Title() != "zeta" || strings.Contains(string(doc.Text()), "Filter") {
		t.Errorf("the name is still there: %+v", now)
	}
}
