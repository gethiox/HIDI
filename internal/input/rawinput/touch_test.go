package rawinput

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/control"
)

func TestTouchFollower(t *testing.T) {
	var f touchFollower
	t0 := time.Now()
	step := func(at time.Duration, want string, contacts ...contact) {
		t.Helper()
		var got []string
		for _, ev := range f.read(contacts, t0.Add(at), nil) {
			got = append(got, fmt.Sprintf("%v=%g", ev.Code, ev.Value))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("at %v: got %q, want %q", at, s, want)
		}
	}
	x, y, touch := control.Axis(0).String(), control.Axis(1).String(), control.Key(btnTouch).String()
	// A finger goes down and moves; a second finger is not followed.
	step(0, touch+"=1 "+x+"=0.25 "+y+"=0.5", contact{id: 3, tip: true, at: [2]float64{0.25, 0.5}})
	step(10*time.Millisecond, x+"=0.5 "+y+"=0.5",
		contact{id: 4, tip: true, at: [2]float64{0.9, 0.9}}, contact{id: 3, tip: true, at: [2]float64{0.5, 0.5}})
	// The second goes on alone once the first is lifted.
	step(20*time.Millisecond, touch+"=0 "+touch+"=1 "+x+"=0.9 "+y+"=0.9",
		contact{id: 3}, contact{id: 4, tip: true, at: [2]float64{0.9, 0.9}})
	step(30*time.Millisecond, touch+"=0", contact{id: 4})
	step(40*time.Millisecond, "")
	// A finger whose lift went missing gives way after a while.
	step(50*time.Millisecond, touch+"=1 "+x+"=0 "+y+"=0", contact{id: 1, tip: true})
	step(60*time.Millisecond, "", contact{id: 2, tip: true, at: [2]float64{1, 1}})
	step(400*time.Millisecond, touch+"=1 "+x+"=1 "+y+"=1", contact{id: 2, tip: true, at: [2]float64{1, 1}})
}

func TestTouchFrame(t *testing.T) {
	var f touchFollower
	// Three fingers in reports of two collections: two, then one.
	if n := f.frame(3, 2); n != 2 {
		t.Errorf("first report: %d", n)
	}
	if n := f.frame(0, 2); n != 1 {
		t.Errorf("second report: %d", n)
	}
	if n := f.frame(0, 2); n != 0 {
		t.Errorf("a report beyond the frame: %d", n)
	}
	if n := f.frame(1, 5); n != 1 {
		t.Errorf("a report of all its fingers: %d", n)
	}
}

// A value of a range that goes below zero is read with its sign.
func TestSignedValue(t *testing.T) {
	for _, tt := range []struct {
		v    uint32
		min  int32
		bits uint16
		want int64
	}{
		{0xFFF, -2048, 12, -1},
		{0x800, -2048, 12, -2048},
		{0x7FF, -2048, 12, 2047},
		{0xFFF, 0, 12, 4095}, // a range from 0 has no sign
		{5, -10, 0, 5},
	} {
		if got := signed(tt.v, tt.min, tt.bits); got != tt.want {
			t.Errorf("signed(%#x, %d, %d) = %d, want %d", tt.v, tt.min, tt.bits, got, tt.want)
		}
	}
}
