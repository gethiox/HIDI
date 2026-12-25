package midi

import (
	"errors"
	"fmt"
)

// Message types of Universal MIDI Packets: MIDI 1.0 channel voice messages,
// which occupy a single 32-bit word, and those of MIDI 2.0, which occupy two.
const (
	umpTypeMIDI1 = 0x2
	umpTypeMIDI2 = 0x4
)

// data returns the two MIDI 1.0 data bytes of the message. Kinds with a
// single data byte return it first and leave the second zero.
func (m Message) data() (d1, d2 uint8) {
	switch m.Kind {
	case KindNoteOn:
		velocity := To7(m.Value)
		if velocity == 0 {
			velocity = 1
		}
		return m.Index & 0x7F, velocity
	case KindNoteOff, KindPolyPressure, KindControlChange:
		return m.Index & 0x7F, To7(m.Value)
	case KindProgramChange:
		return m.Index & 0x7F, 0
	case KindChannelPressure:
		return To7(m.Value), 0
	case KindPitchBend:
		v := To14(m.Value)
		return uint8(v & 0x7F), uint8(v >> 7)
	}
	return 0, 0
}

// dataLen returns how many data bytes the kind has in MIDI 1.0.
func (k Kind) dataLen() int {
	if k == KindProgramChange || k == KindChannelPressure {
		return 1
	}
	return 2
}

// AppendBytes appends the MIDI 1.0 byte encoding of the message to dst and
// returns the extended slice. The status byte is always written; running
// status is not used. An invalid message appends nothing.
func (m Message) AppendBytes(dst []byte) []byte {
	if !m.Kind.valid() {
		return dst
	}
	d1, d2 := m.data()
	dst = append(dst, m.Kind.status()<<4|m.Channel&0x0F, d1)
	if m.Kind.dataLen() == 2 {
		dst = append(dst, d2)
	}
	return dst
}

// UMP returns the message as a MIDI 1.0 channel voice Universal MIDI Packet
// addressed to the given group (0-15). An invalid message returns 0, which is
// a UMP no-op.
func (m Message) UMP(group uint8) uint32 {
	if !m.Kind.valid() {
		return 0
	}
	d1, d2 := m.data()
	return umpTypeMIDI1<<28 |
		uint32(group&0x0F)<<24 |
		uint32(m.Kind.status())<<20 |
		uint32(m.Channel&0x0F)<<16 |
		uint32(d1)<<8 |
		uint32(d2)
}

// UMP2 returns the message as a MIDI 2.0 channel voice Universal MIDI Packet
// addressed to the given group (0-15), which carries 16 bits of a velocity and
// 32 of any other value. It reports false for a message that has no such form,
// for [Message.UMP] to be sent instead: an invalid one, a program change, and
// the controllers that are part of a longer message in MIDI 1.0, which select
// a bank or a parameter. MIDI 2.0 has other messages for those.
func (m Message) UMP2(group uint8) (words [2]uint32, ok bool) {
	if !m.Kind.valid() || m.Kind == KindProgramChange || m.Kind == KindControlChange && compound(m.Index&0x7F) {
		return words, false
	}
	words[0] = umpTypeMIDI2<<28 |
		uint32(group&0x0F)<<24 |
		uint32(m.Kind.status())<<20 |
		uint32(m.Channel&0x0F)<<16
	words[1] = m.Value
	switch m.Kind {
	case KindNoteOn, KindNoteOff:
		words[1] = m.Value &^ 0xFFFF // the lower half is for an attribute
		if m.Kind == KindNoteOn && To7(m.Value) == 0 {
			words[1] = From7(1) // the lowest there is in MIDI 1.0
		}
		fallthrough
	case KindPolyPressure, KindControlChange:
		words[0] |= uint32(m.Index&0x7F) << 8
	}
	return words, true
}

// compound reports whether a controller is part of a message of several: bank
// select, data entry, and the numbers of registered and other parameters.
func compound(controller uint8) bool {
	switch controller {
	case 0, 6, 32, 38, 98, 99, 100, 101:
		return true
	}
	return false
}

