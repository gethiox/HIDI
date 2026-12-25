package instrument

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
)

// holding says how a device is held.
type holding int

const (
	holdFree    holding = iota // the system has the device
	holdGrabbed                // only HIDI has it
	holdPassing                // the system has it, except for the toggle keys
)

// session is one device being run, from the moment it is plugged in until
// it is gone: the state of the runner's goroutine, which nothing else
// touches. What other goroutines read or ask for is in the runner.
type session struct {
	*runner

	eng      *engine.Engine  // nil while parked
	endpoint output.Endpoint // nil while parked
	profile  *config.Profile
	state    engine.State
	out      []midi.Message
	active   bool // the instrument is on, and grabbed if it should be
	failed   bool // the endpoint broke; a new one is being tried for
	reopened bool // the endpoint did not break but was asked to be another
	events   <-chan control.Event

	// limit thins out axis input; due collects what it releases, and
	// release fires when it next has something.
	limit   *limiter
	due     []control.Event
	release <-chan time.Time
	// queued are the positions of axes that wait for their turn on the
	// MIDI connection, the newest of each.
	queued map[axisKey]control.Event
	// tick fires while the engine has something that moves with time: a
	// glide, or a knob a held key turns. ticking says that it fired and
	// waits for its turn on the MIDI connection.
	tick    <-chan time.Time
	ticking bool
	// turning says that movement of the pointer waits for its turn.
	turning bool
	// steady drops the trembling of resting axes.
	steady *steadier

	// held tracks which keys of each toggle combination are down, by
	// the kind of toggle.
	held [toggleKinds]map[control.Code]bool

	// retry fires when a new MIDI device is to be tried for after the old
	// one broke, and health when the one in use is next asked how it is.
	retry     <-chan time.Time
	retryWait time.Duration
	health    <-chan time.Time
	// openFailed is the assignment whose MIDI device could not be made;
	// it is tried again when retry fires, not at every wake-up.
	openFailed *assignment
	// stale says that the device has been parked for a while: what it
	// reported meanwhile is old, and must not be played when a profile
	// takes the device after all.
	stale bool

	// rule is the input rules in force, and hold says how the device is
	// held now. regrab makes that fit the rules and the state.
	rule *inputRules
	hold holding
	// passer is the device, if it can let single keys through to the
	// system. cannotPass says that passing was tried and failed; it is
	// not tried again.
	passer     input.Passer
	cannotPass bool
	// The keys the selected layout leaves to the system: shared are
	// those the grab lets through now, and passed those of the layout,
	// worked out anew only for another engine or layout.
	shared, passed []control.Code
	// combined is the device, if it is a keyboard and a mouse in one.
	// keeping says that its pointer is kept from the system, buttons are
	// the mouse buttons that are because the selected layout binds them,
	// and prepared that the pointer can be passed on at once.
	combined          input.Combined
	keeping, prepared bool
	buttons           []control.Code
	passedFor         *engine.Engine
	passedLayout      string
	cannotShare       bool

	// The tapped toggles, by kind.
	taps [toggleKinds]tapState

	// light is the lights of the device while it is an instrument, and
	// lightFor the mode they are for. show makes them fit the instrument;
	// what every key does is worked out anew only for another engine or
	// layout.
	light       Light
	lightFor    LightMode
	shownFor    *engine.Engine
	shownName   string
	keys        []engine.KeyRole
	at, layouts int

	// rolesFor and rolesLayout say for which engine and layout roles
	// last recorded what the keys do.
	rolesFor    *engine.Engine
	rolesLayout string
	// sentLayout and sentChannel are those for which sends last looked.
	sentLayout  string
	sentChannel uint8
	// sentHolds is the engine's count of knob holds sends last saw: a
	// knob let go of may send nothing, yet it is no longer held.
	sentHolds uint64

	// learnt is the wish about learning mode the engine has, and
	// learntFor the engine that has it: a new engine knows of none.
	learnt    *learnWish
	learntFor *engine.Engine

	// The pointer, for a pointing device: follower is the device, if it
	// reports its movement only while asked, and following says that it
	// is asked to. touchAt is where the finger was last on a touchpad,
	// for as far as touchKnown says, and touchSeen when it was last
	// reported.
	follower   input.Follower
	following  bool
	touchAt    [2]float64
	touchKnown [2]bool
	touchSeen  time.Time
	// hushing says that the right button let go of the knobs and is still
	// down: the device stays held until it is up, for the system not to
	// see half a click.
	hushing bool
	// gripped is what moves the knobs the instrument grips, as the hub
	// has it.
	gripped gripNeeds
}

// newSession begins with a device that nothing is done with yet.
func newSession(r *runner) *session {
	s := &session{
		runner: r,
		events: r.device.Events(),
		limit:  newLimiter(0),
		queued: map[axisKey]control.Event{},
		steady: newSteadier(0),
		held:   [toggleKinds]map[control.Code]bool{{}, {}},
		rule:   r.rules.Load(),
	}
	s.passer, _ = r.device.(input.Passer)
	if r.pointing {
		s.follower, _ = r.device.(input.Follower)
	}
	if isCombined(r.device) {
		s.combined = r.device.(input.Combined)
	}
	return s
}

// touchpad reports whether the device is a pointing device that tells
// where a finger is on a touchpad, or has such a touchpad behind it now.
func (r *runner) touchpad() bool {
	if !r.pointing {
		return false
	}
	if t, ok := r.device.(input.Toucher); ok {
		return t.Touchpad()
	}
	return tellsTouch(r.has)
}

