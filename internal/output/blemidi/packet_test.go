package blemidi

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

// heard is a message as a receiver reads it out of a packet, with the 13 bits
// of its time.
type heard struct {
	bytes string
	at    int64
}

// read takes a packet apart as the specification of MIDI over Bluetooth says,
// also with what HIDI leaves out.
func read(t *testing.T, packet []byte) (out []heard) {
	t.Helper()
	if len(packet) < 4 || len(packet) > 20 || packet[0]&0xC0 != 0x80 {
		t.Fatalf("% x is no packet for every receiver", packet)
	}
	high, last := int64(packet[0]&0x3F), int64(-1)
	for b := packet[1:]; len(b) > 0; {
		if b[0]&0x80 == 0 || len(b) < 3 || b[1]&0x80 == 0 {
			t.Fatalf("% x: no time and status before % x", packet, b)
		}
		low := int64(b[0] & 0x7F)
		if low < last {
			high++
		}
		last = low
		size := 3
		if k := b[1] >> 4; k == 0xC || k == 0xD {
			size = 2
		}
		if len(b) < 1+size {
			t.Fatalf("% x ends within a message", packet)
		}
		m, err := midi.DecodeBytes(b[1 : 1+size])
		if err != nil {
			t.Fatalf("% x: %v", packet, err)
		}
		out = append(out, heard{string(m.AppendBytes(nil)), (high<<7 | low) & 0x1FFF})
		b = b[1+size:]
	}
	return out
}

// Whatever is played arrives whole, in order and with its time.
func FuzzPackets(f *testing.F) {
	f.Add([]byte{0, 60, 100, 0, 1, 60, 0, 120, 3, 5, 0, 7, 6, 1, 1, 1})
	f.Add(bytes.Repeat([]byte{4, 9, 0, 126}, 12))
	f.Fuzz(func(t *testing.T, data []byte) {
		var msgs []stamped
		var want []heard
		at := 8100 * time.Millisecond // soon the 13 bits are full
		for ; len(data) >= 4; data = data[4:] {
			at += time.Duration(data[3]) * time.Millisecond
			m := midi.Message{Kind: midi.Kind(data[0]%7 + 1), Channel: data[0] >> 4, Index: data[1] & 0x7F, Value: uint32(data[2])<<24 | uint32(data[1])}
			msgs = append(msgs, stamped{m, at})
			want = append(want, heard{string(m.AppendBytes(nil)), at.Milliseconds() & 0x1FFF})
		}
		var got []heard
		for len(msgs) > 0 {
			var packet []byte
			before := len(msgs)
			packet, msgs = appendPacket(nil, msgs)
			if len(msgs) >= before {
				t.Fatal("a packet takes nothing")
			}
			got = append(got, read(t, packet)...)
		}
		if !slices.Equal(got, want) {
			t.Errorf("sent %x\nread %x", want, got)
		}
	})
}

func TestPacket(t *testing.T) {
	packet, rest := appendPacket(nil, []stamped{
		{midi.NoteOn(0, 60, midi.From7(100)), 1000 * time.Millisecond},
		{midi.ControlChange(1, 7, midi.From7(5)), 1030 * time.Millisecond},
	})
	// 1000 is 7*128+104, 1030 is 8*128+6.
	if want := []byte{0x87, 0xE8, 0x90, 60, 100, 0x86, 0xB1, 7, 5}; !bytes.Equal(packet, want) || rest != nil {
		t.Errorf("% x, want % x", packet, want)
	}
	// Too long after the first for one packet.
	if _, rest := appendPacket(nil, []stamped{{midi.NoteOn(0, 60, 1), 0}, {midi.NoteOff(0, 60, 0), 128 * time.Millisecond}}); len(rest) != 1 {
		t.Error("times that cannot be told apart share a packet")
	}
	if _, rest := appendPacket(nil, []stamped{{midi.NoteOn(0, 60, 1), 0}, {midi.NoteOff(0, 60, 0), 127 * time.Millisecond}}); len(rest) != 0 {
		t.Error("times that can be told apart are in two packets")
	}
	// As much as every device takes, and not a byte more.
	var chord []stamped
	for n := range midi.Note(4) {
		chord = append(chord, stamped{Message: midi.NoteOn(0, 60+n, midi.From7(100))})
	}
	full := append(slices.Clone(chord), stamped{Message: midi.ProgramChange(0, 5)})
	if packet, rest := appendPacket(nil, full); len(packet) != maxPacket || len(rest) != 0 {
		t.Errorf("what fits is %d bytes, with %d messages left over", len(packet), len(rest))
	}
	over := append(chord, stamped{Message: midi.NoteOn(0, 70, midi.From7(100))})
	if packet, rest := appendPacket(nil, over); len(packet) != 17 || len(rest) != 1 {
		t.Errorf("what does not fit is %d bytes, with %d messages left over", len(packet), len(rest))
	}
}

