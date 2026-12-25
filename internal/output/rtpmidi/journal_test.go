package rtpmidi

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

// receiver takes packets the way RFC 6295 describes it, and is written from
// that text alone: what it makes of a journal is what others do.
type receiver struct {
	// lenient says that a journal may leave out what is long ago.
	lenient bool
	began   bool
	highest uint16
	// state is what was last said, by "note 0 60", "cc 0 1" and so on.
	state map[string]int
	// repaired counts the losses that were made up for.
	repaired int
}

func (r *receiver) take(b []byte) error {
	if len(b) < 13 || b[0] != 0x80 || b[1]&0x7F != 0x61 {
		return fmt.Errorf("header % x", b)
	}
	seq := binary.BigEndian.Uint16(b[2:])
	if r.began && int16(seq-r.highest) <= 0 {
		return nil // late, or twice
	}
	lost := r.began && seq != r.highest+1
	single := lost && seq == r.highest+2
	flags := b[12]
	length, b := int(flags&0x0F), b[13:]
	if flags&0x80 != 0 {
		length, b = length<<8|int(b[0]), b[1:]
	}
	if flags&0x40 == 0 {
		return fmt.Errorf("no journal")
	}
	list, journal := b[:length], b[length:]
	rest, err := r.journal(journal, lost || !r.began, single, seq)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("%d bytes after the journal", len(rest))
	}
	r.began, r.highest = true, seq
	for len(list) > 0 {
		n := 3
		if k := list[0] >> 4; k == 0xC || k == 0xD {
			n = 2
		}
		r.command(list[:n])
		if list = list[n:]; len(list) > 0 {
			if list[0] != 0 {
				return fmt.Errorf("time %#x between commands", list[0])
			}
			list = list[1:]
		}
	}
	return nil
}

func (r *receiver) command(b []byte) {
	channel := b[0] & 0x0F
	switch b[0] >> 4 {
	case 0x8:
		r.state[fmt.Sprint("note ", channel, b[1])] = 0
	case 0x9:
		r.state[fmt.Sprint("note ", channel, b[1])] = int(b[2])
	case 0xB:
		if b[1] < 120 {
			r.state[fmt.Sprint("cc ", channel, b[1])] = int(b[2])
			return
		}
		r.special(channel, b[1])
	case 0xC:
		r.state[fmt.Sprint("program ", channel)] = int(b[1])
	case 0xE:
		r.state[fmt.Sprint("bend ", channel)] = int(b[2])<<7 | int(b[1])
	}
}

// special carries out a channel mode message.
func (r *receiver) special(channel, number uint8) {
	r.state[fmt.Sprint("count ", channel, number)] = (r.state[fmt.Sprint("count ", channel, number)] + 1) % 64
	switch {
	case number == 121:
		delete(r.state, fmt.Sprint("bend ", channel))
	case number == 120 || number >= 123:
		for note := range 128 {
			if key := fmt.Sprint("note ", channel, note); r.state[key] > 0 {
				r.state[key] = 0
			}
		}
	}
}

func (r *receiver) journal(b []byte, lost, single bool, seq uint16) (rest []byte, err error) {
	if len(b) < 3 {
		return nil, fmt.Errorf("short journal")
	}
	head, from := b[0], binary.BigEndian.Uint16(b[1:])
	b = b[3:]
	if head&0x50 != 0 {
		return nil, fmt.Errorf("system or enhanced journal in %#x", head)
	}
	if lost && r.began && !r.lenient && int16(from-(r.highest+1)) > 0 {
		return nil, fmt.Errorf("packet %d: the journal goes back to %d only, received was %d", seq, from, r.highest)
	}
	if head&0x20 == 0 {
		if head&0x80 == 0 {
			return nil, fmt.Errorf("an empty journal about the last packet")
		}
		return b, nil
	}
	if lost {
		r.repaired++
	}
	previous := -1
	anyLast := false
	for range int(head&0x0F) + 1 {
		length := int(b[0]&3)<<8 | int(b[1])
		channel, contents, last := b[0]>>3&0x0F, b[2], b[0]&0x80 == 0
		if int(channel) <= previous {
			return nil, fmt.Errorf("channel %d after %d", channel, previous)
		}
		previous = int(channel)
		anyLast = anyLast || last
		c := b[3:length]
		b = b[length:]
		if err := r.channel(c, channel, contents, last, lost && !(single && !last)); err != nil {
			return nil, err
		}
	}
	if anyLast == (head&0x80 != 0) {
		return nil, fmt.Errorf("the first bit of the journal is wrong")
	}
	return b, nil
}

