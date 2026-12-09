package tray

import (
	"time"

	"github.com/gethiox/HIDI/internal/assets/icon"
	"github.com/gethiox/HIDI/internal/ipc"
)

// While a knob of HIDI's moves, the middle key of the icon shows its value,
// and for meterHold after its last move; then the icon is as before. The
// icon changes at most every meterPace. Variables for the tests.
var (
	meterHold = 2 * time.Second
	meterPace = 100 * time.Millisecond
)

// knobID names a knob of one instrument.
type knobID struct{ instrument, knob string }

// knobWatch notices the knobs that move, from one snapshot to the next.
type knobWatch struct {
	last        map[knobID]icon.Meter
	instruments map[string]bool // those of the last snapshot
}

// update takes a new snapshot, nil for a HIDI that is not running, and
// returns a knob that moved since the last one, if one did: the last of
// them, as the window lists them.
func (w *knobWatch) update(s *ipc.Snapshot) (moved icon.Meter, ok bool) {
	if s == nil {
		*w = knobWatch{}
		return moved, false
	}
	now, instruments := map[knobID]icon.Meter{}, map[string]bool{}
	known := map[knobID]bool{}
	for _, in := range s.Instruments {
		instruments[in.ID] = true
		for _, c := range in.Controllers {
			if c.Knob == "" {
				continue
			}
			id := knobID{in.ID, c.Knob}
			m := now[id]
			i := 0
			if c.Y {
				i, m.XY = 1, true
			}
			m.Bend[i] = c.Bend
			m.At[i] = placeOf(c)
			now[id] = m
			known[id] = known[id] || c.Known
		}
	}
	for _, in := range s.Instruments {
		for _, c := range in.Controllers {
			id := knobID{in.ID, c.Knob}
			if c.Knob == "" || c.Y || !known[id] {
				continue
			}
			before, had := w.last[id]
			if had && before != now[id] || !had && w.instruments[in.ID] {
				moved, ok = now[id], true
			}
		}
	}
	for id := range now {
		if !known[id] {
			delete(now, id) // a knob that sent nothing yet has not moved
		}
	}
	w.last, w.instruments = now, instruments
	return moved, ok
}

// placeOf is where a controller stands, from 0 to 1; one that sent
// nothing yet is at rest.
func placeOf(c ipc.Controller) float64 {
	switch {
	case c.Bend && !c.Known:
		return 0.5
	case c.Bend:
		return (float64(c.Value) + 8192) / 16383
	case !c.Known:
		return 0
	}
	return float64(c.Value) / 127
}
