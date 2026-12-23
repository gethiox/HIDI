package engine

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/midi"
)

func TestChannelFor(t *testing.T) {
	for _, c := range []struct{ selected, own, offset, want uint8 }{
		{0, 0, 0, 0}, {3, 0, 2, 5}, {15, 0, 1, 0}, {3, 1, 0, 0}, {3, 16, 0, 15}, {15, 10, 0, 9},
	} {
		if got := ChannelFor(c.selected, c.own, c.offset); got != c.want {
			t.Errorf("ChannelFor(%d, %d, %d) = %d, want %d", c.selected, c.own, c.offset, got, c.want)
		}
	}
	for _, a := range []Action{
		Note{Note: 60, Channel: 17}, Note{Note: 60, Channel: 2, ChannelOffset: 1},
		ControlChange{Channel: 17}, PitchBend{Channel: 17}, ProgramChange{Channel: 2, ChannelOffset: 1},
	} {
		if p := baseProfile(key(keyA, a)); p.Validate() == nil {
			t.Errorf("%+v is taken", a)
		}
	}
}

// Every kind of binding plays on a channel of its own whatever channel the
// instrument is on, next to those that follow it.
func TestOwnChannel(t *testing.T) {
	r := newRig(t, baseProfile(
		key(keyA, Note{Note: 60, Channel: 10}),
		key(keyB, ControlChange{Controller: 1, Channel: 10}),
		key(keyC, ProgramChange{Program: 5, Channel: 10}),
		key(keyDown, Note{Note: 61}),
		key(keyUp, CommandChannelUp),
		Binding{Source: Source{Code: stickX, Centered: true}, Action: PitchBend{Channel: 10}},
	))
	for range 2 {
		r.press(keyA, "NoteOn ch=10 note=C3 velocity=100")
		r.release(keyA, "NoteOff ch=10 note=C3 velocity=0")
		r.press(keyB, midi.ControlChange(9, 1, midi.From7(127)).String())
		r.release(keyB, midi.ControlChange(9, 1, 0).String())
		r.press(keyC, midi.ProgramChange(9, 5).String())
		r.release(keyC, "")
		r.set(stickX, 1, "PitchBend ch=10 bend=+8191")
		r.set(stickX, 0.5, "PitchBend ch=10 bend=+0")
		r.press(keyUp, "")
		r.release(keyUp, "")
	}
	r.press(keyDown, "NoteOn ch=3 note=C#3 velocity=100")
}

// A change of the channel does not touch what is on a channel of its own:
// the bend stays where the stick holds it, a glide goes on, and a latched
// controller stays on and is switched off by its key.
func TestChannelChangeLeavesOwnChannels(t *testing.T) {
	r := newRig(t, baseProfile(
		Binding{Source: Source{Code: stickX, Centered: true}, Action: PitchBend{Channel: 10}},
		Binding{Source: Source{Code: trigger}, Action: ControlChange{Controller: 7}},
		key(keyA, ControlChange{Controller: 64, Latch: true, Channel: 10}),
		key(keyB, ControlChange{Controller: 65, Latch: true}),
		key(keyUp, CommandChannelUp),
	))
	r.set(stickX, 1, "PitchBend ch=10 bend=+8191")
	r.set(trigger, 1, midi.ControlChange(0, 7, midi.From7(127)).String())
	r.press(keyA, midi.ControlChange(9, 64, midi.From7(127)).String())
	r.release(keyA, "")
	r.press(keyB, midi.ControlChange(0, 65, midi.From7(127)).String())
	r.release(keyB, "")
	r.press(keyUp, midi.ControlChange(0, 65, 0).String())
	r.release(keyUp, "")
	r.set(stickX, 0, "PitchBend ch=10 bend=-8192")
	r.press(keyA, midi.ControlChange(9, 64, 0).String())
	r.release(keyA, "")
	r.press(keyA, midi.ControlChange(9, 64, midi.From7(127)).String())
	r.reset("PitchBend ch=10 bend=+0; " + midi.ControlChange(0, 7, 0).String() + "; " + midi.ControlChange(9, 64, 0).String())
}

