package engine

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/midi"
)

// t0 is when the timed tests begin.
var t0 = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func ms(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }

// at feeds one event at a time and checks the messages it produces.
func (r *rig) at(when time.Time, code control.Code, value float64, want string) {
	r.t.Helper()
	got := render(r.e.Handle(control.Event{Code: code, Value: value, Time: when}, nil))
	if got != want {
		r.t.Errorf("%v = %v at %v\n got: %s\nwant: %s", code, value, when.Sub(t0), got, want)
	}
}

// tick moves time on and checks what it sends.
func (r *rig) tick(when time.Time, want string) {
	r.t.Helper()
	got := render(r.e.Tick(when, nil))
	if got != want {
		r.t.Errorf("tick at %v\n got: %s\nwant: %s", when.Sub(t0), got, want)
	}
}

// ticks moves time on in steps up to the end, and returns the last
// message each step sent, which is all that the tests look at.
func (r *rig) ticks(from, to, step int) []string {
	var last []string
	for n := from; n <= to; n += step {
		msgs := r.e.Tick(ms(n), nil)
		if len(msgs) > 0 {
			last = append(last, msgs[len(msgs)-1].String())
		}
	}
	return last
}

func TestLatch(t *testing.T) {
	r := newRig(t, baseProfile(key(keyA, ControlChange{Controller: 64, Latch: true})))
	on := midi.ControlChange(0, 64, midi.From7(127)).String()
	off := midi.ControlChange(0, 64, 0).String()
	r.press(keyA, on)
	r.release(keyA, "")
	r.press(keyA, off)
	r.release(keyA, "")
	r.press(keyA, on)
	if r.e.Moving() {
		t.Error("a latch without a glide moves nothing with time")
	}
	// Another channel switches the latched controller off: the key
	// switches the controller of the new channel from then on.
	r = newRig(t, baseProfile(key(keyA, ControlChange{Controller: 64, Latch: true}), key(keyUp, CommandChannelUp)))
	r.press(keyA, on)
	r.press(keyUp, off)
	r.release(keyUp, "")
	r.release(keyA, "")
	r.press(keyA, midi.ControlChange(1, 64, midi.From7(127)).String())
}

func TestLatchAndSilence(t *testing.T) {
	r := newRig(t, baseProfile(key(keyA, ControlChange{Controller: 64, Latch: true})))
	r.press(keyA, midi.ControlChange(0, 64, midi.From7(127)).String())
	r.release(keyA, "")
	// Kept on when HIDI is turned off: the next tap switches it off.
	r.expect("silence", r.e.Silence(Rest{PitchBend: true}, nil), "")
	r.press(keyA, midi.ControlChange(0, 64, 0).String())
	r.release(keyA, "")
	r.press(keyA, midi.ControlChange(0, 64, midi.From7(127)).String())
	// Returned to rest: the next tap switches it on.
	r.expect("silence", r.e.Silence(Rest{Controllers: true}, nil), midi.ControlChange(0, 64, 0).String())
	r.release(keyA, "")
	r.press(keyA, midi.ControlChange(0, 64, midi.From7(127)).String())
}

func TestControllerValue(t *testing.T) {
	r := newRig(t, baseProfile(
		key(keyA, ControlChange{Controller: 1, Value: 90}),
		key(keyB, ControlChange{Controller: 2, Value: 40, Latch: true}),
	))
	r.press(keyA, midi.ControlChange(0, 1, midi.From7(90)).String())
	r.release(keyA, midi.ControlChange(0, 1, 0).String())
	r.press(keyB, midi.ControlChange(0, 2, midi.From7(40)).String())
}

func TestValueAndLatchAreForKeys(t *testing.T) {
	for _, a := range []ControlChange{{Controller: 1, Value: 90}, {Controller: 1, Latch: true}} {
		p := baseProfile(Binding{Source: Source{Code: trigger}, Action: a})
		if err := p.Validate(); err == nil {
			t.Errorf("%+v on an axis: no error", a)
		}
	}
}

func TestPitchBendGlide(t *testing.T) {
	r := newRig(t, baseProfile(key(keyA, PitchBend{Glide: 100 * time.Millisecond})))
	r.at(ms(0), keyA, 1, "")
	if !r.e.Moving() {
		t.Fatal("a gliding bend does not move")
	}
	r.tick(ms(50), midi.PitchBend(0, midi.Bipolar(spring(0.5))).String())
	r.tick(ms(100), midi.PitchBend(0, midi.ValueMax).String())
	if r.e.Moving() {
		t.Error("the glide does not end")
	}
	r.tick(ms(150), "")
	// Let go, and pressed again halfway back: it turns round where it
	// is, and is at the top a whole glide's time after.
	r.at(ms(200), keyA, 0, "")
	r.tick(ms(250), midi.PitchBend(0, midi.Bipolar(1-spring(0.5))).String())
	r.at(ms(250), keyA, 1, "")
	last := bend(t, r.e.Tick(ms(255), nil))
	for n := 260; n < 350; n += 5 {
		now := bend(t, r.e.Tick(ms(n), nil))
		if now < last && n > 270 || now >= 8191 {
			t.Errorf("at %dms: %d after %d", n, now, last)
		}
		last = now
	}
	r.tick(ms(350), midi.PitchBend(0, midi.ValueMax).String())
}

// spring is how far a glide is from where it began, after the share f of
// its time.
func spring(f float64) float64 {
	return 1 - (1+glideSettle*f)*math.Exp(-glideSettle*f)
}

// bend returns the last pitch bend among msgs, -1 for none.
func bend(t *testing.T, msgs []midi.Message) int {
	t.Helper()
	for _, msg := range slices.Backward(msgs) {
		if msg.Kind == midi.KindPitchBend {
			return int(midi.To14(msg.Value)) - 8192
		}
	}
	return -1
}

