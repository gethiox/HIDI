package blemidi

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

// Status is how HIDI stands as a Bluetooth device.
type Status struct {
	Enabled bool
	// Ready says that devices can find HIDI. While it is not, Problem is
	// the reason.
	Ready   bool
	Problem string
	// Pairing is until when a new device can be paired, zero if none can.
	Pairing time.Time
	// Receivers are the names of the devices that are connected and take
	// MIDI.
	Receivers []string
}

func (s Status) equal(o Status) bool {
	return s.Enabled == o.Enabled && s.Ready == o.Ready && s.Problem == o.Problem && s.Pairing.Equal(o.Pairing) && slices.Equal(s.Receivers, o.Receivers)
}

// Options are what a session is made with.
type Options struct {
	// Name is what others see.
	Name string
	// Changed is called when the status is another. It may be nil.
	Changed func()
	Logger  *slog.Logger
}

// Session is the Bluetooth side of all instruments. It is safe for concurrent
// use.
type Session struct {
	opts  Options
	log   *slog.Logger
	began time.Time

	mu     sync.Mutex
	status Status
	queue  []stamped // what waits to be sent
	heard  bool      // somebody listens
	// sounding are the notes sent and not ended, by channel and note, and
	// left those that sounded when a connection ended: they are ended when
	// there is one again.
	sounding, left map[[2]uint8]bool

	changed chan struct{} // holds a value after what the user wants changed
	waiting chan struct{} // holds a value while queue has something
	urgent  chan struct{} // the same, for what is more than a position
}

// PairingTime is how long new devices can be paired after the user asked.
const PairingTime = 3 * time.Minute

// New returns a session that does nothing until [Session.Run].
func New(opts Options) *Session {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Changed == nil {
		opts.Changed = func() {}
	}
	return &Session{
		opts: opts, log: opts.Logger, began: time.Now(),
		sounding: map[[2]uint8]bool{}, left: map[[2]uint8]bool{},
		changed: make(chan struct{}, 1), waiting: make(chan struct{}, 1), urgent: make(chan struct{}, 1),
	}
}

// Set turns the session on or off. It takes effect at once.
func (s *Session) Set(enabled bool) {
	s.update(func(now *Status) {
		now.Enabled = enabled
		if !enabled {
			now.Pairing = time.Time{}
		}
	})
	poke(s.changed)
}

// Pair lets new devices be paired for [PairingTime], or until one was. It
// reports whether the session is on.
func (s *Session) Pair() bool {
	on := false
	s.update(func(now *Status) {
		if on = now.Enabled; on {
			now.Pairing = time.Now().Add(PairingTime)
		}
	})
	poke(s.changed)
	return on
}

// Status returns how the session stands.
func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.status
	out.Receivers = slices.Clone(out.Receivers)
	return out
}

func (s *Session) update(change func(*Status)) {
	s.mu.Lock()
	was := s.status
	was.Receivers = slices.Clone(was.Receivers)
	change(&s.status)
	same := was.equal(s.status)
	s.mu.Unlock()
	if !same {
		s.opts.Changed()
	}
}

// Send passes messages on to every device that is connected. It never waits
// for the radio.
func (s *Session) Send(msgs []midi.Message) {
	at := time.Since(s.began)
	urgent := false
	s.mu.Lock()
	heard := s.heard
	if heard {
		for _, m := range msgs {
			s.queue = append(s.queue, stamped{m, at})
			urgent = urgent || !m.Continuous()
			switch key := [2]uint8{m.Channel, m.Index}; m.Kind {
			case midi.KindNoteOn:
				s.sounding[key] = true
				delete(s.left, key)
			case midi.KindNoteOff:
				delete(s.sounding, key)
				delete(s.left, key)
			}
		}
	}
	s.mu.Unlock()
	if heard {
		poke(s.waiting)
	}
	if urgent {
		poke(s.urgent)
	}
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// settle is how long a device that comes back has to begin to listen, before
// what it was left with is ended.
var settle = 500 * time.Millisecond

// listen says whether anybody is connected who takes MIDI. What sounds when
// the last one leaves is ended when there is one again.
func (s *Session) listen(heard bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if heard == s.heard {
		return
	}
	s.heard, s.queue = heard, nil
	if !heard {
		maps.Copy(s.left, s.sounding)
		clear(s.sounding)
		return
	}
	time.AfterFunc(settle, func() {
		s.mu.Lock()
		if s.heard {
			s.end(s.left)
		}
		s.mu.Unlock()
		poke(s.waiting)
	})
}

// end sends the end of notes and forgets them.
func (s *Session) end(notes map[[2]uint8]bool) {
	at := time.Since(s.began)
	for key := range notes {
		s.queue = append(s.queue, stamped{midi.NoteOff(key[0], midi.Note(key[1]), 0), at})
	}
	clear(notes)
}

func (s *Session) take() []stamped {
	s.mu.Lock()
	defer s.mu.Unlock()
	queue := s.queue
	s.queue = nil
	return queue
}

// pause is the least time between two times positions are sent. A Bluetooth
// connection carries packets only every few milliseconds anyway. Notes and
// the like do not wait for it.
const pause = 8 * time.Millisecond

// write sends what is played until ctx ends or send fails. Positions that a
// newer one follows before they are sent are left out: BlueZ keeps all it gets,
// so more than the radio carries would arrive later and later.
func (s *Session) write(ctx context.Context, send func(packet []byte) error) error {
	flush := func() error {
		for msgs := thin(s.take()); len(msgs) > 0; {
			var packet []byte
			packet, msgs = appendPacket(nil, msgs)
			if err := send(packet); err != nil {
				return err
			}
		}
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			s.end(s.sounding)
			s.mu.Unlock()
			return flush()
		case <-s.waiting:
		}
		if err := flush(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-s.urgent:
		case <-time.After(pause):
		}
	}
}

// retry is how long after a failure the Bluetooth service is asked again: the
// adapter may be plugged in later.
var retry = 5 * time.Second

// Run is the session until ctx ends. What was sent before that still goes out.
func (s *Session) Run(ctx context.Context) {
	said := ""
	for ctx.Err() == nil {
		if !s.Status().Enabled {
			select {
			case <-ctx.Done():
			case <-s.changed:
			}
			continue
		}
		err := s.serve(ctx)
		problem := ""
		if err != nil {
			problem = err.Error()
			if problem != said {
				s.log.Error("Bluetooth MIDI unavailable; retrying", "error", err)
			}
		}
		said = problem
		s.update(func(now *Status) { now.Ready, now.Problem, now.Receivers = false, problem, nil })
		if err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-s.changed:
		case <-time.After(retry):
		}
	}
	s.update(func(now *Status) { *now = Status{Enabled: now.Enabled} })
}
