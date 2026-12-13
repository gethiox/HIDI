package tray

import (
	"slices"
	"testing"

	"github.com/gethiox/HIDI/internal/assets/icon"
	"github.com/gethiox/HIDI/internal/ipc"
)

func TestKnobWatch(t *testing.T) {
	// Knobs of one value a to e, at 0 to 4, and the XY pads p and q.
	snapshot := func(held ...string) *ipc.Snapshot {
		in := ipc.Instrument{ID: "k", Controllers: []ipc.Controller{{Number: 64, Value: 127, Known: true}}}
		for i, name := range []string{"a", "b", "c", "d", "e"} {
			in.Controllers = append(in.Controllers, ipc.Controller{Number: 20 + i, Value: i, Known: true, Knob: name, Held: slices.Contains(held, name)})
		}
		for i, name := range []string{"p", "q"} {
			h := slices.Contains(held, name)
			in.Controllers = append(in.Controllers,
				ipc.Controller{Number: 30 + 2*i, Value: 127 - 27*i, Known: true, Knob: name, Held: h},
				ipc.Controller{Number: 31 + 2*i, Value: 0, Known: true, Knob: name, Y: true, Held: h})
		}
		return &ipc.Snapshot{Active: true, Instruments: []ipc.Instrument{in}}
	}
	at := func(v int) icon.Level { return icon.Level{On: true, At: float64(v) / 127} }
	keys := func(m icon.Meter) (out [3]float64) {
		for i, l := range m.Keys {
			out[i] = -1
			if l.On {
				out[i] = l.At * 127
			}
		}
		return out
	}
	var w knobWatch
	if m := w.update(snapshot()); m.Shows() {
		t.Errorf("nothing held, yet %+v", m)
	}
	if m := w.update(snapshot("b")); m.Keys != [3]icon.Level{at(1)} || m.X.On {
		t.Errorf("b held: %+v", m)
	}
	// The next ones on the next keys; a fourth is not shown.
	w.update(snapshot("b", "d"))
	w.update(snapshot("b", "d", "a"))
	if m := w.update(snapshot("b", "d", "a", "e")); keys(m) != [3]float64{1, 3, 0} {
		t.Errorf("four held: %v", keys(m))
	}
	// d let go: its key goes to e, the others stay where they are.
	if m := w.update(snapshot("b", "a", "e")); keys(m) != [3]float64{1, 4, 0} {
		t.Errorf("d let go: %v", keys(m))
	}
	// The first pad on the black keys, X and Y; the second is not shown.
	w.update(snapshot("b", "a", "e", "q"))
	m := w.update(snapshot("b", "a", "e", "q", "p"))
	if m.X != (icon.Level{On: true, At: 100.0 / 127}) || m.Y != (icon.Level{On: true}) || keys(m) != [3]float64{1, 4, 0} {
		t.Errorf("pads held: %+v", m)
	}
	// All let go: nothing shows, whatever the knobs do then.
	if m := w.update(snapshot()); m.Shows() {
		t.Errorf("all let go: %+v", m)
	}
	// Held again, from the first key.
	if m := w.update(snapshot("c")); keys(m) != [3]float64{2, -1, -1} {
		t.Errorf("c held: %v", keys(m))
	}
	// HIDI gone: nothing.
	if m := w.update(nil); m.Shows() {
		t.Errorf("HIDI gone: %+v", m)
	}
	// A pitch bend, held.
	bend := &ipc.Snapshot{Instruments: []ipc.Instrument{{ID: "k", Controllers: []ipc.Controller{{Bend: true, Value: 8191, Known: true, Knob: "bend", Held: true}}}}}
	if m := w.update(bend); m.Keys[0] != (icon.Level{On: true, Bend: true, At: 1}) {
		t.Errorf("a bend: %+v", m)
	}
}
