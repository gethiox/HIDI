// Package blemidi makes this machine a Bluetooth MIDI device: phones, tablets
// and computers connect to it and receive what the instruments play.
//
// It is MIDI over Bluetooth Low Energy as the MIDI Association specifies it:
// one service with one characteristic, which notifies those connected of
// packets with MIDI messages and timestamps in them. The work with the radio
// is that of BlueZ, the Bluetooth service of Linux, over D-Bus; other systems
// are not supported.
//
// A device has to be paired to receive anything, and can be paired only for a
// few minutes after the user asked for it ([Session.Pair]). One that is paired
// connects whenever it likes. HIDI only sends: what a device sends is ignored.
package blemidi