// A control pushed on past its end, as the pointer turns a knob, sends
// the end again and again: the glide gets there as soon after the end
// was first reached as a glide back to rest takes from letting go.
func TestGlideToTheEndArrives(t *testing.T) {
	grip := KnobAction{Knob: "bend", Role: KnobGrip}
	r := newRig(t, knobProfile([]Knob{{Name: "bend", X: KnobAxis{PitchBend: true, Rest: 0.5, Glide: 50 * time.Millisecond, Release: ReleaseReturn}}},
		key(keyA, grip)))
	r.at(ms(0), keyA, 1, "")
	top, at := 0, 0 // when the knob, and the bend, were at the top
	for n := 2; n <= 150; n += 2 {
		msgs := r.e.Turn(ms(n), 0, 0.05, nil) // on past the end
		msgs = r.e.Tick(ms(n), msgs)
		if v, ok := r.e.Level(grip); ok && v >= 1 && top == 0 {
			top = n
		}
		if bend(t, msgs) == 8191 && at == 0 {
			at = n
		}
	}
	if top == 0 || at == 0 || at-top > 50 {
		t.Errorf("the knob was at the top at %dms, the bend at %dms", top, at)
	}
	// Back to rest takes the glide's time as well.
	r.at(ms(200), keyA, 0, "")
	r.e.Tick(ms(249), nil)
	if !r.e.Moving() {
		t.Error("back at rest before the glide's time")
	}
	r.tick(ms(250), midi.PitchBend(0, midi.ValueCenter).String())
	if r.e.Moving() {
		t.Error("still moving after the glide back")
	}
}

func TestGlideStopsOnSilence(t *testing.T) {
	r := newRig(t, baseProfile(key(keyA, ControlChange{Controller: 7, Glide: 100 * time.Millisecond})))
	r.at(ms(0), keyA, 1, "")
	r.tick(ms(50), midi.ControlChange(0, 7, midi.Unit(spring(0.5))).String())
	// Kept where it was when HIDI is turned off, and glides no more.
	r.expect("silence", r.e.Silence(Rest{PitchBend: true}, nil), "")
	if r.e.Moving() {
		t.Error("still gliding after silence")
	}
	r.tick(ms(100), "")
}

func TestGlideToRestIsTheFirstThing(t *testing.T) {
	// A target nothing was sent to is taken to be at rest: the first
	// glide sends nothing before it begins.
	r := newRig(t, baseProfile(key(keyA, ControlChange{Controller: 7, Glide: 100 * time.Millisecond})))
	r.at(ms(0), keyA, 1, "")
	r.at(ms(0), keyA, 0, "")
	if r.e.Moving() {
		t.Error("a glide that went nowhere moves")
	}
}

func knobProfile(knobs []Knob, bindings ...Binding) Profile {
	p := baseProfile(bindings...)
	p.Knobs = knobs
	return p
}

func cc(controller uint8, v float64) string {
	return midi.ControlChange(0, controller, midi.Unit(v)).String()
}

func TestKnobTurnTaps(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "cutoff", X: KnobAxis{Controller: 74, Rest: 64.0 / 127}}},
		key(keyUp, KnobAction{Knob: "cutoff", Role: KnobStep}),
		key(keyDown, KnobAction{Knob: "cutoff", Role: KnobStep, Direction: DirectionDown}),
	))
	r.press(keyUp, midi.ControlChange(0, 74, midi.From7(72)).String())
	r.release(keyUp, "")
	r.press(keyUp, midi.ControlChange(0, 74, midi.From7(80)).String())
	r.release(keyUp, "")
	r.press(keyDown, midi.ControlChange(0, 74, midi.From7(72)).String())
	r.release(keyDown, "")
	// It stops at the ends.
	for range 20 {
		r.e.Handle(control.Event{Code: keyUp, Value: 1}, nil)
		r.e.Handle(control.Event{Code: keyUp, Value: 0}, nil)
	}
	r.press(keyUp, "")
	if k := r.e.Knobs()[0]; k.At[0] != 1 || k.Name != "cutoff" {
		t.Errorf("knob = %+v", k)
	}
}

func TestKnobTurnHeld(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1}}},
		key(keyUp, KnobAction{Knob: "k", Role: KnobTurn})))
	r.e.SetPace(Pace{Turn: 2 * time.Second})
	// A press alone moves nothing: the knob moves with time.
	r.at(ms(0), keyUp, 1, "")
	if !r.e.Moving() {
		t.Fatal("a held turning key moves nothing")
	}
	// At one speed all the way: a tenth of the travel each 0.2 s.
	r.ticks(10, 200, 10)
	early := r.e.Knobs()[0].At[0]
	r.ticks(210, 1000, 10)
	before := r.e.Knobs()[0].At[0]
	r.ticks(1010, 1200, 10)
	late := r.e.Knobs()[0].At[0] - before
	for _, got := range []float64{early, late} {
		if !(got > 0.095 && got < 0.105) {
			t.Errorf("0.2 s moved %v; want 0.1", got)
		}
	}
	r.at(ms(1200), keyUp, 0, "")
	if r.e.Moving() {
		t.Error("still moving after the key was let go")
	}
	// A tap barely moves it: stepping is another key's work.
	at := r.e.Knobs()[0].At[0]
	r.at(ms(2000), keyUp, 1, "")
	r.e.Tick(ms(2010), nil)
	r.at(ms(2010), keyUp, 0, "")
	if moved := r.e.Knobs()[0].At[0] - at; moved > 0.01 {
		t.Errorf("a tap of a turning key moved %v", moved)
	}
}

// Turning keys held together count each way once: two up keys turn no
// faster than one, and up and down leave the knob where it is.
func TestKnobTurnWaysTogether(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1, Rest: 0.5}}},
		key(keyUp, KnobAction{Knob: "k", Role: KnobTurn}),
		key(keyA, KnobAction{Knob: "k", Role: KnobTurn}),
		key(keyDown, KnobAction{Knob: "k", Role: KnobTurn, Direction: DirectionDown}),
	))
	r.e.SetPace(Pace{Turn: time.Second})
	r.at(ms(0), keyUp, 1, "")
	r.at(ms(0), keyA, 1, "")
	r.ticks(10, 100, 10)
	if got := r.e.Knobs()[0].At[0]; got < 0.595 || got > 0.605 {
		t.Errorf("two up keys for 0.1 s: at %v; want 0.6", got)
	}
	r.at(ms(100), keyDown, 1, "")
	r.ticks(110, 500, 10)
	if got := r.e.Knobs()[0].At[0]; got < 0.595 || got > 0.605 {
		t.Errorf("up and down held: at %v; want it to stay at 0.6", got)
	}
	r.at(ms(500), keyUp, 0, "")
	r.at(ms(500), keyA, 0, "")
	r.ticks(510, 600, 10)
	if got := r.e.Knobs()[0].At[0]; got < 0.495 || got > 0.505 {
		t.Errorf("down alone for 0.1 s: at %v; want 0.5", got)
	}
}

