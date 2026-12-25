package blemidi

import (
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

// stamped is a message with the time it was played at, since the session
// began.
type stamped struct {
	midi.Message
	at time.Duration
}

// maxPacket is the most bytes of a packet that every device takes: a
// connection starts out with that much, and devices that agreed on more get
// the same packets as those that did not.
const maxPacket = 20

// appendPacket writes a packet with as many of the messages as fit and returns
// the rest. Every message has its status and its time in full: leaving them
// out where they repeat is allowed, but not every receiver gets it right.
func appendPacket(dst []byte, msgs []stamped) (packet []byte, rest []stamped) {
	first := msgs[0].at.Milliseconds()
	dst = append(dst, 0x80|byte(first>>7)&0x3F)
	size := 1
	for i, m := range msgs {
		at := m.at.Milliseconds()
		var buf [3]byte
		b := m.AppendBytes(buf[:0])
		// The header has the upper bits of the time for the whole packet; a
		// receiver notices when the lower ones begin again, once.
		if size+1+len(b) > maxPacket || at-first > 127 {
			return dst, msgs[i:]
		}
		dst = append(append(dst, 0x80|byte(at)&0x7F), b...)
		size += 1 + len(b)
	}
	return dst, nil
}

// continuous reports whether a message is a position on the way to another
// one, which a newer one makes pointless.
func continuous(m midi.Message) bool {
	switch m.Kind {
	case midi.KindPitchBend, midi.KindChannelPressure, midi.KindPolyPressure:
		return true
	case midi.KindControlChange:
		// Not bank select, data entry and the parameter numbers, where the
		// order counts, nor the switches and the channel mode messages.
		switch c := m.Index; {
		case c == 0, c == 6, c == 32, c == 38, c >= 64 && c < 70, c >= 96 && c <= 101, c >= 120:
			return false
		}
		return true
	}
	return false
}

// thin leaves out the positions that are followed by a newer one with nothing
// but positions in between: a radio connection that is behind does not have to
// pass on each of them.
func thin(msgs []stamped) []stamped {
	type key struct {
		kind           midi.Kind
		channel, index uint8
	}
	seen := map[key]bool{}
	keep := len(msgs)
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if continuous(m.Message) {
			k := key{m.Kind, m.Channel, m.Index}
			if seen[k] {
				continue
			}
			seen[k] = true
		} else {
			clear(seen)
		}
		keep--
		msgs[keep] = m
	}
	return msgs[keep:]
}
