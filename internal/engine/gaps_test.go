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

// tap presses and lets go of a key, whatever it sends.
func (r *rig) tap(codes ...control.Code) {
	for _, code := range codes {
		r.e.Handle(control.Event{Code: code, Value: 1}, nil)
		r.e.Handle(control.Event{Code: code}, nil)
	}
}

// Both keys of a pair held together bring back what the profile starts
// with, whichever is pressed last, and that is not zero here.
func TestOppositesRestoreTheDefaults(t *testing.T) {
	for _, pair := range [][2]Command{
		{CommandOctaveUp, CommandOctaveDown}, {CommandTransposeUp, CommandTransposeDown}, {CommandChannelUp, CommandChannelDown},
		{CommandVelocityUp, CommandVelocityDown}, {CommandLayoutNext, CommandLayoutPrevious},
	} {
		p := Profile{
			Layouts:  []Layout{{Name: "a"}, {Name: "b"}, {Name: "c"}},
			Global:   []Binding{key(keyUp, pair[0]), key(keyDown, pair[1])},
			Defaults: Defaults{Octave: 1, Transpose: -2, Channel: 5, Velocity: 70, Layout: "b"},
		}
		start := newRig(t, p).e.State()
		for _, order := range [][2]control.Code{{keyUp, keyDown}, {keyDown, keyUp}} {
			r := newRig(t, p)
			r.tap(order[0])
			r.press(order[0], "")
			if r.e.State() == start {
				t.Errorf("%v changed nothing", pair)
			}
			r.press(order[1], "")
			if got := r.e.State(); got != start {
				t.Errorf("%v together: %+v, want %+v", pair, got, start)
			}
			// Turned off with a key held, the other does its own again.
			r.reset("")
			r.tap(order[1])
			if r.e.State() == start {
				t.Errorf("%v: a key held before the instrument was silenced still counts", pair)
			}
		}
	}
}

// At either end of the layouts, the channels and the notes there is no next
// one, and the last one is still there.
func TestEndsOfRanges(t *testing.T) {
	p := Profile{Layouts: []Layout{{Name: "a"}, {Name: "b"}}, Defaults: Defaults{Velocity: 100},
		Global: []Binding{key(keyUp, CommandLayoutNext), key(keyDown, CommandLayoutPrevious), key(keyA, Note{Note: 127}), key(keyB, Note{Note: 120}), key(keyC, CommandChord)}}
	r := newRig(t, p)
	r.tap(keyDown)
	if got := r.e.State().Layout; got != "a" {
		t.Errorf("before the first layout: %s", got)
	}
	r.tap(keyUp, keyUp, keyUp)
	if got := r.e.State().Layout; got != "b" {
		t.Errorf("behind the last layout: %s", got)
	}
	r.press(keyA, "NoteOn ch=1 note=G8 velocity=100")
	r.press(keyB, "NoteOn ch=1 note=C8 velocity=100")
	r.tap(keyC)
	if got := r.e.State().Chord; got != "+7" {
		t.Errorf("chord %q", got)
	}
	r.release(keyA, "NoteOff ch=1 note=G8 velocity=0")
	r.release(keyB, "NoteOff ch=1 note=C8 velocity=0")
	// The chord's note at the very end plays, one beyond it does not.
	r.press(keyB, "NoteOn ch=1 note=C8 velocity=100; NoteOn ch=1 note=G8 velocity=100")
	r.release(keyB, "NoteOff ch=1 note=C8 velocity=0; NoteOff ch=1 note=G8 velocity=0")
	r.press(keyA, "NoteOn ch=1 note=G8 velocity=100")
	// With one note held, the chord is forgotten.
	r.tap(keyC)
	if got := r.e.State().Chord; got != "" {
		t.Errorf("chord of one note: %q", got)
	}
}

// After a panic nothing is shown as sounding, and the keys start afresh.
func TestPanicForgetsAll(t *testing.T) {
	r := newRig(t, baseProfile(key(keyA, Note{Note: 60}), key(keyB, Note{Note: 100}), key(keyPanic, CommandPanic)))
	start := r.e.State()
	r.press(keyA, "NoteOn ch=1 note=C3 velocity=100")
	r.press(keyB, "NoteOn ch=1 note=E6 velocity=100")
	r.tap(keyPanic)
	if got := r.e.State(); got != start {
		t.Errorf("after the panic: %+v", got)
	}
	r.release(keyA, "")
	r.press(keyA, "NoteOn ch=1 note=C3 velocity=100")
	if got := r.e.State().Notes; got != [2]uint64{1 << 60, 0} {
		t.Errorf("shown as sounding: %b", got)
	}
	r.release(keyA, "NoteOff ch=1 note=C3 velocity=0")
	if got := r.e.State(); got != start {
		t.Errorf("after the note: %+v", got)
	}
}

