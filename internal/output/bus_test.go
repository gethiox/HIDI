package output

import (
	"slices"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

type noting struct{ got []string }

func (n *noting) Send(msgs []midi.Message) {
	for _, m := range msgs {
		n.got = append(n.got, m.String())
	}
}

type ownEndpoint struct {
	noting
	line   *Line
	closed int
	heard  chan []midi.Message
}

func (e *ownEndpoint) Send(msgs []midi.Message) error { e.noting.Send(msgs); return nil }
func (e *ownEndpoint) Close() error                   { e.closed++; return nil }
func (e *ownEndpoint) Line() *Line                    { return e.line }
func (e *ownEndpoint) Receive(out []midi.Message) ([]midi.Message, error) {
	return append(out, <-e.heard...), nil
}

func TestWithBuses(t *testing.T) {
	own, bus := &ownEndpoint{line: NewLine(), heard: make(chan []midi.Message, 1)}, &noting{}
	e := WithBuses(own, true, bus)
	if e.(Shared).Line() != own.line || e.(Checker).Check() != nil {
		t.Error("the endpoint does not stand for its own device")
	}
	own.heard <- []midi.Message{midi.NoteOn(0, 1, midi.From7(1))}
	if msgs, err := e.(Receiver).Receive(nil); len(msgs) != 1 || err != nil {
		t.Errorf("received %v, %v", msgs, err)
	}
	msgs := []midi.Message{midi.NoteOn(0, 60, midi.From7(1)), midi.NoteOn(1, 60, midi.From7(1)), midi.NoteOff(0, 60, 0)}
	if err := e.Send(msgs); err != nil {
		t.Fatal(err)
	}
	if len(own.got) != 3 || !slices.Equal(own.got, bus.got) {
		t.Errorf("sent %q and %q", own.got, bus.got)
	}
	// The note left ends on the bus; the device takes its own with it.
	for range 2 {
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if len(own.got) != 3 || len(bus.got) != 4 || bus.got[3] != midi.NoteOff(1, 60, 0).String() || own.closed == 0 {
		t.Errorf("after closing: %q and %q", own.got, bus.got)
	}
	if e.Send(msgs) == nil || len(bus.got) != 4 {
		t.Error("a closed endpoint still sends")
	}
}

// Without a device of its own an instrument sends to the buses all the same.
func TestBusesAlone(t *testing.T) {
	bus := &noting{}
	e := WithBuses(nil, false, bus)
	if err := e.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(1))}); err != nil || len(bus.got) != 1 {
		t.Errorf("%q, %v", bus.got, err)
	}
	if e.(Shared).Line() != nil || e.(Checker).Check() != nil {
		t.Error("it claims to have a device")
	}
	ended := make(chan error)
	go func() { _, err := e.(Receiver).Receive(nil); ended <- err }()
	if err := e.Close(); err != nil {
		t.Error(err)
	}
	select {
	case err := <-ended:
		if err == nil {
			t.Error("a closed endpoint received")
		}
	case <-time.After(5 * time.Second):
		t.Error("receiving goes on")
	}
}

// A bus carries MIDI 1.0: a change it cannot tell is not worth sending there.
// The device gets it, and an endless knob, which says the same for every step,
// is heard for every step.
func TestFineValuesAndBuses(t *testing.T) {
	own, bus := &ownEndpoint{}, &noting{}
	e := WithBuses(own, true, bus)
	at := midi.From7(20)
	for _, m := range []midi.Message{
		midi.ControlChange(0, 1, at), midi.ControlChange(0, 1, at+1), midi.ControlChange(0, 1, at+2),
		midi.ControlChange(1, 1, at+2), midi.ControlChange(0, 2, at+2), // others
		midi.ControlChange(0, 1, midi.From7(21)),
		midi.ControlChange(0, 2, at+2), // the same again
		midi.PitchBend(0, midi.ValueCenter), midi.PitchBend(0, midi.ValueCenter+1), midi.PitchBend(0, midi.ValueCenter+1<<18),
		midi.NoteOn(0, 60, at), midi.NoteOn(0, 60, at+1),
	} {
		if err := e.Send([]midi.Message{m}); err != nil {
			t.Fatal(err)
		}
	}
	if len(own.got) != 12 || len(bus.got) != 9 {
		t.Errorf("%d messages reached the device, want 12, and %d the bus, want 9:\n%q", len(own.got), len(bus.got), bus.got)
	}
}

// fineBus is a bus that carries MIDI 2.0, which the others are spared.
type fineBus struct{ noting }

func (*fineBus) Fine() bool { return true }

func TestFineBus(t *testing.T) {
	own, coarse, fine := &ownEndpoint{}, &noting{}, &fineBus{}
	e := WithBuses(own, false, coarse, fine)
	at := midi.From7(20)
	for _, msgs := range [][]midi.Message{
		{midi.ControlChange(0, 1, at)},
		{midi.ControlChange(0, 1, at+1)},
		{midi.ControlChange(0, 1, at+2), midi.NoteOn(0, 60, at)},
	} {
		if err := e.Send(msgs); err != nil {
			t.Fatal(err)
		}
	}
	if len(own.got) != 2 || !slices.Equal(own.got, coarse.got) || len(fine.got) != 4 {
		t.Errorf("the MIDI 1.0 device got %q, the MIDI 1.0 bus %q and the MIDI 2.0 one %q", own.got, coarse.got, fine.got)
	}
}
