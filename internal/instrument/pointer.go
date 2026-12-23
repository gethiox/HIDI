package instrument

import (
	"sync"
	"sync/atomic"

	"github.com/gethiox/HIDI/internal/engine"
)

// pointerHub joins the pointing devices to the instruments that have a
// knob gripped: while a key holds a knob, the movement of every mouse and
// touchpad turns it, or a touchpad places it where the finger is. The
// pointing devices are usually parked; they read their input as it comes
// only while something is gripped that they move, and are poked when that
// changes.
type pointerHub struct {
	mu       sync.Mutex
	grips    map[*runner]gripNeeds // the instruments with a knob gripped
	pointers map[*runner]bool      // the pointing devices
	// moving says that some instrument grips a knob the pointer moves,
	// and placing one that a touchpad places.
	moving, placing atomic.Bool
}

// gripNeeds is what moves the knobs an instrument grips: the movement of
// the pointer, the place of a finger on a touchpad, or both.
type gripNeeds struct{ movement, position bool }

func (g gripNeeds) any() bool { return g.movement || g.position }

func newPointerHub() *pointerHub {
	return &pointerHub{grips: map[*runner]gripNeeds{}, pointers: map[*runner]bool{}}
}

// wanted reports whether some instrument grips a knob that a pointing
// device moves: every one moves a knob the pointer moves, and a touchpad
// that tells where the finger is also places one.
func (h *pointerHub) wanted(touchpad bool) bool {
	return h != nil && (h.moving.Load() || touchpad && h.placing.Load())
}

// grip records what moves the knobs an instrument grips. The pointing
// devices are told when that changes for all of them together.
func (h *pointerHub) grip(r *runner, needs gripNeeds) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.grips[r] == needs {
		return
	}
	if needs.any() {
		h.grips[r] = needs
	} else {
		delete(h.grips, r)
	}
	var all gripNeeds
	for _, g := range h.grips {
		all.movement = all.movement || g.movement
		all.position = all.position || g.position
	}
	moved := h.moving.Swap(all.movement) != all.movement
	placed := h.placing.Swap(all.position) != all.position
	if moved || placed {
		for p := range h.pointers {
			p.poke()
		}
	}
}

// letGo has every instrument let go of the knobs the pointer holds: the
// right button gives the pointer back to the system.
func (h *pointerHub) letGo() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for r := range h.grips {
		r.addLetGo()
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
	if h == nil || !h.moving.Load() || dx == 0 && dy == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for r := range h.grips {
		r.addTurn(dx, dy)
	}
}

// touch hands what a finger does on a touchpad to every instrument that
// grips a knob: change is applied to what gathered for each.
func (h *pointerHub) touch(change func(*engine.Touch)) {
	if h == nil || !h.moving.Load() && !h.placing.Load() {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for r := range h.grips {
		r.addTouch(change)
	}
}

// turns gathers the movement of the pointer for one instrument until its
// goroutine takes it: a mouse reports a thousand times a second, and the
// instrument turns its knobs by what gathered whenever it gets to it.
type turns struct {
	mu     sync.Mutex
	dx, dy float64
	// touch is what a finger did on a touchpad, if touched says so.
	touch   engine.Touch
	touched bool
	// letGo says that the right button let go of the knobs.
	letGo bool
	ready chan struct{} // holds a value while some movement waits
}

// urgent reports whether the knobs are to be let go of, which waits for
// nothing.
func (t *turns) urgent() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.letGo
}

// addTurn adds movement for the instrument to take.
func (r *runner) addTurn(dx, dy float64) {
	t := &r.turns
	t.mu.Lock()
	t.dx += dx
	t.dy += dy
	t.mu.Unlock()
	t.wake()
}

// addTouch changes what a finger did on a touchpad for the instrument to
// take.
func (r *runner) addTouch(change func(*engine.Touch)) {
	t := &r.turns
	t.mu.Lock()
	change(&t.touch)
	t.touched = true
	t.mu.Unlock()
	t.wake()
}

// addLetGo asks the instrument to let go of the knobs the pointer holds.
func (r *runner) addLetGo() {
	t := &r.turns
	t.mu.Lock()
	t.letGo = true
	t.mu.Unlock()
	t.wake()
}

func (t *turns) wake() {
	select {
	case t.ready <- struct{}{}:
	default:
	}
}

// takeTurn takes the movement that gathered: that of mice, what a finger
// did on a touchpad if touched says so, and whether the knobs are to be
// let go of.
func (r *runner) takeTurn() (dx, dy float64, touch engine.Touch, touched, letGo bool) {
	t := &r.turns
	t.mu.Lock()
	defer t.mu.Unlock()
	dx, dy, touch, touched, letGo = t.dx, t.dy, t.touch, t.touched, t.letGo
	t.dx, t.dy, t.touch, t.touched, t.letGo = 0, 0, engine.Touch{}, false, false
	return dx, dy, touch, touched, letGo
}
