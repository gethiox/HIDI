package engine

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/midi"
)

// point is where a momentary action of the source triggers: half of the
// way, or the source's own threshold.
func (s *Source) point() float64 {
	if s.Threshold > 0 && s.Code.Kind != control.KindKey {
		return s.Threshold
	}
	return pressThreshold
}

// DefaultHysteresis is the hysteresis of an axis that acts as a button,
// unless it is set: two hundredths of its travel.
const DefaultHysteresis = 0.02

// thresholds returns where a momentary action of a source begins and where
// it ends. A key is down or not. An axis has to pass its trigger point by
// half the hysteresis to count as pressed, and to come back behind it by
// as much to count as let go, so that an axis that rests near the point,
// or trembles there, does not trigger over and over. Neither end leaves
// the travel of the axis: with the usual point at half of the way, a
// hysteresis of the whole travel means pressed at the far end and let go
// at rest.
func (e *Engine) thresholds(s *Source) (press, release float64) {
	if s.Code.Kind == control.KindKey {
		return pressThreshold, releaseThreshold
	}
	at := s.point()
	return min(at+e.hysteresis/2, 1), max(at-e.hysteresis/2, 0)
}

// SetHysteresis sets the hysteresis of axes that act as buttons, as a part
// of their travel from 0 to 1: see [DefaultHysteresis]. What is held
// stays held until it is let go by the new measure.
func (e *Engine) SetHysteresis(h float64) {
	if !(h >= 0 && h <= 1) {
		h = DefaultHysteresis
	}
	e.hysteresis = h
}

// A key triggers its momentary action when it rises to pressThreshold and
// ends it when it falls below releaseThreshold. A key reports only 0 and 1;
// an axis acting as a button goes by its trigger point and the hysteresis
// instead (see thresholds).
const (
	pressThreshold   = 0.5
	releaseThreshold = 0.45
)

// controlKey identifies a control on the device.
type controlKey struct {
	part string
	code control.Code
}

// sourceKey identifies one range of a control. Each has its own state, so the
// two halves of a stick axis can be bound independently.
type sourceKey struct {
	control controlKey
	rng     Range
}

// target is something a position-following action drives: one controller on
// one channel, or the pitch bend of one channel.
type target struct {
	pitchBend  bool
	channel    uint8
	controller uint8
}

// targetState is the last value sent to a target and the value it rests at.
type targetState struct {
	value, rest uint32
	// A target that glides follows to as a critically damped spring
	// does, from where it was at since, off by off and moving at speed,
	// in units of the value per second. It is there at end: see
	// [glideSettle].
	gliding    bool
	to         uint32
	since, end time.Time
	off, speed float64
	omega      float64
	// latched says that a latching key switched the controller on.
	latched bool
	// owner is the source that last moved the target away from rest, nil
	// while it rests. Two sources may drive one target, the two halves
	// of an axis that bend the pitch up and down for one; the one that
	// rests must not put the target back while the other holds it.
	owner *sourceState
}

// noteRef is a note the engine turned on.
type noteRef struct {
	channel uint8
	note    midi.Note
}

// sourceState remembers what a source is currently doing, so that it can be
// undone no matter how the instrument state changed in the meantime.
type sourceState struct {
	// pressed and latched describe a momentary action in progress: latched
	// is the binding that was resolved when the source was pressed.
	pressed bool
	latched *Binding
	// notes are the notes the press turned on.
	notes []noteRef
	// leftRest is when the source last left its rest position, for
	// measuring how fast it is pressed; zero while it rests.
	leftRest time.Time
	// travel is how long the press took from there to the trigger point,
	// zero if that was not seen.
	travel time.Duration
	// dropped says, of a key that grips a knob for the pointer, that the
	// pointer was given back while the key stayed down: it holds nothing
	// until it is pressed again.
	dropped bool

	// driving reports that the source last drove target with a
	// position-following action. centering records whether the source
	// returns to rest on its own.
	driving   bool
	target    target
	centering bool

	// key is the source this state is of.
	key sourceKey
	// lastV is where the control last stood, as the device reported it,
	// from 0 to 1. What was acted on may differ while the instrument is
	// learning: held says that it was where the source stood before.
	lastV float64
	held  bool
	// baseV is where the control stood when learning began, or when it
	// first reported after that, as the device reported it; hasBase
	// says that there is one. fresh says that the source has not acted
	// since it first reported during learning, or since the instrument
	// was silenced.
	baseV          float64
	hasBase, fresh bool
	// actedBy and actedOn are the binding the source last acted under
	// and the channel it did so on. Held back while learning, a
	// source only does again what it did under them.
	actedBy *Binding
	actedOn uint8
}

// State is a snapshot of an instrument, for display. It is comparable, so a
// caller can detect changes by comparing snapshots.
type State struct {
	// Octave and Transpose are the current note shifts.
	Octave, Transpose int
	// Channel is the current MIDI channel, 0-15.
	Channel uint8
	// Velocity is the current note velocity, 1-127.
	Velocity uint8
	// Layout is the name of the selected layout.
	Layout string
	// Sounding is the number of notes currently on.
	Sounding int
	// Chord is the remembered chord as its intervals in semitones above
	// the note played, such as "+4 +7", or empty when there is none.
	Chord string
	// Learning reports that the instrument is in learning mode: axes
	// stand still until they are moved far.
	Learning bool
	// Notes has a bit set for every note number that is on, on whatever
	// channel: bit n%64 of element n/64 for note n.
	Notes [2]uint64
}

// NoteNumbers lists the notes that are on, lowest first.
func (s State) NoteNumbers() []int {
	notes := []int{}
	for n := range 128 {
		if s.Notes[n/64]&(1<<(n%64)) != 0 {
			notes = append(notes, n)
		}
	}
	return notes
}