// What the numbers of a profile may be at most, and at least, is allowed;
// one beyond is not. The message says which binding it is.
func TestLimitsOfProfiles(t *testing.T) {
	on := func(b Binding) Profile { return baseProfile(key(keyC, Note{}), b) }
	with := func(d Defaults) Profile { p := baseProfile(); p.Defaults = d; return p }
	knob := func(k Knob) Profile { return knobProfile([]Knob{k}) }
	part := key(keyA, Passthrough{})
	part.Source.Part = "Touchpad"
	for name, tt := range map[string]struct {
		p  Profile
		ok bool
	}{
		"lowest defaults":  {with(Defaults{Octave: -MaxOctave, Transpose: -MaxTranspose, Velocity: 1}), true},
		"highest defaults": {with(Defaults{Octave: MaxOctave, Transpose: MaxTranspose, Channel: 15, Velocity: 127}), true},
		"octave":           {with(Defaults{Octave: -MaxOctave - 1, Velocity: 1}), false},
		"transpose":        {with(Defaults{Transpose: MaxTranspose + 1, Velocity: 1}), false},
		"note":             {on(key(keyA, Note{Note: 127, Velocity: 127, Channel: 16})), true},
		"note channel":     {on(key(keyA, Note{Channel: 17})), false},
		"note offset":      {on(key(keyA, Note{ChannelOffset: 15})), true},
		"note offset 16":   {on(key(keyA, Note{ChannelOffset: 16})), false},
		"controller":       {on(key(keyA, ControlChange{Controller: 127, Value: 127, Glide: MaxGlide})), true},
		"value":            {on(key(keyA, ControlChange{Value: 128})), false},
		"glide":            {on(key(keyA, ControlChange{Glide: MaxGlide + 1})), false},
		"glide below 0":    {on(key(keyA, ControlChange{Glide: -1})), false},
		"cc channel":       {on(key(keyA, ControlChange{Channel: 17})), false},
		"bend":             {on(key(keyA, PitchBend{Glide: MaxGlide})), true},
		"bend glide":       {on(key(keyA, PitchBend{Glide: MaxGlide + 1})), false},
		"bend glide -1":    {on(key(keyA, PitchBend{Glide: -1})), false},
		"program":          {on(key(keyA, ProgramChange{Program: 127})), true},
		"program channel":  {on(key(keyA, ProgramChange{Channel: 17})), false},
		"last command":     {on(key(keyA, commandCount-1)), true},
		"no command":       {on(key(keyA, commandCount)), false},
		"passed":           {on(key(keyA, Passthrough{})), true},
		"passed axis":      {on(key(stickX, Passthrough{})), false},
		"passed with":      {on(key(keyA, Passthrough{}, keyShift)), false},
		"passed part":      {on(part), false},
		"names":            {knob(Knob{Name: "azAZ09_", Label: strings.Repeat("é", MaxKnobLabel)}), true},
		"long label":       {knob(Knob{Name: "k", Label: strings.Repeat("a", MaxKnobLabel+1)}), false},
		"label blanks":     {knob(Knob{Name: "k", Label: " a"}), false},
		"label not text":   {knob(Knob{Name: "k", Label: "a\xff"}), false},
		"label line":       {knob(Knob{Name: "k", Label: "a\nb"}), false},
		"no name":          {knob(Knob{}), false},
		"name with dash":   {knob(Knob{Name: "a-b"}), false},
		"second value":     {knob(Knob{Name: "k", XY: true, Y: KnobAxis{Controller: 128}}), false},
	} {
		_, err := New(tt.p)
		if (err == nil) != tt.ok {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && len(tt.p.Layouts[0].Bindings) == 2 && !strings.Contains(err.Error(), `layout "main", binding 2: `) {
			t.Errorf("%s: does not say where: %v", name, err)
		}
	}
}

// A setting beyond its limits is as if it was not made.
func TestSettingsOutOfRange(t *testing.T) {
	at := func(set func(*Engine)) string {
		r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 9}}},
			key(trigger, Note{Note: 60}), key(keyA, KnobAction{Knob: "k", Role: KnobStep}), key(keyB, KnobAction{Knob: "k", Role: KnobTurn})))
		set(r.e)
		var out []midi.Message
		for i, v := range []float64{0.45, 0.502, 0.52, 0.6, 1, 0.52, 0.495, 0.48, 0} {
			out = r.e.Handle(control.Event{Code: trigger, Value: v, Time: ms(i)}, out)
			out = append(out, midi.ProgramChange(15, uint8(i)))
		}
		out = r.e.Handle(control.Event{Code: keyA, Value: 1, Time: ms(20)}, out)
		out = r.e.Handle(control.Event{Code: keyB, Value: 1, Time: ms(20)}, out)
		return render(r.e.Tick(ms(100), out))
	}
	usual := at(func(*Engine) {})
	for name, set := range map[string]func(*Engine){
		"hysteresis below 0": func(e *Engine) { e.SetHysteresis(-0.1) }, "hysteresis above 1": func(e *Engine) { e.SetHysteresis(1.1) },
		"no number": func(e *Engine) { e.SetHysteresis(math.NaN()) },
		"no pace":   func(e *Engine) { e.SetPace(Pace{}) }, "a step above 1": func(e *Engine) { e.SetPace(Pace{Step: 1.1}) },
	} {
		if got := at(set); got != usual {
			t.Errorf("%s:\n got: %s\nwant: %s", name, got, usual)
		}
	}
	for name, set := range map[string]func(*Engine){
		"hysteresis 0": func(e *Engine) { e.SetHysteresis(0) }, "hysteresis 1": func(e *Engine) { e.SetHysteresis(1) },
		"step 1": func(e *Engine) { e.SetPace(Pace{Step: 1}) }, "turn": func(e *Engine) { e.SetPace(Pace{Turn: time.Second / 4}) },
	} {
		if at(set) == usual {
			t.Errorf("%s changes nothing", name)
		}
	}

	learn := func(threshold float64) string {
		r := newRig(t, baseProfile(key(trigger, ControlChange{Controller: 9})))
		r.e.Handle(control.Event{Code: trigger}, nil)
		r.e.SetLearning(true, threshold, nil)
		var out []midi.Message
		for i := range 101 {
			out = r.e.Handle(control.Event{Code: trigger, Value: float64(i) / 100}, out)
		}
		return render(out)
	}
	for _, v := range []float64{0, -1, 1.5, math.NaN()} {
		if learn(v) != learn(DefaultLearnThreshold) {
			t.Errorf("a learn threshold of %v is not taken as the usual one", v)
		}
	}
	if learn(1) != learn(MaxLearnThreshold) || learn(1) == learn(DefaultLearnThreshold) {
		t.Error("a learn threshold of 1 is not the highest there is")
	}
}

