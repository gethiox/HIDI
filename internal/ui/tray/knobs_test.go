package tray

import (
	"testing"

	"github.com/gethiox/HIDI/internal/assets/icon"
	"github.com/gethiox/HIDI/internal/ipc"
)

func TestKnobWatch(t *testing.T) {
	snapshot := func(cutoff, x, y int, known bool) *ipc.Snapshot {
		return &ipc.Snapshot{Active: true, Instruments: []ipc.Instrument{{ID: "k", Controllers: []ipc.Controller{
			{Number: 64, Value: 127, Known: true},
			{Number: 74, Value: cutoff, Known: known, Knob: "cutoff"},
			{Number: 20, Value: x, Known: known, Knob: "pad"},
			{Number: 21, Value: y, Known: known, Knob: "pad", Y: true},
		}}}}
	}
	var w knobWatch
	if _, ok := w.update(snapshot(0, 0, 0, false)); ok {
		t.Error("a knob moved in the first snapshot")
	}
	if _, ok := w.update(snapshot(0, 0, 0, false)); ok {
		t.Error("a knob moved in a snapshot like the last")
	}
	// Knobs that send for the first time move; of two, the last.
	if m, ok := w.update(snapshot(127, 0, 127, true)); !ok || !m.XY || m.At != [2]float64{0, 1} {
		t.Errorf("first sent: %+v, %v", m, ok)
	}
	if m, ok := w.update(snapshot(0, 0, 127, true)); !ok || m.XY || m.At[0] != 0 {
		t.Errorf("the cutoff turned down: %+v, %v", m, ok)
	}
	if _, ok := w.update(snapshot(0, 0, 127, true)); ok {
		t.Error("nothing moved, yet a knob did")
	}
	// HIDI gone and back: nothing moved.
	w.update(nil)
	if _, ok := w.update(snapshot(64, 0, 0, true)); ok {
		t.Error("a knob moved in the first snapshot after HIDI came back")
	}
	// A pitch bend.
	bend := &ipc.Snapshot{Instruments: []ipc.Instrument{{ID: "k", Controllers: []ipc.Controller{{Bend: true, Value: 8191, Known: true, Knob: "bend"}}}}}
	if m, ok := w.update(bend); !ok || m != (icon.Meter{Bend: [2]bool{true}, At: [2]float64{1}}) {
		t.Errorf("a bend: %+v, %v", m, ok)
	}
}