// Engine is one instrument. Create it with [New].
type Engine struct {
	profile Profile
	// index holds, for each layout, the bindings that apply to each control:
	// the layout's own bindings first, then the global ones.
	index []map[controlKey][]*Binding

	octave, transpose int
	channel           uint8
	layout            int
	// velocityAt is the place of the velocity on its ladder, and
	// velocityStep the distance between two places; see velocity.go.
	velocityAt, velocityStep int
	defaultLayout            int

	// states and stateOrder hold the per-source state. The slice gives
	// iteration a stable order so that output is deterministic.
	states     map[sourceKey]*sourceState
	stateOrder []*sourceState
	// targets and targetOrder do the same for everything that was driven.
	targets     map[target]*targetState
	targetOrder []target

	// down is the set of keys currently held, for modifier matching.
	down map[control.Code]bool
	// held counts the sources currently pressing each command.
	held [commandCount]uint8
	// sounding counts the sources holding each note.
	sounding      [16][128]uint8
	soundingNotes int
	// pitches counts, for each note number, the channels it is on.
	pitches  [128]uint8
	noteBits [2]uint64
	// chord holds the intervals of the remembered chord, lowest first, and
	// chordText the same for display.
	chord     []int
	chordText string
	// now is the time of the event being handled.
	now time.Time
	// usedChannels has a bit set for every channel a note was sent on.
	usedChannels uint16
	// learning says that the instrument is in learning mode, and
	// learnThreshold how far an axis has to move to get through then, as
	// a part of its whole range. learnAsked says that the learn command
	// was pressed and nobody has asked about it yet.
	learning       bool
	learnThreshold float64
	learnAsked     bool
	// hysteresis is described at [Engine.SetHysteresis].
	hysteresis float64
	// fine is described at [Engine.SetFineValues].
	fine bool

	// knobs holds the knobs of the profile by name, knobOrder in the
	// order of their names and knobsShown in that of the profile. What is
	// sent goes by knobOrder, and knobsShown is for display alone: the
	// order the user gives the knobs never changes what is played. knobAt
	// is when their movement was last moved on, and pace how fast keys
	// move them.
	knobs                 map[string]*knobState
	knobOrder, knobsShown []*knobState
	knobAt                time.Time
	pace                  Pace
	// holds counts the presses and releases of knobs' keys, for
	// [Engine.KnobHolds].
	holds uint64
	// gliding counts the targets that glide.
	gliding int
}

// DefaultLearnThreshold is how far an axis has to be moved to get through
// in learning mode, unless it is set: half of its way (see
// [Engine.learnGate]).
const DefaultLearnThreshold = 0.5

// MaxLearnThreshold is the most the threshold is.
const MaxLearnThreshold = 0.75

// SetLearning turns learning mode on or off and sets how far an axis has
// to move in it, as a part of its way from 0 to 1: see [Engine.learnGate].
// A threshold that is not above 0 and at most 1 means
// [DefaultLearnThreshold], and one above [MaxLearnThreshold] is taken as
// [MaxLearnThreshold].
//
// Learning mode is for teaching a program which controller or note to
// listen to. Such a program takes the first one it hears, and an axis
// that trembles by one step, or a stick that is brushed, must not be that
// one. So when the mode begins, every axis is taken to stand where it
// stands, and everything it does stays exactly there until it has moved
// by the threshold: the controller or pitch bend it drives, and the note,
// program change or command it triggers as a button. From then on it acts
// on where it is. When it comes back within the threshold it acts on the
// place it stood at again, and stands still there. An axis that first
// reports during the mode stands where it says it is, and that first word
// does nothing. Keys are not held back.
//
// When the mode ends, every axis that was held back acts on where it
// really is.
func (e *Engine) SetLearning(on bool, threshold float64, out []midi.Message) []midi.Message {
	if !(threshold > 0 && threshold <= 1) {
		threshold = DefaultLearnThreshold
	}
	// Three quarters at the most: a stick that stood near its middle
	// gets that far either way, and all of the way not quite.
	e.learnThreshold = min(threshold, MaxLearnThreshold)
	if on == e.learning {
		return out
	}
	e.learning = on
	if on {
		for _, st := range e.stateOrder {
			// A source that has not acted since the instrument was
			// silenced stays fresh: what it would do where it stands, it
			// never did.
			st.baseV, st.hasBase, st.held = st.lastV, true, false
		}
		return out
	}
	// What was held back acts on where it is, sources that are busy
	// first, as for an event (see Handle).
	for _, busy := range [...]bool{true, false} {
		for _, st := range e.stateOrder {
			if st.held && (st.pressed || st.driving) == busy {
				out = e.handleSource(st.key, st, st.lastV, out)
			}
		}
	}
	for _, st := range e.stateOrder {
		st.hasBase, st.held = false, false
	}
	return out
}

// learnGate is what a source acts on while the instrument is learning: v,
// where the control stands, once it has moved from where it stood by the
// threshold, and where it stood until then; held says that it is held
// back. skip says that the source is to do nothing at all: it has not
// acted since it first reported during learning, whose first word only
// says where it stands, or since the instrument was silenced, before
// learning began or after. Acting on where it stood would play what it
// never played: a trigger that first says it is pulled would sound its
// note at the next tremble.
//
// The way is measured on the values the device reports, before the dead
// zone, in the source's own part of the travel: the whole travel of the
// control, or for a source that is one half of an axis, the half from the
// middle out. The threshold is a part of the longest way the source can
// go from where it stood: from the middle of a stick, to either end; from
// the end of a trigger or a throttle, all its way; from the middle, the
// whole of a half. That takes the same distance whether or not a profile
// says a stick rests in the middle, and a source that stood near an end
// does not get through by trembling there. Keys are never held back: a
// key is pressed on purpose.
func (e *Engine) learnGate(st *sourceState, s *Source, v float64) (act float64, held, skip bool) {
	if !e.learning || s.Code.Kind != control.KindAxis {
		return v, false, false
	}
	if !st.hasBase {
		st.baseV, st.hasBase, st.fresh = v, true, true
		return v, true, true
	}
	p, p0 := s.way(v), s.way(st.baseV)
	if math.Abs(p-p0) >= e.learnThreshold*max(p0, 1-p0) {
		st.fresh = false
		return v, false, false
	}
	return st.baseV, true, st.fresh
}

