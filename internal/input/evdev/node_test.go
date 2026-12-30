//go:build linux

package evdev

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/input/evdev/uinput"
)

// rawEvent builds a struct input_event the way the kernel lays it out on
// this architecture.
func rawEvent(typ, code uint16, value int32) []byte {
	raw := make([]byte, rawEventSize)
	body := raw[2*wordSize:]
	native.PutUint16(body[0:], typ)
	native.PutUint16(body[2:], code)
	native.PutUint32(body[4:], uint32(value))
	return raw
}

// testNode returns a node that is not backed by a device, for exercising
// the translation of raw events.
func testNode() *Node {
	return &Node{
		ranges:   map[uint16]axisRange{0: {min: -100, max: 100}, 2: {min: 0, max: 255}},
		absValue: map[uint16]int32{},
	}
}

func TestRawEventSize(t *testing.T) {
	// 24 bytes on 64-bit kernels, 16 bytes on 32-bit ones.
	if want := map[int]int{8: 24, 4: 16}[wordSize]; rawEventSize != want {
		t.Errorf("rawEventSize = %d, want %d", rawEventSize, want)
	}
}

// What a node reports as a pointer is gathered as it was sent, packet by
// packet, wheels included; keys, repeats and empty packets are not in it.
func TestMoves(t *testing.T) {
	n := testNode()
	n.carries = true
	const keyA, wheel, wheelHiRes = 30, 0x08, 0x0b
	for _, ev := range []uinput.Event{
		{Type: evRel, Code: relX, Value: 3}, {Type: evRel, Code: relY, Value: -2}, {Type: evSyn},
		{Type: evKey, Code: keyA, Value: 1}, {Type: evSyn},
		{Type: evRel, Code: wheel, Value: 1}, {Type: evRel, Code: wheelHiRes, Value: 120}, {Type: evSyn},
		{Type: evKey, Code: btnLeft, Value: 1}, {Type: evSyn},
		{Type: evKey, Code: btnLeft, Value: 1}, {Type: evSyn}, // as it was
	} {
		n.translate(rawEvent(ev.Type, ev.Code, ev.Value), nil)
	}
	want := []uinput.Event{
		{Type: evRel, Code: relX, Value: 3}, {Type: evRel, Code: relY, Value: -2}, {Type: evSyn},
		{Type: evRel, Code: wheel, Value: 1}, {Type: evRel, Code: wheelHiRes, Value: 120}, {Type: evSyn},
		{Type: evKey, Code: btnLeft, Value: 1}, {Type: evSyn},
	}
	if got := n.Moves(); !slices.Equal(got, want) {
		t.Errorf("gathered %v, want %v", got, want)
	}
	n = testNode()
	n.translate(rawEvent(evRel, relX, 3), nil)
	if len(n.Moves()) > 0 {
		t.Error("a node that does not carry a pointer gathered its movement")
	}
}

// The request numbers must match the values the C macros in linux/input.h
// expand to.
func TestRequestNumbers(t *testing.T) {
	tests := []struct {
		name      string
		got, want uintptr
	}{
		{"EVIOCGID", reqID, 0x80084502},
		{"EVIOCGRAB", reqGrab, 0x40044590},
		{"EVIOCGNAME(256)", reqName(256), 0x81004506},
		{"EVIOCGPHYS(256)", reqPhys(256), 0x81004507},
		{"EVIOCGUNIQ(256)", reqUniq(256), 0x81004508},
		{"EVIOCGKEY(96)", reqKeyState(96), 0x80604518},
		{"EVIOCGBIT(0, 4)", reqBits(0, 4), 0x80044520},
		{"EVIOCGBIT(EV_KEY, 96)", reqBits(evKey, 96), 0x80604521},
		{"EVIOCGABS(5)", reqAbs(5), 0x80184545},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %#x, want %#x", tt.name, tt.got, tt.want)
		}
	}
}

func TestNormalize(t *testing.T) {
	tests := []struct {
		value int32
		r     axisRange
		want  float64
	}{
		{0, axisRange{0, 255}, 0},
		{255, axisRange{0, 255}, 1},
		{0, axisRange{-32768, 32767}, 32768.0 / 65535},
		{-100, axisRange{-100, 100}, 0},
		{0, axisRange{-100, 100}, 0.5},
		{100, axisRange{-100, 100}, 1},
		{-1, axisRange{-1, 1}, 0}, // a hat
		{0, axisRange{-1, 1}, 0.5},
		{1, axisRange{-1, 1}, 1},
		{500, axisRange{0, 255}, 1}, // clamped
		{-5, axisRange{0, 255}, 0},
		{7, axisRange{0, 0}, 0}, // empty range
		{0, axisRange{-2147483648, 2147483647}, 2147483648.0 / 4294967295},
	}
	for _, tt := range tests {
		if got := normalize(tt.value, tt.r); got != tt.want {
			t.Errorf("normalize(%d, %+v) = %v, want %v", tt.value, tt.r, got, tt.want)
		}
	}
}

func TestHatRange(t *testing.T) {
	tests := []struct {
		r    axisRange
		want bool
	}{
		{axisRange{-1, 1}, true},
		{axisRange{0, 2}, true},
		{axisRange{0, 255}, false},
		{axisRange{-32768, 32767}, false},
		// Wider than an int32 can hold: no hat.
		{axisRange{-2147483648, 2147483647}, false},
		{axisRange{-2, 2147483647}, false},
	}
	for _, tt := range tests {
		if got := tt.r.hat(); got != tt.want {
			t.Errorf("%+v.hat() = %v, want %v", tt.r, got, tt.want)
		}
	}
}

