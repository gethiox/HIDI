package rtpmidi

import (
	"cmp"
	"encoding/binary"
	"slices"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

// A network loses packets, above all a wireless one, and a lost end of a
// note would leave it sounding. So every packet also tells what the packets
// before it said, as far as the receiver has not confirmed them: the recovery
// journal of RFC 6295, section 5 and appendix A. A receiver that missed
// packets works out from the next one what it has to make up for.
//
// It does not repeat the commands but says how things stand: for every note
// and controller the last thing sent about it. That keeps it short however
// long the receiver has not been heard.

// journal remembers what one receiver was sent.
type journal struct {
	// sent is the number of the last packet, and confirmed that of the
	// last one known to have arrived. They count on where the 16 bits of a
	// packet's number start again.
	sent, confirmed uint64
	// told is the last packet that carried commands.
	told     uint64
	channels [16]*channelLog
	// order counts the commands.
	order uint64
}

// logged is the last command about one note or controller.
type logged struct {
	seq   uint64 // the packet it was in; 0 for none
	order uint64
	value uint8 // the velocity of a note, 0 for its end
	count uint8 // how often there was such a command
	at    time.Time
}

type channelLog struct {
	notes, controllers [128]logged
	program            logged
	bend               logged
	bendHigh           uint8 // with bend.value the low part
	// bank is what the program was chosen with, bankNow what the next one
	// will be.
	bank, bankNow [2]uint8
	banked        [2]bool // the same, whether there was a bank at all
}

// newJournal starts with a packet number of which only the low 16 bits are
// sent.
func newJournal(first uint16) *journal {
	n := uint64(first) + 1<<16
	return &journal{sent: n, confirmed: n}
}

// packet returns the next packet, with these messages, of which list are the
// commands, and with the journal of what went before them.
func (j *journal) packet(list []byte, msgs []midi.Message, clock, ssrc uint32, now time.Time) []byte {
	b := appendHeader(make([]byte, 0, 256), uint16(j.sent+1), clock, ssrc, len(list))
	b = append(b, list...)
	b = j.append(b, now)
	j.sent++
	j.add(msgs, now)
	return b
}

// add records messages as being in the packet sent last.
func (j *journal) add(msgs []midi.Message, now time.Time) {
	if len(msgs) == 0 {
		return
	}
	j.told = j.sent
	for _, m := range msgs {
		var buf [3]byte
		b := m.AppendBytes(buf[:0])
		if len(b) == 0 {
			continue
		}
		c := j.channels[m.Channel&0x0F]
		if c == nil {
			c = &channelLog{}
			j.channels[m.Channel&0x0F] = c
		}
		j.order++
		say := func(l *logged, value uint8) {
			*l = logged{seq: j.sent, order: j.order, value: value, count: l.count + 1, at: now}
		}
		switch m.Kind {
		case midi.KindNoteOn:
			say(&c.notes[b[1]], b[2])
		case midi.KindNoteOff:
			say(&c.notes[b[1]], 0)
		case midi.KindControlChange:
			say(&c.controllers[b[1]], b[2])
			switch {
			case b[1] == 0:
				c.bankNow, c.banked[1] = [2]uint8{b[2], 0}, true
			case b[1] == 32:
				c.bankNow[1] = b[2]
			case b[1] == 121: // reset all controllers
				c.bend = logged{}
			case b[1] == 120 || b[1] >= 123: // all sound or notes off
				c.notes = [128]logged{}
			}
		case midi.KindProgramChange:
			say(&c.program, b[1])
			c.bank, c.banked[0] = c.bankNow, c.banked[1]
		case midi.KindPitchBend:
			say(&c.bend, b[1])
			c.bendHigh = b[2]
		}
		// HIDI sends no key or channel pressure.
	}
}

// confirm takes in the number of the last packet the receiver got, as its
// feedback says it. Programs put the 16 bits of a packet's number into either
// half of the field.
func (j *journal) confirm(received uint32) {
	low, okLow := j.full(uint16(received))
	high, okHigh := j.full(uint16(received >> 16))
	switch {
	case okHigh && (!okLow || uint16(received) == 0):
		j.confirmed = high
	case okLow:
		j.confirmed = low
	}
}

// full returns the packet whose number ends with these bits, if it is one
// that waits to be confirmed.
func (j *journal) full(seq uint16) (uint64, bool) {
	n := j.sent - uint64(uint16(j.sent)-seq)
	return n, n > j.confirmed
}

// pending reports whether commands were sent that may not have arrived.
func (j *journal) pending() bool { return j.told > j.confirmed }

// sounding returns the messages that end every note the receiver was told
// to play.
func (j *journal) sounding() []midi.Message {
	var out []midi.Message
	for channel, c := range j.channels {
		if c == nil {
			continue
		}
		for note, l := range c.notes {
			if l.value > 0 {
				out = append(out, midi.NoteOff(uint8(channel), midi.Note(note), 0))
			}
		}
	}
	return out
}

// append writes the journal for the next packet.
func (j *journal) append(dst []byte, now time.Time) []byte {
	from := j.confirmed + 1
	for {
		out := j.appendFrom(dst, from, now)
		if len(out)-len(dst) <= maxJournal || from > j.sent {
			return out
		}
		// More than there is room for: what was sent longest ago is left
		// out, which is likely to have arrived.
		from += (j.sent-from)/2 + 1
	}
}

// Bits of the journal. An element whose first bit is set says nothing about
// the packet right before this one, so a receiver that missed only that one
// may skip it.
const (
	notLast = 0x80

	hasChannels = 0x20

	hasProgram     = 0x80
	hasControllers = 0x40
	hasBend        = 0x10
	hasNotes       = 0x08
)

// appendFrom writes a journal about the packets since from.
func (j *journal) appendFrom(dst []byte, from uint64, now time.Time) []byte {
	start := len(dst)
	dst = append(dst, notLast, 0, 0)
	binary.BigEndian.PutUint16(dst[start+1:], uint16(from))
	channels := 0
	for channel, c := range j.channels {
		if c == nil {
			continue
		}
		before := len(dst)
		var last bool
		dst, last = c.append(dst, uint8(channel), from, j.sent, now)
		if len(dst) > before {
			channels++
		}
		if last {
			dst[start] &^= notLast
		}
	}
	if channels > 0 {
		dst[start] |= hasChannels | uint8(channels-1)
	}
	return dst
}

// playAgain is how long after its start a note that got lost is still worth
// playing.
const playAgain = 200 * time.Millisecond

// append writes the journal of a channel about the packets since from, or
// nothing if none has a command of it. It reports whether something is about
// the last packet.
func (c *channelLog) append(dst []byte, channel uint8, from, sent uint64, now time.Time) (_ []byte, last bool) {
	start := len(dst)
	dst = append(dst, 0, 0, 0)
	contents := uint8(0)
	// flag is the first bit of an element about l.
	flag := func(l logged) uint8 {
		if l.seq == sent {
			last = true
			return 0
		}
		return notLast
	}
	if c.program.seq >= from {
		contents |= hasProgram
		dst = append(dst, flag(c.program)|c.program.value, 0, 0)
		if c.banked[0] {
			dst[len(dst)-2], dst[len(dst)-1] = 0x80|c.bank[0], c.bank[1]
		}
	}
	if list := since(&c.controllers, from); len(list) > 0 {
		contents |= hasControllers
		at := len(dst)
		dst = append(dst, notLast|uint8(len(list)-1))
		for _, number := range list {
			l := c.controllers[number]
			first := flag(l)
			dst[at] &= first | 0x7F
			value := l.value
			if number >= 120 {
				// It is the command that counts here, not its value.
				value = 0xC0 | l.count&0x3F
			}
			dst = append(dst, first|number, value)
		}
	}
	if c.bend.seq >= from {
		contents |= hasBend
		dst = append(dst, flag(c.bend)|c.bend.value, c.bendHigh)
	}
	if list := since(&c.notes, from); len(list) > 0 {
		contents |= hasNotes
		at := len(dst)
		dst = append(dst, notLast, 0)
		on := 0
		var ends [16]uint8
		low, high := uint8(15), uint8(0)
		for _, note := range list {
			l := c.notes[note]
			first := flag(l)
			if l.value == 0 {
				ends[note/8] |= 0x80 >> (note % 8)
				low, high = min(low, note/8), max(high, note/8)
				dst[at] &= first | 0x7F
				continue
			}
			on++
			play := uint8(0)
			if now.Sub(l.at) < playAgain {
				play = 0x80
			}
			dst = append(dst, first|note, play|l.value)
		}
		if ends == [16]uint8{} {
			low, high = 15, 0
			if on == 127 {
				high = 1 // with 0 the 127 would stand for 128
			}
		} else {
			dst = append(dst, ends[low:high+1]...)
		}
		dst[at] |= uint8(min(on, 127))
		dst[at+1] = low<<4 | high
	}
	if contents == 0 {
		return dst[:start], false
	}
	length := len(dst) - start
	dst[start] = channel<<3 | uint8(length>>8)
	if !last {
		dst[start] |= notLast
	}
	dst[start+1], dst[start+2] = uint8(length), contents
	return dst, last
}

// since returns the notes or controllers something was sent about since the
// packet from, the one that was longest ago first.
func since(all *[128]logged, from uint64) []uint8 {
	var out []uint8
	for i := range all {
		if all[i].seq >= from {
			out = append(out, uint8(i))
		}
	}
	slices.SortFunc(out, func(a, b uint8) int { return cmp.Compare(all[a].order, all[b].order) })
	return out
}