// LearnRequested reports whether the learn command was pressed since the
// last call. The command asks for learning mode to be turned on or off;
// whoever owns the engine does that, for all instruments at once, with
// [Engine.SetLearning].
func (e *Engine) LearnRequested() bool {
	asked := e.learnAsked
	e.learnAsked = false
	return asked
}

// New returns an engine for the profile, in the profile's default state. It
// returns an error describing every problem if the profile is invalid.
//
// The engine keeps references into the profile; the caller must not modify
// its slices afterwards.
func New(p Profile) (*Engine, error) {
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("invalid profile: %w", err)
	}

	e := &Engine{
		profile: p,
		index:   make([]map[controlKey][]*Binding, len(p.Layouts)),
		states:  map[sourceKey]*sourceState{},
		targets: map[target]*targetState{},
		down:    map[control.Code]bool{},

		hysteresis: DefaultHysteresis,
		knobs:      map[string]*knobState{},
		pace:       DefaultPace,
	}
	for i := range p.Knobs {
		k := newKnobState(&e.profile.Knobs[i])
		e.knobs[k.def.Name] = k
		e.knobsShown = append(e.knobsShown, k)
	}
	e.knobOrder = slices.SortedFunc(slices.Values(e.knobsShown), func(a, b *knobState) int {
		return cmp.Compare(a.def.Name, b.def.Name)
	})
	for i := range p.Layouts {
		idx := map[controlKey][]*Binding{}
		add := func(bindings []Binding) {
			for j := range bindings {
				b := &bindings[j]
				key := controlKey{b.Source.Part, b.Source.Code}
				idx[key] = append(idx[key], b)
			}
		}
		add(p.Layouts[i].Bindings)
		add(p.Global)
		e.index[i] = idx
		if p.Layouts[i].Name == p.Defaults.Layout {
			e.defaultLayout = i
		}
	}

	e.octave = p.Defaults.Octave
	e.transpose = p.Defaults.Transpose
	e.channel = p.Defaults.Channel
	e.velocityStep = DefaultVelocityStep
	e.layout = e.defaultLayout
	return e, nil
}

// Carry takes over what the player set on another engine: the layout, if
// this profile has one by its name, the octave, transposition, channel,
// velocity and remembered chord. It is for an engine that takes the place
// of one whose profile was changed, as in the window, so that the
// instrument goes on as it was. Nothing is sounding on a new engine.
//
// What the other engine last sent stays known, for every controller and
// pitch bend this profile sends too: it is not sent again while it stays
// as it is, and a latching key that switched a controller on switches it
// off. A knob stands where what it sends was left, whatever else of it
// changed; one whose controller is new to the instrument starts afresh.
// An endless knob of the same name goes on counting from where it was.
func (e *Engine) Carry(from *Engine) {
	if from == nil {
		return
	}
	defer e.carryKnobs(from)
	name := from.profile.Layouts[from.layout].Name
	for i, l := range e.profile.Layouts {
		if l.Name == name {
			e.layout = i
		}
	}
	e.octave, e.transpose, e.channel = from.octave, from.transpose, from.channel
	e.velocityStep = from.velocityStep
	low, high := e.velocityEnds()
	e.velocityAt = min(max(from.velocityAt, low), high)
	e.chord, e.chordText = slices.Clone(from.chord), from.chordText
}

// carryKnobs is the part of [Engine.Carry] that takes over what was sent,
// on the channel taken over.
func (e *Engine) carryKnobs(from *Engine) {
	sends := e.sendsOn(e.channel)
	for _, t := range from.targetOrder {
		ts := from.targets[t]
		if !sends[t] || e.targets[t] != nil {
			continue
		}
		e.targets[t] = &targetState{value: ts.value, rest: ts.rest, latched: ts.latched}
		e.targetOrder = append(e.targetOrder, t)
	}
	for _, k := range e.knobOrder {
		for i := range k.axes() {
			ax := k.axis(i)
			if ax.Endless() {
				if old := from.knobs[k.def.Name]; old != nil && old.axes() > i && old.endless(i) {
					k.pos[i], k.counted[i] = old.counted[i], old.counted[i]
				}
				continue
			}
			if ts := e.targets[e.knobTarget(ax)]; ts != nil {
				k.pos[i], k.moved = valuePlace(ax, ts.value), true
				ts.rest = placeValue(ax, ax.Rest)
			}
		}
	}
}

// sendsOn returns the controllers and pitch bends the profile can send
// with channel selected: by its bindings, in any layout, and its knobs.
func (e *Engine) sendsOn(channel uint8) map[target]bool {
	out := map[target]bool{}
	for _, layout := range e.index {
		for _, bindings := range layout {
			for _, b := range bindings {
				if t, ok := targetOn(b.Action, channel); ok {
					out[t] = true
				}
			}
		}
	}
	for _, k := range e.knobOrder {
		for i := range k.axes() {
			out[k.axis(i).targetOn(channel)] = true
		}
	}
	return out
}

// Handover ends the instrument for next, an engine of its profile changed
// that takes its place and [Engine.Carry] from it: every note is released,
// what moves with time gets where it was going at once, and a controller
// or pitch bend that next does not send returns to rest. What next sends
// as well stays as it is, unlike with [Engine.Reset]: a setting changed in
// the window does not put the knobs and controllers back.
func (e *Engine) Handover(next *Engine, out []midi.Message) []midi.Message {
	for _, st := range e.stateOrder {
		if st.pressed {
			out = e.release(st, out) // a knob may be let go to rest
		}
	}
	for _, t := range e.targetOrder {
		if ts := e.targets[t]; ts.gliding {
			e.stopGlide(ts)
			out = e.send(t, ts.to, ts.rest, out)
		}
	}
	sends := next.sendsOn(e.channel)
	keys := make(map[*sourceState]sourceKey, len(e.states))
	for key, st := range e.states {
		keys[st] = key
	}
	layout := next.layoutNamed(e.profile.Layouts[e.layout].Name)
	for _, t := range e.targetOrder {
		// An axis that holds it away from rest drives it on in next
		// only where next has it drive the same; otherwise nothing
		// would bring it back.
		o := e.targets[t].owner
		held := o != nil && o.driving && o.target == t && !next.drivesOn(layout, keys[o], e.channel, t)
		if !sends[t] || held {
			out = e.rest(t, out)
		}
	}
	return e.Silence(Rest{}, out)
}