// The values of a knob go their own ways: the one on a channel of its own
// is left alone when the channel changes, the other moves over.
func TestKnobOwnChannel(t *testing.T) {
	p := baseProfile(key(keyA, KnobAction{Knob: "pad", Role: KnobSet, Set: [2]float64{1, 1}}), key(keyUp, CommandChannelUp))
	p.Knobs = []Knob{{Name: "pad", XY: true, X: KnobAxis{PitchBend: true, Rest: 0.5, Channel: 10}, Y: KnobAxis{Controller: 2}}}
	r := newRig(t, p)
	r.press(keyA, "PitchBend ch=10 bend=+8191; "+midi.ControlChange(0, 2, midi.From7(127)).String())
	r.release(keyA, "")
	r.press(keyUp, midi.ControlChange(1, 2, midi.From7(127)).String())
	r.release(keyUp, "")
	// The same for a bend that follows the channel: it goes to rest on
	// the old one and arrives on the new.
	p.Knobs[0].X.Channel = 0
	r = newRig(t, p)
	r.press(keyA, "PitchBend ch=1 bend=+8191; "+midi.ControlChange(0, 2, midi.From7(127)).String())
	r.release(keyA, "")
	r.press(keyUp, "PitchBend ch=1 bend=+0; PitchBend ch=2 bend=+8191; "+midi.ControlChange(1, 2, midi.From7(127)).String())
}

// The order of the knobs in a profile is for display alone: the same input
// sends the same messages, to the byte and in the same order, however the
// knobs are ordered and whatever the user calls them.
func TestKnobOrderSendsTheSame(t *testing.T) {
	keys := []control.Code{keyA, keyB, keyC, keyShift, keyDown, control.Key(2), control.Key(3), control.Key(4), control.Key(5)}
	p := baseProfile(
		key(keyA, KnobAction{Knob: "a"}),
		key(keyB, KnobAction{Knob: "b", Role: KnobTurn}),
		key(keyC, KnobAction{Knob: "c", Role: KnobSet, Set: [2]float64{0.2, 0.9}}),
		key(keyShift, KnobAction{Knob: "d", Role: KnobTurn, Direction: DirectionDown}),
		key(keyDown, KnobAction{Knob: "c", Toggle: true}),
		key(control.Key(2), CommandChannelUp),
		key(control.Key(3), CommandPanic),
		key(control.Key(4), KnobAction{Knob: "d", Role: KnobStep}),
		key(control.Key(5), KnobAction{Knob: "a", Role: KnobTurn}),
	)
	p.Knobs = []Knob{
		// Two knobs with the same controller, and one that glides.
		{Name: "a", X: KnobAxis{Controller: 1, Glide: 50 * time.Millisecond, Release: ReleaseReturn}},
		{Name: "b", X: KnobAxis{Controller: 1}},
		{Name: "c", XY: true, X: KnobAxis{PitchBend: true, Rest: 0.5, Release: ReleaseReturn}, Y: KnobAxis{Controller: 2, Channel: 5}},
		{Name: "d", X: KnobAxis{Controller: 3, Encoding: EncodingTwos}},
	}
	run := func(p Profile) string {
		e, err := New(p)
		if err != nil {
			t.Fatal(err)
		}
		rnd := rand.New(rand.NewPCG(7, 7))
		var out []midi.Message
		for n := range 3000 {
			now := ms(n * 5)
			switch rnd.IntN(3) {
			case 0:
				out = e.Handle(control.Event{Code: keys[rnd.IntN(len(keys))], Value: float64(rnd.IntN(2)), Time: now}, out)
			case 1:
				out = e.Turn(now, rnd.Float64()-0.5, rnd.Float64()-0.5, out)
			default:
				out = e.Tick(now, out)
			}
		}
		return render(e.Reset(out))
	}
	want := run(p)
	if len(want) < 1000 {
		t.Fatalf("hardly anything was sent: %s", want)
	}
	rnd := rand.New(rand.NewPCG(3, 4))
	for range 10 {
		q := p
		q.Knobs = slices.Clone(p.Knobs)
		rnd.Shuffle(len(q.Knobs), func(i, j int) { q.Knobs[i], q.Knobs[j] = q.Knobs[j], q.Knobs[i] })
		for i := range q.Knobs {
			q.Knobs[i].Label = "called " + q.Knobs[i].Name
		}
		if got := run(q); got != want {
			t.Fatalf("with the knobs in the order %v, something else is sent", q.Knobs)
		}
		// They show in the order of the profile.
		e, _ := New(q)
		for i, k := range e.Knobs() {
			if k.Name != q.Knobs[i].Name {
				t.Fatalf("shown as %+v, want the order %+v", e.Knobs(), q.Knobs)
			}
		}
	}
}
