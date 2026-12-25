// Package instrument runs instruments: it joins an input device, the engine
// built from the device's profile, and a MIDI output, and keeps them
// together for as long as the device is connected.
//
// The package contains no platform code. It receives devices and opens
// outputs through the interfaces of the input and output packages.
package instrument

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/light"
	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
)

// EndpointPrefix starts the name of every MIDI device HIDI creates, so that
// they are easy to find in a list of MIDI devices.
const EndpointPrefix = "HIDI "

// Options configures a [Manager].
type Options struct {
	// Profiles are the available instrument profiles. Later entries take
	// precedence over earlier ones that describe a device equally well.
	// [Manager.SetProfiles] replaces them while the manager runs.
	Profiles []*config.Profile
	// OpenEndpoint creates the MIDI output for an instrument.
	OpenEndpoint func(name string) (output.Endpoint, error)
	// Logger receives what the manager reports. Nil discards it.
	Logger *slog.Logger

	// Grab decides whether a device is taken away from the rest of the
	// system while HIDI is active. Nil grabs nothing.
	Grab func(control.DeviceInfo) bool
	// Toggle is a set of keys that, pressed together on one device, turns
	// HIDI off and on again, whatever the device and its profile. Empty
	// leaves it to the profiles: each device then goes by the toggle of
	// its own ([config.Profile.Toggle]), and one whose profile has none
	// cannot turn HIDI off or on. The toggle of a device alone is always
	// its profile's ([config.Profile.DeviceToggle]), unless it is the same
	// keys as the toggle of HIDI.
	Toggle []control.Code
	// ToggleTap passes a toggle of one key through to the system when it
	// is held, the toggle of HIDI and that of a device alike. A toggle of
	// one key is kept from the rest of the system, while HIDI is off too,
	// on a device that is grabbed and can do that (see [input.Passer]).
	// With ToggleTap it works by tapping: pressed and let go within
	// [TapHold], it turns HIDI off or on; held for longer, it does not
	// toggle and is passed on to the system, so that it still does what
	// it normally does. Without, it turns HIDI off or on as it is pressed
	// and is HIDI's alone: Caps Lock as the toggle then never changes the
	// keyboard's state.
	ToggleTap bool
	// StartInactive makes the manager start turned off.
	StartInactive bool
	// Allow decides whether a device may become an instrument at all.
	// Nil allows every device. [Manager.SetAllow] replaces it while the
	// manager runs.
	Allow func(control.DeviceInfo) bool
	// Playing is how every instrument plays beside what its profile
	// says. [Manager.SetPlaying] changes it.
	Playing Playing
	// LearnThreshold is how far an axis has to move to get through in
	// learning mode, as a part of its range. Zero means
	// [engine.DefaultLearnThreshold]. [Manager.SetLearnThreshold] changes
	// it while the manager runs.
	LearnThreshold float64
	// Lights, if set, returns the lights of a keyboard that became an
	// instrument, or nil if it has none to offer. With preview they are
	// lights that never light the keyboard and only say what it would
	// show; see [LightsSimulated].
	Lights func(info control.DeviceInfo, preview bool) Light
	// LogMIDI writes every MIDI message an instrument sends to the log,
	// at debug level. It is for finding faults: an instrument sends
	// hundreds of messages a second.
	LogMIDI bool
	// Changed, if set, is called whenever what [Manager.Status] or
	// [Manager.Active] report has changed. It is called from several
	// goroutines, at times with the manager's lock held: it must return
	// quickly and must not call the manager.
	Changed func()
	// Prefs are what the user chose for single devices, by [DeviceKey],
	// as SavePrefs last had them. SavePrefs, if set, is given all of
	// them whenever one changes, to keep them for the next start; it is
	// called with the manager's lock held, one call at a time, and must
	// not call the manager.
	Prefs     map[string]Prefs
	SavePrefs func(map[string]Prefs)
	// ByModel, if set, says which kinds of device are remembered by their
	// model alone, not by where they are plugged in: every device of one
	// model then shares what is chosen for it. [Manager.SetByModel]
	// changes it while the manager runs.
	ByModel func(control.DeviceType) bool
}

// Playing is how every instrument plays beside what its profile says.
type Playing struct {
	// Hysteresis is the hysteresis of axes that act as buttons, as a
	// part of their travel; see [engine.Engine.SetHysteresis].
	Hysteresis float64
	// VelocityStep is how far the velocity commands move the velocity;
	// see [engine.Engine.SetVelocityStep]. Zero is the engine's default.
	VelocityStep int
	// Rest is what turning HIDI off returns to rest beside the notes: the
	// pitch bend, the controllers, both or neither.
	Rest engine.Rest
	// Pace is how fast keys move knobs; see [engine.Engine.SetPace]. The
	// zero value is the engine's default.
	Pace engine.Pace
	// FineValues says that the MIDI devices carry finer values than MIDI
	// 1.0; see [engine.Engine.SetFineValues].
	FineValues bool
	// Travel is how far the pointer moves to turn a knob a key grips all
	// the way, in the counts of a mouse. A finger across the whole of a
	// touchpad counts as [DefaultTravel]. Zero is DefaultTravel.
	Travel float64
	// FreePointer lets the pointer move on the screen while it turns a
	// knob. Otherwise it stays where it is: its movement goes to the knob
	// alone.
	FreePointer bool
	// RightButtonReleases has the right mouse button let go of every knob
	// the pointer holds, and give the pointer back to the system: a key
	// that grips grips again at its next press, and a grip that toggles
	// is off.
	RightButtonReleases bool
}

// DefaultTravel is how far the pointer moves to turn a knob all the way,
// unless [Playing.Travel] says otherwise.
const DefaultTravel = 600

// travel is Travel, with zero as DefaultTravel.
func (p Playing) travel() float64 {
	if p.Travel <= 0 {
		return DefaultTravel
	}
	return p.Travel
}

// GrabKeyboards is a grab policy that takes keyboards and leaves every
// other device, game controllers in particular, usable by other programs.
func GrabKeyboards(d control.DeviceInfo) bool { return d.Type == control.DeviceKeyboard }