// A glide that is sent elsewhere on its way goes on from where it is, as
// fast as it was, without a jump, and never past its new place.
func TestGlideTurnsAround(t *testing.T) {
	for _, tt := range []struct {
		turn     int // when it is sent elsewhere, in milliseconds
		to       float64
		straight bool // never past the place, as it was on the way there
	}{{50, 0, false}, {12, 0.3, true}, {20, 0.9, true}, {30, 0.1, false}} {
		r := newRig(t, baseProfile(key(trigger, ControlChange{Controller: 9, Glide: 100 * time.Millisecond})))
		var values []float64
		at := func(msgs []midi.Message) {
			if len(msgs) > 0 {
				values = append(values, float64(msgs[len(msgs)-1].Value)/float64(midi.ValueMax))
			} else if len(values) > 0 {
				values = append(values, values[len(values)-1])
			}
		}
		at(r.e.Handle(control.Event{Code: trigger, Value: 1, Time: ms(0)}, nil))
		for n := 1; n <= tt.turn; n++ {
			at(r.e.Tick(ms(n), nil))
		}
		speed := values[len(values)-1] - values[len(values)-2]
		n := len(values)
		at(r.e.Handle(control.Event{Code: trigger, Value: tt.to, Time: ms(tt.turn)}, nil))
		for n := tt.turn + 1; n <= tt.turn+100; n++ {
			at(r.e.Tick(ms(n), nil))
		}
		if next := values[n+1] - values[n]; !tt.straight && (next < 0 || next > speed+0.01) {
			t.Errorf("%+v: went on by %.3f a millisecond, after %.3f", tt, next, speed)
		}
		for i := 1; i < len(values); i++ {
			// The spring moves by 8/e of the way in a glide's time at most.
			if d := math.Abs(values[i] - values[i-1]); d > 0.04 {
				t.Errorf("%+v: jumped by %.3f at step %d", tt, d, i)
			}
			if tt.straight && values[i] > tt.to+0.001 {
				t.Errorf("%+v: at %.3f, past its place", tt, values[i])
			}
		}
		// What is the same on the wire is not sent again.
		last := uint32(values[len(values)-1] * float64(midi.ValueMax))
		if r.e.Moving() || midi.To7(last) != midi.To7(midi.Unit(tt.to)) {
			t.Errorf("%+v: ended at %.3f, moving: %v", tt, values[len(values)-1], r.e.Moving())
		}
	}
}