// tellsTouch reports whether a device's own controls tell where a finger
// is on it: a touchpad, and not one that is a part of a game controller.
func tellsTouch(controls []control.Input) bool {
	var touch, x, y bool
	for _, c := range controls {
		if c.Part != "" {
			continue
		}
		switch c.Code {
		case btnTouch:
			touch = true
		case control.Axis(0):
			x = true
		case control.Axis(1):
			y = true
		}
	}
	return touch && x && y
}

// fail takes the instrument off a MIDI device that broke, and arranges for
// a new one to be tried for.
func (s *session) fail() {
	// The MIDI device broke, which on Windows happens when the MIDI
	// service is restarted. The instrument plays nothing until a new
	// device could be created, and gives its keys back meanwhile.
	if s.failed {
		return
	}
	s.failed = true
	if s.endpoint != nil {
		go s.endpoint.Close() // may wait for a service that is gone
		s.endpoint = nil
		s.pace.use(nil)
	}
	s.dropAxes()
	// A toggle key that is being held, and passed on to the system,
	// is let go of there; and what other programs sent to the device
	// that is gone does not stay lit.
	s.endTaps()
	s.heard.clear()
	s.retryWait = RetryOutput
	s.retry = time.After(s.retryWait)
	s.regrab()
	s.grip()
}

// renew ends what sounds on the output, closes it and arranges for it to be
// opened anew at once, if that was asked for.
func (s *session) renew() {
	if !s.reopen.Swap(false) || s.endpoint == nil {
		return // what is opened later is the new kind anyway
	}
	if s.active {
		s.send(s.endpoint, s.eng.Reset(s.out[:0]))
	}
	s.fail()
	s.reopened, s.retry = true, time.After(0)
}

// regrab makes the way the device is held fit the rules and the state of
// the instrument: grabbed while it plays, the toggle keys alone kept from
// the system where that is asked for, and free otherwise.
func (s *session) regrab() {
	want := holdFree
	var share, buttons []control.Code
	switch {
	case s.eng == nil || !s.rule.grab || s.failed:
	case s.active:
		want = holdGrabbed
		if s.passedFor != s.eng || s.passedLayout != s.state.Layout {
			s.passed, s.passedFor, s.passedLayout = s.eng.Passed(), s.eng, s.state.Layout
			s.buttons = s.eng.MouseButtons()
		}
		buttons = s.buttons
		if s.passer != nil && !s.cannotShare {
			share = s.passed
		}
	case s.rule.hide && s.passer != nil && !s.cannotPass:
		want = holdPassing
	}
	s.follow()
	// The pointer that turns a knob stays where it is meanwhile, unless it
	// is to be free.
	keep := s.following && !s.rule.playing.FreePointer
	typing := false // held for its pointer alone, and still typing
	switch {
	case s.combined != nil:
		// A keyboard and a mouse in one is held as the keyboard it is, and
		// its pointer is kept beside that. Where the keyboard is free, it
		// goes on typing while the pointer is kept.
		if !keep {
			// Last: not before the system has the device back.
			defer s.keepPointer(false, buttons)
			break
		}
		s.keepPointer(true, buttons)
		if want == holdGrabbed {
			break
		}
		if typed := s.typing(want == holdPassing); s.shareTyping(typed) {
			want, share, typing = holdGrabbed, typed, true
		} else {
			s.keepPointer(false, buttons) // it is the system's as before
		}
	case keep && want == holdFree:
		want = holdGrabbed
	}
	if s.combined != nil && !s.prepared && s.eng != nil && s.rule.grab {
		// Ready before the device is first held, so that the pointer does
		// not stand still then. Where it fails, so will that, which says so.
		s.prepared = true
		if err := s.combined.PreparePointer(); err != nil {
			s.log.Debug("failed to pass through pointer input", "error", err)
		}
	}
	if want == s.hold && slices.Equal(share, s.shared) {
		return
	}
	if want == holdPassing {
		if err := s.passer.Pass(s.rule.hidden()); err != nil {
			s.cannotPass = true
			s.log.Warn("failed to block the toggle key from the system", "error", err)
			want = holdFree
			if s.hold == holdFree {
				return
			}
		}
	}
	switch want {
	case holdGrabbed:
		if typing {
			break // done above
		}
		if len(share) > 0 {
			err := s.passer.Share(share)
			if err == nil {
				break
			}
			s.cannotShare, share = true, nil
			s.log.Warn("failed to pass through system keys; they will not work while HIDI is on", "error", err)
		}
		if err := s.device.Grab(); errors.Is(err, input.ErrGrabbedElsewhere) {
			// Not a fault: the user runs a program that takes the
			// device and passes its input on through one of its own.
			s.log.Info("device is grabbed by another application (e.g. an input remapper); using that application's virtual device instead", "error", err)
		} else if err != nil {
			s.log.Warn("failed to grab device; other applications will still receive its input", "error", err)
		}
	case holdFree:
		if err := s.device.Release(); err != nil {
			s.log.Warn("failed to release device", "error", err)
		}
	}
	s.hold, s.shared = want, share
	if kept := want == holdGrabbed && !typing; s.kept.Swap(kept) != kept {
		s.changed() // what KeyboardsHeld says may be another
	}
}

// keepPointer keeps the pointer of a keyboard and a mouse in one from the
// system while the device is held, or lets it go on to the system but for
// the buttons the layout binds.
func (s *session) keepPointer(keep bool, buttons []control.Code) {
	s.keeping = keep
	s.combined.KeepPointer(keep, buttons)
}