// layoutNamed returns the layout of a name, or the one the instrument
// starts with where there is none: the layout [Engine.Carry] selects.
func (e *Engine) layoutNamed(name string) int {
	for i, l := range e.profile.Layouts {
		if l.Name == name {
			return i
		}
	}
	return e.defaultLayout
}

// drivesOn reports whether a source follows its position to a target in
// a layout, with channel selected.
func (e *Engine) drivesOn(layout int, key sourceKey, channel uint8, t target) bool {
	for _, b := range e.index[layout][key.control] {
		if b.Source.Range != key.rng {
			continue
		}
		if cc, ok := b.Action.(ControlChange); ok && cc.Latch {
			continue
		}
		if to, ok := targetOn(b.Action, channel); ok && to == t {
			return true
		}
	}
	return false
}

// State returns a snapshot of the instrument.
func (e *Engine) State() State {
	return State{
		Octave:    e.octave,
		Transpose: e.transpose,
		Channel:   e.channel,
		Velocity:  e.velocity(),
		Layout:    e.profile.Layouts[e.layout].Name,
		Sounding:  e.soundingNotes,
		Notes:     e.noteBits,
		Chord:     e.chordText,
		Learning:  e.learning,
	}
}

// Handle processes one control event. It appends the resulting MIDI messages
// to out and returns the extended slice, so a caller can reuse one buffer.
func (e *Engine) Handle(ev control.Event, out []midi.Message) []midi.Message {
	e.now = ev.Time
	if ev.Code.Kind == control.KindKey || e.movesKnob(ev) {
		// The knobs keys move, up to this event, which may begin or end
		// such a movement. Not for the others: the axes that report most
		// would have the knob sent as often as all of them together, at
		// the cost of their own share of what MIDI carries.
		out = e.advance(ev.Time, out)
	}
	v := ev.Value
	switch {
	case !(v > 0): // also catches NaN
		v = 0
	case v > 1:
		v = 1
	}
	if ev.Code.Kind == control.KindKey {
		if v >= pressThreshold {
			e.down[ev.Code] = true
		} else {
			delete(e.down, ev.Code)
		}
	}

	// One control feeds up to three sources. Sources that are busy go first,
	// so that an axis crossing from one half to the other releases the old
	// half before it presses the new one.
	key := sourceKey{control: controlKey{ev.Part, ev.Code}}
	for _, busy := range [...]bool{true, false} {
		for key.rng = RangeWhole; key.rng <= RangeLower; key.rng++ {
			st := e.states[key]
			if (st != nil && (st.pressed || st.driving)) == busy {
				out = e.handleSource(key, st, v, out)
			}
		}
	}
	return out
}

// movesKnob reports whether an event is one of an axis that acts on a knob,
// as a key does.
func (e *Engine) movesKnob(ev control.Event) bool {
	if len(e.knobOrder) == 0 {
		return false
	}
	key := sourceKey{control: controlKey{ev.Part, ev.Code}}
	for key.rng = RangeWhole; key.rng <= RangeLower; key.rng++ {
		b := e.resolve(key)
		if st := e.states[key]; st != nil && st.pressed {
			b = st.latched
		}
		if b == nil {
			continue
		}
		if _, ok := b.Action.(KnobAction); ok {
			return true
		}
	}
	return false
}

// Follows reports whether all that an event of an axis does is to have a
// controller or the pitch bend follow its position: of several such events
// only the newest counts, and it may wait. An axis that acts as a button is
// not such a one, nor is one of which only a half does, while it is in that
// half or has it pressed.
func (e *Engine) Follows(ev control.Event) bool {
	follows := false
	key := sourceKey{control: controlKey{ev.Part, ev.Code}}
	for key.rng = RangeWhole; key.rng <= RangeLower; key.rng++ {
		st := e.states[key]
		if st != nil && st.pressed {
			return false
		}
		switch b := e.resolve(key); {
		case b == nil:
		case !b.Action.momentary():
			follows = true
		case math.Abs(shape(&b.Source, ev.Value)) > restLevel:
			return false
		}
	}
	return follows
}

func (e *Engine) handleSource(key sourceKey, st *sourceState, v float64, out []midi.Message) []midi.Message {
	var b *Binding
	if st != nil && st.pressed {
		b = st.latched
	} else {
		b = e.resolve(key)
	}
	if b == nil {
		if st != nil {
			// Where the control stands counts while nothing reads it too:
			// learning takes it to stand there when it begins.
			st.lastV = v
			if st.driving {
				out = e.abandon(st, out)
			}
		}
		return out
	}
	if st == nil {
		st = &sourceState{key: key}
		e.states[key] = st
		e.stateOrder = append(e.stateOrder, st)
	}
	act, held, skip := e.learnGate(st, &b.Source, v)
	st.lastV, st.held = v, held
	if skip {
		return out
	}
	on := channelOn(b.Action, e.channel)
	if held && (b != st.actedBy || on != st.actedOn) {
		// Acting on where it stood would now be something it never did:
		// another layout, channel or modifier key gave it another
		// controller or note. What it drove is let go of, as whenever
		// a source is pointed elsewhere.
		if st.driving {
			out = e.abandon(st, out)
		}
		return out
	}
	st.actedBy, st.actedOn, st.fresh = b, on, false

	// x is where the source is, and at where it acts: the same but while
	// learning holds it back.
	x, at := shape(&b.Source, v), shape(&b.Source, act)
	if !b.Action.momentary() {
		return e.drive(st, b, at, out)
	}

	if st.driving { // the source followed a position under another binding
		out = e.abandon(st, out)
	}
	// Follow the way from rest to the trigger point, for notes that take
	// their velocity from how fast it is covered: the real way, also
	// while learning holds the press back.
	press, release := e.thresholds(&b.Source)
	if !st.pressed {
		switch {
		case x <= restLevel:
			st.leftRest = time.Time{}
		case st.leftRest.IsZero() && x < press:
			st.leftRest = e.now // on its way, and not there yet
		}
	}
	x = at
	switch {
	case !st.pressed && x >= press:
		st.travel = 0
		switch {
		case !st.leftRest.IsZero() && !e.now.IsZero():
			st.travel = max(e.now.Sub(st.leftRest), 1)
		case st.leftRest.IsZero() && b.Source.Code.Kind == control.KindAxis:
			// From rest to the trigger point between two reports: as
			// fast as can be told. A key, which is only on or off, says
			// nothing of the kind.
			st.travel = 1
		}
		st.leftRest = time.Time{}
		st.pressed, st.latched = true, b
		out = e.press(st, out)
	case st.pressed && (x < release || x <= release && release < press):
		// Behind the point by the hysteresis. Reaching that place is
		// enough where there is one, so that an axis whose place to let
		// go at is its very end gets there; with no hysteresis at all
		// the point itself still counts as pressed.
		out = e.release(st, out)
	}
	return out
}

