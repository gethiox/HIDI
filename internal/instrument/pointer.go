package instrument

import (
	"sync"
	"sync/atomic"
)

// pointerHub joins the pointing devices to the instruments that have a
// knob gripped: while a key holds a knob, the movement of every mouse and
// touchpad turns it. The pointing devices are usually parked; they read
// their input as it comes only while something is gripped, and are poked
// when that changes.
type pointerHub struct {
	mu       sync.Mutex
	grips    map[*runner]bool // the instruments with a knob gripped
	pointers map[*runner]bool // the pointing devices
	on       atomic.Bool      // some instrument grips a knob
}

func newPointerHub() *pointerHub {
	return &pointerHub{grips: map[*runner]bool{}, pointers: map[*runner]bool{}}
}

// gripping reports whether some instrument grips a knob.
func (h *pointerHub) gripping() bool { return h != nil && h.on.Load() }

// grip records whether an instrument grips a knob. The pointing devices
// are told when that changes whether any does.
func (h *pointerHub) grip(r *runner, on bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.grips[r] == on {
		return
	}
	if on {
		h.grips[r] = true
	} else {
		delete(h.grips, r)
	}
	any := len(h.grips) > 0
	if h.on.Swap(any) != any {
		for p := range h.pointers {
			p.poke()
		}
	}
}

// point adds or removes a pointing device.
func (h *pointerHub) point(r *runner, on bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if on {
		h.pointers[r] = true
	} else {
		delete(h.pointers, r)
	}
}

// move hands the movement of a pointing device to every instrument that
// grips a knob, as parts of the knobs' travel, right and up positive.
func (h *pointerHub) move(dx, dy float64) {
	if h == nil || !h.on.Load() || dx == 0 && dy == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for r := range h.grips {
		r.addTurn(dx, dy)
	}
}

// turns gathers the movement of the pointer for one instrument until its
// goroutine takes it: a mouse reports a thousand times a second, and the
// instrument turns its knobs by what gathered whenever it gets to it.
type turns struct {
	mu     sync.Mutex
	dx, dy float64
	ready  chan struct{} // holds a value while some movement waits
}

// addTurn adds movement for the instrument to take.
func (r *runner) addTurn(dx, dy float64) {
	t := &r.turns
	t.mu.Lock()
	t.dx += dx
	t.dy += dy
	t.mu.Unlock()
	select {
	case t.ready <- struct{}{}:
	default:
	}
}

// takeTurn takes the movement that gathered.
func (r *runner) takeTurn() (dx, dy float64) {
	t := &r.turns
	t.mu.Lock()
	defer t.mu.Unlock()
	dx, dy = t.dx, t.dy
	t.dx, t.dy = 0, 0
	return dx, dy
}