// shareTyping holds a keyboard and a mouse in one with its keys typing on,
// and reports whether it could. The keyboard is not taken from its owner
// where it could not.
func (s *session) shareTyping(keys []control.Code) bool {
	if s.passer == nil || s.cannotShare || len(keys) == 0 {
		return false
	}
	err := s.passer.Share(keys)
	if err != nil {
		s.cannotShare = true
		s.hold, s.shared = holdFree, nil // as a failed Share leaves it
		s.log.Warn("failed to lock the pointer while turning a virtual knob", "error", err)
	}
	return err == nil
}

// typing returns the keys that a keyboard that plays nothing goes on typing
// while it is held for the sake of its pointer: all of them, but with
// hiding for those of the toggles, which are kept from the system anyway.
func (s *session) typing(hiding bool) []control.Code {
	d, ok := s.device.(input.Describer)
	if !ok {
		return nil
	}
	var hidden, out []control.Code
	if hiding {
		hidden = s.rule.hidden()
	}
	for _, c := range d.Controls() {
		if c.Code.Kind == control.KindKey && !slices.Contains(hidden, c.Code) {
			out = append(out, c.Code)
		}
	}
	return out
}

// pointerHeld reports whether the pointer of the device is kept from the
// system, and the buttons with it.
func (s *session) pointerHeld() bool {
	if s.combined != nil {
		return s.keeping
	}
	return s.hold == holdGrabbed
}

// ungrab turns the instrument off and gives the device back.
func (s *session) ungrab() {
	s.active = false
	s.regrab()
}

// tapState is what a tapped toggle has under way: down says its key is
// down, timer fires when it has been down too long for a tap and long says
// that it has, and typed says that the key was then passed on to the
// system, which still awaits its release.
type tapState struct {
	down, long, typed bool
	timer             <-chan time.Time
}

// endTap ends what the tapped toggle of a kind has under way: a key that
// was passed on to the system is let go of there.
func (s *session) endTap(kind int) {
	t := &s.taps[kind]
	if t.typed && s.passer != nil {
		s.passer.Type(s.rule.toggles[kind].keys[0], false)
	}
	*t = tapState{}
}

// endTaps ends what every tapped toggle has under way.
func (s *session) endTaps() {
	for kind := range s.taps {
		if s.taps[kind].down {
			s.endTap(kind)
		}
	}
}

// tap handles an event of the key of a tapped toggle and reports whether
// it was a tap that toggles.
func (s *session) tap(kind int, ev control.Event) bool {
	t := &s.taps[kind]
	switch {
	case ev.Pressed() && !t.down:
		*t = tapState{down: true, timer: time.After(TapHold)}
	case !ev.Pressed() && t.down:
		toggles := !t.long
		s.endTap(kind)
		return toggles
	}
	return false
}

// tapHeld handles the key of a tapped toggle that has been down too long
// for a tap: it does what it normally does, which takes passing it on
// where it is hidden.
func (s *session) tapHeld(kind int) {
	t := &s.taps[kind]
	t.timer = nil
	if t.down {
		t.long = true
		if s.rule.hide && s.passer != nil && s.hold != holdFree {
			t.typed = s.passer.Type(s.rule.toggles[kind].keys[0], true) == nil
		}
	}
}

// toggled handles an event of a toggle key, of either kind, and reports
// whether it belonged to a toggle and plays nothing for that. A toggle
// that is complete turns HIDI, or this device, off or on.
//
// Combinations come first: Ctrl+Caps Lock may turn the device over where
// Caps Lock alone, tapped, turns HIDI over, and the press that completes
// the combination is then no tap.
func (s *session) toggled(ev control.Event) bool {
	for kind, t := range s.rule.toggles {
		if !t.tap && toggled(t.keys, s.held[kind], ev) {
			s.toggle(kind)
			return true
		}
	}
	for kind, t := range s.rule.toggles {
		if t.tap && ev.Code == t.keys[0] {
			if s.tap(kind, ev) {
				s.toggle(kind)
			} else {
				s.lightDown(ev)
			}
			return true // the key of a tapped toggle plays nothing
		}
	}
	return false
}

// toggle turns HIDI or this device over, and follows at once.
func (s *session) toggle(kind int) {
	if kind == toggleDevice {
		s.onDeviceToggle()
	} else {
		s.onToggle()
	}
	s.apply()
}

// lightDown shows a key that went down or up while HIDI is off, where
// the keys that are down light up. apply shows the lights before the
// event is recorded, so a key needs this to show as it is now; the
// toggle key does too, held as long as it is passed on to the system.
func (s *session) lightDown(ev control.Event) {
	if !s.active && s.light != nil && ev.Code.Kind == control.KindKey {
		s.show()
	}
}

// show makes the lights fit the instrument.
func (s *session) show() {
	if s.light == nil || s.eng == nil {
		return
	}
	if s.shownFor != s.eng || s.shownName != s.state.Layout {
		s.keys, s.at, s.layouts = s.eng.Keys()
		s.shownFor, s.shownName = s.eng, s.state.Layout
	}
	scene := light.Scene{Active: s.active, Keys: s.keys, Layout: s.at, Layouts: s.layouts, State: s.state, External: s.heard.snapshot()}
	// Knobs and latching keys show how far they stand. A new slice each
	// time: the hub paints the scene later, on its own.
	for i, k := range s.keys {
		level, ok := s.eng.Level(k.Action)
		if !ok {
			continue
		}
		if scene.Levels == nil {
			scene.Levels = make([]float64, len(s.keys))
			scene.LevelsY = make([]float64, len(s.keys))
			for j := range scene.Levels {
				scene.Levels[j], scene.LevelsY[j] = math.NaN(), math.NaN()
			}
		}
		scene.Levels[i], scene.LevelsY[i] = level, level
		if a, isKnob := k.Action.(engine.KnobAction); isKnob {
			scene.Levels[i], scene.LevelsY[i], _ = s.eng.LevelXY(a)
			if a.Toggle && !s.eng.GripOn(a) {
				if scene.GripOff == nil {
					scene.GripOff = make([]bool, len(s.keys))
				}
				scene.GripOff[i] = true
			}
		}
	}
	// The keys that are down show while HIDI is off, and those left to
	// the system while it is on.
	s.mu.Lock()
	scene.Pressed = s.input.keysDown()
	s.mu.Unlock()
	s.light.Show(scene)
}

