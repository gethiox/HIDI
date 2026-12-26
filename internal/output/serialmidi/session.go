package serialmidi

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

// The speeds used where none is chosen: that of a MIDI cable, and for MIDI 2.0
// one that every microcontroller with USB takes and that sends a note in about
// a tenth of a millisecond.
const (
	Baud1 = 31250
	Baud2 = 1_000_000
)

// Config is what the user chose.
type Config struct {
	Enabled bool
	// Port is the device file of the serial port.
	Port string
	// Baud is the speed, 0 for the usual one.
	Baud int
	// MIDI2 sends MIDI 2.0.
	MIDI2 bool
}

// Speed is the speed in bits a second.
func (c Config) Speed() int {
	switch {
	case c.Baud != 0:
		return c.Baud
	case c.MIDI2:
		return Baud2
	}
	return Baud1
}

// Status is how the port stands.
type Status struct {
	Config
	// Ready says that the port is open. While it is not, Problem is the
	// reason. Whether anything is at the other end cannot be known.
	Ready   bool
	Problem string
}

// Options are what a session is made with.
type Options struct {
	// Changed is called when the status is another. It may be nil.
	Changed func()
	Logger  *slog.Logger
}

// Session is the serial port of all instruments. It is safe for concurrent
// use.
type Session struct {
	opts Options
	log  *slog.Logger

	mu     sync.Mutex
	status Status
	queue  []waiting
	// sounding are the notes sent and not ended, by channel and note, and
	// left those that sounded when the port was lost: they are ended when it
	// is back.
	sounding, left map[[2]uint8]bool

	changed chan struct{} // holds a value after the configuration changed
	ready   chan struct{} // holds a value while queue has something
}

// waiting is a message in the queue.
type waiting struct {
	midi.Message
	since time.Time
}

// New returns a session that does nothing until [Session.Run].
func New(opts Options) *Session {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Changed == nil {
		opts.Changed = func() {}
	}
	return &Session{
		opts: opts, log: opts.Logger,
		sounding: map[[2]uint8]bool{}, left: map[[2]uint8]bool{},
		changed: make(chan struct{}, 1), ready: make(chan struct{}, 1),
	}
}

// Set changes the configuration. It takes effect at once.
func (s *Session) Set(c Config) {
	if s.update(func(now *Status) { now.Config = c }) {
		poke(s.changed)
	}
}

// Status returns how the port stands.
func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Fine implements [output.FineBus].
func (s *Session) Fine() bool {
	c := s.Status().Config
	return c.Enabled && c.MIDI2
}

func (s *Session) update(change func(*Status)) (changed bool) {
	s.mu.Lock()
	was := s.status
	change(&s.status)
	changed = was != s.status
	s.mu.Unlock()
	if changed {
		s.opts.Changed()
	}
	return changed
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Send passes messages on. It never waits for the line.
func (s *Session) Send(msgs []midi.Message) {
	s.mu.Lock()
	ready := s.status.Ready
	if ready {
		now := time.Now()
		for _, m := range msgs {
			s.put(m, now)
		}
	}
	s.mu.Unlock()
	if ready {
		poke(s.ready)
	}
}

// put adds a message to the queue. A position takes the place of an older one
// that still waits, and its turn.
func (s *Session) put(m midi.Message, now time.Time) {
	switch key := [2]uint8{m.Channel, m.Index}; m.Kind {
	case midi.KindNoteOn:
		s.sounding[key] = true
		delete(s.left, key)
	case midi.KindNoteOff:
		delete(s.sounding, key)
		delete(s.left, key)
	}
	if m.Continuous() {
		for i := len(s.queue) - 1; i >= 0; i-- {
			if q := &s.queue[i]; q.Kind == m.Kind && q.Channel == m.Channel && q.Index == m.Index {
				q.Value = m.Value
				return
			}
		}
	}
	s.queue = append(s.queue, waiting{m, now})
}

// end puts the end of notes into the queue and forgets them. The caller holds
// s.mu.
func (s *Session) end(notes map[[2]uint8]bool) {
	for key := range notes {
		s.queue = append(s.queue, waiting{midi.NoteOff(key[0], midi.Note(key[1]), 0), time.Now()})
	}
	clear(notes)
}

// patience is how long a note lets positions go first that were there before
// it. As long as the line has room everything keeps its order.
const patience = 2 * time.Millisecond

// next takes the message whose turn it is out of the queue.
func (s *Session) next(now time.Time) (m midi.Message, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) == 0 {
		return m, false
	}
	turn := 0
	if first := s.queue[0]; first.Continuous() && now.Sub(first.since) > patience {
		for i, q := range s.queue {
			if !q.Continuous() {
				turn = i
				break
			}
		}
	}
	m = s.queue[turn].Message
	s.queue = append(s.queue[:turn], s.queue[turn+1:]...)
	return m, true
}

