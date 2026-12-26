// Package serialmidi sends MIDI over a serial port, one that all instruments
// share: to the MIDI input of a synthesizer, or to a microcontroller that
// passes it on, by USB for instance. Nothing is received.
//
// There are two forms. As MIDI 1.0 the bytes are those of a MIDI cable, at the
// 31250 baud of one unless another speed is chosen. As MIDI 2.0 they are
// Universal MIDI Packets, for a microcontroller only. Those have no beginning
// one could tell in a stream of bytes, so each packet is put into a frame:
//
//	COBS(packet, checksum) 0x00
//
// The packet is one or more Universal MIDI Packets, each of their words with
// the highest byte first. The checksum is the CRC-8 of the packet with the
// polynomial 0x07, beginning with 0xFF. COBS, consistent overhead byte
// stuffing, writes both without a zero byte, so that a zero ends a frame and
// nothing else. A receiver that begins to listen in the middle, or gets a
// frame whose checksum is wrong, skips to the next zero.
//
// Either way the line is never silent for longer than 300 ms: while nothing is
// played, HIDI sends the message Active Sensing. A receiver that knows it ends
// all notes when it stays away, because the cable was pulled for instance.
//
// The line is slow and all instruments share it. What waits is therefore kept
// here and not in the buffers of the system, and only a millisecond of it is
// given to those: of the positions of a controller only the newest is sent,
// and notes go before positions that wait.
package serialmidi