// A stepping key moves its knob once a press, however long it is held.
func TestKnobStepHeld(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1}}},
		key(keyUp, KnobAction{Knob: "k", Role: KnobStep})))
	r.at(ms(0), keyUp, 1, midi.ControlChange(0, 1, midi.From7(8)).String())
	if r.e.Moving() {
		t.Error("a held stepping key moves its knob on")
	}
	if got := r.ticks(10, 2000, 10); len(got) != 0 {
		t.Errorf("moved while held: %v", got)
	}
}

func TestKnobSetAndRelease(t *testing.T) {
	knobs := []Knob{{Name: "k", X: KnobAxis{Controller: 1}}}
	r := newRig(t, knobProfile(knobs,
		key(keyA, KnobAction{Knob: "k", Role: KnobSet, Set: [2]float64{1, 0}}),
		key(keyB, KnobAction{Knob: "k", Role: KnobSet, Set: [2]float64{0.5, 0}, Release: ReleaseReturn}),
	))
	r.press(keyA, cc(1, 1))
	r.release(keyA, "") // stays
	r.press(keyB, cc(1, 0.5))
	r.release(keyB, cc(1, 0)) // back to rest
	// A knob that rests by itself, set by a key that says to stay.
	knobs[0].X.Release = ReleaseReturn
	r = newRig(t, knobProfile(knobs,
		key(keyA, KnobAction{Knob: "k", Role: KnobSet, Set: [2]float64{1, 0}}),
		key(keyB, KnobAction{Knob: "k", Role: KnobSet, Set: [2]float64{0.5, 0}, Release: ReleaseStay}),
	))
	r.press(keyA, cc(1, 1))
	r.release(keyA, cc(1, 0))
	r.press(keyB, cc(1, 0.5))
	r.release(keyB, "")
	// Two keys hold it: it rests when the last is let go.
	r.press(keyA, cc(1, 1))
	r.press(keyB, cc(1, 0.5))
	r.release(keyA, "")
	r.release(keyB, "")
}

func TestKnobGlide(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "bend", X: KnobAxis{PitchBend: true, Rest: 0.5, Glide: 100 * time.Millisecond, Release: ReleaseReturn}}},
		key(keyA, KnobAction{Knob: "bend", Role: KnobSet, Set: [2]float64{1, 0}}),
		key(keyB, KnobAction{Knob: "bend", Role: KnobSet, Set: [2]float64{0, 0}, OwnGlide: true}),
	))
	r.at(ms(0), keyA, 1, "")
	r.tick(ms(50), midi.PitchBend(0, midi.Bipolar(spring(0.5))).String())
	r.tick(ms(100), midi.PitchBend(0, midi.ValueMax).String())
	r.at(ms(200), keyA, 0, "")
	r.tick(ms(300), midi.PitchBend(0, midi.ValueCenter).String())
	// A key with a glide of its own, none: at once, and back at once.
	r.at(ms(400), keyB, 1, midi.PitchBend(0, 0).String())
	r.at(ms(450), keyB, 0, midi.PitchBend(0, midi.ValueCenter).String())
}

func TestKnobXY(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "pad", Label: "Morph", XY: true, X: KnobAxis{Controller: 74}, Y: KnobAxis{Controller: 71, Rest: 0.5}}},
		key(keyA, KnobAction{Knob: "pad", Role: KnobSet, Set: [2]float64{1, 0}}),
		key(keyUp, KnobAction{Knob: "pad", Role: KnobStep}),
		key(keyB, KnobAction{Knob: "pad", Role: KnobStep, Direction: DirectionRight}),
	))
	r.press(keyA, cc(74, 1)+"; "+cc(71, 0))
	r.release(keyA, "")
	r.press(keyUp, midi.ControlChange(0, 71, midi.From7(8)).String())
	r.press(keyB, "") // X is at its end
	got := r.e.Controllers()
	if len(got) != 2 || got[0].Knob != "pad" || got[0].Y || !got[1].Y || got[1].Controller != 71 || got[0].Label != "Morph" || got[1].Label != "Morph" {
		t.Errorf("Controllers = %+v", got)
	}
}

func TestEndlessKnob(t *testing.T) {
	for _, c := range []struct {
		enc      Encoding
		up, down uint8
	}{{EncodingOffset, 72, 56}, {EncodingTwos, 8, 120}, {EncodingSigned, 8, 72}} {
		r := newRig(t, knobProfile([]Knob{{Name: "enc", X: KnobAxis{Controller: 20, Encoding: c.enc}}},
			key(keyUp, KnobAction{Knob: "enc", Role: KnobStep}),
			key(keyDown, KnobAction{Knob: "enc", Role: KnobStep, Direction: DirectionDown}),
		))
		r.press(keyUp, midi.ControlChange(0, 20, midi.From7(c.up)).String())
		r.release(keyUp, "")
		r.press(keyDown, midi.ControlChange(0, 20, midi.From7(c.down)).String())
		r.release(keyDown, "")
		// No end: it turns on below where it started.
		r.press(keyDown, midi.ControlChange(0, 20, midi.From7(c.down)).String())
		if got := r.e.Controllers(); len(got) != 0 {
			t.Errorf("%v: an endless knob is listed: %+v", c.enc, got)
		}
	}
}

func TestEndlessKnobLimits(t *testing.T) {
	bad := []Binding{
		key(keyA, KnobAction{Knob: "enc", Role: KnobSet}),
		key(keyA, KnobAction{Knob: "enc", Role: KnobStep, Release: ReleaseReturn}),
		key(keyA, KnobAction{Knob: "enc", Role: KnobStep, OwnGlide: true, Glide: time.Second}),
	}
	for _, b := range bad {
		p := knobProfile([]Knob{{Name: "enc", X: KnobAxis{Controller: 20, Encoding: EncodingTwos}}}, b)
		if err := p.Validate(); err == nil {
			t.Errorf("%+v: no error", b.Action)
		}
	}
	for _, k := range []Knob{
		{Name: "pb", X: KnobAxis{PitchBend: true, Encoding: EncodingOffset}},
		{Name: "rest", X: KnobAxis{Controller: 1, Encoding: EncodingOffset, Release: ReleaseReturn}},
		{Name: "bad name", X: KnobAxis{Controller: 1}},
		{Name: "far", X: KnobAxis{Controller: 1, Rest: 2}},
	} {
		if p := knobProfile([]Knob{k}); p.Validate() == nil {
			t.Errorf("%+v: no error", k)
		}
	}
}

