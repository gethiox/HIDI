// Package backend selects the input and output implementations for the
// platform HIDI is built for. It is the one place that chooses between
// them, so that everything above it, the runtime included, uses them the
// same way everywhere.
package backend

import (
	"sync"

	"github.com/gethiox/HIDI/internal/input"
)

// Source delivers the input devices of the system: those present when it
// was opened and those connected afterwards.
type Source struct {
	// Devices is the channel new devices arrive on. Whoever receives a
	// device owns it and must close it. The channel is closed when the
	// source is closed.
	Devices <-chan input.Device

	close func() error
	// done is closed when the source is closed.
	done chan struct{}
	once sync.Once
}

// newSource returns a source whose devices arrive on devices, and whose
// Close calls close.
func newSource(devices <-chan input.Device, close func() error) *Source {
	return &Source{Devices: devices, close: close, done: make(chan struct{})}
}

// Close stops delivering devices. Devices already delivered are not
// affected.
func (s *Source) Close() error {
	s.once.Do(func() { close(s.done) })
	return s.close()
}

// forward delivers the devices that arrive on from to the source, until
// from is closed. A device that nobody has taken when the source is closed
// is closed here: it would otherwise wait for a reader that is gone, and
// stay open, for as long as HIDI runs.
func forward[D input.Device](s *Source, from <-chan D, to chan<- input.Device) {
	for d := range from {
		select {
		case to <- d:
		case <-s.done:
			d.Close()
		}
	}
}
