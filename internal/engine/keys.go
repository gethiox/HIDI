package engine

import (
	"cmp"
	"slices"

	"github.com/gethiox/HIDI/internal/control"
)

// KeyRole is what a key of the main part of the device does when it is
// pressed alone, without modifiers.
type KeyRole struct {
	Code   control.Code
	Action Action
}

// Keys returns what every bound key does in the layout that is selected,
// ordered by code, and which of the profile's layouts that is. It is for
// showing the instrument, on the keyboard's own lights for one.
func (e *Engine) Keys() (keys []KeyRole, layout, layouts int) {
	for code, b := range e.alone {
		// A key that is to do nothing has no part to show.
		if _, none := b.Action.(Nothing); !none {
			keys = append(keys, KeyRole{Code: code, Action: b.Action})
		}
	}
	slices.SortFunc(keys, func(a, b KeyRole) int { return cmp.Compare(a.Code.Num, b.Code.Num) })
	return keys, e.layout, len(e.profile.Layouts)
}

// Passed returns the keys the selected layout leaves to the rest of the
// system (see [Passthrough]), ordered by code.
func (e *Engine) Passed() []control.Code {
	var out []control.Code
	for code, b := range e.alone {
		if _, passed := b.Action.(Passthrough); passed {
			out = append(out, code)
		}
	}
	slices.SortFunc(out, func(a, b control.Code) int { return cmp.Compare(a.Num, b.Num) })
	return out
}

// MouseButtons returns the buttons of a mouse the selected layout gives
// something to do, or to do nothing, ordered by code: those that are not
// for the rest of the system.
func (e *Engine) MouseButtons() []control.Code {
	const first, last = 0x110, 0x11f // BTN_LEFT and up
	var out []control.Code
	for code, b := range e.alone {
		if _, passed := b.Action.(Passthrough); !passed && code.Num >= first && code.Num <= last {
			out = append(out, code)
		}
	}
	slices.SortFunc(out, func(a, b control.Code) int { return cmp.Compare(a.Num, b.Num) })
	return out
}

// alone yields every key of the main part that the selected layout binds,
// with the binding a press of it alone gets, in no particular order. The
// layout's own bindings come first in the index, so that is the first
// binding without modifiers.
func (e *Engine) alone(yield func(control.Code, *Binding) bool) {
	for key, bindings := range e.index[e.layout] {
		if key.part != "" || key.code.Kind != control.KindKey {
			continue
		}
		for _, b := range bindings {
			if len(b.Source.Modifiers) == 0 && b.Source.Range == RangeWhole {
				if !yield(key.code, b) {
					return
				}
				break
			}
		}
	}
}

// Sent is something the selected layout sends by the position of a
// control: a controller, or the pitch bend.
type Sent struct {
	// Source, Part and Range say which control drives it, and which
	// part of its travel.
	Source control.Code
	Part   string
	Range  Range
	// PitchBend says that it is the pitch bend; otherwise Controller is
	// the number of the controller. Channel is the channel it goes out
	// on now, from 0.
	PitchBend  bool
	Controller uint8
	Channel    uint8
	// Value is what was last sent, if Known, over the full range a
	// [midi.Message] carries: [midi.To7] or [midi.To14] reduce it to
	// what went out. Nothing was sent yet otherwise.
	Value uint32
	Known bool
	// Knob is the name of the knob that sends it, for one that a knob
	// sends rather than a control; Source is then none, and Value where
	// the knob stands also while nothing was sent. Y says that it is the
	// second value of an XY knob. Held says that a key holds the knob.
	Knob string
	Y    bool
	Held bool
	// Label is what the user calls the knob, or what an axis sends, if
	// anything.
	Label string
}

