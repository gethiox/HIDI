package output

import (
	"errors"
	"slices"
	"sync"

	"github.com/gethiox/HIDI/internal/midi"
)

// Bus is an output that all instruments share, such as the network. They are
// told apart by their MIDI channels there. A bus carries MIDI 1.0, unless it is
// a [FineBus].
type Bus interface {
	// Send passes messages on. It must not wait for anything: the
	// instrument plays on its own MIDI device at the same time.
	Send(msgs []midi.Message)
}

// FineBus is a bus that can carry MIDI 2.0.
type FineBus interface {
	Bus
	// Fine reports whether it does at the moment.
	Fine() bool
}

// WithBuses returns an endpoint that sends to e and to every bus. Without a
// MIDI device of its own, e being nil, an instrument sends to the buses only.
// fine says that e carries MIDI 2.0. What does not is spared the changes that
// MIDI 1.0 cannot tell.
//
// Closing the endpoint ends the notes it left sounding on the buses. On a MIDI
// device they end with the device, but a bus goes on.
func WithBuses(e Endpoint, fine bool, buses ...Bus) Endpoint {
	return &shared{own: e, fine: fine, buses: buses, sounding: map[[2]uint8]bool{}, last: map[midi.Message]uint32{}, closed: make(chan struct{})}
}

type shared struct {
	own   Endpoint // nil for none
	fine  bool     // own carries MIDI 2.0
	buses []Bus

	mu       sync.Mutex
	sounding map[[2]uint8]bool // by channel and note
	// last is the last value of every controller, pressure and pitch bend, by
	// the message without its value.
	last     map[midi.Message]uint32
	out      []midi.Message
	isClosed bool
	closed   chan struct{}
}

var errClosed = errors.New("MIDI output is closed")

func (s *shared) Send(msgs []midi.Message) error {
	s.mu.Lock()
	if s.isClosed {
		s.mu.Unlock()
		return errClosed
	}
	s.out = s.out[:0]
	for _, m := range msgs {
		switch key := [2]uint8{m.Channel, m.Index}; m.Kind {
		case midi.KindNoteOn:
			s.sounding[key] = true
		case midi.KindNoteOff:
			delete(s.sounding, key)
		}
		if !s.unchanged(m) {
			s.out = append(s.out, m)
		}
	}
	coarse := s.out
	if len(coarse) == len(msgs) {
		coarse = msgs
	}
	for _, b := range s.buses {
		if f, ok := b.(FineBus); ok && f.Fine() {
			b.Send(msgs)
		} else if len(coarse) > 0 {
			b.Send(coarse)
		}
	}
	switch {
	case s.own == nil:
		s.mu.Unlock()
		return nil
	case !s.fine && len(coarse) < len(msgs):
		msgs = slices.Clone(coarse) // s.out is used again without the lock
	}
	s.mu.Unlock()
	if len(msgs) == 0 {
		return nil
	}
	return s.own.Send(msgs)
}

// unchanged reports whether a message is a value that changed by less than MIDI
// 1.0 can tell, and remembers the value. One that comes again just as it was is
// meant to: an endless knob says the same for every step.
func (s *shared) unchanged(m midi.Message) bool {
	shift := 32 - 7
	switch m.Kind {
	case midi.KindPitchBend:
		shift = 32 - 14
	case midi.KindControlChange, midi.KindPolyPressure, midi.KindChannelPressure:
	default:
		return false
	}
	what := m
	what.Value = 0
	was, known := s.last[what]
	s.last[what] = m.Value
	return known && was != m.Value && was>>shift == m.Value>>shift
}

func (s *shared) Close() error {
	s.mu.Lock()
	if !s.isClosed {
		s.isClosed = true
		close(s.closed)
		var ends []midi.Message
		for key := range s.sounding {
			ends = append(ends, midi.NoteOff(key[0], midi.Note(key[1]), 0))
		}
		if len(ends) > 0 {
			for _, b := range s.buses {
				b.Send(ends)
			}
		}
	}
	s.mu.Unlock()
	if s.own == nil {
		return nil
	}
	return s.own.Close()
}

// Check implements [Checker].
func (s *shared) Check() error {
	if c, ok := s.own.(Checker); ok {
		return c.Check()
	}
	return nil
}

// Receive implements [Receiver].
func (s *shared) Receive(out []midi.Message) ([]midi.Message, error) {
	if r, ok := s.own.(Receiver); ok {
		return r.Receive(out)
	}
	<-s.closed
	return out, errClosed
}

// Line implements [Shared].
func (s *shared) Line() *Line {
	if l, ok := s.own.(Shared); ok {
		return l.Line()
	}
	return nil
}