// channel reads the journal of one channel, and makes up for what it tells if
// asked to.
func (r *receiver) channel(c []byte, channel, contents uint8, last, repair bool) error {
	anyLast := false
	set := func(key string, value int) {
		if repair {
			r.state[key] = value
		}
	}
	// The order matters: all notes off comes before the notes after it.
	if contents&0x80 != 0 {
		anyLast = anyLast || c[0]&0x80 == 0
		set(fmt.Sprint("program ", channel), int(c[0]&0x7F))
		if c[1]&0x80 != 0 {
			set(fmt.Sprint("bank ", channel), int(c[1]&0x7F)<<7|int(c[2]))
		}
		c = c[3:]
	}
	if contents&0x40 != 0 {
		n, first := int(c[0]&0x7F)+1, c[0]&0x80 == 0
		c = c[1:]
		some := false
		for range n {
			some = some || c[0]&0x80 == 0
			number := c[0] & 0x7F
			if number >= 120 {
				if c[1]&0xC0 != 0xC0 {
					return fmt.Errorf("controller %d is not counted", number)
				}
				if repair && r.state[fmt.Sprint("count ", channel, number)] != int(c[1]&0x3F) {
					r.special(channel, number)
					r.state[fmt.Sprint("count ", channel, number)] = int(c[1] & 0x3F)
				}
			} else {
				set(fmt.Sprint("cc ", channel, number), int(c[1]))
			}
			c = c[2:]
		}
		if some != first {
			return fmt.Errorf("the first bit of the controllers is wrong")
		}
		anyLast = anyLast || some
	}
	if contents&0x10 != 0 {
		anyLast = anyLast || c[0]&0x80 == 0
		set(fmt.Sprint("bend ", channel), int(c[1])<<7|int(c[0]&0x7F))
		c = c[2:]
	}
	if contents&0x08 != 0 {
		anyLast = anyLast || c[0]&0x80 == 0
		n, low, high := int(c[0]&0x7F), int(c[1]>>4), int(c[1]&0x0F)
		if n == 127 && low == 15 && high == 0 {
			n = 128
		}
		c = c[2:]
		seen := map[int]bool{}
		for range n {
			if c[1]&0x7F == 0 {
				return fmt.Errorf("a note without velocity")
			}
			anyLast = anyLast || c[0]&0x80 == 0
			seen[int(c[0]&0x7F)] = true
			set(fmt.Sprint("note ", channel, c[0]&0x7F), int(c[1]&0x7F))
			c = c[2:]
		}
		if low > high && !(low == 15 && high <= 1) {
			return fmt.Errorf("notes that ended from %d to %d", low, high)
		}
		for i := low; i <= high; i++ {
			for bit := range 8 {
				if c[0]&(0x80>>bit) != 0 {
					if seen[8*i+bit] {
						return fmt.Errorf("note %d both ways", 8*i+bit)
					}
					set(fmt.Sprint("note ", channel, 8*i+bit), 0)
				}
			}
			c = c[1:]
		}
	}
	if len(c) > 0 {
		return fmt.Errorf("%d bytes left in channel %d", len(c), channel)
	}
	if last != anyLast {
		return fmt.Errorf("the first bit of channel %d is wrong", channel)
	}
	return nil
}

func message(r *rand.Rand) midi.Message {
	channel := uint8(r.IntN(3))
	switch n := r.IntN(100); {
	case n < 35:
		return midi.NoteOn(channel, midi.Note(r.IntN(128)), midi.From7(uint8(1+r.IntN(127))))
	case n < 70:
		return midi.NoteOff(channel, midi.Note(r.IntN(128)), 0)
	case n < 85:
		return midi.ControlChange(channel, uint8(r.IntN(120)), midi.From7(uint8(r.IntN(128))))
	case n < 86:
		return midi.ControlChange(channel, []uint8{120, 121, 123}[r.IntN(3)], 0)
	case n < 90:
		return midi.ProgramChange(channel, uint8(r.IntN(128)))
	}
	return midi.PitchBend(channel, midi.From14(uint16(r.IntN(1<<14))))
}