func TestThin(t *testing.T) {
	bend := func(v uint32) stamped { return stamped{Message: midi.PitchBend(0, v)} }
	cc := func(c uint8, v uint32) stamped { return stamped{Message: midi.ControlChange(0, c, v)} }
	on := stamped{Message: midi.NoteOn(0, 60, 1)}
	for _, c := range []struct{ in, want []stamped }{
		{nil, nil},
		{[]stamped{bend(1), cc(1, 1), bend(2), cc(1, 2), cc(2, 1)}, []stamped{bend(2), cc(1, 2), cc(2, 1)}},
		// A note sounds as things are when it begins.
		{[]stamped{bend(1), bend(2), on, bend(3), bend(4)}, []stamped{bend(2), on, bend(4)}},
		// A pedal, and the parameters that go in steps.
		{[]stamped{cc(64, 1), cc(64, 0), cc(101, 0), cc(6, 1), cc(101, 0), cc(6, 2)}, []stamped{cc(64, 1), cc(64, 0), cc(101, 0), cc(6, 1), cc(101, 0), cc(6, 2)}},
	} {
		if got := thin(slices.Clone(c.in)); !slices.Equal(got, c.want) {
			t.Errorf("%v is thinned to %v, want %v", c.in, got, c.want)
		}
	}
}

// radio is what write sends to.
type radio struct {
	t  *testing.T
	mu sync.Mutex
	// began is when the radio was turned on, at when each message arrived
	// since then.
	began time.Time
	got   []string
	at    []time.Duration
}

func (r *radio) send(packet []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, h := range read(r.t, packet) {
		m, _ := midi.DecodeBytes([]byte(h.bytes))
		r.got, r.at = append(r.got, m.String()), append(r.at, time.Since(r.began))
	}
	return nil
}

func (r *radio) take() (got []string, at []time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	got, at, r.got, r.at = r.got, r.at, nil, nil
	return got, at
}

func onAir(t *testing.T, f func(s *Session, r *radio, stop func())) {
	synctest.Test(t, func(t *testing.T) {
		s, r := New(Options{Name: "HIDI"}), &radio{t: t, began: time.Now()}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); s.write(ctx, r.send) }()
		f(s, r, func() { cancel(); <-done })
		cancel()
		<-done
	})
}

// Notes go out at once, positions as often as makes sense.
func TestWrite(t *testing.T) {
	onAir(t, func(s *Session, r *radio, stop func()) {
		s.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(1))})
		s.listen(true)
		synctest.Wait()
		if got, _ := r.take(); len(got) > 0 {
			t.Error("sent though nobody listened:", got)
		}
		for i := range 40 {
			s.Send([]midi.Message{midi.PitchBend(0, uint32(i)<<24)})
			time.Sleep(time.Millisecond)
		}
		time.Sleep(pause)
		got, _ := r.take()
		if len(got) < 5 || len(got) > 7 || got[len(got)-1] != midi.PitchBend(0, 39<<24).String() {
			t.Errorf("40 positions in 40 ms are sent as %q", got)
		}
		time.Sleep(time.Second)
		r.take()
		s.Send([]midi.Message{midi.PitchBend(0, 1<<31)})
		time.Sleep(time.Millisecond)
		sent := time.Since(r.began)
		s.Send([]midi.Message{midi.NoteOn(0, 61, midi.From7(1))})
		synctest.Wait()
		if got, at := r.take(); len(got) != 2 || at[1] != sent {
			t.Errorf("a note after a position is sent as %q at %v, played at %v", got, at, sent)
		}
		stop()
		if got, _ := r.take(); !slices.Equal(got, []string{midi.NoteOff(0, 61, 0).String()}) {
			t.Errorf("at the end %q is sent", got)
		}
	})
}

// A device that is lost while a note sounds hears its end when it is back,
// unless the note was played again since.
func TestLostWhileSounding(t *testing.T) {
	onAir(t, func(s *Session, r *radio, stop func()) {
		s.listen(true)
		s.Send([]midi.Message{midi.NoteOn(3, 60, midi.From7(9)), midi.NoteOn(3, 62, midi.From7(9)), midi.NoteOn(3, 64, midi.From7(9)), midi.NoteOff(3, 64, 0)})
		time.Sleep(time.Second)
		s.listen(false)
		s.Send([]midi.Message{midi.NoteOff(3, 60, 0)})
		time.Sleep(time.Minute)
		r.take()
		s.listen(true)
		s.Send([]midi.Message{midi.NoteOn(3, 62, midi.From7(9))})
		time.Sleep(settle + time.Second)
		if got, _ := r.take(); !slices.Equal(got, []string{midi.NoteOn(3, 62, midi.From7(9)).String(), midi.NoteOff(3, 60, 0).String()}) {
			t.Errorf("back again: %q", got)
		}
	})
}

func TestWriteEnds(t *testing.T) {
	s := New(Options{})
	s.listen(true)
	s.Send([]midi.Message{midi.NoteOn(0, 60, 1)})
	gone := errors.New("gone")
	if err := s.write(t.Context(), func([]byte) error { return gone }); err != gone {
		t.Error(err)
	}
}