// dark gives the lights back, and forgets what other programs played.
func (s *session) dark() {
	s.unlight()
	s.heard.clear()
}

// unlight gives the lights back.
func (s *session) unlight() {
	if s.light != nil {
		s.light.Close()
		s.light = nil
		s.mu.Lock()
		s.lamp = nil
		s.mu.Unlock()
	}
}

// attachLight takes the lights of a keyboard as the user wants them: the
// keyboard's own, lights that only say what they would show, or none.
func (s *session) attachLight() {
	s.mu.Lock()
	mode := s.lightMode
	s.mu.Unlock()
	s.lightFor = mode
	if s.lights == nil || s.info.Type != control.DeviceKeyboard || mode == LightsOff {
		return
	}
	s.light = s.lights(s.info, mode == LightsSimulated)
	s.mu.Lock()
	s.lamp = s.light
	s.mu.Unlock()
}

// roles records what the keys do, for [Manager.Status], when the engine
// or its layout is another.
func (s *session) roles() {
	if s.eng == nil || (s.rolesFor == s.eng && s.rolesLayout == s.state.Layout) {
		return
	}
	s.rolesFor, s.rolesLayout = s.eng, s.state.Layout
	now, _, _ := s.eng.Keys()
	s.stage.roles, s.stage.keys, s.stage.neutrals = true, now, s.eng.Neutrals()
	s.flush()
}

// sends records what the instrument sends by the position of controls,
// its controllers and the pitch bend with their last values, for
// [Manager.Status]: when one of them was among the messages just sent, and
// whenever asked to look anyway, after something other than a played
// event may have changed them.
func (s *session) sends(look bool, sent []midi.Message) {
	for _, m := range sent {
		if look {
			break
		}
		look = m.Kind == midi.KindControlChange || m.Kind == midi.KindPitchBend
	}
	if !look {
		return
	}
	var now []engine.Sent
	if s.eng != nil {
		now = s.eng.Controllers()
	}
	if !slices.Equal(s.controllers(), now) {
		s.stage.controllers = &now
		s.flush()
	}
}

// reassign makes the device what the manager last asked for.
func (s *session) reassign() {
	if s.failed {
		return // what is pending is taken up once there is an output again
	}
	a := s.pending.Swap(nil)
	if a == nil {
		return
	}
	// What cannot be done now is put back, unless the manager has
	// asked for something newer meanwhile: the manager believes the
	// device has what it assigned, and would never assign it again.
	keep := func() { s.pending.CompareAndSwap(nil, a) }
	if a == s.openFailed && s.retry != nil {
		keep() // its next try has a time
		return
	}
	// The same profile, changed, as in the window: the player's layout and
	// the rest go on as they were, and so do the controllers.
	same := s.eng != nil && s.profile != nil && a.engine != nil && a.profile.Source == s.profile.Source
	if s.eng != nil && s.active {
		var msgs []midi.Message
		if same {
			msgs = s.eng.Handover(a.engine, s.out[:0])
		} else {
			msgs = s.eng.Reset(s.out[:0])
		}
		if !s.send(s.endpoint, msgs) {
			keep()
			s.fail() // the old profile's notes could not be released
			return
		}
	}
	if a.engine == nil {
		if s.eng == nil {
			s.log.Debug("device ignored", "type", s.info.Type.String(), "hardware", s.info.Hardware.String())
			return
		}
		// A toggle key passed on to the system is let go of there: the
		// device is parked from now on, and its release would come to
		// nothing.
		s.endTaps()
		if s.active {
			s.ungrab()
		}
		s.dropAxes()
		if err := s.endpoint.Close(); err != nil {
			s.log.Warn("failed to close MIDI device", "error", err)
		}
		s.dark()
		s.eng, s.endpoint, s.profile = nil, nil, nil
		s.pace.use(nil)
		s.clearHeld()
		s.setStatus(Status{}, false)
		s.log.Info("instrument stopped", "reason", "no matching profile")
		return
	}
	if s.endpoint == nil {
		// Before the MIDI device is there for anyone to see: from then
		// on, what the device reports counts.
		if s.stale {
			s.stale = false
			s.discard()
		}
		e, err := s.open(s.endpointName)
		if err != nil {
			// Tried again, like for a MIDI device that broke: the
			// MIDI service of the system may only be starting.
			if a != s.openFailed {
				s.log.Error("failed to create MIDI device; retrying", "error", err)
				s.openFailed, s.retryWait = a, RetryOutput
			} else {
				s.log.Debug("MIDI device still unavailable; retrying", "error", err)
				s.retryWait = min(s.retryWait*2, maxRetryOutput)
			}
			s.retry = time.After(s.retryWait)
			keep()
			return
		}
		// A try that was waiting is not needed any more: the
		// device is there.
		s.openFailed, s.retry = nil, nil
		s.endpoint = e
		s.pace.use(e)
		s.health = time.After(healthPeriod)
		s.attachLight()
		if receiver, ok := e.(output.Receiver); ok {
			go s.listen(receiver)
		}
		s.log.Info("instrument started",
			"type", s.info.Type.String(), "hardware", s.info.Hardware.String(),
			"location", s.info.Location, "profile", a.profile.Name, "kind", a.profile.Kind, "source", a.profile.Source)
	} else {
		s.log.Info("profile changed", "profile", a.profile.Name, "kind", a.profile.Kind, "source", a.profile.Source, "was", s.profile.Name)
	}
	if same {
		a.engine.Carry(s.eng)
	}
	s.eng, s.profile = a.engine, a.profile
	s.dropAxes()
	s.limit = newLimiter(s.profile.AxisRate)
	s.steady = newSteadier(s.profile.AxisThreshold)
	s.state = s.eng.State()
	s.setStatus(Status{
		Device: s.info, Profile: s.profile.Name, ProfileSource: s.profile.Source, ProfileKind: s.profile.Kind,
		// A factory profile with a rule: what the device plays is made
		// for it, written nowhere.
		Generated:        s.profile.Kind == config.KindFactory && s.profile.Generate.Any(),
		ProfileForDevice: s.profile.Kind == config.KindUser && s.profile.Match.Specific(),
		Layouts:          layoutNames(s.profile),
		State:            s.state,
		// With the rest, so that nobody sees the instrument without them.
		Controllers: s.eng.Controllers(),
	}, true)
	s.roles()
	s.replay() // where the axes stand, for the new profile
}