func TestKnobBindingsChecked(t *testing.T) {
	knobs := []Knob{{Name: "k", X: KnobAxis{Controller: 1}}, {Name: "xy", XY: true}}
	for _, b := range []Binding{
		key(keyA, KnobAction{Knob: "none"}),
		key(keyA, KnobAction{Knob: "k", Role: KnobStep, Direction: DirectionLeft}),
		key(keyA, KnobAction{Knob: "k", Role: KnobTurn, Direction: DirectionRight}),
	} {
		if p := knobProfile(knobs, b); p.Validate() == nil {
			t.Errorf("%+v: no error", b.Action)
		}
	}
	p := knobProfile(append(knobs, Knob{Name: "k"}))
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "more than once") {
		t.Errorf("a name twice: %v", err)
	}
}

func TestKnobKeepsItsPlaceAcrossLayoutsAndSilence(t *testing.T) {
	p := knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1}}},
		key(keyUp, KnobAction{Knob: "k", Role: KnobStep}), key(keyB, CommandLayoutNext))
	p.Layouts = append(p.Layouts, Layout{Name: "other", Bindings: []Binding{key(keyDown, KnobAction{Knob: "k", Role: KnobStep})}})
	r := newRig(t, p)
	r.press(keyUp, midi.ControlChange(0, 1, midi.From7(8)).String())
	r.release(keyUp, "")
	r.press(keyB, "")
	r.release(keyB, "")
	r.press(keyDown, midi.ControlChange(0, 1, midi.From7(16)).String())
	r.release(keyDown, "")
	// Kept by a silence that keeps controllers, at rest after one that
	// does not.
	r.expect("silence", r.e.Silence(Rest{PitchBend: true}, nil), "")
	r.press(keyDown, midi.ControlChange(0, 1, midi.From7(24)).String())
	r.release(keyDown, "")
	r.reset(midi.ControlChange(0, 1, 0).String())
	r.press(keyDown, midi.ControlChange(0, 1, midi.From7(8)).String())
}

func TestKnobFollowsTheChannel(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{
		{Name: "bend", X: KnobAxis{PitchBend: true, Rest: 0.5}},
		{Name: "k", X: KnobAxis{Controller: 1}},
		{Name: "still", X: KnobAxis{Controller: 2}},
	},
		key(keyA, KnobAction{Knob: "bend", Role: KnobSet, Set: [2]float64{1, 0}}),
		key(keyB, KnobAction{Knob: "k", Role: KnobSet, Set: [2]float64{1, 0}}),
		key(keyUp, CommandChannelUp)))
	r.press(keyA, midi.PitchBend(0, midi.ValueMax).String())
	r.press(keyB, midi.ControlChange(0, 1, midi.ValueMax).String())
	// The bend of the old channel rests; the knobs that were moved say
	// where they are on the new one; the one never moved says nothing.
	r.press(keyUp, strings.Join([]string{
		midi.PitchBend(0, midi.ValueCenter).String(),
		midi.PitchBend(1, midi.ValueMax).String(),
		midi.ControlChange(1, 1, midi.ValueMax).String(),
	}, "; "))
}

func TestKnobGrip(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1, Release: ReleaseReturn}}},
		key(keyA, KnobAction{Knob: "k"})))
	r.press(keyA, "")
	if k := r.e.Knobs()[0]; !k.Held {
		t.Errorf("a gripped knob is not held: %+v", k)
	}
	r.release(keyA, "") // at rest already
}

func TestKnobTurnedByThePointer(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{
		{Name: "k", X: KnobAxis{Controller: 1}},
		{Name: "pad", XY: true, X: KnobAxis{Controller: 74}, Y: KnobAxis{Controller: 71}},
		{Name: "other", X: KnobAxis{Controller: 2}},
	},
		key(keyA, KnobAction{Knob: "k"}),
		key(keyB, KnobAction{Knob: "pad"}),
		key(keyC, KnobAction{Knob: "other", Release: ReleaseReturn}),
	))
	if r.e.Gripped() {
		t.Error("gripped with no key down")
	}
	r.expect("turn with nothing held", r.e.Turn(time.Time{}, 0.5, 0.5, nil), "")
	r.press(keyA, "")
	if !r.e.Gripped() {
		t.Error("not gripped while a knob's key is down")
	}
	// Up turns a knob of one value up; sideways does nothing to it.
	r.expect("up", r.e.Turn(time.Time{}, 0.3, 0.5, nil), cc(1, 0.5))
	r.expect("down", r.e.Turn(time.Time{}, 0, -0.25, nil), cc(1, 0.25))
	// Two knobs held turn together; an XY knob takes both ways.
	r.press(keyB, "")
	r.expect("both", r.e.Turn(time.Time{}, 0.5, 0.25, nil), cc(1, 0.5)+"; "+cc(74, 0.5)+"; "+cc(71, 0.25))
	r.release(keyA, "")
	r.release(keyB, "")
	if r.e.Gripped() {
		t.Error("gripped after the keys were let go")
	}
	r.expect("let go", r.e.Turn(time.Time{}, 1, 1, nil), "")
	// Shift is a key like any other: the pointer turns as far.
	r.press(keyShift, "")
	r.press(keyC, "")
	r.expect("with shift", r.e.Turn(time.Time{}, 0, 0.5, nil), cc(2, 0.5))
	r.release(keyC, cc(2, 0)) // the knob rests when let go
}