// resolve returns the binding that applies to a source right now: among the
// bindings whose modifiers are all held, the one with the most modifiers.
// Ties go to the layout's own bindings over global ones, then to the binding
// declared first.
func (e *Engine) resolve(key sourceKey) *Binding {
	var best *Binding
candidates:
	for _, b := range e.index[e.layout][key.control] {
		if b.Source.Range != key.rng {
			continue
		}
		for _, m := range b.Source.Modifiers {
			if !e.down[m] {
				continue candidates
			}
		}
		if best == nil || len(b.Source.Modifiers) > len(best.Source.Modifiers) {
			best = b
		}
	}
	return best
}

// shape reduces a raw control value (0 to 1) to what the action sees: -1 to
// 1 for a centered whole-range source, 0 to 1 for every other source.
func shape(s *Source, v float64) float64 {
	switch {
	case s.Range != RangeWhole:
		return deadzone(s.half(v), s.Deadzone)
	case !s.Centered:
		if s.Invert {
			v = 1 - v
		}
		return deadzone(v, s.Deadzone)
	}
	x := 2*v - 1
	if s.Invert {
		x = -x
	}
	if x < 0 {
		return -deadzone(-x, s.Deadzone)
	}
	return deadzone(x, s.Deadzone)
}

// deadzone maps x from the range zone-1 onto 0-1 and everything below the
// zone to 0.
func deadzone(x, zone float64) float64 {
	if x <= zone {
		return 0
	}
	return (x - zone) / (1 - zone)
}

// press starts the momentary action latched in st.
func (e *Engine) press(st *sourceState, out []midi.Message) []midi.Message {
	switch a := st.latched.Action.(type) {
	case Note:
		return e.noteOn(st, a, out)
	case ProgramChange:
		return append(out, midi.ProgramChange(ChannelFor(e.channel, a.Channel, a.ChannelOffset), a.Program))
	case Command:
		return e.commandPress(a, out)
	case KnobAction:
		return e.knobPress(st, a, out)
	case ControlChange:
		return e.latch(a, out)
	}
	return out
}

// latch switches the controller of a latching key: on if it is not, and
// off if it is.
func (e *Engine) latch(a ControlChange, out []midi.Message) []midi.Message {
	t, _ := e.targetOf(a)
	on := midi.From7(a.top())
	if ts := e.targets[t]; ts != nil && ts.latched {
		out = e.aim(t, 0, 0, a.Glide, out)
		e.targets[t].latched = false
		return out
	}
	out = e.aim(t, on, 0, a.Glide, out)
	e.targets[t].latched = true
	return out
}

// release ends the momentary action latched in st.
func (e *Engine) release(st *sourceState, out []midi.Message) []midi.Message {
	switch a := st.latched.Action.(type) {
	case Note:
		for _, ref := range st.notes {
			out = e.noteOff(ref, out)
		}
		st.notes = st.notes[:0]
	case Command:
		if e.held[a] > 0 {
			e.held[a]--
		}
	case KnobAction:
		out = e.knobRelease(st, a, out)
	}
	st.pressed, st.latched = false, nil
	return out
}

func (e *Engine) noteOn(st *sourceState, a Note, out []midi.Message) []midi.Message {
	n := int(a.Note) + e.octave*12 + e.transpose
	if n < 0 || n > int(midi.MaxNote) {
		return out // the press stays latched, so its release is a no-op
	}
	channel := ChannelFor(e.channel, a.Channel, a.ChannelOffset)
	velocity := e.velocity()
	if a.Velocity != 0 {
		velocity = a.Velocity
	}
	if a.Touch && st.travel > 0 {
		velocity = touchVelocity(st.travel)
	}
	// The note played comes first in st.notes; rememberChord relies on it.
	out = e.sound(st, noteRef{channel, midi.Note(n)}, velocity, out)
	for _, interval := range e.chord {
		if m := n + interval; m <= int(midi.MaxNote) {
			out = e.sound(st, noteRef{channel, midi.Note(m)}, velocity, out)
		}
	}
	return out
}

// sound turns a note on for a source, which remembers it for its release.
func (e *Engine) sound(st *sourceState, ref noteRef, velocity uint8, out []midi.Message) []midi.Message {
	count := &e.sounding[ref.channel][ref.note]
	if *count == 255 {
		return out
	}

	// A note that sounds already, held by another control, is ended and
	// started again, so that every press is heard. It ends for good when
	// the last control holding it is let go (noteOff).
	if *count > 0 {
		out = append(out, midi.NoteOff(ref.channel, ref.note, 0))
	}
	out = append(out, midi.NoteOn(ref.channel, ref.note, midi.From7(velocity)))

	if *count == 0 {
		e.soundingNotes++
		e.pitches[ref.note]++
		e.noteBits[ref.note/64] |= 1 << (ref.note % 64)
	}
	*count++
	e.usedChannels |= 1 << ref.channel
	st.notes = append(st.notes, ref)
	return out
}