// layoutNames returns the names of a profile's layouts.
func layoutNames(p *config.Profile) []string {
	out := make([]string, len(p.Engine.Layouts))
	for i, l := range p.Engine.Layouts {
		out[i] = l.Name
	}
	return out
}

// apply brings the device to the state the manager wants.
func (s *session) apply() {
	asked := s.asked.Load()
	defer s.answered.Store(asked) // last: when all of it is done
	defer s.begin()()             // the window sees all of it at once
	defer s.show()                // whatever changed, the lights follow
	defer s.sends(true, nil)
	defer s.grip()
	defer s.commanded() // after the rest: on what the instrument now is
	s.renew()
	s.reassign()
	s.mu.Lock()
	mode := s.lightMode
	s.mu.Unlock()
	if s.endpoint != nil && mode != s.lightFor {
		// Other lights: the keyboard's own are given back, or taken.
		s.unlight()
		s.attachLight()
	}
	if wish := s.learn.Load(); s.eng != nil && !s.failed && (wish != s.learnt || s.learntFor != s.eng) {
		s.learnt, s.learntFor = wish, s.eng
		// Leaving the mode, the axes say where they really are.
		if msgs := s.eng.SetLearning(wish.on, wish.threshold, s.out[:0]); s.active && !s.send(s.endpoint, msgs) {
			s.fail()
		}
		s.publish(s.eng, &s.state)
	}
	if now := s.rules.Load(); now != s.rule {
		// Changed settings. Another toggle, or another way of holding
		// the device, starts with no key of the toggle held, and the
		// grab follows at once; settings of the playing alone leave
		// the device as it is held.
		if !now.sameInput(s.rule) {
			s.endTaps()
			s.clearHeld()
			s.cannotPass, s.cannotShare = false, false
			if s.hold == holdPassing {
				// The keys to hide may be others now.
				if err := s.device.Release(); err != nil {
					s.log.Warn("failed to release device", "error", err)
				}
				s.hold = holdFree
			}
		}
		s.rule = now
		s.regrab()
	}
	if s.eng != nil {
		// A new engine has none of these of its own. Another step can
		// move the velocity to the nearest value of its own, which is
		// then shown.
		s.eng.SetHysteresis(s.rule.playing.Hysteresis)
		s.eng.SetVelocityStep(s.rule.playing.VelocityStep)
		s.eng.SetPace(s.rule.playing.Pace)
		s.eng.SetFineValues(s.rule.playing.FineValues)
		s.publish(s.eng, &s.state)
	}
	want := s.wanted.Load()
	if s.eng == nil || want == s.active || s.failed {
		s.regrab() // a new instrument, or one that stopped being one
		return
	}
	s.active = want
	if s.active {
		s.regrab()
		s.replay() // turning off put every controller to rest
		return
	}
	// Turning off: the device goes back to the system, and nothing
	// may keep sounding. The device first: whatever holds up the
	// sending must not keep a keyboard from its owner. The pitch bend
	// and the controllers go back to rest as far as the settings say;
	// what stays is as it was last sent.
	s.dropAxes() // a position from before must not arrive after
	s.regrab()
	if !s.send(s.endpoint, s.eng.Silence(s.rule.playing.Rest, s.out[:0])) {
		s.fail()
	}
	s.publish(s.eng, &s.state)
}

// commanded carries out the commands the manager was asked for, where the
// instrument plays; elsewhere they are dropped, as a key's would be.
func (s *session) commanded() {
	s.mu.Lock()
	commands := s.commands
	s.commands = nil
	s.mu.Unlock()
	if len(commands) == 0 {
		return
	}
	if s.eng == nil || !s.active || s.failed {
		s.log.Debug("commands discarded: instrument not running", "count", len(commands))
		return
	}
	for _, c := range commands {
		s.out = s.eng.Do(c, s.out[:0])
		if !s.send(s.endpoint, s.out) {
			s.fail()
			return
		}
	}
	s.publish(s.eng, &s.state)
	s.sentLayout, s.sentChannel, s.sentHolds = s.state.Layout, s.state.Channel, s.eng.KnobHolds()
	if s.state.Layout != s.passedLayout {
		s.regrab()
	}
	s.roles()
	if s.eng.LearnRequested() {
		s.onLearn()
	}
	s.schedule()
}