func TestKnobPlacedByTheTouchpad(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{
		{Name: "k", X: KnobAxis{Controller: 1}},
		{Name: "pad", XY: true, PointerInput: PointerAbsolute, X: KnobAxis{Controller: 74}, Y: KnobAxis{Controller: 71, Rest: 0.5}},
		{Name: "enc", XY: true, X: KnobAxis{Controller: 20, Encoding: EncodingOffset}, Y: KnobAxis{Controller: 21, Encoding: EncodingOffset}},
	},
		key(keyA, KnobAction{Knob: "k"}),
		key(keyB, KnobAction{Knob: "pad"}),
		key(keyC, KnobAction{Knob: "pad", Release: ReleaseReturn}),
		key(keyUp, KnobAction{Knob: "enc"}),
	))
	r.expect("touch with nothing held", r.e.Touch(time.Time{}, Touch{At: [2]float64{1, 1}, Known: [2]bool{true, true}}, nil), "")
	// The finger places the knob the touchpad places; a knob of one
	// value turns by its movement, as with a mouse.
	r.press(keyA, "")
	r.press(keyB, "")
	// A mouse does not move the knob the touchpad places.
	r.expect("mouse", r.e.Turn(time.Time{}, 0.25, 0, nil), "")
	r.expect("touch", r.e.Touch(time.Time{}, Touch{Move: [2]float64{0.1, 0.25}, At: [2]float64{0.25, 1}, Known: [2]bool{true, true}}, nil),
		cc(1, 0.25)+"; "+cc(74, 0.25)+"; "+cc(71, 1))
	// What is not known yet stays.
	r.expect("x alone", r.e.Touch(time.Time{}, Touch{At: [2]float64{0.5, 0}, Known: [2]bool{true, false}}, nil), cc(74, 0.5))
	// The knob stays where the finger left it, also where the last place
	// and the lift come together.
	r.expect("lifted", r.e.Touch(time.Time{}, Touch{Lifted: true}, nil), "")
	r.expect("moved and lifted", r.e.Touch(time.Time{}, Touch{At: [2]float64{0.75, 0}, Known: [2]bool{true, false}, Lifted: true}, nil), cc(74, 0.75))
	r.release(keyA, "")
	r.release(keyB, "")
	// A key that rests the knob when let go rests it when the finger lifts.
	r.press(keyC, "")
	r.expect("lifted to rest", r.e.Touch(time.Time{}, Touch{At: [2]float64{0.3, 0.3}, Known: [2]bool{true, true}, Lifted: true}, nil), cc(74, 0)+"; "+cc(71, 0.5))
	r.release(keyC, "")
	// An endless XY knob turns by the movement: a place means nothing to it.
	r.press(keyUp, "")
	r.expect("endless", r.e.Touch(time.Time{}, Touch{Move: [2]float64{1.0 / 16, 0}, At: [2]float64{1, 1}, Known: [2]bool{true, true}}, nil),
		midi.ControlChange(0, 20, midi.From7(72)).String())
}

func TestKeyLevels(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{
		{Name: "k", X: KnobAxis{Controller: 1}},
		{Name: "pad", XY: true, X: KnobAxis{Controller: 74}, Y: KnobAxis{Controller: 71}},
		{Name: "enc", X: KnobAxis{Controller: 20, Encoding: EncodingOffset}},
	},
		key(keyA, KnobAction{Knob: "k", Role: KnobSet, Set: [2]float64{0.75, 0}}),
		key(keyB, KnobAction{Knob: "pad", Role: KnobSet, Set: [2]float64{1, 0.5}}),
		key(keyC, ControlChange{Controller: 64, Latch: true}),
	))
	level := func(a Action) float64 {
		t.Helper()
		v, ok := r.e.Level(a)
		if !ok {
			t.Errorf("no level for %v", a)
		}
		return v
	}
	if v := level(KnobAction{Knob: "k"}); v != 0 {
		t.Errorf("a knob at rest: %v", v)
	}
	r.press(keyA, cc(1, 0.75))
	r.press(keyB, cc(74, 1)+"; "+cc(71, 0.5))
	if v := level(KnobAction{Knob: "k", Role: KnobStep}); v != 0.75 {
		t.Errorf("the knob: %v", v)
	}
	if v := level(KnobAction{Knob: "pad", Role: KnobStep, Direction: DirectionRight}); v != 1 {
		t.Errorf("X of the pad: %v", v)
	}
	if v := level(KnobAction{Knob: "pad"}); v != 0.75 {
		t.Errorf("the pad as a whole: %v", v)
	}
	if v := level(KnobAction{Knob: "enc"}); v != 0.5 {
		t.Errorf("an endless knob: %v", v)
	}
	latch := ControlChange{Controller: 64, Latch: true}
	if v := level(latch); v != 0 {
		t.Errorf("a latch that is off: %v", v)
	}
	r.press(keyC, midi.ControlChange(0, 64, midi.From7(127)).String())
	if v := level(latch); v != 1 {
		t.Errorf("a latch that is on: %v", v)
	}
	if _, ok := r.e.Level(ControlChange{Controller: 64}); ok {
		t.Error("a level for a key that does not latch")
	}
}

// An event that carries a time from before the last tick does not move a
// held key's knob twice over the same time.
func TestKnobTimeDoesNotGoBack(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1}}},
		key(keyUp, KnobAction{Knob: "k", Role: KnobTurn})))
	r.e.SetPace(Pace{Turn: 5 * time.Second})
	r.at(ms(0), keyUp, 1, "")
	r.ticks(10, 1000, 10)
	before := r.e.Knobs()[0].At[0]
	// Late news of another key, 50 ms old, then the next tick 10 ms on.
	r.e.Handle(control.Event{Code: keyA, Value: 1, Time: ms(950)}, nil)
	r.e.Tick(ms(1010), nil)
	got := r.e.Knobs()[0].At[0] - before
	want := 0.01 / 5.0
	if got > want*1.5 {
		t.Errorf("10 ms moved the knob %v; want about %v", got, want)
	}
}

// A knob that sent nothing says where it starts.
func TestUnmovedKnobSaysWhereItStarts(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 74, Rest: 64.0 / 127}}},
		key(keyA, KnobAction{Knob: "k"})))
	for _, s := range r.e.Controllers() {
		if s.Knob == "k" && (s.Known || midi.To7(s.Value) != 64) {
			t.Errorf("unmoved knob: %+v", s)
		}
	}
}

