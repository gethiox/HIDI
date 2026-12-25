package rtpmidi

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/gethiox/HIDI/internal/midi"
)

// The commands of a session. Each packet of one begins with 0xFFFF, which no
// RTP packet does, and the two letters.
const (
	cmdInvite   = "IN"
	cmdAccept   = "OK"
	cmdReject   = "NO"
	cmdEnd      = "BY"
	cmdSync     = "CK"
	cmdFeedback = "RS"
)

// protocolVersion is the only version of the session protocol there is.
const protocolVersion = 2

// command is a session packet, as far as HIDI has a use for it.
type command struct {
	name string
	// token is what the inviting side chose for the invitation, and ssrc
	// what the sender goes by in all it sends.
	token, ssrc uint32
	peerName    string
	// count and times are those of a clock synchronisation.
	count uint8
	times [3]uint64
	// received is the number of the last packet that arrived, in a feedback.
	received uint32
}

func isCommand(b []byte) bool { return len(b) >= 4 && b[0] == 0xFF && b[1] == 0xFF }

var errMalformed = errors.New("malformed session packet")

// parseCommand reads a session packet.
func parseCommand(b []byte) (command, error) {
	if !isCommand(b) {
		return command{}, errMalformed
	}
	c := command{name: string(b[2:4])}
	b = b[4:]
	switch c.name {
	case cmdInvite, cmdAccept, cmdReject, cmdEnd:
		if len(b) < 12 || binary.BigEndian.Uint32(b) != protocolVersion {
			return c, errMalformed
		}
		c.token, c.ssrc = binary.BigEndian.Uint32(b[4:]), binary.BigEndian.Uint32(b[8:])
		name, _, _ := bytes.Cut(b[12:], []byte{0})
		c.peerName = strings.ToValidUTF8(string(name), "\uFFFD")
	case cmdSync:
		if len(b) < 32 {
			return c, errMalformed
		}
		c.ssrc, c.count = binary.BigEndian.Uint32(b), b[4]
		for i := range c.times {
			c.times[i] = binary.BigEndian.Uint64(b[8+8*i:])
		}
	case cmdFeedback:
		if len(b) < 8 {
			return c, errMalformed
		}
		c.ssrc, c.received = binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[4:])
	}
	return c, nil
}

// append writes the packet.
func (c command) append(dst []byte) []byte {
	dst = append(dst, 0xFF, 0xFF)
	dst = append(dst, c.name...)
	switch c.name {
	case cmdInvite, cmdAccept, cmdReject, cmdEnd:
		dst = binary.BigEndian.AppendUint32(dst, protocolVersion)
		dst = binary.BigEndian.AppendUint32(dst, c.token)
		dst = binary.BigEndian.AppendUint32(dst, c.ssrc)
		if c.name == cmdInvite || c.name == cmdAccept {
			dst = append(dst, c.peerName...)
			dst = append(dst, 0)
		}
	case cmdSync:
		dst = binary.BigEndian.AppendUint32(dst, c.ssrc)
		dst = append(dst, c.count, 0, 0, 0)
		for _, t := range c.times {
			dst = binary.BigEndian.AppendUint64(dst, t)
		}
	case cmdFeedback:
		dst = binary.BigEndian.AppendUint32(dst, c.ssrc)
		dst = binary.BigEndian.AppendUint32(dst, c.received)
	}
	return dst
}

const (
	// maxCommands is how many bytes of MIDI commands go into one packet.
	// With the journal it stays below what a network carries in one piece.
	maxCommands = 600
	maxJournal  = 700
)

// appendHeader begins an RTP packet with this number and time, that carries
// so many bytes of MIDI commands and a journal.
func appendHeader(dst []byte, seq uint16, now, ssrc uint32, commands int) []byte {
	// By RFC 6295 the marker bit, the top one of the second byte, says that
	// there are commands. The usual driver for Windows ignores what comes
	// with it, and nobody misses it.
	dst = append(dst, 0x80, 0x61)
	dst = binary.BigEndian.AppendUint16(dst, seq)
	dst = binary.BigEndian.AppendUint32(dst, now)
	dst = binary.BigEndian.AppendUint32(dst, ssrc)
	const journal = 0x40
	if commands < 16 {
		return append(dst, journal|uint8(commands))
	}
	return append(dst, 0x80|journal|uint8(commands>>8), uint8(commands))
}

// takeCommands appends to dst the commands of as many messages as go into
// one packet, and returns them with the messages that are left.
func takeCommands(dst []byte, msgs []midi.Message) (list []byte, taken, rest []midi.Message) {
	for i, m := range msgs {
		if len(dst)+4 > maxCommands {
			return dst, msgs[:i], msgs[i:]
		}
		if len(dst) > 0 {
			dst = append(dst, 0) // no time after the one before
		}
		dst = m.AppendBytes(dst)
	}
	return dst, msgs, nil
}

// shortName makes a name one that a packet and a table can hold.
func shortName(name string) string {
	const most = 63
	for len(name) > most {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}
