package backend

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input"
)

type device struct{ closed atomic.Bool }

func (d *device) Info() control.DeviceInfo     { return control.DeviceInfo{} }
func (d *device) Events() <-chan control.Event { return nil }
func (d *device) Err() error                   { return nil }
func (d *device) Grab() error                  { return nil }
func (d *device) Release() error               { return nil }
func (d *device) Close() error                 { d.closed.Store(true); return nil }

// A device that arrives once nobody reads the source any more is closed,
// and the source still ends when the watcher behind it does.
func TestForwardAfterClose(t *testing.T) {
	from := make(chan *device)
	devices := make(chan input.Device)
	source := newSource(devices, func() error { close(from); return nil })
	done := make(chan struct{})
	go func() {
		defer close(done)
		forward(source, from, devices)
	}()

	first := &device{}
	from <- first
	if got := <-source.Devices; got != first {
		t.Fatal("the first device did not arrive")
	}
	late := &device{}
	from <- late // nobody reads the source any more
	source.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("forwarding did not end with the source")
	}
	if !late.closed.Load() {
		t.Error("the device nobody took was left open")
	}
	if first.closed.Load() {
		t.Error("a delivered device was closed")
	}
}