// Manager turns input devices into running instruments.
type Manager struct {
	opts Options
	log  *slog.Logger

	mu       sync.Mutex
	profiles []*config.Profile
	running  map[*runner]struct{} // every connected device, parked ones too
	names    map[string]bool      // the names of MIDI devices in use
	active   bool
	learning bool
	// away says that the user is away from the session: its screen is
	// locked, another user has the screen, or the system sleeps. HIDI is
	// then off whatever active says; see [Manager.SetAway].
	away bool
	// prefs are what the user chose for single devices; see
	// [Options.Prefs].
	prefs map[string]Prefs
	// pointer joins the pointing devices to the instruments that grip a
	// knob.
	pointer *pointerHub
	// pacer shares out what the MIDI connections carry among the
	// instruments.
	pacer *pacer
	done  sync.WaitGroup
	quit  chan struct{} // closed when Run ends
}

// NewManager returns a manager with no instruments.
func NewManager(opts Options) *Manager {
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	prefs := map[string]Prefs{}
	for key, p := range opts.Prefs {
		if p != (Prefs{}) {
			prefs[key] = p
		}
	}
	return &Manager{
		opts: opts, log: log, profiles: opts.Profiles,
		running: map[*runner]struct{}{}, active: !opts.StartInactive,
		prefs: prefs, pointer: newPointerHub(), pacer: newPacer(), quit: make(chan struct{}),
	}
}

// Active reports whether HIDI is turned on.
func (m *Manager) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// SetActive turns HIDI on or off. While it is off, the instruments are
// silent, their devices are given back to the system, and their input is
// only watched for the toggle combinations. The MIDI devices stay in
// place, so that connections made in other programs survive. A device
// that is turned off by itself stays off when HIDI is turned on.
func (m *Manager) SetActive(active bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setActive(active)
}

// setActive is SetActive for a caller that holds m.mu.
func (m *Manager) setActive(active bool) {
	if m.active == active {
		return
	}
	m.active = active
	for r := range m.running {
		r.setWanted(m.wants(r))
	}
	if active {
		m.log.Debug("HIDI turned on")
	} else {
		m.log.Debug("HIDI turned off; devices released")
	}
	m.changed()
}

func (m *Manager) changed() {
	if m.opts.Changed != nil {
		m.opts.Changed()
	}
}

// Toggle flips between on and off, in one step: two devices that toggle
// at the same moment turn HIDI over twice, not once. While the user is
// away it does nothing: a key typed on the lock screen, which HIDI still
// watches for its toggle, is not for HIDI.
func (m *Manager) Toggle() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.away {
		m.log.Debug("toggle ignored: session inactive")
		return
	}
	m.setActive(!m.active)
}

// SetAway says whether the user is away from the session: its screen is
// locked, another user has the screen, or the system goes to sleep. While
// away, HIDI is off as if turned off, though it is to be on: the
// instruments are silent, the devices are given back to the system, and
// the lights show HIDI off. Coming back, HIDI is as it was, unless
// stayOff asks for it to be off then.
func (m *Manager) SetAway(away, stayOff bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.away == away {
		return
	}
	if !away && stayOff {
		m.active = false
	}
	m.away = away
	for r := range m.running {
		r.away.Store(away)
		r.setWanted(m.wants(r))
	}
	m.changed()
}

// Resync has every device that can set right what it reported as held,
// for when it may have missed input: the releases of keys typed into a
// lock screen, for one, whose presses it saw. Without it such a key
// would stay lit, and down for the instrument, until pressed again. See
// [input.Resyncer].
func (m *Manager) Resync() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for r := range m.running {
		if d, ok := r.device.(input.Resyncer); ok {
			d.Resync()
		}
	}
}

// Away reports whether the user is away from the session, as
// [Manager.SetAway] was last told.
func (m *Manager) Away() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.away
}

// Settle waits until every instrument has done what it was last asked
// to, turning off or on, its lights included as far as they are its own
// to show, or until ctx ends. It reports whether all of them did.
func (m *Manager) Settle(ctx context.Context) bool {
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		m.mu.Lock()
		settled := true
		for r := range m.running {
			if r.answered.Load() < r.asked.Load() {
				settled = false
				break
			}
		}
		m.mu.Unlock()
		if settled {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
}

// wants reports whether a device is to play: HIDI is on, the user is not
// away, and the device is not turned off by itself. The caller holds
// m.mu.
func (m *Manager) wants(r *runner) bool { return m.active && !m.away && !m.prefs[r.key].Off }

// SetDeviceOn turns one device on or off by itself, named by [DeviceKey],
// whether or not it is connected: what is chosen for it is kept for when
// it comes, and for the next start. While HIDI is off the device stays
// off whatever this says, and plays again when HIDI is turned on.
func (m *Manager) SetDeviceOn(key string, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setDeviceOn(key, on)
}

// ToggleDevice turns one device over by itself, in one step like Toggle.
func (m *Manager) ToggleDevice(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setDeviceOn(key, m.prefs[key].Off)
}

// toggleRunner turns the device of a runner over by itself: what its own
// toggle does. Its key is the manager's to change, so it is read under
// the manager's lock.
func (m *Manager) toggleRunner(r *runner) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.away {
		return // as for [Manager.Toggle]
	}
	m.setDeviceOn(r.key, m.prefs[r.key].Off)
}

// keyOf names a device for what is chosen for it: by [DeviceKey], with
// the place it is plugged into left out for a kind [Options.ByModel] says
// is remembered by its model. The caller holds m.mu.
func (m *Manager) keyOf(info control.DeviceInfo) string {
	location := info.Location
	if m.opts.ByModel != nil && m.opts.ByModel(info.Type) {
		location = ""
	}
	return DeviceKey(info.Name, info.Type.String(), location)
}

// SetByModel changes which kinds of device are remembered by their model,
// while the manager runs: a device then goes by what is chosen for its
// model, or for its port, at once.
func (m *Manager) SetByModel(byModel func(control.DeviceType) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opts.ByModel = byModel
	for r := range m.running {
		key := m.keyOf(r.info)
		if key == r.key {
			continue
		}
		r.key = key
		r.mu.Lock()
		r.lightMode = m.prefs[key].Lights
		r.mu.Unlock()
		r.setWanted(m.wants(r))
	}
	m.changed()
}

