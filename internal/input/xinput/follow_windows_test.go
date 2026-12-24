package xinput

import (
	"slices"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/gethiox/HIDI/internal/control"
)

// plugs stands in for XInput: its functions are called as those of the
// library are, and tell of the controllers the test plugs in.
type plugs struct {
	mu    sync.Mutex
	state [slots]*xState
}

func (p *plugs) set(slot int, change func(s *xState)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state[slot] == nil {
		p.state[slot] = &xState{}
	}
	p.state[slot].packet++
	change(p.state[slot])
}

func (p *plugs) unplug(slot int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state[slot] = nil
}

func (p *plugs) library() *library {
	const notConnected = 1167
	return &library{
		getState: windows.NewCallback(func(slot uintptr, out *xState) uintptr {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.state[slot] == nil {
				return notConnected
			}
			*out = *p.state[slot]
			return errorSuccess
		}),
		getCaps: windows.NewCallback(func(_, slot, _ uintptr, out unsafe.Pointer) uintptr {
			caps := (*xCapabilitiesEx)(out)
			caps.vendor, caps.product = 0x045e, uint16(slot)
			return errorSuccess
		}),
	}
}

// A controller is found, followed, gone when it is unplugged, and found
// again as a new one.
func TestFollowController(t *testing.T) {
	p := &plugs{}
	w := &Watcher{lib: p.library(), devices: make(chan *Device, slots), stop: make(chan struct{}), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	go w.run()
	defer w.Close()
	const patience = 5 * time.Second
	next := func() *Device {
		t.Helper()
		select {
		case d := <-w.Devices():
			return d
		case <-time.After(patience):
			t.Fatal("no controller was found")
			return nil
		}
	}
	event := func(d *Device, want string) {
		t.Helper()
		var seen []string
		for deadline := time.After(patience); ; {
			select {
			case ev, open := <-d.Events():
				if !open {
					t.Fatalf("the events ended without %q", want)
				}
				seen = append(seen, describe([]control.Event{ev})...)
				if slices.Contains(seen, want) {
					return
				}
			case <-deadline:
				t.Fatalf("%q did not come, but %q", want, seen)
			}
		}
	}

	p.set(1, func(*xState) {})
	d := next()
	if info := d.Info(); info.Hardware.Vendor != 0x045e || info.Hardware.Product != 1 || info.Location != "XInput 2" {
		t.Errorf("found %+v", info)
	}
	const buttonA = 0x1000
	p.set(1, func(s *xState) { s.pad.buttons = buttonA })
	event(d, "BTN_SOUTH=1.00")
	p.set(1, func(s *xState) { s.pad.buttons, s.pad.leftTrigger = 0, 255 })
	event(d, "BTN_SOUTH=0.00")
	event(d, "ABS_Z=1.00")

	p.unplug(1)
	select {
	case <-drained(d):
	case <-time.After(patience):
		t.Fatal("the events of an unplugged controller go on")
	}
	if d.Err() != ErrDisconnected {
		t.Errorf("unplugged: %v", d.Err())
	}

	// Closed by its owner, a controller is not found again until it was
	// unplugged.
	p.set(1, func(*xState) {})
	d = next()
	d.Close()
	select {
	case d := <-w.Devices():
		t.Errorf("a closed controller was found again: %+v", d.Info())
	case <-time.After(probeInterval + 200*time.Millisecond):
	}
}
