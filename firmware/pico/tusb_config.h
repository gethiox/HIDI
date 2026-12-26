// What of TinyUSB is used, and how.

#ifndef HIDI_TUSB_CONFIG_H_
#define HIDI_TUSB_CONFIG_H_

#define CFG_TUSB_RHPORT0_MODE OPT_MODE_DEVICE
#define CFG_TUD_ENABLED 1

#define CFG_TUD_MIDI2 1
#define CFG_TUD_MIDI2_TX_BUFSIZE 512
#define CFG_TUD_MIDI2_EP_NAME "HIDI"
#define CFG_TUD_MIDI2_PRODUCT_ID "HIDI-serial"

#endif