// setDeviceOn is SetDeviceOn for a caller that holds m.mu.
func (m *Manager) setDeviceOn(key string, on bool) {
	if m.prefs[key].Off == !on {
		return
	}
	m.setPrefs(key, func(p *Prefs) { p.Off = !on })
	for r := range m.running {
		if r.key == key {
			r.setWanted(m.wants(r))
			r.log.Debug("device toggled individually", "on", on)
		}
	}
	m.changed()
}

// setPrefs changes what is chosen for one device and keeps it. The caller
// holds m.mu.
func (m *Manager) setPrefs(key string, change func(*Prefs)) {
	p := m.prefs[key]
	change(&p)
	if p == (Prefs{}) {
		delete(m.prefs, key) // as HIDI comes: nothing to keep
	} else {
		m.prefs[key] = p
	}
	if m.opts.SavePrefs != nil {
		m.opts.SavePrefs(maps.Clone(m.prefs))
	}
}

// Learning reports whether learning mode is on: see
// [engine.Engine.SetLearning].
func (m *Manager) Learning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.learning
}

// SetLearning turns learning mode on or off, for all instruments at once.
func (m *Manager) SetLearning(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setLearning(on)
}

// setLearning is SetLearning for a caller that holds m.mu.
func (m *Manager) setLearning(on bool) {
	if m.learning == on {
		return
	}
	m.learning = on
	for r := range m.running {
		r.setLearning(on, m.opts.LearnThreshold)
	}
	if on {
		m.log.Debug("learning mode enabled; small axis movements are ignored")
	} else {
		m.log.Debug("learning mode disabled")
	}
	m.changed()
}

// SetLearnThreshold changes how far an axis has to move to get through
// in learning mode, as a part of its range.
func (m *Manager) SetLearnThreshold(threshold float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opts.LearnThreshold = threshold
	for r := range m.running {
		r.setLearning(m.learning, threshold)
	}
}

// ToggleLearning turns learning mode over, in one step like Toggle; the
// learn command of an instrument calls it.
func (m *Manager) ToggleLearning() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setLearning(!m.learning)
}

// Run starts an instrument for every usable device that arrives on devices.
// It returns when ctx is cancelled or devices is closed, after stopping
// every instrument: held notes are released and the MIDI devices are
// removed.
func (m *Manager) Run(ctx context.Context, devices <-chan input.Device) {
	rates := time.NewTicker(ratePeriod / rateSteps)
	defer rates.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case dev, ok := <-devices:
			if !ok {
				break loop
			}
			m.add(dev)
		case <-rates.C:
			m.measure()
		}
	}

	close(m.quit)
	m.mu.Lock()
	for r := range m.running {
		r.device.Close()
	}
	m.mu.Unlock()
	m.done.Wait()
}

// ratePeriod is the time over which the rates in a [Status] are counted.
// They are worked out anew rateSteps times in that time, each time over
// the whole period that just ended, so that they move evenly and can be
// drawn as a curve.
var ratePeriod = time.Second

const rateSteps = 10

// TrailLen is how many steps of the past a [Trail] holds.
const TrailLen = 122

// Trail is how busy an instrument was over the last while, step by step:
// one value for every tenth of [ratePeriod], the newest last, each the
// number of events of that step alone, as a rate per period. Nothing is
// averaged; that is what the rates in a [Status] are for.
type Trail struct {
	// Seq counts the steps since the instrument's device was connected:
	// it tells whoever draws the trail when a step was added.
	Seq uint64
	// Step is the time one value covers, and Age how long ago the newest
	// was added: whoever draws the trail moving evenly from step to step
	// needs to know where between two steps the time is, and that is
	// better told than guessed from when a step was noticed.
	Step, Age time.Duration
	// Input and MIDI are what came in from the device and what went out.
	Input, MIDI []int
}

// measure works out how much every instrument did since the last time.
func (m *Manager) measure() {
	m.mu.Lock()
	changed := false
	for r := range m.running {
		if r.measure() {
			changed = true
		}
	}
	m.mu.Unlock()
	if changed {
		m.changed()
	}
}

// SetProfiles replaces the available profiles while the manager runs. Every
// connected device is matched again. An instrument whose profile is the
// same as before is not disturbed. One whose profile changed goes silent
// and continues with the new profile on the same MIDI device, so that
// connections made in other programs survive. A device that no profile
// selected before can become an instrument, and an instrument whose
// profile is gone stops.
func (m *Manager) SetProfiles(profiles []*config.Profile) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profiles = profiles
	m.rematch()
}

// rematch gives every device the profile it is to have now, where that
// is another. The caller holds m.mu.
func (m *Manager) rematch() {
	for r := range m.running {
		a := m.choose(r.info, r.has, r.log)
		if sameProfile(a.profile, r.assigned) {
			continue
		}
		m.assign(r, a)
	}
}

// sameProfile reports whether two profiles are the same profile: the same
// file with the same content. A copy of a factory profile that the user
// made and has not changed yet reads the same and is another profile all
// the same: a device that goes over to it has to be told, or it would be
// shown, and opened for changing, as playing with the factory one until
// HIDI starts again.
func sameProfile(a, b *config.Profile) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Digest == b.Digest && a.Source == b.Source && a.Kind == b.Kind
}

// assignment is what a device is to be: an instrument with a profile and
// the engine built from it, or, with both nil, nothing.
type assignment struct {
	profile *config.Profile
	engine  *engine.Engine
}

// SetAllow replaces what decides whether a device may become an
// instrument; nil allows every device. Instruments of devices that may
// not be one any more stop, and devices that may now become instruments.
func (m *Manager) SetAllow(allow func(control.DeviceInfo) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opts.Allow = allow
	m.rematch()
}

// Device is a connected device that a profile selects.
type Device struct {
	Info control.DeviceInfo
	// Allowed says whether the device may be an instrument (see
	// [Options.Allow]).
	Allowed bool
}

