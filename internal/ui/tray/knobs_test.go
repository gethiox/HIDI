package tray

import (
	"slices"
	"testing"

	"github.com/gethiox/HIDI/internal/assets/icon"
	"github.com/gethiox/HIDI/internal/ipc"
)

func TestKnobWatch(t *testing.T) {
	presses := map[string]uint32{}
	snapshot := func(cutoff, x, y int, held ...string) *ipc.Snapshot {
		holds := func(name string) bool { return slices.Contains(held, name) }
		return &ipc.Snapshot{Active: true, Instruments: []ipc.Instrument{{ID: "k", Controllers: []ipc.Controller{
			{Number: 64, Value: 127, Known: true},
			{Number: 74, Value: cutoff, Known: true, Knob: "cutoff", Held: holds("cutoff"), Presses: presses["cutoff"]},
			{Number: 20, Value: x, Known: true, Knob: "pad", Held: holds("pad"), Presses: presses["pad"]},
			{Number: 21, Value: y, Known: true, Knob: "pad", Y: true, Held: holds("pad"), Presses: presses["pad"]},
		}}}}
	}
	var w knobWatch
	if _, how := w.update(snapshot(0, 0, 0)); how != showNone {
		t.Error("a knob shows in the first snapshot")
	}
	// Pressed, not moved yet: shown.
	presses["cutoff"]++
	if m, how := w.update(snapshot(0, 0, 0, "cutoff")); how != showHeld || m.XY {
		t.Errorf("the cutoff pressed: %+v, %v", m, how)
	}
	// Two held, both moved: the last; held still, it stays.
	presses["pad"]++
	if m, how := w.update(snapshot(127, 0, 127, "cutoff", "pad")); how != showHeld || !m.XY || m.At != [2]float64{0, 1} {
		t.Errorf("both moved: %+v, %v", m, how)
	}
	if m, how := w.update(snapshot(127, 0, 127, "cutoff", "pad")); how != showHeld || !m.XY {
		t.Errorf("both held still: %+v, %v", m, how)
	}
	// The pad let go: the cutoff, held still.
	if m, how := w.update(snapshot(127, 0, 120, "cutoff")); how != showHeld || m.XY || m.At[0] != 1 {
		t.Errorf("the pad let go: %+v, %v", m, how)
	}
	// Both let go, gliding back: nothing.
	if m, how := w.update(snapshot(100, 0, 100)); how != showNone {
		t.Errorf("let go, gliding back: %+v, %v", m, how)
	}
	if m, how := w.update(snapshot(0, 0, 90)); how != showNone {
		t.Errorf("gliding back: %+v, %v", m, how)
	}
	// A tap between two snapshots.
	presses["cutoff"]++
	if m, how := w.update(snapshot(64, 0, 90)); how != showTapped || m.XY || m.At[0] != 64.0/127 {
		t.Errorf("tapped: %+v, %v", m, how)
	}
	if _, how := w.update(snapshot(64, 0, 90)); how != showNone {
		t.Error("nothing moved, yet a knob shows")
	}
	// HIDI gone and back: nothing moved.
	w.update(nil)
	presses["cutoff"]++
	if _, how := w.update(snapshot(64, 0, 0)); how != showNone {
		t.Error("a knob shows in the first snapshot after HIDI came back")
	}
	// A pitch bend, held.
	bend := &ipc.Snapshot{Instruments: []ipc.Instrument{{ID: "k", Controllers: []ipc.Controller{{Bend: true, Value: 8191, Known: true, Knob: "bend", Held: true, Presses: 1}}}}}
	if m, how := w.update(bend); how != showHeld || m != (icon.Meter{Bend: [2]bool{true}, At: [2]float64{1}}) {
		t.Errorf("a bend: %+v, %v", m, how)
	}
}