// The pointer's movements and letting go of it tell the time: a glide they
// begin begins then, and not when a key was last heard.
func TestPointerTellsTheTime(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1, Glide: 100 * time.Millisecond, Release: ReleaseReturn}}},
		key(keyA, KnobAction{Knob: "k"}), key(keyB, KnobAction{Knob: "k", Toggle: true})))
	r.at(ms(0), keyA, 1, "")
	r.expect("turn", r.e.Turn(ms(1000), 0, 1, nil), "")
	r.tick(ms(1050), cc(1, spring(0.5)))
	r.tick(ms(1100), cc(1, 1))
	holds := r.e.KnobHolds()
	r.expect("let go", r.e.LetGoOfPointer(ms(2000), nil), "")
	if r.e.KnobHolds() == holds {
		t.Error("letting go of a grip is not counted")
	}
	r.tick(ms(2050), cc(1, 1-spring(0.5)))
	r.tick(ms(2100), cc(1, 0))
	r.at(ms(2200), keyA, 0, "")

	r.at(ms(3000), keyB, 1, "")
	r.at(ms(3000), keyB, 0, "")
	if !r.e.GripOn(KnobAction{Knob: "k"}) {
		t.Fatal("the grip is not on")
	}
	holds = r.e.KnobHolds()
	r.e.LetGoOfPointer(ms(3100), nil)
	if r.e.KnobHolds() == holds || r.e.GripOn(KnobAction{Knob: "k"}) || r.e.Gripped() {
		t.Error("a toggled grip was not let go of")
	}
	if got := r.e.Knobs()[0]; got.Held {
		t.Error("still held by nothing")
	}
}

// The place of a knob and the value it sends lead to each other.
func TestPlaceAndValue(t *testing.T) {
	for _, ax := range []KnobAxis{{Controller: 1}, {PitchBend: true}} {
		for i := range 101 {
			at := float64(i) / 100
			if got := valuePlace(&ax, placeValue(&ax, at)); math.Abs(got-at) > 1e-6 {
				t.Errorf("pitch bend %v: %v leads back to %v", ax.PitchBend, at, got)
			}
		}
	}
	if placeValue(&KnobAxis{PitchBend: true}, 0.5) != midi.ValueCenter {
		t.Error("the middle of a bend is not its middle")
	}
}

// What another engine takes over: the step of the velocity and the chord too.
func TestCarryChordAndStep(t *testing.T) {
	p := baseProfile(key(keyA, Note{Note: 60}), key(keyB, Note{Note: 64}), key(keyC, CommandChord), key(keyDown, CommandVelocityDown))
	r := newRig(t, p)
	r.e.SetVelocityStep(5)
	r.press(keyA, "NoteOn ch=1 note=C3 velocity=100")
	r.press(keyB, "NoteOn ch=1 note=E3 velocity=100")
	r.tap(keyC)
	next := newRig(t, p)
	next.e.Carry(nil)
	next.e.Carry(r.e)
	if got := next.e.State().Chord; got != "+4" {
		t.Errorf("chord %q", got)
	}
	r.e.Do(CommandVelocityDown, nil)
	next.tap(keyDown)
	if got, want := next.e.State().Velocity, r.e.State().Velocity; got != want || got == 100 {
		t.Errorf("velocity a step down: %d, want %d", got, want)
	}
	r.e.Do(CommandVelocityUp, nil)
	next.e.Do(CommandVelocityUp, nil)
	next.press(keyA, "NoteOn ch=1 note=C3 velocity=100; NoteOn ch=1 note=E3 velocity=100")
	next.release(keyA, "NoteOff ch=1 note=C3 velocity=0; NoteOff ch=1 note=E3 velocity=0")
}