// A control that sends what a knob sends leaves the knob listed as itself:
// a key bound to the knob's controller does not hide its bar.
func TestKnobListedBesideAControlOfItsController(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 74}}},
		key(keyA, KnobAction{Knob: "k"}), key(keyB, KnobAction{Knob: "k", Role: KnobSet}),
		key(keyC, ControlChange{Controller: 74})))
	knobs := 0
	for _, s := range r.e.Controllers() {
		switch {
		case s.Knob == "k":
			knobs++
		case !s.PitchBend && s.Controller == 74:
			t.Errorf("the control is listed in the knob's place: %+v", s)
		}
	}
	if knobs != 1 {
		t.Errorf("the knob is listed %d times", knobs)
	}
	sent := func() Sent {
		for _, s := range r.e.Controllers() {
			if s.Knob == "k" {
				return s
			}
		}
		return Sent{}
	}
	holds := r.e.KnobHolds()
	r.press(keyA, "")
	if s := sent(); !s.Held || r.e.KnobHolds() == holds {
		t.Errorf("held: %+v, holds %d", s, r.e.KnobHolds())
	}
	// Let go where it stays, it sends nothing, yet the holds tell of it.
	holds = r.e.KnobHolds()
	r.release(keyA, "")
	if s := sent(); s.Held || r.e.KnobHolds() == holds {
		t.Errorf("let go: %+v, holds %d", s, r.e.KnobHolds())
	}
	r.press(keyB, "")
	r.release(keyB, "")
	if s := sent(); s.Held {
		t.Errorf("tapped: %+v", s)
	}
}

// A press of a stepping key moves a knob by the step of the settings.
func TestKnobStepSize(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1}}}, key(keyUp, KnobAction{Knob: "k", Role: KnobStep})))
	r.press(keyUp, cc(1, 8./127))
	r.release(keyUp, "")
	r.e.SetPace(Pace{Step: 1. / 127})
	r.press(keyUp, cc(1, 9./127))
	r.release(keyUp, "")
	r.e.SetPace(Pace{Step: 20. / 127})
	r.press(keyUp, cc(1, 29./127))
}

// Anchored, the pointer takes back what it moved a knob past an end before
// the knob turns again, for as long as a key grips it; not anchored, the
// knob turns back at once.
func TestKnobAnchoredPointer(t *testing.T) {
	profile := knobProfile([]Knob{
		{Name: "k", X: KnobAxis{Controller: 1, Rest: 0.5}},
		{Name: "pad", XY: true, X: KnobAxis{Controller: 74}, Y: KnobAxis{Controller: 71}},
	},
		key(keyA, KnobAction{Knob: "k"}),
		key(keyB, KnobAction{Knob: "pad"}),
	)
	r := newRig(t, profile)
	r.press(keyA, "")
	r.expect("past the top", r.e.Turn(time.Time{}, 0, 0.75, nil), cc(1, 1))
	r.expect("back at once", r.e.Turn(time.Time{}, 0, -0.25, nil), cc(1, 0.75))
	r.release(keyA, "")

	r = newRig(t, profile)
	r.e.SetPace(Pace{Anchored: true})
	r.press(keyA, "")
	r.expect("past the top", r.e.Turn(time.Time{}, 0, 0.75, nil), cc(1, 1))
	r.expect("back, still past", r.e.Turn(time.Time{}, 0, -0.125, nil), "")
	r.expect("back past the end", r.e.Turn(time.Time{}, 0, -0.25, nil), cc(1, 0.875))
	r.expect("past the bottom", r.e.Turn(time.Time{}, 0, -2, nil), cc(1, 0))
	r.expect("up, still past", r.e.Turn(time.Time{}, 0, 1, nil), "")
	// Gripped again, the knob turns from where it is.
	r.release(keyA, "")
	r.press(keyA, "")
	r.expect("gripped again", r.e.Turn(time.Time{}, 0, 0.25, nil), cc(1, 0.25))
	r.release(keyA, "")
	// An XY knob keeps what went past each end by itself.
	r.press(keyB, "")
	r.expect("pad past the right", r.e.Turn(time.Time{}, 1.5, 0.5, nil), cc(74, 1)+"; "+cc(71, 0.5))
	r.expect("pad back left, up", r.e.Turn(time.Time{}, -0.25, 0.25, nil), cc(71, 0.75))
	r.expect("pad left again", r.e.Turn(time.Time{}, -0.5, 0, nil), cc(74, 0.75))
}

// handover replaces the rig's engine by one of p, as a change of the
// profile in the window does, and checks what the old one sends.
func (r *rig) handover(p Profile, want string) {
	r.t.Helper()
	next, err := New(p)
	if err != nil {
		r.t.Fatalf("New: %v", err)
	}
	r.expect("handover", r.e.Handover(next, nil), want)
	next.Carry(r.e)
	r.e = next
}

func TestHandoverKeepsKnobs(t *testing.T) {
	knobs := []Knob{
		{Name: "bend", X: KnobAxis{PitchBend: true, Rest: 0.5}},
		{Name: "mod", X: KnobAxis{Controller: 1}},
		{Name: "cutoff", X: KnobAxis{Controller: 74, Rest: 64.0 / 127}},
	}
	bindings := []Binding{
		key(keyA, KnobAction{Knob: "bend", Role: KnobSet, Set: [2]float64{1, 0}}),
		key(keyB, KnobAction{Knob: "mod", Role: KnobSet, Set: [2]float64{0.5, 0}}),
		key(keyUp, KnobAction{Knob: "cutoff", Role: KnobStep}),
	}
	r := newRig(t, knobProfile(knobs, bindings...))
	r.press(keyA, midi.PitchBend(0, midi.Bipolar(1)).String())
	r.release(keyA, "")
	r.press(keyB, cc(1, 0.5))
	r.release(keyB, "")

	// Another glide for one knob, another start for another: nothing
	// is sent, and every knob stands where it stood.
	changed := slices.Clone(knobs)
	changed[0].X.Glide = 50 * time.Millisecond
	changed[1].X.Rest = 1
	r.handover(knobProfile(changed, bindings...), "")
	got := r.e.Knobs()
	if got[0].At[0] != 1 || math.Abs(got[1].At[0]-0.5) > 0.01 || got[2].At[0] != 64.0/127 {
		t.Errorf("knobs after the change: %+v", got)
	}
	for _, s := range r.e.Controllers() {
		if s.Knob != "cutoff" && !s.Known {
			t.Errorf("%s is not known after the change: %+v", s.Knob, s)
		}
	}
	// The next move goes on from there.
	r.press(keyUp, cc(74, 72.0/127))

	// mod sends another controller now: the old one goes back to rest,
	// to its start, and the knob starts afresh: what it stands at is not
	// known.
	changed[1].X.Controller = 2
	r.handover(knobProfile(changed, bindings...), midi.ControlChange(0, 1, midi.From7(127)).String()) // its start
	for _, s := range r.e.Controllers() {
		if s.Knob == "mod" && (s.Known || s.Controller != 2) {
			t.Errorf("the moved knob: %+v", s)
		}
	}
	// What the old engine had sent of the bend is still known.
	r.press(keyA, "")
}

