// Package input defines what the rest of HIDI needs from an input device.
// The implementations live in subpackages, one per platform, and are the
// only place that talks to the operating system's input stack.
package input

import (
	"errors"

	"github.com/gethiox/HIDI/internal/control"
)

// ErrGrabbedElsewhere is what Grab returns when another program has taken
// the device for itself. Such a program, an input remapper for one,
// usually passes the input on through a device of its own; the device it
// took then reports nothing to anyone else.
var ErrGrabbedElsewhere = errors.New("another program has the device to itself")

// Device is one connected piece of input hardware: a keyboard, a game
// controller. Hardware that the operating system presents in several pieces
// is merged into a single Device.
//
// A Device is safe for concurrent use.
type Device interface {
	// Info describes the device.
	Info() control.DeviceInfo
	// Events returns the channel the device's input arrives on. The channel
	// is closed when the device is unplugged or closed; Err then tells
	// which.
	Events() <-chan control.Event
	// Err returns why Events was closed, or nil while it is open.
	Err() error
	// Grab takes the device away from the rest of the system, so that its
	// input reaches only HIDI. Release gives it back.
	Grab() error
	Release() error
	// Close stops reading the device and releases a grab. Closing a device
	// twice is not an error.
	Close() error
}

// Describer is a [Device] that knows which keys, buttons and absolute
// axes it has, before any of them is used. The window lists them from the
// start, and numbers them: the order is that of their codes, part by
// part, and so the same whenever the same kind of device is plugged in.
type Describer interface {
	Controls() []control.Input
}

// Passer is a [Device] that can also be shared with the rest of the
// system in part: its input goes on to the system, except for some keys
// that are kept back. HIDI uses it for a key that turns it off and on with
// a tap, which the system should not see.
//
// Share is the other way round: the device is kept from the system as by
// a grab, except for some keys that still reach it. HIDI uses it for the
// keys a profile leaves to the system while the others play.
//
// Pass, Share, Grab and Release each end what the others began.
type Passer interface {
	// Pass gives the device's input to the rest of the system except for
	// the hidden keys, which reach only HIDI.
	Pass(hidden []control.Code) error
	// Share takes the device away from the rest of the system like Grab,
	// except for the open keys, which the system gets as well as HIDI.
	Share(open []control.Code) error
	// Type presses or releases a key for the rest of the system, as if on
	// this device.
	Type(key control.Code, down bool) error
}

// Combined is a [Device] that may be a keyboard and a mouse in one, which
// the system can only be given or denied as a whole. HasPointer says
// whether it is one, and nothing else here means anything where it is not.
//
// The pointer of such a device is not lost to a grab: while the device is
// grabbed or shared, its movement, wheels and buttons still reach the
// system, and HIDI as well. KeepPointer changes that: with keep the
// pointer is HIDI's alone while the device is held, and otherwise only the
// buttons given are. A button the system saw pressed it also sees come up.
//
// PreparePointer has ready what passing the pointer on takes. Where it
// fails, so do Grab and Share, and the device stays the system's: the
// pointer is never taken away without anything in its place.
type Combined interface {
	HasPointer() bool
	PreparePointer() error
	KeepPointer(keep bool, buttons []control.Code)
}

// Follower is a [Device] that moves the pointer and reports its movement
// only while asked to, because following it costs where nobody needs it:
// on Windows every movement of the mouse then passes through HIDI first.
// A device that is not a Follower reports its movement all the time, as
// relative axes (REL_X, REL_Y: how far it moved, in its own counts).
//
// While it follows, Grab keeps the pointer where it is: the movement is
// reported and goes nowhere else.
type Follower interface {
	Follow(on bool) error
}

// Toucher is a [Follower] that may have touchpads behind it which report
// where a finger is, as BTN_TOUCH and the axes X and Y while it follows:
// the pointer of Windows, which every touchpad moves. Touchpad says
// whether there is one now. A device that is not a Toucher says what it
// has through [Describer].
type Toucher interface {
	Touchpad() bool
}

// RightCatcher is a [Follower] whose clicks reach the system while it is
// held, unless asked otherwise: CatchRight keeps the right button from the
// system while the pointer is held, and reports it as BTN_RIGHT instead.
// A device that is grabbed keeps every button from the system anyway.
type RightCatcher interface {
	CatchRight(on bool)
}

// Resyncer is a [Device] that can set right what it reported as held
// when its input may have been missed: while another desktop or session
// had the input, or while the system slept. A key or button it reported
// down and that is not down now is reported released, through Events like
// any release, so that whatever follows the device, its lights among
// them, lets go of it. Where the device can read the state of its
// controls back, it reports what changed; where it cannot, as with the
// keyboards of Windows, everything it reported down is released, and a
// key still held is reported again by its next press or repeat.
type Resyncer interface {
	Resync()
}