// Devices returns the connected devices that are instruments or would be
// if they were allowed to, in no particular order.
func (m *Manager) Devices() []Device {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Device, 0, len(m.running))
	for r := range m.running {
		if m.selected(r.info) != nil {
			out = append(out, Device{Info: r.info, Allowed: m.opts.Allow == nil || m.opts.Allow(r.info)})
		}
	}
	return out
}

// Touchpad reports whether a touchpad that tells where the finger is is
// connected: a knob a touchpad places needs one.
func (m *Manager) Touchpad() bool {
	m.mu.Lock()
	runners := make([]*runner, 0, len(m.running))
	for r := range m.running {
		runners = append(runners, r)
	}
	m.mu.Unlock()
	for _, r := range runners {
		if r.touchpad() {
			return true
		}
	}
	return false
}

// choose decides what a device with these controls is to be with the
// current profiles. The caller holds m.mu.
func (m *Manager) choose(info control.DeviceInfo, has []control.Input, log *slog.Logger) assignment {
	profile := m.selected(info)
	if profile == nil {
		return assignment{}
	}
	if m.opts.Allow != nil && !m.opts.Allow(info) {
		return assignment{}
	}
	if profile.Generate.Any() && len(has) == 0 {
		log.Debug("device does not report its controls; using only those defined in the profile", "profile", profile.Name)
	}
	eng, err := engine.New(profile.For(has))
	if err != nil {
		log.Error("invalid profile", "profile", profile.Name, "source", profile.Source, "error", err)
		return assignment{}
	}
	return assignment{profile: profile, engine: eng}
}

// selected returns the profile that makes a device an instrument, if it
// were allowed to be one, or nil. The caller holds m.mu.
func (m *Manager) selected(info control.DeviceInfo) *config.Profile {
	profile := config.Select(m.profiles, info)
	if profile == nil || !usable(info, profile) {
		return nil
	}
	return profile
}

// usable reports whether a device with this profile should become an
// instrument. Keyboards and game controllers always do. Anything else, a
// mouse or a device HIDI cannot classify, does only if the profile names
// that particular hardware, so that a general profile never takes over a
// device the user did not mean.
func usable(info control.DeviceInfo, p *config.Profile) bool {
	if info.Type == control.DeviceKeyboard || info.Type == control.DeviceGamepad {
		return true
	}
	return p.Match.Vendor != nil || p.Match.Product != nil || p.Match.Serial != ""
}

// add takes a device in. It becomes an instrument if a profile selects it.
// Otherwise it is parked: kept open and unused, so that a profile added
// later can still turn it into an instrument.
func (m *Manager) add(dev input.Device) {
	info := dev.Info()
	// What a game controller says it has is listed from the start. A
	// keyboard's keys are known by what it is.
	var has []control.Input
	if d, ok := dev.(input.Describer); ok && info.Type != control.DeviceKeyboard {
		has = d.Controls()
	}
	r := &runner{
		device: dev, info: info, has: has, log: m.log.With("device", info.Name),
		open:     m.opts.OpenEndpoint,
		lights:   m.opts.Lights,
		onToggle: m.Toggle,
		onLearn:  m.ToggleLearning,
		wake:     make(chan struct{}, 1),
		quit:     m.quit,
		changed:  m.changed,
		logMIDI:  m.opts.LogMIDI,
		hub:      m.pointer,
		pace:     m.pacer.join(),
		pointing: info.Type == control.DeviceMouse || isCombined(dev),
		turns:    turns{ready: make(chan struct{}, 1)},
	}
	r.onDeviceToggle = func() { m.toggleRunner(r) }
	r.input.seed(has)
	m.mu.Lock()
	r.key = m.keyOf(info)
	m.running[r] = struct{}{}
	r.endpointName = m.takeName(EndpointPrefix + info.Name)
	r.wanted.Store(m.wants(r))
	r.away.Store(m.away)
	r.learn.Store(&learnWish{m.learning, m.opts.LearnThreshold})
	r.lightMode = m.prefs[r.key].Lights
	m.assign(r, m.choose(info, r.has, r.log))
	m.mu.Unlock()
	if r.pointing {
		m.pointer.point(r, true)
	}

	m.done.Go(func() {
		r.run()
		m.pointer.point(r, false)
		m.pointer.grip(r, gripNeeds{})
		m.mu.Lock()
		delete(m.running, r)
		delete(m.names, r.endpointName)
		m.mu.Unlock()
	})
}

// isCombined reports whether a device is a keyboard and a mouse in one.
func isCombined(dev input.Device) bool {
	c, ok := dev.(input.Combined)
	return ok && c.HasPointer()
}

// TapHold is how long the key of a tapped toggle may be held and still
// count as a tap.
var TapHold = 500 * time.Millisecond

// The kinds of toggle, which index [inputRules.toggles]: the one that
// turns HIDI off and on, and the one that turns the device alone.
const (
	toggleGlobal = iota
	toggleDevice
	toggleKinds
)

// toggleBinding are the keys of one toggle: one key, or several pressed
// together; none where there is no such toggle. tap says that it is one
// key that works by a tap, and is passed on when held.
type toggleBinding struct {
	keys []control.Code
	tap  bool
}

// inputRules is what the settings and its profile say about one device.
type inputRules struct {
	grab bool
	// toggles are those of HIDI and of the device, by kind.
	toggles [toggleKinds]toggleBinding
	// hide says that a toggle is one key, which is kept from the system.
	hide bool
	// left says that the device would be kept from the system and is
	// not, because nothing on it turns it off again.
	left    bool
	playing Playing
}

// hidden returns the keys kept from the system while the device is off:
// those of the toggles of one key.
func (r *inputRules) hidden() []control.Code {
	var out []control.Code
	for _, t := range r.toggles {
		if len(t.keys) == 1 {
			out = append(out, t.keys[0])
		}
	}
	return out
}

// sameInput reports whether two rules take the device and its toggles
// alike, whatever else differs.
func (r *inputRules) sameInput(o *inputRules) bool {
	if r == nil || o == nil || r.grab != o.grab || r.hide != o.hide {
		return false
	}
	for kind := range r.toggles {
		if r.toggles[kind].tap != o.toggles[kind].tap || !slices.Equal(r.toggles[kind].keys, o.toggles[kind].keys) {
			return false
		}
	}
	return true
}