func TestHandoverLetsGo(t *testing.T) {
	knobs := []Knob{{Name: "bend", X: KnobAxis{PitchBend: true, Rest: 0.5, Release: ReleaseReturn, Glide: 50 * time.Millisecond}}}
	bindings := []Binding{
		key(keyA, KnobAction{Knob: "bend", Role: KnobSet, Set: [2]float64{1, 0}}),
		key(keyB, Note{Note: 60}),
		key(keyC, ControlChange{Controller: 64, Latch: true}),
	}
	r := newRig(t, knobProfile(knobs, bindings...))
	r.at(ms(0), keyA, 1, "")
	r.tick(ms(50), midi.PitchBend(0, midi.Bipolar(1)).String())
	r.at(ms(60), keyB, 1, "NoteOn ch=1 note=C3 velocity=100")
	r.at(ms(70), keyC, 1, midi.ControlChange(0, 64, midi.From7(127)).String())
	// The key that holds the bend would let it go back to rest: its
	// release never comes to the new engine, so the bend is there at
	// once, as is the note's end. The latch stays on.
	r.handover(knobProfile(knobs, bindings...), "NoteOff ch=1 note=C3 velocity=0; "+midi.PitchBend(0, midi.ValueCenter).String())
	if r.e.Moving() {
		t.Error("the new engine moves something")
	}
	r.at(ms(100), keyC, 0, "")
	r.at(ms(110), keyC, 1, midi.ControlChange(0, 64, 0).String())
}

func TestHandoverRestsWhatAnAxisNoLongerDrives(t *testing.T) {
	stick := Binding{Source: Source{Code: stickX, Centered: true}, Action: PitchBend{}}
	bend := key(keyA, PitchBend{Down: true})
	r := newRig(t, baseProfile(stick, bend))
	r.set(stickX, 1, midi.PitchBend(0, midi.Bipolar(1)).String())
	// The stick still bends: the bend stays, and the stick drives it on.
	r.handover(baseProfile(stick, bend), "")
	// The stick sends a controller now, and only a key bends: the bend
	// goes back to rest, as nothing that holds it would.
	stickCC := Binding{Source: Source{Code: stickX, Centered: true}, Action: ControlChange{Controller: 1}}
	r.set(stickX, 1, "")
	r.handover(baseProfile(stickCC, bend), midi.PitchBend(0, midi.ValueCenter).String())
}

// Each value of an XY knob moves and lets go as it says: a pitch bend that
// glides back to the middle beside an endless controller.
func TestKnobValuesOfTheirOwn(t *testing.T) {
	knobs := []Knob{{Name: "pad", XY: true,
		X: KnobAxis{PitchBend: true, Rest: 0.5, Release: ReleaseReturn, Glide: 100 * time.Millisecond},
		Y: KnobAxis{Controller: 1, Encoding: EncodingOffset},
	}}
	r := newRig(t, knobProfile(knobs, key(keyA, KnobAction{Knob: "pad"})))
	r.at(ms(0), keyA, 1, "")
	// The pointer turns both; the bend glides, the endless one says how
	// far it turned at once.
	r.expect("turn", r.e.Turn(ms(0), 0.25, 1.0/127, nil), midi.ControlChange(0, 1, midi.From7(65)).String())
	if last := r.ticks(10, 100, 10); len(last) == 0 || last[len(last)-1] != midi.PitchBend(0, midi.Bipolar(0.5)).String() {
		t.Errorf("the bend glides to a quarter of the way up: %v", last)
	}
	// Let go, the bend glides back, the endless value stays.
	r.at(ms(100), keyA, 0, "")
	if last := r.ticks(110, 200, 10); len(last) == 0 || last[len(last)-1] != midi.PitchBend(0, midi.ValueCenter).String() {
		t.Errorf("the bend glides back: %v", last)
	}
	// A touchpad turns both by the finger's movement, as the mouse
	// does: where the finger is counts for nothing.
	r.at(ms(300), keyA, 1, "")
	got := render(r.e.Touch(ms(300), Touch{Move: [2]float64{0.25, 2.0 / 127}, At: [2]float64{0.1, 0.9}, Known: [2]bool{true, true}}, nil))
	if got != midi.ControlChange(0, 1, midi.From7(66)).String() {
		t.Errorf("touch: %s", got)
	}
	if v := r.e.Knobs()[0]; v.Endless != [2]bool{false, true} || v.At[0] != 0.75 {
		t.Errorf("knob: %+v", v)
	}
	// A key that sets the knob is no key of it: an endless value has no
	// value to be set to.
	bad := knobProfile(knobs, key(keyB, KnobAction{Knob: "pad", Role: KnobSet}))
	if _, err := New(bad); err == nil || !strings.Contains(err.Error(), "set is not supported") {
		t.Errorf("set: %v", err)
	}
}

// A knob the touchpad does not place turns by the finger's movement, XY
// or not, and lifting the finger is nothing to it.
func TestKnobMovedByTheTouchpad(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{
		{Name: "pad", XY: true, X: KnobAxis{Controller: 74, Release: ReleaseReturn}, Y: KnobAxis{Controller: 71, Release: ReleaseReturn}},
	}, key(keyA, KnobAction{Knob: "pad"})))
	r.press(keyA, "")
	r.expect("touch", r.e.Touch(time.Time{}, Touch{Move: [2]float64{0.25, 0.5}, At: [2]float64{1, 1}, Known: [2]bool{true, true}}, nil),
		cc(74, 0.25)+"; "+cc(71, 0.5))
	r.expect("lifted", r.e.Touch(time.Time{}, Touch{Lifted: true}, nil), "")
	r.release(keyA, cc(74, 0)+"; "+cc(71, 0))
}