// play passes one event through the engine to the endpoint.
func (s *session) play(ev control.Event) {
	defer s.begin()() // the window sees all of it at once
	s.out = s.eng.Handle(ev, s.out[:0])
	if !s.send(s.endpoint, s.out) {
		s.fail()
		return
	}
	s.publish(s.eng, &s.state)
	if s.eng.LearnRequested() {
		s.onLearn() // for all instruments; this one follows below
	}
	// Another layout or channel sends other things, or to elsewhere; a
	// knob held or let go of is listed so.
	other := s.state.Layout != s.sentLayout || s.state.Channel != s.sentChannel ||
		s.eng.KnobHolds() != s.sentHolds
	s.sentLayout, s.sentChannel, s.sentHolds = s.state.Layout, s.state.Channel, s.eng.KnobHolds()
	if s.state.Layout != s.passedLayout {
		s.regrab() // another layout may leave other keys to the system
	}
	s.roles()
	s.sends(other, s.out)
	s.show()
	s.schedule()
	s.grip()
}

// tickRate is how often the engine is moved on while something moves with
// time, where the profile sets no rate for its axes.
const tickRate = 120

// schedule arranges for the engine to be moved on while something in it
// moves with time, as often as the profile passes the positions of axes
// on.
func (s *session) schedule() {
	if s.tick != nil || s.ticking || s.eng == nil || !s.eng.Moving() {
		return
	}
	rate := s.profile.AxisRate
	if rate <= 0 {
		rate = tickRate
	}
	s.tick = time.After(time.Second / time.Duration(rate))
}

// moveOn moves the engine on to now: glides, and knobs held keys turn.
func (s *session) moveOn() {
	defer s.begin()() // the window sees all of it at once
	s.tick, s.ticking = nil, false
	if s.eng == nil || !s.active || s.failed {
		return
	}
	s.out = s.eng.Tick(time.Now(), s.out[:0])
	if !s.send(s.endpoint, s.out) {
		s.fail()
		return
	}
	if len(s.out) > 0 {
		s.publish(s.eng, &s.state)
		s.sends(false, s.out)
		s.show() // the lights of knobs follow them
	}
	s.schedule()
	s.grip()
}

// grip tells the hub what moves the knobs the instrument grips, for the
// pointer to turn them. Movement from before a grip is not for it.
func (s *session) grip() {
	var g gripNeeds
	if s.eng != nil && s.active && !s.failed {
		g.movement, g.position = s.eng.GripNeeds()
	}
	if g == s.gripped {
		return
	}
	if !s.gripped.any() {
		s.takeTurn()
	}
	s.gripped = g
	s.hub.grip(s.runner, g)
}

// turn turns the knobs the instrument grips by the movement of the pointer
// that gathered, or lets go of them where the right button asked.
func (s *session) turn() {
	defer s.begin()() // the window sees all of it at once
	s.turning = false
	dx, dy, touch, touched, letGo := s.takeTurn()
	if s.eng == nil || !s.active || s.failed || !s.gripped.any() {
		return
	}
	now := time.Now()
	s.out = s.out[:0]
	if letGo {
		s.out = s.eng.LetGoOfPointer(now, s.out)
		dx, dy, touched = 0, 0, false
	}
	if dx != 0 || dy != 0 {
		s.out = s.eng.Turn(now, dx, dy, s.out)
	}
	if touched {
		s.out = s.eng.Touch(now, touch, s.out)
	}
	if !s.send(s.endpoint, s.out) {
		s.fail()
		return
	}
	if len(s.out) > 0 || letGo {
		s.publish(s.eng, &s.state)
		s.sends(letGo, s.out) // a knob let go of is listed so, though it may send nothing
		s.show()
	}
	s.schedule()
	if letGo {
		s.grip()
	}
}

// follow asks a pointing device to report its movement while some
// instrument grips a knob it moves, and to stop when none does: a mouse
// moves knobs the pointer moves, and a touchpad that tells where the
// finger is also those it places. A right button that let go of the knobs
// keeps the device followed, and held, until it is up.
func (s *session) follow() {
	want := s.pointing && (s.hushing || s.hub.wanted(s.hasTouchpad()))
	if want == s.following {
		return
	}
	s.following = want
	if c, ok := s.device.(input.RightCatcher); ok && want {
		c.CatchRight(s.rule.playing.RightButtonReleases)
	}
	s.touchKnown, s.touchSeen = [2]bool{}, time.Time{} // the finger may be anywhere now
	if want && s.eng == nil {
		// What a parked device reported before is no movement of now.
		for len(s.events) > 0 {
			<-s.events
		}
	}
	if s.follower != nil {
		if err := s.follower.Follow(want); err != nil {
			s.log.Warn("failed to track pointer movement", "error", err)
		}
	}
}

// hasTouchpad reports whether the pointing device is a touchpad that
// tells where the finger is, or has one behind it now, as far as it
// matters: while some knob is gripped that a touchpad places.
func (s *session) hasTouchpad() bool {
	return s.hub.placing.Load() && s.runner.touchpad()
}

// Codes of a touchpad, the finger touching it, and of a mouse, its right
// button.
var (
	btnTouch = control.Key(0x14a)
	btnRight = control.Key(0x111)
)

// padEdge is the share of a touchpad along each edge that counts as the
// edge itself, for placing knobs: a finger hardly reaches the very edge of
// what a touchpad reports.
const padEdge = 0.05

