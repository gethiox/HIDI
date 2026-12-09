package rawinput

import (
	"time"

	"github.com/gethiox/HIDI/internal/control"
)

// A precision touchpad is a HID digitizer: its reports tell where each
// finger is on it, in "finger" collections, and how many fingers there
// are. HIDI follows one finger, the first put down, and reports it as a
// touchpad does on Linux: BTN_TOUCH while it is down, and its place as
// the axes X and Y, from 0 to 1, left to right and top to bottom.

// The usage page of digitizers, and the usages a touchpad's reports have;
// the place of a finger is usageX and usageY of the generic desktop page.
const (
	pageDigitizer     = 0x0D
	usageTouchpad     = 0x05 // the collection of a precision touchpad
	usageFinger       = 0x22 // the collection of one finger
	usageTipSwitch    = 0x42 // the finger touches
	usageContactID    = 0x51 // which finger it is
	usageContactCount = 0x54 // how many fingers the report counts
)

// btnTouch is the Linux code of a finger touching a touchpad.
const btnTouch = 0x14a

// touchStale is how long a finger may go unreported before another may
// take its place: a lift that went missing would otherwise leave HIDI
// following a finger that is long gone.
const touchStale = 250 * time.Millisecond

// contact is one finger as a report has it.
type contact struct {
	id  uint32
	tip bool       // touching
	at  [2]float64 // from 0 to 1
}

// touchFollower follows one finger across the reports of a touchpad.
type touchFollower struct {
	following bool
	id        uint32
	seen      time.Time
	// left is how many fingers of the frame are still to come: a
	// touchpad may report a frame in several reports, the count in the
	// first and none in the rest.
	left int
}

// frame returns how many of the collections of a report hold fingers, by
// the count it reports, and the number of collections it has.
func (f *touchFollower) frame(count, collections int) int {
	if count > 0 {
		f.left = count
	}
	n := min(f.left, collections)
	f.left -= n
	return n
}

// read returns the events the fingers of one report make.
func (f *touchFollower) read(contacts []contact, now time.Time, dst []control.Event) []control.Event {
	put := func(c contact) {
		dst = append(dst,
			control.Event{Code: control.Axis(0), Value: c.at[0], Time: now},
			control.Event{Code: control.Axis(1), Value: c.at[1], Time: now})
	}
	for _, c := range contacts {
		if f.following && c.id == f.id {
			f.seen = now
			if c.tip {
				put(c)
				continue
			}
			f.following = false
			dst = append(dst, control.Event{Code: control.Key(btnTouch), Value: 0, Time: now})
		}
	}
	if f.following && now.Sub(f.seen) < touchStale {
		return dst
	}
	for _, c := range contacts {
		if c.tip && (!f.following || c.id != f.id) {
			f.following, f.id, f.seen = true, c.id, now
			dst = append(dst, control.Event{Code: control.Key(btnTouch), Value: 1, Time: now})
			put(c)
			break
		}
	}
	return dst
}

// unfollow forgets the finger: what comes next starts anew.
func (f *touchFollower) unfollow() { *f = touchFollower{} }

// signed reads a value as a report has it, in bits bits: as a number
// below zero, where the range goes below zero and the highest bit is set.
// HidP_GetUsageValue gives the bits as they are.
func signed(v uint32, min int32, bits uint16) int64 {
	if min >= 0 || bits == 0 || bits >= 32 || v&(1<<(bits-1)) == 0 {
		return int64(v)
	}
	return int64(v) - int64(1)<<bits
}