// A key that toggles a grip takes the pointer at one press and gives it
// back at the next; what the knob does then is what it does when let go.
func TestKnobToggledGrip(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1, Release: ReleaseReturn}}},
		key(keyA, KnobAction{Knob: "k", Toggle: true})))
	r.press(keyA, "")
	r.release(keyA, "")
	if !r.e.Gripped() || !r.e.GripOn(KnobAction{Knob: "k", Toggle: true}) {
		t.Fatal("a toggled grip is not on after its key was let go")
	}
	r.expect("turn", r.e.Turn(time.Time{}, 0, 0.5, nil), cc(1, 0.5))
	r.press(keyA, cc(1, 0)) // off: back to rest
	r.release(keyA, "")
	if r.e.Gripped() || r.e.GripOn(KnobAction{Knob: "k", Toggle: true}) {
		t.Error("the grip is still on after the second press")
	}
	r.expect("turn after", r.e.Turn(time.Time{}, 0, 0.5, nil), "")
}

// The right mouse button gives the pointer back: a toggled grip is off,
// and a held key grips again only once pressed again.
func TestLetGoOfPointer(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{
		{Name: "k", X: KnobAxis{Controller: 1, Release: ReleaseReturn}},
		{Name: "pad", XY: true, PointerInput: PointerAbsolute, X: KnobAxis{Controller: 74}, Y: KnobAxis{Controller: 71}},
	},
		key(keyA, KnobAction{Knob: "k"}),
		key(keyB, KnobAction{Knob: "pad", Toggle: true}),
	))
	r.press(keyA, "")
	r.press(keyB, "")
	if movement, position := r.e.GripNeeds(); !movement || !position {
		t.Fatalf("needs: movement %v, position %v", movement, position)
	}
	r.expect("turn", r.e.Turn(time.Time{}, 0, 0.5, nil), cc(1, 0.5))
	r.expect("let go", r.e.LetGoOfPointer(time.Time{}, nil), cc(1, 0))
	if r.e.Gripped() {
		t.Fatal("still gripped")
	}
	r.expect("turn after", r.e.Turn(time.Time{}, 0, 0.5, nil), "")
	// The held key, let go and pressed again, grips again; the toggle's
	// next press turns its grip on.
	r.release(keyA, "")
	r.release(keyB, "")
	r.press(keyA, "")
	r.press(keyB, "")
	if movement, position := r.e.GripNeeds(); !movement || !position {
		t.Errorf("pressed again: movement %v, position %v", movement, position)
	}
}

// A knob that the touchpad places has two values, neither endless.
func TestKnobPlacedNeedsTwoValues(t *testing.T) {
	for _, k := range []Knob{
		{Name: "one", PointerInput: PointerAbsolute, X: KnobAxis{Controller: 1}},
		{Name: "enc", XY: true, PointerInput: PointerAbsolute, X: KnobAxis{Controller: 1}, Y: KnobAxis{Controller: 2, Encoding: EncodingOffset}},
	} {
		if _, err := New(knobProfile([]Knob{k})); err == nil {
			t.Errorf("%s: no error", k.Name)
		}
	}
	if _, err := New(knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1}}}, key(keyA, KnobAction{Knob: "k", Role: KnobStep, Toggle: true}))); err == nil {
		t.Error("a stepping key toggles")
	}
}

// While a key turns a knob, the knob is sent as often as the engine is
// moved on, and not with every position of an axis or movement of the
// pointer as well: those come a thousand times a second each. A key still
// finds the knob where it is by then.
func TestTurningKnobIsSentAtItsOwnPace(t *testing.T) {
	stick := control.Axis(0)
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1}}, {Name: "g", X: KnobAxis{Controller: 2}}},
		key(keyUp, KnobAction{Knob: "k", Role: KnobTurn}),
		key(keyDown, KnobAction{Knob: "g", Role: KnobGrip}),
		Binding{Source: Source{Code: stick}, Action: ControlChange{Controller: 7}}))
	r.e.SetPace(Pace{Turn: time.Second})
	r.at(ms(0), keyUp, 1, "")
	r.at(ms(0), keyDown, 1, "")
	for n := 1; n <= 90; n++ {
		for _, m := range r.e.Handle(control.Event{Code: stick, Value: float64(n) / 100, Time: ms(n)}, nil) {
			if m.Index == 1 {
				t.Fatalf("after %d ms the position of an axis sent the knob: %v", n, m)
			}
		}
		for _, m := range r.e.Turn(ms(n), 0, 0.01, nil) {
			if m.Index == 1 {
				t.Fatalf("after %d ms the pointer sent the knob: %v", n, m)
			}
		}
	}
	r.at(ms(90), keyUp, 0, cc(1, 0.09))
}

// What an axis sends is listed by the name it has; two halves that send one
// thing are listed once, by the name either has.
func TestNamedAxes(t *testing.T) {
	half := func(r Range, label string, down bool) Binding {
		return Binding{Source: Source{Code: control.Axis(1), Range: r}, Action: PitchBend{Down: down}, Label: label}
	}
	for _, c := range []struct{ lower, upper, want string }{{"Down", "Up", "Up"}, {"", "Up", "Up"}, {"Down", "", "Down"}, {"", "", ""}} {
		r := newRig(t, knobProfile([]Knob{{Name: "mod", Label: "Wheel", X: KnobAxis{Controller: 1}}},
			key(keyA, KnobAction{Knob: "mod"}),
			Binding{Source: Source{Code: control.Axis(0)}, Action: ControlChange{Controller: 16}, Label: "Filter"},
			// The knob sends this as well, and is what is listed.
			Binding{Source: Source{Code: control.Axis(2)}, Action: ControlChange{Controller: 1}, Label: "Hidden"},
			half(RangeLower, c.lower, true), half(RangeUpper, c.upper, false),
		))
		var got []string
		for _, s := range r.e.Controllers() {
			got = append(got, s.Label)
		}
		if want := []string{"Filter", c.want, "Wheel"}; !slices.Equal(got, want) {
			t.Errorf("listed as %q, want %q", got, want)
		}
	}
}