// rulesFor works out the rules for a device that plays with a profile, or
// with none. The toggle of HIDI is the one the settings name for every
// device, or else the profile's own; that of the device is the profile's,
// unless it is the same keys as the toggle of HIDI. A keyboard without
// either is not kept from the system, whatever the settings say: with
// nothing on it to turn it off, whoever has only that keyboard could not
// type again.
func (m *Manager) rulesFor(info control.DeviceInfo, profile *config.Profile) *inputRules {
	global := m.opts.Toggle
	if len(global) == 0 && profile != nil {
		global = profile.Toggle
	}
	var device []control.Code
	if profile != nil && !sameKeys(profile.DeviceToggle, global) {
		device = profile.DeviceToggle
	}
	r := &inputRules{grab: m.opts.Grab != nil && m.opts.Grab(info), playing: m.opts.Playing}
	for kind, keys := range [toggleKinds][]control.Code{global, device} {
		r.toggles[kind] = toggleBinding{keys: keys, tap: m.opts.ToggleTap && len(keys) == 1}
		r.hide = r.hide || len(keys) == 1
	}
	if r.grab && len(global) == 0 && len(device) == 0 && info.Type == control.DeviceKeyboard {
		r.grab, r.left = false, profile != nil
	}
	return r
}

// sameKeys reports whether two sets of keys pressed together are the same,
// in whatever order.
func sameKeys(a, b []control.Code) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for _, c := range a {
		if !slices.Contains(b, c) {
			return false
		}
	}
	return true
}

// rule gives a device the rules that go with a profile, and says so when
// they leave a keyboard typing that was to be kept from it. The caller
// holds m.mu.
func (m *Manager) rule(r *runner, profile *config.Profile) {
	rules := m.rulesFor(r.info, profile)
	if was := r.rules.Load(); rules.left && (was == nil || !was.left) {
		r.log.Warn("keyboard input not blocked: no toggle key defined in the profile or settings",
			"profile", profile.Name)
	}
	r.rules.Store(rules)
}

// assign gives a device what it is to be, with the rules that go with
// it. The caller holds m.mu.
func (m *Manager) assign(r *runner, a assignment) {
	m.rule(r, a.profile)
	r.assign(a)
}

// reconfigure changes the options and gives every device the rules that
// follow from them, in one step.
func (m *Manager) reconfigure(change func(*Options)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change(&m.opts)
	for r := range m.running {
		m.rule(r, r.assigned)
		r.poke()
	}
}

// SetToggleTap changes whether a toggle of one key works by a tap and is
// passed through to the system when held, while the manager runs; see
// [Options.ToggleTap].
func (m *Manager) SetToggleTap(tap bool) {
	m.reconfigure(func(o *Options) { o.ToggleTap = tap })
}

// SetPlaying changes how every instrument plays beside what its profile
// says, while the manager runs; see [Playing].
func (m *Manager) SetPlaying(p Playing) {
	m.reconfigure(func(o *Options) { o.Playing = p })
}

// SetInput replaces the toggle combination and the grab policy while the
// manager runs. Devices that are grabbed and should not be any more are
// released at once, and the other way round.
func (m *Manager) SetInput(toggle []control.Code, grab func(control.DeviceInfo) bool) {
	m.reconfigure(func(o *Options) { o.Toggle, o.Grab = toggle, grab })
}

// SetToggleAndGrab is SetInput and SetToggleTap at once: a device never
// goes by the new toggle with the old way of tapping it, nor the other
// way round.
func (m *Manager) SetToggleAndGrab(toggle []control.Code, grab func(control.DeviceInfo) bool, tap bool) {
	m.reconfigure(func(o *Options) { o.Toggle, o.Grab, o.ToggleTap = toggle, grab, tap })
}

// takeName returns a name for a MIDI device that no other device of this
// HIDI has: the name wanted, or, for the second device of a model and
// those after it, the name with a number. Two devices of one name cannot
// be told apart in another program, and Windows wants every device to
// declare an identifier of its own. The caller holds m.mu.
func (m *Manager) takeName(wanted string) string {
	if m.names == nil {
		m.names = map[string]bool{}
	}
	name := wanted
	for n := 2; m.names[name]; n++ {
		name = fmt.Sprintf("%s %d", wanted, n)
	}
	m.names[name] = true
	return name
}

// Status describes a running instrument.
type Status struct {
	// Device is the input device.
	Device control.DeviceInfo
	// MIDIName is the name of the instrument's MIDI device, with its
	// prefix ([EndpointPrefix]) and its number among devices of one name.
	MIDIName string
	// Profile is the name of the profile in use.
	Profile string
	// ProfileSource is where that profile comes from: its file, or a name
	// that begins with "built-in/". ProfileKind is the profile's kind: a
	// factory profile or one of the user's.
	ProfileSource string
	ProfileKind   string
	// ProfileForDevice says that the profile is the user's and made for
	// devices of one model, or one device, rather than for every device
	// of a type.
	ProfileForDevice bool
	// Generated says that the profile is a factory profile with a rule
	// for what it does not name: most of what the device plays is made
	// for this device by that rule.
	Generated bool
	// Layouts are the names of the profile's layouts, in their order. They
	// must not be changed.
	Layouts []string
	// State is the current state of the instrument.
	State engine.State
	// Input is what the device itself reports, before any profile is
	// applied to it.
	Input Input
	// InputRate is how many events the device reported in the last
	// second, and MIDIRate how many MIDI messages the instrument sent.
	InputRate, MIDIRate int
	// Trail is how busy the instrument was over the last seconds.
	Trail Trail
	// Keys is what every bound key does in the selected layout.
	Keys []engine.KeyRole
	// Neutrals is where every axis rests that the selected layout reads.
	// It must not be changed.
	Neutrals []engine.Neutral
	// Controllers is what the selected layout sends by the position of
	// controls, in the order of those controls, with the values last
	// sent. It must not be changed.
	Controllers []engine.Sent
	// Lit says that the lights of the keyboard show the instrument. Then
	// Lights is the colour of every key that has one of its own, and
	// LightRest the colour of the other keys. Lights must not be changed.
	Lit       bool
	Lights    map[control.Code]light.RGB
	LightRest light.RGB
	// Simulated says that the lights are not the keyboard's own: HIDI
	// does not control them, and Lights and LightRest are what it would
	// show, as [LightsSimulated] asks for.
	Simulated bool
	// LightMode is what is to be done with the lights of a keyboard, and
	// LightNote why they are not lit where they are to be.
	LightMode LightMode
	LightNote string
	// RawPort is the Virtual Raw MIDI port the user chose for the device;
	// see [Prefs.RawPort].
	RawPort int
	// Toggle is the key, or the keys pressed together, that turn HIDI
	// off and on from this device, and DeviceToggle those that turn the
	// device alone; none if it has no way to.
	Toggle, DeviceToggle []control.Code
	// Off says that the device is turned off by itself: it plays only
	// when HIDI is on and the device is not off. Key names the device for
	// what is chosen for it, as [Manager.SetDeviceOn] takes it.
	Off bool
	Key string
	// Left says that the device would be kept from the rest of the
	// system while it plays and is not, because it has no toggle: a
	// keyboard that keeps typing.
	Left bool
}

