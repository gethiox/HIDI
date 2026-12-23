package tray

import (
	"time"

	"github.com/gethiox/HIDI/internal/assets/icon"
	"github.com/gethiox/HIDI/internal/ipc"
)

// While keys hold knobs of HIDI's, the icon shows their values over its
// keys (see [icon.Meter]), and it is as before as soon as no key holds
// one. The icon changes at most every meterPace. A variable for the tests.
var meterPace = 100 * time.Millisecond

// knobID names a knob of one instrument, the instrument by its MIDI device:
// two devices of one model may share an ID.
type knobID struct{ instrument, knob string }

// knobSeen is what a snapshot says of a knob.
type knobSeen struct {
	xy   bool
	x, y icon.Level
	held bool
}

// knobWatch gives the knobs that keys hold the bars of the icon: up to
// three knobs of one value the white keys, from the left, and one XY knob
// the black keys. A knob keeps its bar while it is held; a bar that is let
// go of goes to the knob that was held first of those without one, and
// the others are not shown.
type knobWatch struct {
	keys [3]knobID
	xy   knobID
	// since orders the knobs held, by when they were first seen held.
	since map[knobID]uint64
	next  uint64
}

// update takes a new snapshot, nil for a HIDI that is not running, and
// returns what the icon is to show of the knobs.
func (w *knobWatch) update(s *ipc.Snapshot) (meter icon.Meter) {
	if s == nil {
		*w = knobWatch{}
		return meter
	}
	now := map[knobID]knobSeen{}
	var order []knobID
	for _, in := range s.Instruments {
		for _, c := range in.Controllers {
			if c.Knob == "" {
				continue
			}
			id := knobID{in.MIDIName, c.Knob}
			k, seen := now[id]
			if !seen {
				order = append(order, id)
			}
			l := icon.Level{On: true, Bend: c.Bend, At: placeOf(c)}
			if c.Y {
				k.xy, k.y = true, l
			} else {
				k.x = l
			}
			k.held = k.held || c.Held
			now[id] = k
		}
	}
	// The knobs no longer held give up their bars; those newly held
	// queue for one.
	since := map[knobID]uint64{}
	for _, id := range order {
		if !now[id].held {
			continue
		}
		at, was := w.since[id]
		if !was {
			at = w.next
			w.next++
		}
		since[id] = at
	}
	w.since = since
	for i, id := range w.keys {
		if _, held := since[id]; !held {
			w.keys[i] = knobID{}
		}
	}
	if _, held := since[w.xy]; !held {
		w.xy = knobID{}
	}
	for {
		var first knobID
		found := false
		for id, at := range since {
			if w.has(id) || (now[id].xy && w.xy != (knobID{})) || (!now[id].xy && w.full()) {
				continue
			}
			if !found || at < since[first] {
				first, found = id, true
			}
		}
		if !found {
			break
		}
		if now[first].xy {
			w.xy = first
			continue
		}
		for i := range w.keys {
			if w.keys[i] == (knobID{}) {
				w.keys[i] = first
				break
			}
		}
	}
	for i, id := range w.keys {
		if id != (knobID{}) {
			meter.Keys[i] = now[id].x
		}
	}
	if w.xy != (knobID{}) {
		meter.X, meter.Y = now[w.xy].x, now[w.xy].y
	}
	return meter
}

// has reports whether a knob has a bar.
func (w *knobWatch) has(id knobID) bool {
	return id == w.xy || id == w.keys[0] || id == w.keys[1] || id == w.keys[2]
}

// full reports whether every white key has a bar.
func (w *knobWatch) full() bool {
	return w.keys[0] != (knobID{}) && w.keys[1] != (knobID{}) && w.keys[2] != (knobID{})
}

// placeOf is where a knob's controller stands, from 0 to 1, as the
// snapshot says also before it sent anything.
func placeOf(c ipc.Controller) float64 {
	if c.Bend {
		return (float64(c.Value) + 8192) / 16383
	}
	return float64(c.Value) / 127
}

// KnobWatch gives the knobs that keys hold the bars of the icon, as the
// icon in the tray shows them, for HIDI's window to show them on its own
// icon. The zero value is ready to use.
type KnobWatch struct{ w knobWatch }

// Update takes a snapshot, nil for a HIDI that is not running, and
// returns what the icon is to show of the knobs: nothing while HIDI is
// off. It may be called again with the same snapshot.
func (k *KnobWatch) Update(s *ipc.Snapshot) icon.Meter {
	m := k.w.update(s)
	if s == nil || !s.Active {
		return icon.Meter{}
	}
	return m
}