// play sends random messages over a network that loses packets, except for the
// first and the last, and returns what was sent and what the receiver made of
// it. Extra adds messages at a step.
func play(t *testing.T, seed uint64, confirms bool, extra func(step int) []midi.Message) (sent, got *receiver) {
	r := rand.New(rand.NewPCG(seed, 1))
	j := newJournal(uint16(r.Uint32()))
	sent, got = &receiver{state: map[string]int{}}, &receiver{state: map[string]int{}, lenient: extra != nil}
	loss, now := r.IntN(60), time.Now()
	const steps = 400
	for i := range steps {
		var msgs []midi.Message
		for range r.IntN(4) {
			msgs = append(msgs, message(r))
		}
		if extra != nil {
			msgs = append(msgs, extra(i)...)
		}
		now = now.Add(time.Duration(r.IntN(50)) * time.Millisecond)
		for first := true; first || len(msgs) > 0; first = false {
			var list []byte
			var taken []midi.Message
			list, taken, msgs = takeCommands(nil, msgs)
			b := j.packet(list, taken, 0, 1, now)
			if len(b) > 1400 {
				t.Fatalf("seed %d: a packet of %d bytes", seed, len(b))
			}
			for _, m := range taken {
				sent.command(m.AppendBytes(nil))
			}
			if r.IntN(100) >= loss || i == 0 || i == steps-1 {
				if err := got.take(b); err != nil {
					t.Fatalf("seed %d, step %d: %v", seed, i, err)
				}
			}
		}
		if confirms && r.IntN(5) == 0 {
			// Programs differ in where they put the number.
			j.confirm(uint32(got.highest) << (16 * (seed % 2)))
		}
	}
	return sent, got
}

// Whatever gets lost, the next packet that arrives puts the receiver right.
func TestJournalMakesUpForLoss(t *testing.T) {
	repaired := 0
	for seed := range uint64(50) {
		sent, got := play(t, seed, true, nil)
		repaired += got.repaired
		for key, want := range sent.state {
			if got.state[key] != want {
				t.Fatalf("seed %d: %s is %d, want %d", seed, key, got.state[key], want)
			}
		}
		for key, value := range got.state {
			if value != sent.state[key] && !strings.HasPrefix(key, "bank ") {
				t.Fatalf("seed %d: %s is %d, though it was not sent", seed, key, value)
			}
		}
	}
	if repaired < 250 {
		t.Errorf("only %d losses to make up for", repaired)
	}
}

// Where nobody says what arrived, or there is more to tell than fits, the
// packets stay small and well formed.
func TestJournalStaysSmall(t *testing.T) {
	for seed := range uint64(8) {
		play(t, seed, false, func(step int) (msgs []midi.Message) {
			if step%100 != 50 {
				return nil
			}
			for n := range 128 {
				for channel := range uint8(8) {
					msgs = append(msgs, midi.NoteOn(channel, midi.Note(n), midi.From7(9)))
				}
			}
			return msgs
		})
	}
}

// What is told is what counts most, in the order it was sent.
func TestJournalContents(t *testing.T) {
	cc := func(number, value uint8) midi.Message { return midi.ControlChange(0, number, midi.From7(value)) }
	program := midi.ProgramChange(0, 5)
	for _, c := range []struct {
		what string
		sent []midi.Message
		want []byte // the contents of the channel
	}{
		{"a program alone", []midi.Message{program}, []byte{hasProgram, 5, 0, 0}},
		{"a program of a bank", []midi.Message{cc(0, 1), cc(32, 2), program, cc(0, 9)},
			[]byte{hasProgram | hasControllers, 5, 0x81, 2, 1, 32, 2, 0, 9}},
		{"a bank without its low part", []midi.Message{cc(32, 2), cc(0, 1), program},
			[]byte{hasProgram | hasControllers, 5, 0x81, 0, 1, 32, 2, 0, 1}},
		{"a parameter", []midi.Message{cc(101, 0), cc(100, 1), cc(6, 2)}, []byte{hasControllers, 2, 101, 0, 100, 1, 6, 2}},
		{"a reset after a bend", []midi.Message{midi.PitchBend(0, 0), cc(121, 0)}, []byte{hasControllers, 0, 121, 0xC1}},
	} {
		j, now := newJournal(1), time.Now()
		j.packet(nil, c.sent, 0, 1, now)
		// After the head of the journal and the length of the channel.
		if got := j.append(nil, now)[5:]; !bytes.Equal(got, c.want) {
			t.Errorf("%s: % x, want % x", c.what, got, c.want)
		}
	}

	// Of more than fits, what was sent last is told.
	j, now := newJournal(1), time.Now()
	for channel := range uint8(8) {
		for n := range midi.Note(128) {
			j.packet(nil, []midi.Message{midi.NoteOn(channel, n, midi.From7(9))}, 0, 1, now)
		}
	}
	b := j.append(nil, now)
	if len(b) < maxJournal/4 || len(b) > maxJournal || b[len(b)-2] != 127 {
		t.Errorf("% x", b)
	}
}