const (
	// ahead is how much of what is played the system gets before the line
	// has room for it, in time. It is what a note has to wait at most behind
	// others, and has to bridge the time until HIDI runs again.
	ahead = time.Millisecond
	// sensing is how long the line is silent at most; 300 ms are allowed.
	sensing = 250 * time.Millisecond
)

// port is an open serial port.
type port interface {
	Write(b []byte) (int, error)
	// Close closes the port after what was written is sent.
	Close() error
}

// openPort is a variable for the tests.
var openPort = open

// serve sends what is played until the configuration changes, ctx ends or the
// port is lost.
func (s *Session) serve(ctx context.Context, c Config) error {
	p, err := openPort(c.Port, c.Speed())
	if err != nil {
		return err
	}
	defer p.Close()
	s.mu.Lock()
	s.queue = nil
	s.end(s.left)
	s.mu.Unlock()
	s.update(func(now *Status) { now.Ready, now.Problem = now.Config == c, "" })
	s.log.Info("serial MIDI started", "port", c.Port, "baud", c.Speed(), "midi_2", c.MIDI2)
	lost := func(err error) error {
		s.mu.Lock()
		s.status.Ready = false // nothing is put into the queue any more
		maps.Copy(s.left, s.sounding)
		clear(s.sounding)
		s.queue = nil
		s.mu.Unlock()
		return fmt.Errorf("failed to write to %s: %w", c.Port, err)
	}

	// A byte takes ten bits: one to begin and one to end it.
	perByte := 10 * time.Second / time.Duration(c.Speed())
	free := time.Now() // when the line has sent all it was given
	e := encoder{midi2: c.MIDI2}
	var buf []byte
	send := func() error {
		if _, err := p.Write(buf); err != nil {
			return lost(err)
		}
		if now := time.Now(); free.Before(now) {
			free = now
		}
		free = free.Add(time.Duration(len(buf)) * perByte)
		return nil
	}
	// flush sends what is in the queue, each message when there is room for
	// it.
	flush := func() error {
		for {
			if wait := time.Until(free) - ahead; wait > 0 {
				time.Sleep(wait)
			}
			m, ok := s.next(time.Now())
			if !ok {
				return nil
			}
			buf = e.message(buf[:0], m)
			if err := send(); err != nil {
				return err
			}
		}
	}

	silence := time.NewTimer(sensing)
	defer silence.Stop()
	for {
		if err := flush(); err != nil {
			return err
		}
		silence.Reset(sensing)
		select {
		case <-s.ready:
			continue
		case <-silence.C:
			buf = e.sensing(buf[:0])
			if err := send(); err != nil {
				return err
			}
			continue
		case <-ctx.Done():
		case <-s.changed:
		}
		// The port may be another from now on, or none.
		s.mu.Lock()
		s.status.Ready = false
		s.end(s.sounding)
		s.mu.Unlock()
		return flush()
	}
}

// retry is how long after a failure the port is tried again: an adapter may be
// plugged in later.
var retry = 2 * time.Second

// Run is the session until ctx ends. What was sent before that still goes out.
func (s *Session) Run(ctx context.Context) {
	said := ""
	for ctx.Err() == nil {
		select {
		case <-s.changed: // it is read now
		default:
		}
		c := s.Status().Config
		if !c.Enabled {
			said = ""
			select {
			case <-ctx.Done():
			case <-s.changed:
			}
			continue
		}
		err := s.serve(ctx, c)
		problem := ""
		if err != nil {
			problem = err.Error()
			if problem != said {
				s.log.Error("serial MIDI unavailable; retrying", "error", err)
			}
		}
		said = problem
		s.update(func(now *Status) { now.Ready, now.Problem = false, problem })
		if err == nil {
			continue
		}
		select {
		case <-ctx.Done():
		case <-s.changed:
		case <-time.After(retry):
		}
	}
}