// touchWhile is how long after the last report of a finger on a touchpad
// the pointer's own movement is taken for that finger's: the pointer of
// Windows reports both.
const touchWhile = 100 * time.Millisecond

// pointed hands the movement of a pointing device to the hub, and reports
// whether the event was that alone: a movement, which plays nothing. A
// mouse moves in its own counts; a touchpad by where the finger is on it,
// from one edge to the other, which counts as [DefaultTravel], and the
// finger's place places XY knobs. Right and up are the positive ways.
func (s *session) pointed(ev control.Event) bool {
	if !s.following { // or no pointing device: a keyboard's pointing stick
		return ev.Code.Kind == control.KindRelative
	}
	travel := s.rule.playing.travel()
	switch {
	case ev.Code == btnRight && ev.Part == "" && (s.hushing || s.pointerHeld() && s.rule.playing.RightButtonReleases):
		// The right button gives the pointer back to the system: every
		// knob is let go of, and the device stays held until the button
		// is up, which the system does not see either.
		if ev.Value != 0 {
			if !s.hushing {
				s.hushing = true
				s.hub.letGo()
			}
		} else if s.hushing {
			s.hushing = false
			s.regrab()
		}
		return true
	case ev.Code.Kind == control.KindRelative:
		if !s.touchSeen.IsZero() && ev.Time.Sub(s.touchSeen) < touchWhile {
			return true // the finger's movement, which the touchpad told
		}
		switch ev.Code.Num {
		case 0:
			s.hub.move(ev.Value/travel, 0)
		case 1:
			s.hub.move(0, -ev.Value/travel)
		}
		return true
	case ev.Part != "" || s.combined != nil: // no touchpad of the pointer's
	case ev.Code == btnTouch:
		s.touchKnown = [2]bool{} // a finger put down anywhere moves nothing
		if ev.Value == 0 {
			s.touchSeen = time.Time{}
			s.hub.touch(func(t *engine.Touch) {
				t.Lifted = true // where it was last stays known
			})
		}
	case ev.Code.Kind == control.KindAxis && ev.Code.Num < 2:
		i := ev.Code.Num
		var d float64
		if s.touchKnown[i] {
			d = (ev.Value - s.touchAt[i]) * DefaultTravel / travel
		}
		s.touchAt[i], s.touchKnown[i] = ev.Value, true
		s.touchSeen = ev.Time
		at := min(max((ev.Value-padEdge)/(1-2*padEdge), 0), 1)
		if i == 1 { // a touchpad counts from the top
			d, at = -d, 1-at
		}
		s.hub.touch(func(t *engine.Touch) {
			t.Move[i] += d
			t.At[i], t.Known[i], t.Lifted = at, true, false
		})
	}
	return false
}

// replay sends where every axis stands, as far as the device has
// said. Turning off, another profile and a new MIDI device all leave
// the controllers at rest, while a lever stays where it was put; and
// a lever that rests would not speak up by itself, since its
// trembling is dropped.
func (s *session) replay() {
	if s.eng == nil || !s.active || s.failed {
		return
	}
	s.steady = newSteadier(s.profile.AxisThreshold)
	s.mu.Lock()
	axes := s.input.axesNow()
	s.mu.Unlock()
	now := time.Now()
	for _, a := range axes {
		if s.failed {
			return
		}
		s.pass(control.Event{Code: a.Code, Part: a.Part, Value: a.Value, Time: now})
	}
}

// pass plays an event of the device. The position of an axis that something
// follows waits for its turn while the MIDI connection has no room, and the
// newest position there is then goes out. Everything else is played at once:
// a key, and an axis that acts as one.
func (s *session) pass(ev control.Event) {
	if ev.Code.Kind == control.KindAxis {
		sig := signal{axis: axisKey{ev.Code, ev.Part}}
		if s.eng.Follows(ev) {
			s.queued[sig.axis] = ev
			s.whenRoom(sig)
			return
		}
		delete(s.queued, sig.axis) // it is not there any more
	}
	if s.turning {
		s.turn() // it may be the end of a grip: the pointer moved before
	}
	s.play(ev)
}

// whenRoom has a signal passed on when its turn comes, which may be now.
func (s *session) whenRoom(sig signal) {
	if s.pace.ask(sig) {
		s.passOn(sig)
	}
}

// takeTurns passes on the signals whose turn has come.
func (s *session) takeTurns() {
	for _, sig := range s.pace.take() {
		s.passOn(sig)
	}
}

// passOn sends what a signal has to say, whose turn it is.
func (s *session) passOn(sig signal) {
	defer s.pace.finish(sig)
	switch sig.kind {
	case signalTime:
		s.moveOn()
	case signalPointer:
		s.turn()
	default:
		ev, waits := s.queued[sig.axis]
		delete(s.queued, sig.axis)
		if waits && s.eng != nil && s.active && !s.failed {
			s.play(ev)
		}
	}
}

// dropAxes forgets every position that was held back.
func (s *session) dropAxes() {
	s.limit.drop()
	clear(s.queued)
}

// flush plays the axis events the limiter held back long enough, and
// arranges to be called again for those it still holds.
func (s *session) flush() {
	var wait time.Duration
	s.due, wait = s.limit.due(time.Now(), s.due[:0])
	for _, ev := range s.due {
		if s.failed {
			break
		}
		s.pass(ev)
	}
	s.release = nil
	if wait > 0 {
		s.release = time.After(wait)
	}
}

