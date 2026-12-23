//go:build linux

package evdev

import (
	"fmt"
	"slices"
	"sync"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input/evdev/uinput"
)

// carrying passes the pointer of a keyboard on to the system while the
// keyboard is held. Some hardware is a keyboard and a mouse in one node: a
// wireless keyboard with a touchpad, such as Logitech's K400, and mice whose
// receiver says that they have a keyboard, as those of Logitech's Lightspeed
// line do. A grab takes the whole node. So what such a node reports as a
// mouse, its movement, its wheels and its buttons, is reported again, packet
// by packet, by a mouse of HIDI's own.
//
// The pointer is passed on whenever a node is grabbed, whatever for, so that
// no way of holding the device can forget about it; only a caller that wants
// the pointer for itself keeps it ([Device.KeepPointer]).
type carrying struct {
	// nodes are those that are a pointer, of a device that is a keyboard.
	// They do not change.
	nodes []*Node

	mu  sync.Mutex
	out *uinput.Device
	// on says that the device is held, or is to be once its keys are up.
	on bool
	// keep says that the pointer is kept from the system, and buttons
	// which mouse buttons are in any case.
	keep    bool
	buttons map[uint16]bool
	// down are the buttons that were passed on as pressed. The system is
	// always told when they come up.
	down   map[uint16]bool
	closed bool
	packet []uinput.Event
}

// HasPointer reports whether the device is a keyboard that is a mouse as
// well: its pointer then goes on to the system while the device is grabbed
// or shared, unless [Device.KeepPointer] keeps it. A mouse by itself is
// only a pointer, and is all taken by a grab.
func (d *Device) HasPointer() bool { return len(d.carry.nodes) > 0 }

// PreparePointer makes the mouse the pointer is passed on through, for the
// first grab not to wait for it. The pointer cannot be passed on, and then
// nothing takes the device from the system, where it fails.
func (d *Device) PreparePointer() error { return d.carryPointer() }

// KeepPointer keeps the pointer from the system while the device is
// grabbed or shared: its movement and its buttons are only reported to
// HIDI. Without keep it goes on to the system, except for the buttons
// given.
func (d *Device) KeepPointer(keep bool, buttons []control.Code) {
	c := &d.carry
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keep, c.buttons = keep, map[uint16]bool{}
	for _, b := range buttons {
		if b.Kind == control.KindKey {
			c.buttons[b.Num] = true
		}
	}
}

// carryPointer makes the mouse that passes the pointer on, where the device
// has one and it is not there yet.
func (d *Device) carryPointer() error {
	c := &d.carry
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.closed:
		return ErrClosed
	case len(c.nodes) == 0 || c.out != nil:
		return nil
	}
	var keys, rels []uint16
	for _, n := range c.nodes {
		info := n.Info()
		rels = append(rels, info.Rels...)
		for _, k := range info.Keys {
			if mouseButton(k.Num) {
				keys = append(keys, k.Num)
			}
		}
	}
	slices.Sort(keys)
	slices.Sort(rels)
	out, err := uinput.Create(uinput.Spec{
		Name:    d.info.Name + " pointer (through HIDI)",
		Phys:    PassPhys,
		Vendor:  d.info.Hardware.Vendor,
		Product: d.info.Hardware.Product,
		Version: d.info.Hardware.Version,
		Keys:    slices.Compact(keys),
		Rels:    slices.Compact(rels),
	})
	if err != nil {
		return fmt.Errorf("the device is a mouse as well, whose pointer cannot be passed on: %w", err)
	}
	c.out, c.down = out, map[uint16]bool{}
	return nil
}

// start lets what the nodes do be passed on, from when they are held.
func (c *carrying) start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.on = true
}

// forward passes on what the pointer of a node did, as of its last Read.
func (c *carrying) forward(node *Node) {
	moves := node.Moves()
	if len(moves) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// As for the keys: what came before the grab was in place, the system
	// got by itself. And what was read just before the device was let go of
	// comes too late: nothing would take back a button pressed now.
	if !c.on || c.out == nil || !node.HeldBefore() {
		return
	}
	c.packet = c.packet[:0]
	for _, ev := range moves {
		switch {
		case ev.Type == evSyn:
			c.flush()
			continue
		case ev.Type == evRel && c.keep:
			continue
		case ev.Type == evKey && ev.Value == 0:
			if !c.down[ev.Code] {
				continue // the system knows nothing of the press
			}
			delete(c.down, ev.Code)
		case ev.Type == evKey:
			if c.keep || c.buttons[ev.Code] {
				continue
			}
			c.down[ev.Code] = true
		}
		c.packet = append(c.packet, ev)
	}
	c.flush()
}

// flush reports the packet gathered, if there is anything in it. The caller
// holds c.mu.
func (c *carrying) flush() {
	if len(c.packet) > 0 {
		c.out.Report(c.packet...)
		c.packet = c.packet[:0]
	}
}

// stop ends the passing on, and has the system see every button that was
// passed on as pressed come up: the device is the system's again.
func (c *carrying) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.on = false
	for code := range c.down {
		c.out.Key(code, false)
		delete(c.down, code)
	}
}

// close removes the mouse.
func (c *carrying) close() {
	c.stop()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.out != nil {
		c.out.Close()
		c.out = nil
	}
}