// ErrNotChannelVoice is returned by the decoders for data that is well formed
// but is not a channel voice message, such as system messages.
var ErrNotChannelVoice = errors.New("not a channel voice message")

// DecodeBytes decodes one complete MIDI 1.0 channel voice message, including
// its status byte. A note on with velocity zero is returned as a note off.
func DecodeBytes(b []byte) (Message, error) {
	if len(b) == 0 {
		return Message{}, errors.New("empty MIDI message")
	}
	status := b[0]
	if status < 0x80 {
		return Message{}, fmt.Errorf("MIDI message starts with data byte 0x%02X", status)
	}
	if status >= 0xF0 {
		return Message{}, ErrNotChannelVoice
	}
	kind := Kind(status>>4 - 0x7)
	if want := 1 + kind.dataLen(); len(b) != want {
		return Message{}, fmt.Errorf("%s message has %d bytes, want %d", kind, len(b), want)
	}
	var d1, d2 uint8 = b[1], 0
	if len(b) == 3 {
		d2 = b[2]
	}
	if d1 > 0x7F || d2 > 0x7F {
		return Message{}, fmt.Errorf("%s message has a data byte above 0x7F", kind)
	}
	return fromData(kind, status&0x0F, d1, d2), nil
}

// DecodeUMP decodes a channel voice Universal MIDI Packet, of MIDI 1.0 or 2.0,
// and returns the message and its group. Words after the packet are ignored.
// Packets of any other type return [ErrNotChannelVoice], and so do the
// messages only MIDI 2.0 has. A MIDI 1.0 note on with velocity zero is
// returned as a note off.
func DecodeUMP(words []uint32) (m Message, group uint8, err error) {
	if len(words) == 0 {
		return Message{}, 0, errors.New("empty UMP")
	}
	word := words[0]
	if word>>28 != umpTypeMIDI1 && word>>28 != umpTypeMIDI2 {
		return Message{}, 0, ErrNotChannelVoice
	}
	status := uint8(word >> 20 & 0x0F)
	group = uint8(word >> 24 & 0x0F)
	channel := uint8(word >> 16 & 0x0F)
	d1, d2 := uint8(word>>8&0x7F), uint8(word&0x7F)
	valid := status >= 0x8 && status <= 0xE
	if word>>28 == umpTypeMIDI1 {
		if !valid {
			return Message{}, 0, fmt.Errorf("invalid channel voice status 0x%X in UMP 0x%08X", status, word)
		}
		return fromData(Kind(status-0x7), channel, d1, d2), group, nil
	}
	if !valid {
		return Message{}, 0, ErrNotChannelVoice
	}
	if len(words) < 2 {
		return Message{}, 0, fmt.Errorf("UMP 0x%08X has one word, want 2", word)
	}
	value := words[1]
	switch kind := Kind(status - 0x7); kind {
	case KindNoteOn, KindNoteOff:
		return Message{Kind: kind, Channel: channel, Index: d1, Value: value &^ 0xFFFF}, group, nil
	case KindProgramChange:
		return ProgramChange(channel, uint8(value>>24&0x7F)), group, nil
	case KindPolyPressure, KindControlChange:
		return Message{Kind: kind, Channel: channel, Index: d1, Value: value}, group, nil
	default: // KindChannelPressure, KindPitchBend
		return Message{Kind: kind, Channel: channel, Value: value}, group, nil
	}
}

// fromData builds a message from validated MIDI 1.0 fields.
func fromData(kind Kind, channel, d1, d2 uint8) Message {
	switch kind {
	case KindNoteOn:
		if d2 == 0 {
			return NoteOff(channel, Note(d1), 0)
		}
		return NoteOn(channel, Note(d1), From7(d2))
	case KindNoteOff:
		return NoteOff(channel, Note(d1), From7(d2))
	case KindPolyPressure:
		return PolyPressure(channel, Note(d1), From7(d2))
	case KindControlChange:
		return ControlChange(channel, d1, From7(d2))
	case KindProgramChange:
		return ProgramChange(channel, d1)
	case KindChannelPressure:
		return ChannelPressure(channel, From7(d1))
	default: // KindPitchBend
		return PitchBend(channel, From14(uint16(d2)<<7|uint16(d1)))
	}
}