func (e *Engine) noteOff(ref noteRef, out []midi.Message) []midi.Message {
	count := &e.sounding[ref.channel][ref.note]
	if *count == 0 {
		return out // already silenced by a panic
	}
	if *count--; *count > 0 {
		return out // another control still holds it
	}
	e.soundingNotes--
	if e.pitches[ref.note]--; e.pitches[ref.note] == 0 {
		e.noteBits[ref.note/64] &^= 1 << (ref.note % 64)
	}
	return append(out, midi.NoteOff(ref.channel, ref.note, 0))
}

// drive sends the position x of a source to the target of its
// position-following action.
func (e *Engine) drive(st *sourceState, b *Binding, x float64, out []midi.Message) []midi.Message {
	t, _ := e.targetOf(b.Action)
	var value, rest uint32
	var glide time.Duration
	switch a := b.Action.(type) {
	case ControlChange:
		switch {
		case b.Source.bipolar():
			value, rest = midi.Unit((x+1)/2), midi.Unit(0.5)
		case a.Value != 0:
			value = midi.Unit(x * float64(a.Value) / 127)
		default:
			value = midi.Unit(x)
		}
		glide = a.Glide
	case PitchBend:
		if a.Down && !b.Source.bipolar() {
			x = -x
		}
		value, rest = midi.Bipolar(x), midi.ValueCenter
		glide = a.Glide
	}

	if st.driving && st.target != t {
		out = e.abandon(st, out)
	}
	st.driving, st.target, st.centering = true, t, b.Source.selfCentering()
	// Also with fine values, a position MIDI 1.0 cannot tell from rest holds
	// nothing.
	atRest := t.sameOnWire(value, rest)
	if atRest && e.heldElsewhere(t, st) {
		return out // another source holds the target away from rest
	}
	out = e.aim(t, value, rest, glide, out)
	switch ts := e.targets[t]; {
	case !atRest:
		ts.owner = st
	case ts.owner == st:
		ts.owner = nil
	}
	return out
}

// targetOf returns what an action that follows a position drives, on the
// channel selected now: its controller, or the pitch bend. It reports
// false for any other action.
func (e *Engine) targetOf(a Action) (target, bool) { return targetOn(a, e.channel) }

// targetOn is targetOf with a channel selected.
func targetOn(a Action, selected uint8) (target, bool) {
	switch a := a.(type) {
	case ControlChange:
		return target{channel: ChannelFor(selected, a.Channel, a.ChannelOffset), controller: a.Controller}, true
	case PitchBend:
		return target{pitchBend: true, channel: ChannelFor(selected, a.Channel, a.ChannelOffset)}, true
	}
	return target{}, false
}

// channelOn returns the channel an action plays on with a channel selected,
// and the one selected for an action that has none.
func channelOn(a Action, selected uint8) uint8 {
	switch a := a.(type) {
	case Note:
		return ChannelFor(selected, a.Channel, a.ChannelOffset)
	case ControlChange:
		return ChannelFor(selected, a.Channel, a.ChannelOffset)
	case PitchBend:
		return ChannelFor(selected, a.Channel, a.ChannelOffset)
	case ProgramChange:
		return ChannelFor(selected, a.Channel, a.ChannelOffset)
	}
	return selected
}

// aim sends a new value for a target, which glides there over glide from
// where it is now, or goes at once without one. The glide moves on with
// [Engine.Tick].
func (e *Engine) aim(t target, value, rest uint32, glide time.Duration, out []midi.Message) []midi.Message {
	ts := e.targets[t]
	if glide <= 0 || e.now.IsZero() || ts == nil && e.same(t, value, rest) {
		e.stopGlide(ts)
		return e.send(t, value, rest, out)
	}
	if ts == nil {
		// Nothing was sent yet: the target is taken to be at rest, and
		// glides from there.
		ts = &targetState{value: rest, rest: rest}
		e.targets[t] = ts
		e.targetOrder = append(e.targetOrder, t)
	}
	ts.rest = rest
	if ts.gliding && e.same(t, ts.to, value) {
		// On its way there already: a control that went on past its
		// end, as the pointer does, sends the end again and again, and
		// the glide keeps its time rather than begin anew each time.
		return out
	}
	from, speed := float64(ts.value), 0.0
	if ts.gliding {
		from, speed = ts.at(e.now)
	}
	if e.same(t, uint32(from), value) {
		e.stopGlide(ts)
		return e.send(t, value, rest, out)
	}
	if !ts.gliding {
		e.gliding++
	}
	omega := glideSettle / glide.Seconds()
	off := from - float64(value)
	if off*speed < 0 && math.Abs(speed) > omega*math.Abs(off) {
		// Faster towards the new place than the spring would go by
		// itself: as fast as it would, so that it does not go past.
		speed = -omega * off
	}
	ts.gliding, ts.to, ts.since, ts.end = true, value, e.now, e.now.Add(glide)
	ts.off, ts.speed, ts.omega = off, speed, omega
	return out
}

// glideSettle is how stiff a glide's spring is for its time: from rest,
// it covers all but a third of a percent of the way in a glide's time,
// and is then put there; half of the way is behind it after a fifth of
// the time. It eases out of and into a move, and follows a control that
// moves with a lag of a quarter of a glide's time, never past where the
// control is. A linear glide begins anew at each move of the control and
// so lags it by the whole time, and never arrives while the control
// moves on past its end.
const glideSettle = 8

// at returns where a gliding target is at now, and how fast it moves.
func (ts *targetState) at(now time.Time) (value, speed float64) {
	if !now.Before(ts.end) {
		return float64(ts.to), 0
	}
	dt := max(now.Sub(ts.since).Seconds(), 0)
	w := ts.omega
	b := ts.speed + w*ts.off
	decay := math.Exp(-w * dt)
	off := (ts.off + b*dt) * decay
	speed = (b - w*(ts.off+b*dt)) * decay
	value = min(max(float64(ts.to)+off, 0), float64(midi.ValueMax))
	return value, speed
}