// run is the life of the device: it applies what the manager asks for and
// plays what the device reports, until the device is gone or HIDI stops.
func (s *session) run() {
	s.apply()
loop:
	for {
		if s.eng == nil && !s.failed {
			// Parked: wait for a profile, and notice the device going.
			s.stale = true
			if s.following {
				// A pointing device whose movement turns knobs.
				select {
				case <-s.wake:
					s.apply()
				case ev, ok := <-s.events:
					if !ok {
						break loop
					}
					s.pointed(ev)
				case <-s.retry:
					s.retry = nil
					s.apply()
				case <-s.quit:
					break loop
				}
				continue
			}
			select {
			case <-s.wake:
				s.apply()
			case <-s.retry:
				s.retry = nil
				s.apply() // the MIDI device is tried for again
			case <-s.quit:
				break loop
			case <-time.After(parkedPoll):
				// Everything that has gathered is thrown away, not one
				// event: only Linux drops for a reader that falls behind,
				// and what is left to pile up elsewhere holds up the
				// reading of other devices, or would be played in one
				// burst when a profile takes the device after all.
				if s.discard() {
					break loop
				}
			}
			continue
		}
		select {
		case <-s.wake:
			s.apply()
		case ev, ok := <-s.events:
			if !ok {
				break loop
			}
			// A request from the manager may be waiting behind this
			// event; it comes first. Every request wakes the session,
			// so without one there is nothing to apply: the event is
			// played, and what it changes is shown, by itself.
			select {
			case <-s.wake:
				s.apply()
			default:
			}
			if s.pointed(ev) {
				continue // the pointer moved
			}
			if s.failed || s.eng == nil {
				continue // draining, or parked a moment ago
			}
			if s.away.Load() && ev.Code.Kind == control.KindKey && ev.Pressed() {
				// What is typed while the user is away goes to a lock
				// screen, a password perhaps: it is not shown on the
				// lights or anywhere, and toggles nothing. Releases go
				// on, so that what was down before comes up.
				continue
			}
			s.saw(ev)
			if s.toggled(ev) {
				continue
			}
			if !s.active {
				s.lightDown(ev)
				continue
			}
			now := time.Now()
			if !s.steady.admit(ev, now) {
				continue
			}
			if !s.limit.admit(ev, now) {
				if s.release == nil {
					s.flush()
				}
				continue
			}
			s.pass(ev)
		case <-s.pace.ready:
			select { // as before an event of the device
			case <-s.wake:
				s.apply()
			default:
			}
			s.takeTurns()
		case <-s.tick:
			s.tick, s.ticking = nil, true
			s.whenRoom(signal{kind: signalTime})
		case <-s.turns.ready:
			if s.turns.urgent() {
				s.turn() // the pointer goes back to the system at once
				break
			}
			s.turning = true
			s.whenRoom(signal{kind: signalPointer})
		case <-s.taps[toggleGlobal].timer:
			s.tapHeld(toggleGlobal)
		case <-s.taps[toggleDevice].timer:
			s.tapHeld(toggleDevice)
		case <-s.release:
			s.release = nil
			s.apply()
			if s.eng != nil && s.active && !s.failed {
				s.flush()
			}
		case <-s.health:
			s.health = nil
			if s.endpoint == nil {
				break
			}
			if checker, ok := s.endpoint.(output.Checker); ok {
				if err := checker.Check(); err != nil {
					s.log.Error("MIDI device lost; recreating", "error", err)
					s.fail()
					break
				}
				s.health = time.After(healthPeriod)
			}
		case <-s.retry:
			s.retry = nil
			if !s.failed || s.endpoint != nil {
				break // nothing is broken; the device is there
			}
			e, err := s.open(s.endpointName)
			if err != nil {
				if s.reopened {
					s.log.Error("failed to create MIDI device; retrying", "error", err)
				} else {
					s.log.Debug("MIDI device still unavailable; retrying", "error", err)
				}
				s.reopened = false
				s.retryWait = min(s.retryWait*2, maxRetryOutput)
				s.retry = time.After(s.retryWait)
				break
			}
			s.endpoint, s.failed = e, false
			s.pace.use(e)
			s.health = time.After(healthPeriod)
			if receiver, ok := e.(output.Receiver); ok {
				go s.listen(receiver)
			}
			// Whatever was held when the old device broke is forgotten.
			s.eng.Reset(s.out[:0])
			s.clearHeld()
			if !s.reopened {
				s.log.Info("MIDI device restored")
			}
			s.reopened = false
			// What the manager asked for meanwhile first: HIDI may have
			// been turned off, and the device is then not taken again
			// for a moment, nor anything played.
			end := s.begin()
			s.apply()
			s.replay() // the new device knows nothing of where the axes stand
			if s.eng != nil {
				s.publish(s.eng, &s.state)
			}
			end()
		}
	}

	s.pace.leave()
	s.endTaps()
	if s.following && s.follower != nil {
		s.follower.Follow(false)
	}
	if s.eng == nil {
		s.log.Debug("ignored device disconnected", "reason", s.device.Err())
		return
	}
	if !s.failed && s.active {
		// Release whatever is still held, so that nothing keeps sounding.
		s.send(s.endpoint, s.eng.Reset(s.out[:0]))
	}
	if s.endpoint != nil {
		if err := s.endpoint.Close(); err != nil {
			s.log.Warn("failed to close MIDI device", "error", err)
		}
	}
	s.dark()
	s.setStatus(Status{}, false)
	s.log.Info("instrument stopped", "reason", s.device.Err())
}

// clearHeld forgets which keys of the toggle combinations are down.
func (s *session) clearHeld() {
	for _, held := range s.held {
		clear(held)
	}
}