// SetLights sets what HIDI does with the lights of one keyboard, named by
// [DeviceKey], whether or not it is connected; it is kept like
// [Manager.SetDeviceOn].
func (m *Manager) SetLights(key string, mode LightMode) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.prefs[key].Lights == mode {
		return
	}
	m.setPrefs(key, func(p *Prefs) { p.Lights = mode })
	for r := range m.running {
		if r.key == key {
			r.mu.Lock()
			r.lightMode = mode
			r.mu.Unlock()
			r.poke()
		}
	}
	m.changed()
}

// SetRawPort sets which Virtual Raw MIDI port a device has, named by
// [DeviceKey], whether or not it is connected; see [Prefs.RawPort]. It is
// kept like [Manager.SetDeviceOn]. The router that gives out the ports asks
// for it with [Manager.RawWishes], at its next look.
func (m *Manager) SetRawPort(key string, port int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.prefs[key].RawPort == port {
		return
	}
	m.setPrefs(key, func(p *Prefs) { p.RawPort = port })
	m.changed()
}

// RawWishes says which device each MIDI device is of, by the MIDI device's
// name without [EndpointPrefix], and which Virtual Raw MIDI port the user
// chose for it: what [output.Router.FollowRaw] asks for. The device is
// named with where it is connected, also where the choice is one for its
// model.
func (m *Manager) RawWishes() map[string]output.RawWish {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]output.RawWish, len(m.running))
	for r := range m.running {
		out[strings.TrimPrefix(r.endpointName, EndpointPrefix)] = output.RawWish{
			Device: output.RawDevice{Name: r.info.Name, Type: r.info.Type.String(), Location: r.info.Location},
			Port:   m.prefs[r.key].RawPort,
		}
	}
	return out
}

// maxCommands is how many commands may wait for one instrument; more are
// dropped, as a key pressed that often in a moment would be lost to the
// system's own buffer.
const maxCommands = 64

// Command carries out one command on an instrument, named by its MIDI
// device ([Status.MIDIName]), as a key of its own would, except that it
// holds nothing: a key holding the opposite command does not make the two
// a reset. The name of a device ([DeviceKey]) stands for every instrument
// that shares it: those of one model, where that is what they are
// remembered by, and those nothing tells apart. An instrument that does not
// play ignores the command. Command reports whether there is an instrument
// of that name.
func (m *Manager) Command(name string, c engine.Command) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	found := false
	for r := range m.running {
		if r.endpointName != name && r.key != name {
			continue
		}
		found = true
		r.mu.Lock()
		if len(r.commands) < maxCommands {
			r.commands = append(r.commands, c)
		}
		r.mu.Unlock()
		r.asked.Add(1)
		r.poke()
	}
	return found
}

// ReopenOutputs has every instrument close its output and open it anew: what
// OpenEndpoint makes is now something else. Notes that sound are ended before.
func (m *Manager) ReopenOutputs() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for r := range m.running {
		r.reopen.Store(true)
		r.asked.Add(1)
		r.poke()
	}
}

// KeyboardsHeld returns the names of the keyboards that are connected,
// whether they play or not, ordered by name, and reports whether one of
// them is kept from the rest of the system. Where the system can keep
// keyboards from it only all together, as Windows, that is when all of
// them are, and every key goes to one instrument.
func (m *Manager) KeyboardsHeld() (names []string, held bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for r := range m.running {
		if r.info.Type == control.DeviceKeyboard {
			names = append(names, r.info.Name)
			held = held || r.kept.Load()
		}
	}
	slices.Sort(names)
	return names, held
}

// Status returns the running instruments in the order of their MIDI names,
// which no two share: the order of two devices that nothing else tells
// apart is the same every time.
func (m *Manager) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.running))
	for r := range m.running {
		if status, ok := r.snapshot(); ok {
			if rules := r.rules.Load(); rules != nil {
				status.Toggle, status.DeviceToggle = rules.toggles[toggleGlobal].keys, rules.toggles[toggleDevice].keys
				status.Left = rules.left
			}
			prefs := m.prefs[r.key]
			status.Off, status.RawPort, status.Key, status.MIDIName = prefs.Off, prefs.RawPort, r.key, r.endpointName
			out = append(out, status)
		}
	}
	slices.SortFunc(out, func(a, b Status) int { return cmp.Compare(a.MIDIName, b.MIDIName) })
	return out
}

// RetryOutput is how long after its MIDI device broke an instrument first
// tries for a new one. Each further try waits twice as long, up to
// maxRetryOutput. healthPeriod is how often a MIDI device that can tell is
// asked whether it still works.
var (
	RetryOutput    = 2 * time.Second
	maxRetryOutput = 30 * time.Second
	healthPeriod   = 2 * time.Second
)

