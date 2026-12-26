package serialmidi

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

// unframe is the receiver's side of a frame, without its zero at the end.
func unframe(t *testing.T, frame []byte) []byte {
	t.Helper()
	var out []byte
	for len(frame) > 0 {
		n := int(frame[0])
		if n == 0 || n > len(frame) {
			t.Fatalf("a frame that is none: % x", frame)
		}
		out = append(out, frame[1:n]...)
		if frame = frame[n:]; len(frame) > 0 {
			out = append(out, 0)
		}
	}
	if len(out) < 5 || checksum(out) != 0 {
		t.Fatalf("a packet with a wrong checksum: % x", out)
	}
	return out[:len(out)-1]
}

func TestFrame(t *testing.T) {
	if got := checksum([]byte("123456789")); got != 0xFB {
		t.Errorf("the checksum of the usual example is %#x, not 0xfb", got)
	}
	e := encoder{midi2: true}
	for _, c := range []struct {
		m    midi.Message
		want string // the packet
	}{
		{midi.NoteOn(1, 60, midi.From7(127)), "40913c00ffff0000"},
		{midi.ControlChange(0, 7, 0), "40b0070000000000"},
		{midi.PitchBend(15, midi.ValueCenter+1), "40ef000080000001"},
		{midi.ControlChange(0, 0, midi.From7(1)), "20b00001"}, // has no form in MIDI 2.0
	} {
		frame := e.message(nil, c.m)
		if i := slices.Index(frame, 0); i != len(frame)-1 {
			t.Errorf("%v: a zero inside % x", c.m, frame)
			continue
		}
		if got := hex.EncodeToString(unframe(t, frame[:len(frame)-1])); got != c.want {
			t.Errorf("%v: %s, want %s", c.m, got, c.want)
		}
	}
	// The example of the guide.
	if got := hex.EncodeToString(e.message(nil, midi.NoteOn(0, 60, midi.From7(127)))); got != "0440903c03ffff0102ea00" {
		t.Errorf("the frame of the guide is %s", got)
	}
}

// line is a serial port that keeps what it gets and when.
type line struct {
	mu     sync.Mutex
	got    []byte
	at     []time.Time
	broken bool
	closed bool
}

func (l *line) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.broken {
		return 0, errors.New("unplugged")
	}
	l.got = append(l.got, b...)
	l.at = append(l.at, time.Now())
	return len(b), nil
}

func (l *line) Close() error { l.closed = true; return nil }

func (l *line) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	got := hex.EncodeToString(l.got)
	l.got = nil
	return got
}

// session runs one on a line, in a bubble where time does not pass by itself.
func session(t *testing.T, c Config, test func(t *testing.T, s *Session, l *line, end func())) {
	synctest.Test(t, func(t *testing.T) {
		l := &line{}
		openPort = func(string, int) (port, error) {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.broken {
				return nil, errors.New("no such port")
			}
			return l, nil
		}
		defer func() { openPort = open }()
		s := New(Options{})
		s.Set(c)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); s.Run(ctx) }()
		synctest.Wait()
		end := func() { cancel(); <-done }
		test(t, s, l, end)
		end()
	})
}

func TestMIDI1(t *testing.T) {
	session(t, Config{Enabled: true, Port: "/dev/x"}, func(t *testing.T, s *Session, l *line, end func()) {
		if now := s.Status(); !now.Ready || now.Speed() != 31250 || s.Fine() {
			t.Fatalf("%+v", now)
		}
		s.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(100)), midi.NoteOn(1, 61, midi.From7(1)), midi.NoteOff(1, 61, 0)})
		time.Sleep(20 * time.Millisecond)
		if got := l.take(); got != "903c64"+"913d01"+"813d00" {
			t.Errorf("sent %s", got)
		}
		time.Sleep(time.Second)
		if got := l.take(); got != "fefefe" && got != "fefefefe" {
			t.Errorf("sent %s in a silent second", got)
		}
		// What sounds is ended.
		end()
		if got := l.take(); got != "803c00" || !l.closed {
			t.Errorf("sent %s at the end", got)
		}
	})
}

// A controller that says more than the line carries does not make notes wait.
func TestSlowLine(t *testing.T) {
	session(t, Config{Enabled: true, Port: "/dev/x"}, func(t *testing.T, s *Session, l *line, end func()) {
		var worst time.Duration
		for i := range 500 {
			// Eight axes that all move, each a thousand times a second.
			var moved []midi.Message
			for axis := range uint8(8) {
				moved = append(moved, midi.PitchBend(axis, uint32(i)<<20))
			}
			s.Send(moved)
			if i%50 == 25 {
				l.take()
				s.Send([]midi.Message{midi.NoteOn(9, 60, midi.From7(100))})
				began := time.Now()
				for !strings.Contains(hex.EncodeToString(l.peek()), "993c64") {
					time.Sleep(100 * time.Microsecond)
				}
				worst = max(worst, time.Since(began))
			}
			time.Sleep(time.Millisecond)
		}
		if worst > 5*time.Millisecond {
			t.Errorf("a note waited %v", worst)
		}
		// The last positions arrive, soon after they are reached.
		time.Sleep(10 * time.Millisecond)
		sent := l.take()
		for axis := range uint8(8) {
			last := hex.EncodeToString(midi.PitchBend(axis, uint32(499)<<20).AppendBytes(nil))
			if !strings.Contains(sent, last) {
				t.Errorf("axis %d did not reach its end", axis)
			}
		}
	})
}

func (l *line) peek() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.got)
}

// A port that was unplugged is used again when it is back, and notes that
// sounded are ended.
func TestUnplugged(t *testing.T) {
	session(t, Config{Enabled: true, Port: "/dev/x"}, func(t *testing.T, s *Session, l *line, end func()) {
		s.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(100))})
		time.Sleep(10 * time.Millisecond)
		l.mu.Lock()
		l.broken = true
		l.mu.Unlock()
		time.Sleep(time.Second)
		if now := s.Status(); now.Ready || now.Problem == "" {
			t.Fatalf("%+v", now)
		}
		s.Send([]midi.Message{midi.NoteOn(0, 70, midi.From7(100))}) // lost
		l.mu.Lock()
		l.broken = false
		l.mu.Unlock()
		l.take()
		time.Sleep(retry)
		if now := s.Status(); !now.Ready || now.Problem != "" {
			t.Fatalf("%+v", now)
		}
		if got := l.take(); !strings.HasPrefix(got, "803c00") || strings.Contains(got, "903c") {
			t.Errorf("sent %s when it was back", got)
		}
	})
}

func TestChanged(t *testing.T) {
	session(t, Config{}, func(t *testing.T, s *Session, l *line, end func()) {
		s.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(100))})
		time.Sleep(time.Second)
		if got := l.take(); got != "" || s.Status().Ready {
			t.Fatalf("sent %s while it is off", got)
		}
		s.Set(Config{Enabled: true, Port: "/dev/x", MIDI2: true})
		time.Sleep(time.Millisecond)
		if now := s.Status(); !now.Ready || now.Speed() != 1_000_000 || !s.Fine() {
			t.Fatalf("%+v", now)
		}
		s.Send([]midi.Message{midi.ControlChange(0, 7, 1)})
		time.Sleep(time.Millisecond)
		got := l.peek()
		if len(got) == 0 || hex.EncodeToString(unframe(t, got[:len(got)-1])) != "40b0070000000001" {
			t.Errorf("sent % x", got)
		}
		s.Set(Config{Port: "/dev/x"})
		time.Sleep(time.Millisecond)
		if s.Status().Ready || !l.closed {
			t.Error("the port is still open")
		}
	})
}
