package output

import (
	"errors"
	"sync"

	"github.com/gethiox/HIDI/internal/midi"
)

// Bus is an output that all instruments share, such as the network. They are
// told apart by their MIDI channels there.
type Bus interface {
	// Send passes messages on. It must not wait for anything: the
	// instrument plays on its own MIDI device at the same time.
	Send(msgs []midi.Message)
}

// WithBuses returns an endpoint that sends to e and to every bus. Without a
// MIDI device of its own, e being nil, an instrument sends to the buses only.
//
// Closing the endpoint ends the notes it left sounding on the buses. On a MIDI
// device they end with the device, but a bus goes on.
func WithBuses(e Endpoint, buses ...Bus) Endpoint {
	return &shared{own: e, buses: buses, sounding: map[[2]uint8]bool{}, closed: make(chan struct{})}
}

type shared struct {
	own   Endpoint // nil for none
	buses []Bus

	mu       sync.Mutex
	sounding map[[2]uint8]bool // by channel and note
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
	for _, m := range msgs {
		switch key := [2]uint8{m.Channel, m.Index}; m.Kind {
		case midi.KindNoteOn:
			s.sounding[key] = true
		case midi.KindNoteOff:
			delete(s.sounding, key)
		}
	}
	for _, b := range s.buses {
		b.Send(msgs)
	}
	s.mu.Unlock()
	if s.own == nil {
		return nil
	}
	return s.own.Send(msgs)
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