// parkedPoll is how often a parked device is looked at. Its input is of no
// interest, so it is taken in one go every so often and thrown away: a
// mouse reports a thousand times a second, and following each report for
// nothing would keep the processor busy.
var parkedPoll = 500 * time.Millisecond

// parkedQuiet is how long nothing has to come from a parked device for
// its input to count as emptied.
const parkedQuiet = 2 * time.Millisecond

// runner looks after one connected device. While a profile selects the
// device it is an instrument, with an engine and a MIDI endpoint; otherwise
// it is parked.
type runner struct {
	device input.Device
	info   control.DeviceInfo
	// has is what the device says it has, if it says.
	has  []control.Input
	log  *slog.Logger
	open func(name string) (output.Endpoint, error)

	// rules says whether the device is grabbed while the instrument is on,
	// which keys turn HIDI and the device off and on, and how it plays.
	// The manager replaces it when the settings or the profile change.
	rules atomic.Pointer[inputRules]
	// endpointName is the name of the instrument's MIDI device.
	endpointName string
	// key names the device for what the user chose for it; see
	// [Manager.keyOf]. The manager's lock guards it.
	key string
	// kept says that the device is kept from the rest of the system.
	kept atomic.Bool
	// onToggle and onDeviceToggle are what the toggle combinations call,
	// of HIDI and of the device.
	onToggle, onDeviceToggle func()
	// onLearn is what the learn command calls, and learn what the
	// manager wants of learning mode.
	onLearn func()
	learn   atomic.Pointer[learnWish]
	// lights gives the lights of the device, and heard holds the notes
	// other programs send to the instrument, which the lights show.
	lights func(info control.DeviceInfo, preview bool) Light
	heard  external

	// assigned is the profile the manager last asked for; the manager
	// guards it with its own lock.
	assigned *config.Profile

	// wanted and pending are what the manager asked for: on or off, and a
	// new assignment. The runner's own goroutine applies them, because the
	// engine must not be used from two goroutines; wake tells that
	// goroutine to look.
	wanted  atomic.Bool
	pending atomic.Pointer[assignment]
	// away says that the user is away from the session; see
	// [Manager.SetAway].
	away atomic.Bool
	// reopen asks for the output to be opened anew.
	reopen atomic.Bool
	wake   chan struct{}
	// asked counts what the manager asked for, and answered how much of
	// it the runner's goroutine had seen when it was last done: see
	// [Manager.Settle].
	asked, answered atomic.Uint64
	// quit is closed when the manager stops.
	quit <-chan struct{}
	// changed tells the manager's owner that the status is different.
	changed func()

	// logMIDI says that every message sent goes to the log.
	logMIDI bool

	// hub joins pointing devices to the instruments that grip a knob.
	// pointing says that this device is one, and turns gathers the
	// movement of the pointer for this instrument while it grips.
	hub      *pointerHub
	pointing bool
	// pace is the instrument's share of the MIDI connection it sends on.
	pace  *paced
	turns turns
	// seen and sent count the events of the device and the MIDI messages
	// of the instrument since the start; measured is where they stood
	// when the rates were last worked out.
	seen, sent atomic.Uint64
	measured   [rateSteps][2]uint64
	measuredAt int
	// trail holds the last steps, input and MIDI, the newest last, and
	// trailSeq counts them; r.mu guards both. trailBusy says that some
	// value in it is not zero.
	trail     [2][TrailLen]int
	trailSeq  uint64
	trailAt   time.Time // when the newest step was added
	trailBusy bool

	mu         sync.Mutex
	status     Status
	instrument bool // whether status describes a running instrument
	input      inputTracker
	lamp       Light // the lights in use, if any
	// lightMode is what is to be done with the lights of the keyboard;
	// lamp follows it when the runner's goroutine gets to it.
	lightMode LightMode
	// commands are what the manager was asked to carry out on the
	// instrument, the first first, until the runner's goroutine does.
	commands []engine.Command
	// stage is what the goroutine changed of status and has not written.
	stage stage
}

// learnWish is what the manager wants of learning mode.
type learnWish struct {
	on        bool
	threshold float64
}

func (r *runner) setLearning(on bool, threshold float64) {
	r.learn.Store(&learnWish{on, threshold})
	r.poke()
}

// measure works out the rates of the last period from the counters and
// reports whether they differ from those before.
func (r *runner) measure() bool {
	now := [2]uint64{r.seen.Load(), r.sent.Load()}
	// The oldest of the kept counts is from one period ago.
	then := r.measured[r.measuredAt]
	last := r.measured[(r.measuredAt+rateSteps-1)%rateSteps]
	in, out := int(now[0]-then[0]), int(now[1]-then[1])
	r.measured[r.measuredAt] = now
	r.measuredAt = (r.measuredAt + 1) % rateSteps
	r.mu.Lock()
	defer r.mu.Unlock()
	// The step that just ended joins the trail, as a rate.
	step := [2]int{int(now[0]-last[0]) * rateSteps, int(now[1]-last[1]) * rateSteps}
	was := r.trailBusy
	r.trailBusy = false
	for i := range r.trail {
		copy(r.trail[i][:], r.trail[i][1:])
		r.trail[i][TrailLen-1] = step[i]
		for _, v := range r.trail[i] {
			if v != 0 {
				r.trailBusy = true
			}
		}
	}
	r.trailSeq++
	r.trailAt = time.Now()
	if !r.instrument {
		return false
	}
	// A trail with something in it moves with every step, until what
	// was in it has left it.
	changed := was || r.trailBusy || r.status.InputRate != in || r.status.MIDIRate != out
	r.status.InputRate, r.status.MIDIRate = in, out
	return changed
}

// snapshot returns the status of the instrument, if the device is one.
func (r *runner) snapshot() (Status, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	status := r.status
	if r.instrument {
		status.Input = r.input.snapshot()
		status.Trail = Trail{
			Seq: r.trailSeq, Step: ratePeriod / rateSteps, Age: time.Since(r.trailAt),
			Input: slices.Clone(r.trail[0][:]), MIDI: slices.Clone(r.trail[1][:]),
		}
		status.LightMode = r.lightMode
		switch {
		case r.lamp == nil:
		case r.lightMode == LightsSimulated:
			status.Lights, status.LightRest = r.lamp.Preview()
			status.Simulated = true
		default:
			status.Lights, status.LightRest, status.Lit = r.lamp.Painted()
			if !status.Lit {
				status.LightNote = r.lamp.Why()
			}
		}
	}
	return status, r.instrument
}

