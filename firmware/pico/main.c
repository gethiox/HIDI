// Passes MIDI from HIDI's serial port on to a computer over USB. HIDI sends
// MIDI 2.0; a computer that does not use it gets MIDI 1.0. See "Serial MIDI" in
// docs/guide.md for how to wire and build it.

#include <string.h>

#include "hardware/irq.h"
#include "hardware/uart.h"
#include "pico/stdlib.h"
#include "pico/unique_id.h"
#include "receiver.h"
#include "tusb.h"

// The serial line: UART 0, on the pin that is the second one of a Pico.
#define LINE uart0
#define LINE_IRQ UART0_IRQ
#define LINE_PIN 1
#define LINE_BAUD 1000000

// HIDI is never silent for longer than 300 ms. After this time it is gone, or
// the wire is.
#define SILENCE_MS 500

// What the interrupt took from the line and the main loop did not yet.
static volatile uint8_t waiting[1024];
static volatile uint16_t head, tail;

static void on_line(void) {
  while (uart_is_readable(LINE)) {
    uint8_t byte = (uint8_t)uart_get_hw(LINE)->dr;
    uint16_t next = (head + 1) % sizeof waiting;
    if (next != tail) {
      waiting[head] = byte;
      head = next;
    }
  }
}

static sent_t sent;

// pass hands a message to the computer, in the form the computer chose. It
// reports false where there is no room at the moment.
static bool pass(const uint32_t words[2]) {
  uint8_t b[3];
  if (tud_midi2_alt_setting() == 0) {
    if (!midi1(&sent, words, b)) {
      return true;
    }
    const uint8_t packet[4] = {b[0] >> 4, b[0], b[1], b[2]};
    return tud_midi2_packet_write(packet, 1) == 1;
  }
  if (tud_midi2_protocol() == MIDI_PROTOCOL_MIDI1) {
    if (!midi1(&sent, words, b)) {
      return true;
    }
    const uint32_t word = 2u << 28 | (uint32_t)b[0] << 16 | (uint32_t)b[1] << 8 | b[2];
    return tud_midi2_ump_write(&word, 1) == 1;
  }
  const unsigned count = words[0] >> 28 == 4 ? 2 : 1;
  return tud_midi2_ump_write(words, count) == count;
}

// Notes by channel, a bit for each.
typedef uint32_t notes_t[16][4];

// The notes that sound, and those whose end the computer did not take.
static notes_t sounding, owed;

static void mark(notes_t notes, const uint32_t words[2], bool on) {
  const unsigned channel = words[0] >> 16 & 0x0F, key = words[0] >> 8 & 0x7F;
  if (on) {
    notes[channel][key / 32] |= 1u << key % 32;
  } else {
    notes[channel][key / 32] &= ~(1u << key % 32);
  }
}

static bool is_note_on(const uint32_t words[2]) { return (words[0] >> 20 & 0x0F) == 0x9; }
static bool is_note_off(const uint32_t words[2]) { return (words[0] >> 20 & 0x0F) == 0x8; }

// deliver passes a message on and keeps track of the notes.
static bool deliver(const uint32_t words[2]) {
  if (!pass(words)) {
    return false;
  }
  if (is_note_on(words) || is_note_off(words)) {
    mark(sounding, words, is_note_on(words));
    mark(owed, words, false);
  }
  return true;
}

// drop gives a message up. A computer on which no program listens takes none.
static void drop(const uint32_t words[2]) {
  memset(&sent, 0, sizeof sent);
  if (is_note_off(words)) {
    mark(owed, words, true);
  }
}

// end ends one of the notes. It reports false when there is none.
static bool end(notes_t notes) {
  for (unsigned channel = 0; channel < 16; channel++) {
    for (unsigned key = 0; key < 128; key++) {
      if (notes[channel][key / 32] >> key % 32 & 1) {
        const uint32_t off[2] = {4u << 28 | 8u << 20 | channel << 16 | key << 8, 0};
        deliver(off);
        return true;
      }
    }
  }
  return false;
}