// Lists come in the same order each time, and hold what they are to.
func TestListsInOrder(t *testing.T) {
	var bindings []Binding
	for i := range uint16(12) {
		bindings = append(bindings, key(control.Key(200-i), Passthrough{}), key(control.Key(0x11f-i), Note{}), key(control.Axis(40-i), PitchBend{}))
	}
	half := Binding{Source: Source{Code: control.Axis(1), Range: RangeUpper, Part: "Pad"}, Action: PitchBend{}}
	touch := Binding{Source: Source{Code: control.Key(7), Part: "Pad"}, Action: Nothing{}}
	bindings = append(bindings, half, touch, key(control.Key(9), Note{}, keyShift), key(control.Key(0x120), Note{}), key(control.Key(0x10f), Note{}))
	e := newRig(t, baseProfile(bindings...)).e
	for range 5 {
		passed, buttons, axes := e.Passed(), e.MouseButtons(), e.Neutrals()
		if len(passed) != 12 || !slices.IsSortedFunc(passed, func(a, b control.Code) int { return int(a.Num) - int(b.Num) }) {
			t.Fatalf("passed: %v", passed)
		}
		if len(buttons) != 12 || !slices.IsSortedFunc(buttons, func(a, b control.Code) int { return int(a.Num) - int(b.Num) }) {
			t.Fatalf("mouse buttons: %v", buttons)
		}
		if len(axes) != 13 || axes[12] != (Neutral{Code: control.Axis(1), Part: "Pad", At: 0.5}) ||
			!slices.IsSortedFunc(axes[:12], func(a, b Neutral) int { return int(a.Code.Num) - int(b.Code.Num) }) {
			t.Fatalf("axes: %v", axes)
		}
		keys, _, _ := e.Keys()
		for _, k := range keys {
			if k.Code == control.Key(7) || k.Code == control.Key(9) {
				t.Errorf("%v is listed as a key of its own", k.Code)
			}
		}
	}
	// A key of a combination with one modifier is not one with another.
	r := newRig(t, baseProfile(key(keyA, Note{Note: 60}, keyShift), key(keyA, Note{Note: 61}, keyUp)))
	r.press(keyShift, "")
	r.press(keyA, "NoteOn ch=1 note=C3 velocity=100")
	if !r.e.HeldWith(keyA, "", RangeWhole, []control.Code{keyShift}) || r.e.HeldWith(keyA, "", RangeWhole, []control.Code{keyUp}) || r.e.HeldWith(keyA, "", RangeWhole, nil) {
		t.Error("held with the wrong modifier")
	}
}

// A knob that glides is on the new channel at once where it stands.
func TestKnobArrivesAtOnce(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1, Glide: 100 * time.Millisecond}}},
		key(keyA, KnobAction{Knob: "k", Role: KnobSet, Set: [2]float64{1}}), key(keyUp, CommandChannelUp)))
	r.at(ms(0), keyA, 1, "")
	r.at(ms(1), keyA, 0, "")
	r.tick(ms(100), cc(1, 1))
	r.at(ms(200), keyUp, 1, midi.ControlChange(1, 1, midi.Unit(1)).String())
	if r.e.Moving() {
		t.Error("it glides there")
	}
}

// A key that was let go of for the pointer holds nothing any longer, and
// letting go of the key itself takes nothing from another that does.
func TestDroppedGripHoldsNothing(t *testing.T) {
	r := newRig(t, knobProfile([]Knob{{Name: "k", X: KnobAxis{Controller: 1, Release: ReleaseReturn}}},
		key(keyA, KnobAction{Knob: "k"}), key(keyB, KnobAction{Knob: "k"}), key(keyC, KnobAction{Knob: "k", Toggle: true})))
	r.press(keyA, "")
	r.e.LetGoOfPointer(time.Time{}, nil)
	r.press(keyB, "")
	r.expect("turn", r.e.Turn(time.Time{}, 0, 0.5, nil), cc(1, 0.5))
	r.release(keyA, "")
	if !r.e.Gripped() {
		t.Error("the other key's grip is gone")
	}
	r.release(keyB, cc(1, 0))
	if r.e.Gripped() {
		t.Error("still gripped")
	}
	// Silenced, a toggled grip is off, and its key turns it on again.
	r.tap(keyC)
	r.reset("")
	if r.e.Gripped() || r.e.GripOn(KnobAction{Knob: "k"}) || r.e.Knobs()[0].Held {
		t.Error("a toggled grip outlived the silence")
	}
	r.tap(keyC)
	if !r.e.Gripped() {
		t.Error("the key does not turn the grip on again")
	}
}