// saw records an event of the device for the view of its raw input.
func (r *runner) saw(ev control.Event) {
	r.seen.Add(1)
	r.mu.Lock()
	changed := r.input.record(ev)
	r.mu.Unlock()
	if changed {
		r.changed()
	}
}

func (r *runner) setStatus(status Status, instrument bool) {
	r.stage = stage{depth: r.stage.depth} // what was gathered is of before
	r.mu.Lock()
	r.status, r.instrument = status, instrument
	r.mu.Unlock()
	r.changed()
}

// stage gathers what one step of the instrument's goroutine changes in
// its status, to be written in one go when the step ends: a snapshot
// taken meanwhile would otherwise show the new channel with the
// controllers of the old, or the new layout with the old keys, and the
// window would draw that for a frame. Only the runner's goroutine uses
// it.
type stage struct {
	// depth counts the steps begun and not ended; outside of any, what
	// is changed is written at once.
	depth       int
	state       *engine.State
	roles       bool
	keys        []engine.KeyRole
	neutrals    []engine.Neutral
	controllers *[]engine.Sent
}

// begin begins a step, and returns what ends it.
func (r *runner) begin() (end func()) {
	r.stage.depth++
	return func() {
		r.stage.depth--
		r.flush()
	}
}

// flush writes what was gathered, unless a step is under way.
func (r *runner) flush() {
	st := &r.stage
	if st.depth > 0 || st.state == nil && !st.roles && st.controllers == nil {
		return
	}
	r.mu.Lock()
	if st.state != nil {
		r.status.State = *st.state
	}
	if st.roles {
		r.status.Keys, r.status.Neutrals = st.keys, st.neutrals
	}
	if st.controllers != nil {
		r.status.Controllers = *st.controllers
	}
	r.mu.Unlock()
	r.stage = stage{}
	r.changed()
}

// controllers returns the controllers of the status as they will be once
// what was gathered is written.
func (r *runner) controllers() []engine.Sent {
	if c := r.stage.controllers; c != nil {
		return *c
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status.Controllers
}

// poke tells the runner's goroutine to look at what the manager asked for.
func (r *runner) poke() {
	select {
	case r.wake <- struct{}{}:
	default: // a wake-up is already pending
	}
}

// setWanted asks the instrument to turn on or off.
func (r *runner) setWanted(active bool) {
	r.wanted.Store(active)
	r.asked.Add(1)
	r.poke()
}

// assign asks the runner to become what a describes. The caller holds the
// manager's lock.
func (r *runner) assign(a assignment) {
	r.assigned = a.profile
	r.pending.Store(&a)
	r.poke()
}

// run feeds the device's input through the engine to the endpoint until the
// device stops, then leaves the instrument silent and removes its endpoint.
func (r *runner) run() { newSession(r).run() }

// discard throws away what the device has reported and nobody took. A
// queue behind the channel fills it again a moment after it was emptied,
// so the emptying ends only when nothing has come for a moment, or after a
// while at the most. It reports whether the device is gone.
func (r *runner) discard() (gone bool) {
	events := r.device.Events()
	quiet, enough := time.NewTimer(parkedQuiet), time.After(parkedPoll/5)
	defer quiet.Stop()
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return true
			}
			quiet.Reset(parkedQuiet)
		case <-quiet.C:
			return false
		case <-enough:
			return false
		}
	}
}

// listen takes in what other programs send to the instrument, until its
// MIDI device is closed. The notes show on the lights.
func (r *runner) listen(from output.Receiver) {
	var buf []midi.Message
	for {
		msgs, err := from.Receive(buf[:0])
		if err != nil {
			return
		}
		changed := false
		for _, m := range msgs {
			if r.heard.take(m) {
				changed = true
			}
		}
		if changed {
			r.poke()
		}
		buf = msgs
	}
}

// toggled tracks the keys of the toggle combination and reports whether ev
// is the press that completes it.
func toggled(toggle []control.Code, held map[control.Code]bool, ev control.Event) bool {
	if len(toggle) == 0 || !slices.Contains(toggle, ev.Code) {
		return false
	}
	if !ev.Pressed() {
		delete(held, ev.Code)
		return false
	}
	if held[ev.Code] {
		return false
	}
	held[ev.Code] = true
	return len(held) == len(toggle)
}

// publish records the engine's state for [Manager.Status] and logs a change
// the player made. last is the state published before.
func (r *runner) publish(eng *engine.Engine, last *engine.State) {
	now := eng.State()
	if now == *last {
		return
	}
	changed := now.Octave != last.Octave || now.Transpose != last.Transpose ||
		now.Channel != last.Channel || now.Velocity != last.Velocity || now.Layout != last.Layout
	chord := now.Chord != last.Chord
	*last = now
	r.stage.state = &now
	r.flush()
	if changed {
		r.log.Debug("instrument state changed",
			"octave", now.Octave, "transpose", now.Transpose,
			"channel", now.Channel+1, "velocity", now.Velocity, "layout", now.Layout)
	}
	switch {
	case chord && now.Chord == "":
		r.log.Debug("chord cleared")
	case chord:
		r.log.Debug("chord stored", "intervals", now.Chord)
	}
}

// send writes messages to the endpoint and reports whether it worked.
func (r *runner) send(endpoint output.Endpoint, msgs []midi.Message) bool {
	if len(msgs) == 0 {
		return true
	}
	if r.logMIDI {
		for _, m := range msgs {
			r.log.Debug("midi", "message", m.String())
		}
	}
	if err := endpoint.Send(msgs); err != nil {
		r.log.Error("failed to send MIDI; recreating MIDI device", "error", err)
		return false
	}
	r.sent.Add(uint64(len(msgs)))
	r.pace.sent(msgs)
	return true
}
