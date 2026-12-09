package tray

import (
	"time"

	"github.com/gethiox/HIDI/internal/assets/icon"
	"github.com/gethiox/HIDI/internal/ipc"
)

// While a key holds a knob of HIDI's, the middle key of the icon shows the
// knob's value, and the icon is as before as soon as no key does. A knob
// whose key was tapped between two snapshots shows for meterLinger. The
// icon changes at most every meterPace. Variables for the tests.
var (
	meterLinger = 500 * time.Millisecond
	meterPace   = 100 * time.Millisecond
)

// knobID names a knob of one instrument.
type knobID struct{ instrument, knob string }

// knobSeen is what a snapshot says of a knob.
type knobSeen struct {
	meter   icon.Meter
	held    bool
	presses uint32
}

// knobWatch notices the knobs that are held, those that move, and the keys
// that were tapped, from one snapshot to the next.
type knobWatch struct {
	last        map[knobID]knobSeen
	instruments map[string]bool // those of the last snapshot
	shown       knobID          // the held knob the icon shows
}

// knobShow is what the icon is to show of the knobs.
type knobShow int

const (
	showNone   knobShow = iota // no knob is held, nor was tapped
	showHeld                   // a knob that a key holds
	showTapped                 // a knob whose key was tapped
)

// update takes a new snapshot, nil for a HIDI that is not running, and
// returns the knob to show: one that a key holds, the last of them to
// move, as the window lists them; or else one whose key was pressed and
// let go between the two snapshots. A knob that glides back to rest after
// its key was let go is not shown.
func (w *knobWatch) update(s *ipc.Snapshot) (meter icon.Meter, show knobShow) {
	if s == nil {
		*w = knobWatch{}
		return meter, showNone
	}
	now, instruments := map[knobID]knobSeen{}, map[string]bool{}
	var order []knobID
	for _, in := range s.Instruments {
		instruments[in.ID] = true
		for _, c := range in.Controllers {
			if c.Knob == "" {
				continue
			}
			id := knobID{in.ID, c.Knob}
			k, seen := now[id]
			if !seen {
				order = append(order, id)
			}
			i := 0
			if c.Y {
				i, k.meter.XY = 1, true
			}
			k.meter.Bend[i] = c.Bend
			k.meter.At[i] = placeOf(c)
			k.held = k.held || c.Held
			k.presses = max(k.presses, c.Presses)
			now[id] = k
		}
	}
	var tapped, moved knobID
	var anyTapped, anyMoved bool
	for _, id := range order {
		k := now[id]
		before, had := w.last[id]
		if !had && !w.instruments[id.instrument] {
			continue // the instrument is new: nothing changed
		}
		switch {
		case k.held && (!had || before.meter != k.meter || before.presses != k.presses):
			moved, anyMoved = id, true
		case !k.held && k.presses != before.presses:
			tapped, anyTapped = id, true
		}
	}
	switch {
	case anyMoved:
		w.shown = moved
	case now[w.shown].held:
		// The knob shown is held still.
	default:
		w.shown = knobID{}
		for _, id := range order {
			if now[id].held {
				w.shown = id
			}
		}
	}
	switch {
	case now[w.shown].held:
		meter, show = now[w.shown].meter, showHeld
	case anyTapped:
		meter, show = now[tapped].meter, showTapped
	}
	w.last, w.instruments = now, instruments
	return meter, show
}

// placeOf is where a knob's controller stands, from 0 to 1, as the
// snapshot says also before it sent anything.
func placeOf(c ipc.Controller) float64 {
	if c.Bend {
		return (float64(c.Value) + 8192) / 16383
	}
	return float64(c.Value) / 127
}