func TestTranslate(t *testing.T) {
	n := testNode()
	feed := func(typ, code uint16, value int32) []control.Event {
		return n.translate(rawEvent(typ, code, value), nil)
	}
	one := func(events []control.Event, code control.Code, value float64) {
		t.Helper()
		if len(events) != 1 || events[0].Code != code || events[0].Value != value {
			t.Errorf("events = %+v, want one event %v = %v", events, code, value)
		}
	}
	none := func(events []control.Event) {
		t.Helper()
		if len(events) != 0 {
			t.Errorf("events = %+v, want none", events)
		}
	}

	one(feed(evKey, 30, 1), control.Key(30), 1)
	none(feed(evKey, 30, 2)) // key repeat
	none(feed(evKey, 30, 1)) // already down
	one(feed(evKey, 30, 0), control.Key(30), 0)
	none(feed(evKey, 30, 0)) // already up
	none(feed(evKey, keyCount, 1))

	one(feed(evAbs, 0, 100), control.Axis(0), 1)
	one(feed(evAbs, 2, 0), control.Axis(2), 0)
	none(feed(evAbs, 9, 5))                              // an axis the device did not declare
	one(feed(evRel, relX, 5), control.Relative(relX), 5) // pointer movement
	one(feed(evRel, relY, -3), control.Relative(relY), -3)
	none(feed(evRel, 8, 1)) // a wheel
	none(feed(evSyn, synReport, 0))
}

// After the kernel reports dropped events, the rest of what was read with
// the news must be discarded, the next packets of that read included: the
// state is read back from the device instead.
func TestTranslateDiscardsAfterDrop(t *testing.T) {
	n := testNode()
	var events []control.Event
	for _, raw := range [][]byte{
		rawEvent(evKey, 29, 1), // before the news: taken
		rawEvent(evSyn, synDropped, 0),
		rawEvent(evKey, 30, 1), // part of the incomplete packet
		rawEvent(evAbs, 0, 100),
		rawEvent(evSyn, synReport, 0),
		// Read together with the news, so older than the state that is
		// read back at the end of the read: its release may be among the
		// events the kernel forgets when it is asked for that state.
		rawEvent(evKey, 31, 1),
	} {
		events = n.translate(raw, events)
	}
	if len(events) != 1 || events[0].Code != control.Key(29) {
		t.Errorf("events = %+v, want only KEY 29", events)
	}
	if !n.dropped {
		t.Error("the node stopped discarding before the end of the read")
	}
	if n.keyDown(31) {
		t.Error("a key from after the dropped events is taken for down")
	}
}

func TestEventTime(t *testing.T) {
	raw := make([]byte, rawEventSize)
	if wordSize == 8 {
		native.PutUint64(raw[0:], 1700000000)
		native.PutUint64(raw[8:], 250000)
	} else {
		native.PutUint32(raw[0:], 1700000000)
		native.PutUint32(raw[4:], 250000)
	}
	if got, want := eventTime(raw), time.Unix(1700000000, 250000000); !got.Equal(want) {
		t.Errorf("eventTime = %v, want %v", got, want)
	}
}

// A controller that has reported nothing has all its axes at 0 for the
// kernel, which for a stick that counts from 0 is one end of its travel:
// that is not taken for where the stick stands. The first report says where
// all of them stand, those at 0 too.
func TestStateBeforeTheFirstReport(t *testing.T) {
	const stickX, stickY, trigger, hat = 0, 1, 2, 0x10
	ranges := map[uint16]axisRange{stickX: {0, 255}, stickY: {0, 255}, trigger: {0, 255}, hat: {-1, 1}}
	open := func(values map[uint16]int32) *Node {
		n := testNode()
		n.ranges = ranges
		for _, a := range []uint16{stickX, stickY, trigger, hat} {
			n.info.Axes = append(n.info.Axes, control.Axis(a))
			n.absValue[a] = values[a]
		}
		return n
	}
	text := func(events []control.Event) string {
		var out []string
		for _, ev := range events {
			out = append(out, fmt.Sprintf("%v=%.2f", ev.Code, ev.Value))
		}
		return strings.Join(out, " ")
	}

	n := open(nil)
	if got, want := text(n.State(nil)), "ABS_HAT0X=0.50"; got != want {
		t.Errorf("before the first report: %q, want %q", got, want)
	}
	var got []control.Event
	for _, raw := range [][]byte{
		rawEvent(evAbs, stickX, 128), rawEvent(evAbs, stickY, 128), rawEvent(evSyn, synReport, 0),
		rawEvent(evAbs, stickX, 130), rawEvent(evSyn, synReport, 0),
	} {
		got = n.translate(raw, got)
	}
	if got, want := text(got), "ABS_X=0.50 ABS_Y=0.50 ABS_Z=0.00 ABS_X=0.51"; got != want {
		t.Errorf("the first two reports: %q, want %q", got, want)
	}

	// One that has reported is where the kernel says, also at an end.
	n = open(map[uint16]int32{stickX: 128, stickY: 0})
	if got, want := text(n.State(nil)), "ABS_X=0.50 ABS_Y=0.00 ABS_Z=0.00 ABS_HAT0X=0.50"; got != want {
		t.Errorf("after a report: %q, want %q", got, want)
	}
	if got := text(n.translate(rawEvent(evSyn, synReport, 0), nil)); got != "" {
		t.Errorf("an empty report said %q", got)
	}
}