// stopGlide ends the glide of a target, where it is.
func (e *Engine) stopGlide(ts *targetState) {
	if ts != nil && ts.gliding {
		ts.gliding = false
		e.gliding--
	}
}

// glide moves every gliding target on to now.
func (e *Engine) glide(now time.Time, out []midi.Message) []midi.Message {
	if e.gliding == 0 {
		return out
	}
	for _, t := range e.targetOrder {
		ts := e.targets[t]
		if !ts.gliding {
			continue
		}
		at, _ := ts.at(now)
		v := uint32(math.Round(at))
		if !now.Before(ts.end) {
			v = ts.to
			e.stopGlide(ts)
		}
		out = e.send(t, v, ts.rest, out)
	}
	return out
}

// send emits a new value for a target unless it would encode the same as the
// last one sent.
func (e *Engine) send(t target, value, rest uint32, out []midi.Message) []midi.Message {
	ts := e.targets[t]
	if ts == nil {
		ts = &targetState{}
		e.targets[t] = ts
		e.targetOrder = append(e.targetOrder, t)
	} else if e.same(t, ts.value, value) {
		ts.rest = rest
		return out
	}
	ts.value, ts.rest = value, rest
	if t.pitchBend {
		return append(out, midi.PitchBend(t.channel, value))
	}
	return append(out, midi.ControlChange(t.channel, t.controller, value))
}

// SetFineValues says whether the outputs carry more of a value than MIDI 1.0
// does, as MIDI 2.0 does. A value is then sent again for a change of one part
// in 65536, where it otherwise is for one of 128, or 16384 for the pitch bend.
func (e *Engine) SetFineValues(on bool) { e.fine = on }

// same reports whether a target's value need not be sent when it goes from a
// to b, or from b to a.
func (e *Engine) same(t target, a, b uint32) bool {
	if e.fine {
		return a>>16 == b>>16
	}
	return t.sameOnWire(a, b)
}

// sameOnWire reports whether two values are indistinguishable at the
// resolution MIDI 1.0 carries for the target.
func (t target) sameOnWire(a, b uint32) bool {
	if t.pitchBend {
		return midi.To14(a) == midi.To14(b)
	}
	return midi.To7(a) == midi.To7(b)
}

// abandon detaches a source from the target it was driving. Pitch bend, and
// controllers driven by a self-centering source, are returned to rest; a
// controller driven by a control that stays where it is put, such as a
// throttle lever, keeps its value unless the profile asks for rest.
//
// A target another source holds away from rest stays where that source
// holds it: the two halves of a stick bend the pitch both ways, and the
// half that lets go must not undo what the other does.
func (e *Engine) abandon(st *sourceState, out []midi.Message) []midi.Message {
	st.driving = false
	if (st.centering || st.target.pitchBend || e.profile.RestAxes) && !e.heldElsewhere(st.target, st) {
		out = e.rest(st.target, out)
	}
	return out
}

// heldElsewhere reports whether a source other than st holds a target
// away from rest.
func (e *Engine) heldElsewhere(t target, st *sourceState) bool {
	ts := e.targets[t]
	if ts == nil {
		return false
	}
	o := ts.owner
	return o != nil && o != st && o.driving && o.target == t
}

// rest returns a target to its rest value, at once.
func (e *Engine) rest(t target, out []midi.Message) []midi.Message {
	if ts := e.targets[t]; ts != nil {
		e.stopGlide(ts)
		ts.latched = false
		out = e.send(t, ts.rest, ts.rest, out)
	}
	return out
}

func (e *Engine) commandPress(c Command, out []midi.Message) []midi.Message {
	if e.held[c] < 255 {
		e.held[c]++
	}
	if opposite := c.opposite(); opposite != 0 && e.held[opposite] > 0 {
		return e.resetPair(c, out)
	}
	return e.command(c, out)
}

// Do carries out one command as if a key pressed and let go of it at
// once, where no key held the opposite: the window's buttons ask for
// them. It returns out with what is to be sent because of it.
func (e *Engine) Do(c Command, out []midi.Message) []midi.Message {
	return e.command(c, out)
}

func (e *Engine) command(c Command, out []midi.Message) []midi.Message {
	switch c {
	case CommandOctaveUp:
		e.octave = min(e.octave+1, MaxOctave)
	case CommandOctaveDown:
		e.octave = max(e.octave-1, -MaxOctave)
	case CommandTransposeUp:
		e.transpose = min(e.transpose+1, MaxTranspose)
	case CommandTransposeDown:
		e.transpose = max(e.transpose-1, -MaxTranspose)
	case CommandChannelUp:
		out = e.setChannel(min(e.channel+1, 15), out)
	case CommandChannelDown:
		out = e.setChannel(max(e.channel, 1)-1, out)
	case CommandLayoutNext:
		out = e.setLayout(min(e.layout+1, len(e.profile.Layouts)-1), out)
	case CommandLayoutPrevious:
		out = e.setLayout(max(e.layout-1, 0), out)
	case CommandVelocityUp:
		e.moveVelocity(1)
	case CommandVelocityDown:
		e.moveVelocity(-1)
	case CommandPanic:
		out = e.panic(out)
	case CommandChord:
		e.rememberChord()
	case CommandLearn:
		e.learnAsked = true
	}
	return out
}

// restLevel is how far a control may be from rest and still count as
// resting, when the time of a press is measured.
const restLevel = 0.05

// A press that takes fastTouch or less plays at full velocity, one that
// takes slowTouch or more at the lowest. In between the velocity falls
// evenly with each doubling of the time, which is how loudness is heard.
const (
	fastTouch = 4 * time.Millisecond
	slowTouch = 160 * time.Millisecond
)

// touchVelocity turns the time a press took into a velocity.
func touchVelocity(travel time.Duration) uint8 {
	switch {
	case travel <= fastTouch:
		return 127
	case travel >= slowTouch:
		return 1
	}
	fraction := math.Log(float64(travel)/float64(fastTouch)) / math.Log(float64(slowTouch)/float64(fastTouch))
	return uint8(127 - fraction*126 + 0.5)
}