int main(void) {
  tusb_rhport_init_t device = {.role = TUSB_ROLE_DEVICE, .speed = TUSB_SPEED_AUTO};
  tusb_init(0, &device);

  uart_init(LINE, LINE_BAUD);
  gpio_set_function(LINE_PIN, GPIO_FUNC_UART);
  gpio_pull_up(LINE_PIN);  // quiet while nothing is connected
  irq_set_exclusive_handler(LINE_IRQ, on_line);
  irq_set_enabled(LINE_IRQ, true);
  uart_set_irq_enables(LINE, true, false);

#ifdef PICO_DEFAULT_LED_PIN
  gpio_init(PICO_DEFAULT_LED_PIN);
  gpio_set_dir(PICO_DEFAULT_LED_PIN, GPIO_OUT);
#endif

  receiver_t receiver = {0};
  uint32_t words[2];
  bool held = false;  // words waits for room
  uint32_t heard = 0;
  bool present = false;
  for (;;) {
    tud_task();
    const uint32_t now = to_ms_since_boot(get_absolute_time());
    if (present && now - heard > SILENCE_MS && !end(sounding)) {
      present = false;
    }
#ifdef PICO_DEFAULT_LED_PIN
    gpio_put(PICO_DEFAULT_LED_PIN, present);  // on while HIDI is heard
#endif
    if (!tud_midi2_mounted()) {
      held = false;
      memset(sounding, 0, sizeof sounding);
      memset(owed, 0, sizeof owed);
      memset(&sent, 0, sizeof sent);
    }
    if (held && !deliver(words)) {
      if ((unsigned)(head - tail) % sizeof waiting < sizeof waiting / 2) {
        continue;
      }
      drop(words);
    }
    held = false;
    while (!held && tail != head) {
      const uint8_t byte = waiting[tail];
      tail = (tail + 1) % sizeof waiting;
      if (receive(&receiver, byte, words) == 0) {
        continue;
      }
      heard = now;
      present = true;
      if (is_message(words) && tud_midi2_mounted()) {
        held = !deliver(words);
      }
    }
    if (!held) {
      end(owed);
    }
  }
}

//--------------------------------------------------------------------
// What the computer reads about the device
//--------------------------------------------------------------------

// TinyUSB's numbers for trying things out. A product needs its own.
static const tusb_desc_device_t about_device = {
    .bLength = sizeof(tusb_desc_device_t),
    .bDescriptorType = TUSB_DESC_DEVICE,
    .bcdUSB = 0x0200,
    .bMaxPacketSize0 = CFG_TUD_ENDPOINT0_SIZE,
    .idVendor = 0xCAFE,
    .idProduct = 0x4062,
    .bcdDevice = 0x0100,
    .iManufacturer = 1,
    .iProduct = 2,
    .iSerialNumber = 3,
    .bNumConfigurations = 1,
};

const uint8_t *tud_descriptor_device_cb(void) { return (const uint8_t *)&about_device; }

static const uint8_t about_configuration[] = {
    TUD_CONFIG_DESCRIPTOR(1, 2, 0, TUD_CONFIG_DESC_LEN + TUD_MIDI2_DESC_LEN, 0, 100),
    TUD_MIDI2_DESCRIPTOR(0, 0, 0x01, 0x81, 64),
};

const uint8_t *tud_descriptor_configuration_cb(uint8_t index) {
  (void)index;
  return about_configuration;
}

const uint16_t *tud_descriptor_string_cb(uint8_t index, uint16_t language) {
  (void)language;
  static uint16_t out[1 + 32];
  char serial[2 * PICO_UNIQUE_BOARD_ID_SIZE_BYTES + 1];
  const char *text;
  switch (index) {
    case 0:
      out[0] = TUSB_DESC_STRING << 8 | 4;
      out[1] = 0x0409;  // English
      return out;
    case 1:
    case 2:
      text = "HIDI";
      break;
    case 3:
      pico_get_unique_board_id_string(serial, sizeof serial);
      text = serial;
      break;
    default:
      return NULL;
  }
  unsigned length = 0;
  for (; text[length] && length < 32; length++) {
    out[1 + length] = (uint8_t)text[length];
  }
  out[0] = (uint16_t)(TUSB_DESC_STRING << 8 | (2 * length + 2));
  return out;
}
