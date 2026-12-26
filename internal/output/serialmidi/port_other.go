//go:build !linux

package serialmidi

import "errors"

// Supported says whether HIDI can send to serial ports on this system.
const Supported = false

func open(string, int) (port, error) {
	return nil, errors.New("serial MIDI is supported on Linux only")
}

// Ports lists the serial ports a user may want.
func Ports() []string { return nil }
