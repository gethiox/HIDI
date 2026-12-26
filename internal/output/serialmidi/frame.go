package serialmidi

import (
	"encoding/binary"

	"github.com/gethiox/HIDI/internal/midi"
)

// activeSensing is the message that says that the sender is still there.
const activeSensing = 0xFE

// encoder writes messages as they go over the line.
type encoder struct{ midi2 bool }

func (e encoder) message(dst []byte, m midi.Message) []byte {
	if !e.midi2 {
		return m.AppendBytes(dst)
	}
	var packet [8]byte
	if words, ok := m.UMP2(0); ok {
		binary.BigEndian.PutUint32(packet[:], words[0])
		binary.BigEndian.PutUint32(packet[4:], words[1])
		return appendFrame(dst, packet[:])
	}
	binary.BigEndian.PutUint32(packet[:], m.UMP(0))
	return appendFrame(dst, packet[:4])
}

func (e encoder) sensing(dst []byte) []byte {
	if !e.midi2 {
		return append(dst, activeSensing)
	}
	return appendFrame(dst, []byte{0x10, activeSensing, 0, 0})
}

// appendFrame writes a frame around a packet, which is far shorter than the 254
// bytes from which on COBS needs more than one byte more.
func appendFrame(dst, packet []byte) []byte {
	count := len(dst) // where the distance to the next zero goes
	dst = append(dst, 1)
	put := func(b byte) {
		if b == 0 {
			count = len(dst)
			dst = append(dst, 1)
			return
		}
		dst = append(dst, b)
		dst[count]++
	}
	for _, b := range packet {
		put(b)
	}
	put(checksum(packet))
	return append(dst, 0)
}

func checksum(data []byte) byte {
	crc := byte(0xFF)
	for _, b := range data {
		crc ^= b
		for range 8 {
			if crc&0x80 != 0 {
				crc = crc<<1 ^ 0x07
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
