// What the firmware does with the bytes of the serial line, apart from the
// chip, so that a test can run it on a computer (TestFirmware in
// internal/output/serialmidi). The format is described in
// internal/output/serialmidi/doc.go.

#ifndef HIDI_RECEIVER_H_
#define HIDI_RECEIVER_H_

#include <stdbool.h>
#include <stdint.h>

// The longest frame is one of a MIDI 2.0 message: eight bytes, the checksum,
// and one more for COBS.
enum { FRAME_MOST = 10 };

typedef struct {
  uint8_t frame[FRAME_MOST];
  uint8_t length;  // more than FRAME_MOST for a frame that is too long
} receiver_t;

// receive takes the next byte. When that completes a frame, it writes its
// packet to words and returns how many words these are, and otherwise 0. Frames
// that are damaged are left out.
static inline unsigned receive(receiver_t *r, uint8_t byte, uint32_t words[2]) {
  if (byte != 0) {
    if (r->length < FRAME_MOST) {
      r->frame[r->length] = byte;
    }
    if (r->length <= FRAME_MOST) {
      r->length++;
    }
    return 0;
  }
  unsigned length = r->length;
  r->length = 0;
  if (length > FRAME_MOST) {
    return 0;
  }
  // The first byte says after how many a zero follows, and so on. The last
  // one points behind the end.
  uint8_t packet[FRAME_MOST];
  unsigned size = 0;
  for (unsigned at = 0; at < length;) {
    unsigned next = at + r->frame[at];
    if (next > length) {
      return 0;
    }
    if (at > 0) {
      packet[size++] = 0;
    }
    while (++at < next) {
      packet[size++] = r->frame[at];
    }
  }
  uint8_t crc = 0xFF;
  for (unsigned i = 0; i < size; i++) {
    crc ^= packet[i];
    for (int bit = 0; bit < 8; bit++) {
      crc = (uint8_t)(crc & 0x80 ? crc << 1 ^ 0x07 : crc << 1);
    }
  }
  if (crc != 0 || (size != 5 && size != 9)) {
    return 0;
  }
  for (unsigned i = 0; i < size / 4; i++) {
    const uint8_t *b = packet + 4 * i;
    words[i] = (uint32_t)b[0] << 24 | (uint32_t)b[1] << 16 | (uint32_t)b[2] << 8 | b[3];
  }
  return size / 4;
}

// is_message reports whether a packet is something to pass on: a message of a
// channel, and not the one that says that HIDI is still there.
static inline bool is_message(const uint32_t words[2]) {
  return words[0] >> 28 == 2 || words[0] >> 28 == 4;
}

// what a computer that uses MIDI 1.0 was sent last, to leave out the steps it
// cannot tell apart: the value of every controller, and at the end that of the
// pitch bend.
typedef struct {
  struct {
    uint32_t value;
    bool known;
  } last[16][128 + 1];
} sent_t;

// midi1 writes a message as MIDI 1.0: its status and two bytes. It reports
// false for one that changes nothing there.
static inline bool midi1(sent_t *sent, const uint32_t words[2], uint8_t out[3]) {
  out[0] = (uint8_t)(words[0] >> 16);
  out[1] = (uint8_t)(words[0] >> 8 & 0x7F);
  out[2] = (uint8_t)(words[0] & 0x7F);
  if (words[0] >> 28 != 4) {
    return true;  // it is one already
  }
  uint32_t value = words[1];
  int which = -1, unused = 25;
  out[2] = (uint8_t)(value >> 25);
  switch (out[0] >> 4) {
    case 0x9:
      if (out[2] == 0) {
        out[2] = 1;  // 0 would end the note
      }
      break;
    case 0xB:
      which = out[1];
      break;
    case 0xD:
      out[1] = out[2];
      out[2] = 0;
      break;
    case 0xE:
      which = 128;
      unused = 18;
      out[1] = (uint8_t)(value >> 18 & 0x7F);
      break;
  }
  if (which >= 0) {
    uint32_t last = sent->last[out[0] & 0x0F][which].value;
    bool known = sent->last[out[0] & 0x0F][which].known;
    // Exactly the same value again is meant: an endless knob sends the same
    // for every step.
    sent->last[out[0] & 0x0F][which].value = value;
    sent->last[out[0] & 0x0F][which].known = true;
    if (known && last != value && last >> unused == value >> unused) {
      return false;
    }
  }
  return true;
}

#endif