// Controllers returns what the selected layout sends by the position of
// controls, on the channel that is selected: each controller and the
// pitch bend once, in the order of the controls that drive them, axes
// before keys, with the value last sent.
func (e *Engine) Controllers() []Sent {
	var out []Sent
	seen := map[target]bool{}
	for key, bindings := range e.index[e.layout] {
		for _, b := range bindings {
			if t, ok := e.targetOf(b.Action); ok {
				s := e.sent(t, key, b.Source.Range)
				s.Label = b.Label
				out = append(out, s)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Sent) int {
		return cmp.Or(
			-cmp.Compare(a.Source.Kind, b.Source.Kind), // axes before keys
			cmp.Compare(a.Part, b.Part),
			cmp.Compare(a.Source.Num, b.Source.Num),
			cmp.Compare(a.Range, b.Range),
			cmp.Compare(a.Controller, b.Controller),
		)
	})
	// The knobs come after the controls, in the order of the profile;
	// those that send their turns have no value to show.
	var knobs []Sent
	for _, k := range e.knobsShown {
		for i := range k.axes() {
			if k.endless(i) {
				continue
			}
			t := e.knobTarget(k.axis(i))
			s := e.sent(t, controlKey{}, RangeWhole)
			s.Knob, s.Label, s.Y, s.Held = k.def.Name, k.def.Label, i == 1, k.holders > 0
			if !s.Known {
				// Nothing was sent: the knob is where it starts.
				s.Value = placeValue(k.axis(i), k.pos[i])
			}
			knobs = append(knobs, s)
		}
	}
	// Two controls may drive one target, the halves of a stick that bend
	// the pitch up and down for one: it is listed once, by the first, and
	// by the first name one of them has. A knob is listed as itself, also
	// where a control sends what it does.
	for _, s := range knobs {
		seen[target{pitchBend: s.PitchBend, channel: s.Channel, controller: s.Controller}] = true
	}
	kept := out[:0]
	at := map[target]int{} // where in kept
	for _, s := range out {
		t := target{pitchBend: s.PitchBend, channel: s.Channel, controller: s.Controller}
		if i, there := at[t]; there && kept[i].Label == "" {
			kept[i].Label = s.Label
		}
		if !seen[t] {
			seen[t], at[t] = true, len(kept)
			kept = append(kept, s)
		}
	}
	return append(kept, knobs...)
}

// Held reports whether a control, or one half of an axis, counts as
// pressed right now for what it is bound to: a key that is down, and an
// axis that has passed its trigger point by what the hysteresis asks and
// has not come back behind it. It is the state notes and commands go by.
func (e *Engine) Held(code control.Code, part string, rng Range) bool {
	st := e.states[sourceKey{control: controlKey{part, code}, rng: rng}]
	return st != nil && st.pressed
}

// HeldWith is Held for the binding with these modifiers: a key pressed as
// part of a combination counts for the combination, and not for the key
// alone, nor the other way round.
func (e *Engine) HeldWith(code control.Code, part string, rng Range, modifiers []control.Code) bool {
	st := e.states[sourceKey{control: controlKey{part, code}, rng: rng}]
	if st == nil || !st.pressed || st.latched == nil || len(st.latched.Source.Modifiers) != len(modifiers) {
		return false
	}
	for _, m := range modifiers {
		if !slices.Contains(st.latched.Source.Modifiers, m) {
			return false
		}
	}
	return true
}

// Sends returns what a control, or one half of an axis, sends by its
// position in the layout that is selected, with the value last sent:
// the controller or the pitch bend of the binding that applies to it
// now. It reports false for a control that sends nothing of the kind.
func (e *Engine) Sends(code control.Code, part string, rng Range) (Sent, bool) {
	key := controlKey{part, code}
	b := e.resolve(sourceKey{control: key, rng: rng})
	if b == nil {
		return Sent{}, false
	}
	t, ok := e.targetOf(b.Action)
	if !ok {
		return Sent{}, false
	}
	return e.sent(t, key, rng), true
}

// sent describes what a control drives, with the value last sent there.
func (e *Engine) sent(t target, key controlKey, rng Range) Sent {
	s := Sent{Source: key.code, Part: key.part, Range: rng, PitchBend: t.pitchBend, Controller: t.controller, Channel: t.channel}
	if ts := e.targets[t]; ts != nil {
		s.Value, s.Known = ts.value, true
	}
	return s
}

// Neutral is where an axis rests, as the layout that is selected reads
// it.
type Neutral struct {
	Code control.Code
	Part string
	// At is the place, from 0 to 1.
	At float64
}

// neutral says where the bindings of a control take it to rest: in the
// middle where one of them reads a half of it, or the whole and says that
// it rests there; otherwise at its lower end, or at its upper end where
// it is read reversed. It reports false where nothing reads the control.
func neutral(bindings []*Binding) (float64, bool) {
	at, bound := 0.0, false
	for _, b := range bindings {
		s := &b.Source
		switch {
		case s.Range != RangeWhole || s.Centered:
			return 0.5, true
		case s.Invert:
			at = 1
		}
		bound = true
	}
	return at, bound
}

// deadRange returns the part of an axis's travel, from 0 to 1, that the
// dead zone of a source reads as rest: around the middle for an axis that
// rests there, at its rest end for one that does not, and next to the
// middle on its own side for a half. It reports false for a source
// without a dead zone. It says in positions what shape does with values.
func deadRange(s *Source) (lo, hi float64, ok bool) {
	z := s.Deadzone
	if z <= 0 {
		return 0, 0, false
	}
	switch {
	case s.Range == RangeWhole && s.Centered:
		return 0.5 - z/2, 0.5 + z/2, true
	case s.Range == RangeWhole && s.Invert:
		return 1 - z, 1, true
	case s.Range == RangeWhole:
		return 0, z, true
	}
	if up := s.Range == RangeUpper; up != s.Invert {
		return 0.5, 0.5 + z/2, true
	}
	return 0.5 - z/2, 0.5, true
}

// Deadzones returns the parts of an axis's travel, from 0 to 1, that the
// selected layout reads as rest by their dead zones, in order and with
// those that touch made one.
func (e *Engine) Deadzones(code control.Code, part string) [][2]float64 {
	var out [][2]float64
	for _, b := range e.index[e.layout][controlKey{part, code}] {
		if lo, hi, ok := deadRange(&b.Source); ok {
			out = append(out, [2]float64{lo, hi})
		}
	}
	slices.SortFunc(out, func(a, b [2]float64) int { return cmp.Compare(a[0], b[0]) })
	merged := out[:0]
	for _, r := range out {
		if n := len(merged); n > 0 && r[0] <= merged[n-1][1] {
			merged[n-1][1] = max(merged[n-1][1], r[1])
			continue
		}
		merged = append(merged, r)
	}
	return merged
}

// Neutral returns where an axis rests as the selected layout reads it,
// and false for one that nothing reads.
func (e *Engine) Neutral(code control.Code, part string) (float64, bool) {
	return neutral(e.index[e.layout][controlKey{part, code}])
}

// Neutrals returns where every axis rests that the selected layout reads,
// ordered by part and code.
func (e *Engine) Neutrals() []Neutral {
	var out []Neutral
	for key, bindings := range e.index[e.layout] {
		if key.code.Kind != control.KindAxis {
			continue
		}
		if at, ok := neutral(bindings); ok {
			out = append(out, Neutral{Code: key.code, Part: key.part, At: at})
		}
	}
	slices.SortFunc(out, func(a, b Neutral) int {
		return cmp.Or(cmp.Compare(a.Part, b.Part), cmp.Compare(a.Code.Num, b.Code.Num))
	})
	return out
}