func TestPacketSizes(t *testing.T) {
	for commands, want := range map[int][]byte{0: {0x40}, 15: {0x4F}, 16: {0xC0, 16}, 600: {0xC2, 0x58}} {
		if got := appendHeader(nil, 0, 0, 0, commands)[12:]; !bytes.Equal(got, want) {
			t.Errorf("%d bytes of commands are % x, want % x", commands, got, want)
		}
	}
	list, taken, rest := takeCommands(nil, slices.Repeat([]midi.Message{midi.NoteOn(0, 60, 1)}, 200))
	if len(list) > maxCommands || len(list) < maxCommands-4 || len(taken)+len(rest) != 200 {
		t.Errorf("%d bytes for %d messages, %d left", len(list), len(taken), len(rest))
	}
}

// Notes that all sound, or all but one: a number of its own stands for the
// 128 that do not fit into seven bits.
func TestJournalOfEveryNote(t *testing.T) {
	for _, most := range []int{126, 127, 128} {
		j := newJournal(1)
		r := &receiver{state: map[string]int{}}
		now := time.Now()
		if err := r.take(j.packet(nil, nil, 0, 1, now)); err != nil {
			t.Fatal(err)
		}
		var msgs []midi.Message
		for n := range most {
			msgs = append(msgs, midi.NoteOn(0, midi.Note(n), midi.From7(1)))
		}
		j.packet(nil, msgs, 0, 1, now) // lost
		if err := r.take(j.packet(nil, nil, 0, 1, now)); err != nil {
			t.Fatal(err)
		}
		if len(r.state) != most {
			t.Errorf("%d notes of %d", len(r.state), most)
		}
		if n := len(j.sounding()); n != most {
			t.Errorf("%d notes sound, want %d", n, most)
		}
	}
}

// Only a note that began a moment ago is worth beginning late.
func TestJournalPlaysOnlyFreshNotes(t *testing.T) {
	j, now := newJournal(1), time.Now()
	list, msgs, _ := takeCommands(nil, []midi.Message{midi.NoteOn(0, 60, midi.From7(100))})
	j.packet(list, msgs, 0, 1, now)
	for _, c := range []struct {
		after time.Duration
		want  uint8
	}{{50 * time.Millisecond, 0x80 | 100}, {time.Second, 100}} {
		b := j.append(nil, now.Add(c.after))
		if got := b[len(b)-1]; got != c.want {
			t.Errorf("after %v: %#x, want %#x", c.after, got, c.want)
		}
	}
}

func TestJournalForgetsWhatArrived(t *testing.T) {
	j, now := newJournal(0xFFFE), time.Now() // over the end of the 16 bits
	for range 5 {
		j.packet(nil, []midi.Message{midi.NoteOn(0, 60, midi.From7(1))}, 0, 1, now)
	}
	if !j.pending() || len(j.append(nil, now)) == 3 {
		t.Error("nothing is pending")
	}
	j.confirm(0xFFFF) // the first of them
	if !j.pending() {
		t.Error("confirmed too much")
	}
	j.confirm(0x7000) // never sent
	if !j.pending() {
		t.Error("confirmed a packet that was not sent")
	}
	j.confirm(3)
	if j.pending() || len(j.append(nil, now)) != 3 {
		t.Error("still pending")
	}
	if n := len(j.sounding()); n != 1 {
		t.Errorf("%d notes sound", n)
	}
}
