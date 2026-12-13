package rawinput

import (
	"errors"
	"slices"
	"time"
	"unsafe"

	"github.com/gethiox/HIDI/internal/control"
)

var procHidGetUsageValue = hid.NewProc("HidP_GetUsageValue")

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

// touchReader reads the reports of a precision touchpad through Raw Input.
type touchReader struct {
	preparsed []byte
	// fingers are the finger collections the touchpad declares, in their
	// order.
	fingers []fingerCaps
	usages  []uint16
	follow  touchFollower
	scratch []contact
}

// fingerCaps is one finger collection: its number, and the range of its X
// and Y, with how many bits each takes in a report.
type fingerCaps struct {
	link     uint16
	min, max [2]int32
	bits     [2]uint16
	known    [2]bool
}

func newTouchReader(handle uintptr) (*touchReader, error) {
	preparsed, err := preparsedData(handle)
	if err != nil {
		return nil, err
	}
	r := &touchReader{preparsed: preparsed, usages: make([]uint16, 64)}
	var caps hidpCaps
	if status, _, _ := procHidGetCaps.Call(r.data(), uintptr(unsafe.Pointer(&caps))); uint32(status) != hidpStatusSuccess {
		return nil, errors.New("the touchpad's description was not understood")
	}
	if caps.inputValueCaps == 0 {
		return nil, errors.New("the touchpad reports no place")
	}
	values := make([]hidpValueCaps, caps.inputValueCaps)
	count := caps.inputValueCaps
	status, _, _ := procHidGetValueCaps.Call(hidpInput, uintptr(unsafe.Pointer(&values[0])), uintptr(unsafe.Pointer(&count)), r.data())
	if uint32(status) != hidpStatusSuccess {
		return nil, errors.New("the touchpad's values could not be listed")
	}
	byLink := map[uint16]*fingerCaps{}
	for _, v := range values[:min(int(count), len(values))] {
		if v.usagePage != pageDesktop || v.isRange != 0 || v.linkUsagePage != pageDigitizer || v.linkUsage != usageFinger {
			continue
		}
		i := -1
		switch v.usageMin {
		case usageX:
			i = 0
		case usageY:
			i = 1
		}
		if i < 0 || v.logicalMax <= v.logicalMin {
			continue
		}
		f := byLink[v.linkCollection]
		if f == nil {
			f = &fingerCaps{link: v.linkCollection}
			byLink[v.linkCollection] = f
		}
		f.min[i], f.max[i], f.bits[i], f.known[i] = v.logicalMin, v.logicalMax, v.bitSize, true
	}
	for _, f := range byLink {
		if f.known[0] && f.known[1] {
			r.fingers = append(r.fingers, *f)
		}
	}
	if len(r.fingers) == 0 {
		return nil, errors.New("the touchpad declares no finger")
	}
	slices.SortFunc(r.fingers, func(a, b fingerCaps) int { return int(a.link) - int(b.link) })
	return r, nil
}

func (r *touchReader) data() uintptr { return uintptr(unsafe.Pointer(&r.preparsed[0])) }

// value reads one value of a report, false where the report has none.
func (r *touchReader) value(report []byte, page, link, usage uint16) (uint32, bool) {
	var v uint32
	status, _, _ := procHidGetUsageValue.Call(hidpInput, uintptr(page), uintptr(link), uintptr(usage), uintptr(unsafe.Pointer(&v)),
		r.data(), uintptr(unsafe.Pointer(&report[0])), uintptr(len(report)))
	return v, uint32(status) == hidpStatusSuccess
}

// tip reports whether the finger of a collection touches.
func (r *touchReader) tip(report []byte, link uint16) bool {
	count := uint32(len(r.usages))
	status, _, _ := procHidGetUsages.Call(hidpInput, pageDigitizer, uintptr(link), uintptr(unsafe.Pointer(&r.usages[0])), uintptr(unsafe.Pointer(&count)),
		r.data(), uintptr(unsafe.Pointer(&report[0])), uintptr(len(report)))
	if uint32(status) != hidpStatusSuccess {
		return false
	}
	return slices.Contains(r.usages[:min(int(count), len(r.usages))], usageTipSwitch)
}

// read returns the events of one report.
func (r *touchReader) read(report []byte, now time.Time, dst []control.Event) []control.Event {
	if len(report) == 0 {
		return dst
	}
	// A report without the count is of another kind (a precision
	// touchpad must count its fingers), and says nothing of them.
	count, ok := r.value(report, pageDigitizer, 0, usageContactCount)
	if !ok {
		return dst
	}
	n := r.follow.frame(int(count), len(r.fingers))
	r.scratch = r.scratch[:0]
fingers:
	for _, f := range r.fingers[:n] {
		c := contact{tip: r.tip(report, f.link)}
		c.id, _ = r.value(report, pageDigitizer, f.link, usageContactID)
		for i, usage := range [2]uint16{usageX, usageY} {
			v, ok := r.value(report, pageDesktop, f.link, usage)
			if !ok {
				continue fingers
			}
			c.at[i] = min(max(float64(signed(v, f.min[i], f.bits[i])-int64(f.min[i]))/float64(int64(f.max[i])-int64(f.min[i])), 0), 1)
		}
		r.scratch = append(r.scratch, c)
	}
	return r.follow.read(r.scratch, now, dst)
}

// unfollow forgets the finger: what comes next starts anew.
func (f *touchFollower) unfollow() { *f = touchFollower{} }