// rememberChord takes the chord from the notes that are held: the
// intervals of the notes played above the lowest of them. Notes that sound
// because of the chord remembered before do not count. With fewer than two
// notes held, the chord is forgotten.
func (e *Engine) rememberChord() {
	var played []int
	for _, st := range e.stateOrder {
		if !st.pressed || len(st.notes) == 0 {
			continue
		}
		if _, isNote := st.latched.Action.(Note); isNote {
			played = append(played, int(st.notes[0].note))
		}
	}
	slices.Sort(played)
	played = slices.Compact(played)
	e.chord, e.chordText = nil, ""
	if len(played) < 2 {
		return
	}
	var text []string
	for _, n := range played[1:] {
		e.chord = append(e.chord, n-played[0])
		text = append(text, fmt.Sprintf("+%d", n-played[0]))
	}
	e.chordText = strings.Join(text, " ")
}

// resetPair restores the default of the value an Up/Down pair controls.
func (e *Engine) resetPair(c Command, out []midi.Message) []midi.Message {
	switch c {
	case CommandOctaveUp, CommandOctaveDown:
		e.octave = e.profile.Defaults.Octave
	case CommandTransposeUp, CommandTransposeDown:
		e.transpose = e.profile.Defaults.Transpose
	case CommandChannelUp, CommandChannelDown:
		out = e.setChannel(e.profile.Defaults.Channel, out)
	case CommandLayoutNext, CommandLayoutPrevious:
		out = e.setLayout(e.defaultLayout, out)
	case CommandVelocityUp, CommandVelocityDown:
		e.velocityAt = 0
	}
	return out
}

func (e *Engine) setChannel(channel uint8, out []midi.Message) []midi.Message {
	if channel == e.channel {
		return out
	}
	// What has a channel of its own goes on there: what it drives is the
	// same before and after, and a latching key switches off what it
	// switched on.
	kept := map[target]bool{}
	for _, bindings := range e.index[e.layout] {
		for _, b := range bindings {
			if cc, ok := b.Action.(ControlChange); ok && cc.Latch && cc.Channel != 0 {
				t, _ := e.targetOf(cc)
				kept[t] = true
			}
		}
	}
	out = e.redirect(func(st *sourceState) bool {
		t, ok := targetOn(st.actedBy.Action, channel)
		return ok && t == st.target
	}, kept, out)
	out = e.knobsLeave(out)
	e.channel = channel
	return e.knobsArrive(out)
}

func (e *Engine) setLayout(layout int, out []midi.Message) []midi.Message {
	if layout == e.layout {
		return out
	}
	out = e.redirect(nil, nil, out)
	e.layout = layout
	return out
}

// redirect detaches every source from what it is driving, ahead of a change
// that may point it somewhere else. The next event from each source attaches
// it to its new target.
//
// A controller a latching key switched on is switched off: the key may
// switch another one from then on, and nothing would switch it off.
//
// The sources for which stays, if there is one, says so are left alone, and
// so are the controllers in latched: the change is none for them.
func (e *Engine) redirect(stays func(*sourceState) bool, latched map[target]bool, out []midi.Message) []midi.Message {
	for _, st := range e.stateOrder {
		if st.driving && (stays == nil || !stays(st)) {
			out = e.abandon(st, out)
		}
	}
	for _, t := range e.targetOrder {
		if e.targets[t].latched && !latched[t] {
			out = e.rest(t, out)
		}
	}
	return out
}

// panic silences the instrument on every channel it has used.
func (e *Engine) panic(out []midi.Message) []midi.Message {
	// Forget held notes; their releases become no-ops.
	for _, st := range e.stateOrder {
		st.notes = st.notes[:0]
	}
	e.sounding = [16][128]uint8{}
	e.soundingNotes = 0
	e.pitches = [128]uint8{}
	e.noteBits = [2]uint64{}

	channels := e.usedChannels | 1<<e.channel
	for ch := range uint8(16) {
		if channels&(1<<ch) == 0 {
			continue
		}
		// Some receivers ignore All Notes Off, so every note is also turned
		// off individually.
		for n := midi.Note(0); n <= midi.MaxNote; n++ {
			out = append(out, midi.NoteOff(ch, n, 0))
		}
		out = append(out,
			midi.ControlChange(ch, midi.ControllerAllNotesOff, 0),
			midi.ControlChange(ch, midi.ControllerAllSoundOff, 0),
		)
	}
	return out
}

// Reset returns the instrument to silence: it releases every held note and
// returns every controller and pitch bend it has moved to rest. Call it when
// the instrument is to end, or its device disconnects. Octave,
// transposition, channel, velocity and layout are kept.
//
// Controls that are still physically held do nothing when they are released
// afterwards.
func (e *Engine) Reset(out []midi.Message) []midi.Message {
	return e.Silence(Rest{Controllers: true, PitchBend: true}, out)
}

// Rest says what [Engine.Silence] returns to rest beside the notes.
type Rest struct {
	// Controllers returns every controller that was moved to rest, and
	// PitchBend the pitch bend.
	Controllers, PitchBend bool
}

// Silence releases every held note and returns to rest what rest names.
// What it leaves stays as it was last sent, and is not sent again while
// the control that drives it stands where it stood: a volume that was set
// before the instrument was turned off is the same when it is turned on
// again.
func (e *Engine) Silence(rest Rest, out []midi.Message) []midi.Message {
	for _, st := range e.stateOrder {
		if st.pressed {
			out = e.release(st, out)
		}
		st.driving, st.held = false, false
		// Turned on again while learning, or when learning begins later,
		// a source stands where it is now, and does nothing until it is
		// moved.
		st.baseV, st.hasBase, st.fresh = st.lastV, e.learning, true
	}
	for _, t := range e.targetOrder {
		if t.pitchBend && rest.PitchBend || !t.pitchBend && rest.Controllers {
			out = e.rest(t, out)
		}
		ts := e.targets[t]
		ts.owner = nil
		e.stopGlide(ts) // what was not returned to rest stays as it was sent
	}
	e.silenceKnobs()
	clear(e.down)
	e.held = [commandCount]uint8{}
	return out
}
