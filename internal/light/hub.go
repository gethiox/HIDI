package light

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gethiox/HIDI/internal/blink"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/light/openrgb"
)

// Server is an OpenRGB server as the hub uses it; *openrgb.Client is one.
type Server interface {
	Controllers() ([]openrgb.Controller, error)
	SetCustomMode(index int) error
	SetLEDs(index int, colours []openrgb.RGB) error
	// Sync returns once the server has taken everything sent to a
	// controller so far, or [openrgb.ErrNoAnswer] once it waited too
	// long; the connection stands then.
	Sync(index int) error
	Close() error
}

// Options configure a [Hub].
type Options struct {
	// Connect reaches the server. It is called again, after a while,
	// whenever there is no connection.
	Connect func() (Server, error)
	// Matches says whether the hardware at an OpenRGB location is a given
	// input device. Nil means [Matches].
	Matches func(location string, info control.DeviceInfo) bool
	// Container, for [Matches], returns the identifier of the piece of
	// hardware the device at a path belongs to, the one an input device
	// has as its location, or an empty string where it is not known.
	// Only Windows needs it.
	Container func(path string) string
	// Colours are the colours to use. The zero value means
	// [DefaultColours].
	Colours Colours
	// Logger receives what the hub reports. Nil discards it.
	Logger *slog.Logger
	// Disabled makes the hub start turned off: it reaches for no server
	// until [Hub.SetEnabled] turns it on.
	Disabled bool
	// Changed, if set, is called when what a lamp shows, or what it says
	// of why its keyboard is dark, has changed. It must return quickly.
	Changed func()
	// Interval is how often the hub looks after what is not a change of
	// the lights: the server, keyboards that show up, and the repeats of
	// what was sent last. Zero means 25 ms. A changed scene is sent at
	// once.
	Interval time.Duration
	// Repeats are the times after a change at which what was sent is
	// sent once more. Nil means [DefaultRepeats]; empty, never.
	Repeats []time.Duration
	// Retry is how long the hub waits before it looks for the server, or
	// for a keyboard's lights, again. Zero means three seconds.
	Retry time.Duration
	// Rescan is how long the hub waits before it looks for a keyboard's
	// lights again with a server that tells when its list of devices
	// changes (see [ListWatcher]), which is also when it looks. Zero
	// means thirty seconds.
	Rescan time.Duration
}

// UpdateKeeper is a [Server] that can say whether it takes every update
// of the lights. One that does is not sent the same colours again (see
// [DefaultRepeats]); *openrgb.Client is one.
type UpdateKeeper interface {
	KeepsUpdates() bool
}

// ListWatcher is a [Server] that tells when its list of devices changed.
// The hub then looks for the keyboards' lights again when it changed,
// and every [Options.Rescan] besides, rather than every [Options.Retry]:
// looking stops the lights for as long as the server takes to describe
// its devices. *openrgb.Client is one.
type ListWatcher interface {
	ListChanged() bool
}

// Hub lights the keyboards of the instruments through one OpenRGB server.
// The server may start later than HIDI, or go away and come back.
//
// How fast the lights follow is up to the keyboard: writing all its keys
// takes some tens of milliseconds on most. The hub sends a changed scene
// at once and then waits until the server has taken it before it sends
// the next, which is then the newest one: nothing queues up behind a slow
// keyboard, and no change is shown later than one write of the keyboard
// after it happened.
type Hub struct {
	opts Options
	log  *slog.Logger
	// colours are the colours in use; [Hub.SetColours] replaces them.
	colours atomic.Pointer[Colours]
	// wake tells the hub's goroutine that a lamp has something new.
	wake chan struct{}
	// disabled says that the hub is turned off, and renew that the
	// connection is to be made anew, to another server for one.
	// connected says that it has a server.
	disabled, renew, connected atomic.Bool
	// problem is why the server could not be reached at the last try,
	// while the hub has none; nil before a try, and once one is reached.
	problem atomic.Pointer[string]

	mu    sync.Mutex
	lamps []*Lamp

	// repeats are the repeats for the server the hub has; they belong to
	// the hub's goroutine.
	repeats []time.Duration

	// settles are those waiting in [Hub.Settle], each closed once a whole
	// round of the hub's goroutine has passed after it came.
	settles chan chan struct{}
}

// Settle waits until the lights were sent as the lamps show them now: one
// whole round of the hub after the call, in which every lamp that has
// lights is sent what it shows. It returns early when ctx ends, which is
// when it returns for a hub that is not running.
func (h *Hub) Settle(ctx context.Context) {
	done := make(chan struct{})
	select {
	case h.settles <- done:
	case <-ctx.Done():
		return
	}
	h.poke()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// DefaultRepeats are the times after a change at which the same colours
// are sent once more. OpenRGB before 1.0 loses an update that arrives
// while the keyboard is still being written with the one before: it notes
// that there is something to write, and forgets the note when the write
// in progress ends. A key would then stay lit until something else
// changed. The repeats make what was sent last arrive in the end. A
// server that keeps every update ([UpdateKeeper]) is not sent them: each
// would be a write of the keyboard that the next change waits for.
var DefaultRepeats = []time.Duration{40 * time.Millisecond, 120 * time.Millisecond, 350 * time.Millisecond, time.Second}

// Lamp is the lights of one instrument's keyboard.
type Lamp struct {
	hub  *Hub
	info control.DeviceInfo

	mu     sync.Mutex
	scene  Scene
	dirty  bool
	closed bool
	// lit says that the keyboard shows what the hub sends, painted is
	// the colour of every key that has one of its own, and rest that of
	// the other keys. A painted map is never changed once it is here.
	lit     bool
	painted map[control.Code]RGB
	rest    RGB
	// absent says that the server has no lights for the keyboard, and
	// preview that the lamp is one of [Hub.Preview], which never has.
	absent, preview bool

	// The fields below belong to the hub's goroutine.
	bound    bool
	index    int
	name     string
	keys     []ledKey      // for each light, its key
	sent     []openrgb.RGB // what the lights were last set to
	sentAt   time.Time     // when they last changed
	repeated int           // how many of the repeats were sent since
	missed   bool          // no lights were found for it, and that was said
	blinked  bool          // the half of the blinking that was last painted
}

// Painted returns what the keyboard shows: the colour of every key that
// has one of its own and the colour of all other keys. lit is false while
// the hub does not control the keyboard's lights; the colours mean nothing
// then. The map must not be changed.
func (l *Lamp) Painted() (keys map[control.Code]RGB, rest RGB, lit bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.painted, l.rest, l.lit && !l.closed
}

// Preview returns what the keyboard would show for the scene it was last
// given, whether or not the hub controls its lights: the colour of every
// bound key and the colour of all others. It is for showing the lights of
// a keyboard that has none HIDI can reach.
func (l *Lamp) Preview() (keys map[control.Code]RGB, rest RGB) {
	l.mu.Lock()
	scene := l.scene
	l.mu.Unlock()
	scene.Blink = blink.Lit(time.Now())
	c := *l.hub.colours.Load()
	return Paint(scene, c), restColour(scene, c)
}

type ledKey struct {
	code  control.Code
	isKey bool
}

// NewHub returns a hub. [Hub.Run] makes it work.
func NewHub(opts Options) *Hub {
	if opts.Matches == nil {
		opts.Matches = func(location string, info control.DeviceInfo) bool {
			return Matches(location, info, opts.Container)
		}
	}
	if opts.Colours == (Colours{}) {
		opts.Colours = DefaultColours()
	}
	if opts.Repeats == nil {
		opts.Repeats = DefaultRepeats
	}
	if opts.Changed == nil {
		opts.Changed = func() {}
	}
	if opts.Interval == 0 {
		opts.Interval = 25 * time.Millisecond
	}
	if opts.Retry == 0 {
		opts.Retry = 3 * time.Second
	}
	if opts.Rescan == 0 {
		opts.Rescan = 30 * time.Second
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	h := &Hub{opts: opts, log: log, wake: make(chan struct{}, 1), settles: make(chan chan struct{}, 16)}
	h.colours.Store(&opts.Colours)
	h.disabled.Store(opts.Disabled)
	return h
}

// SetEnabled turns the hub on or off while it runs. Turned off, it lights
// every keyboard evenly, as while HIDI is off, and lets go of the server;
// turned on, it reaches for the server at once.
func (h *Hub) SetEnabled(on bool) {
	if h.disabled.Swap(!on) != !on {
		h.poke()
		h.opts.Changed() // what a lamp says of why it is dark is another
	}
}

// Connection is how the hub stands with the OpenRGB server.
type Connection int

const (
	// ConnectionOff: the hub is turned off and reaches for no server.
	ConnectionOff Connection = iota
	// ConnectionWaiting: the hub is on but has not reached for the server
	// yet, which it does once a keyboard is to be lit.
	ConnectionWaiting
	// ConnectionUp: the hub has a server.
	ConnectionUp
	// ConnectionFailed: the server could not be reached at the last try,
	// or the connection was lost; the hub tries again every so often.
	ConnectionFailed
)

// Connection says how the hub stands with the server, and where it could
// not reach it, why.
func (h *Hub) Connection() (Connection, string) {
	switch {
	case h.disabled.Load():
		return ConnectionOff, ""
	case h.connected.Load():
		return ConnectionUp, ""
	}
	if p := h.problem.Load(); p != nil {
		return ConnectionFailed, *p
	}
	return ConnectionWaiting, ""
}

// failed notes why the server could not be reached, and says so to whoever
// follows the hub where that is news.
func (h *Hub) failed(err error) {
	why := err.Error()
	if old := h.problem.Swap(&why); old == nil || *old != why {
		h.opts.Changed()
	}
}

// Reconnect makes the hub let go of its server and reach for one anew:
// after the address it is told to connect to has changed.
func (h *Hub) Reconnect() {
	h.renew.Store(true)
	h.poke()
}

// SetColours replaces the colours. The keyboards follow at once.
func (h *Hub) SetColours(c Colours) {
	h.colours.Store(&c)
	h.mu.Lock()
	for _, l := range h.lamps {
		l.mu.Lock()
		l.dirty = true
		l.mu.Unlock()
	}
	h.mu.Unlock()
	h.poke()
}

func (h *Hub) poke() {
	select {
	case h.wake <- struct{}{}:
	default: // the hub is about to look anyway
	}
}

// Preview returns a lamp for an instrument's device that never lights the
// keyboard: it only says, by [Lamp.Preview], what the keyboard would show.
// The caller closes it.
func (h *Hub) Preview(info control.DeviceInfo) *Lamp {
	return &Lamp{hub: h, info: info, preview: true}
}

// Why says why the keyboard of a lamp does not show what the lamp is
// given: the hub is turned off, it has no server, or the server has no
// lights for the keyboard. It is empty while the keyboard is lit or is
// still being looked for, and for a lamp of [Hub.Preview].
func (l *Lamp) Why() string {
	l.mu.Lock()
	lit, absent, preview := l.lit, l.absent, l.preview
	l.mu.Unlock()
	switch {
	case lit, preview:
		return ""
	case l.hub.disabled.Load():
		return "OpenRGB is disabled in settings"
	case !l.hub.connected.Load():
		return "no OpenRGB server"
	case absent:
		return "unsupported device"
	}
	return ""
}

// Attach returns the lamp for an instrument's device. It lights up when
// the server has lights for that device. The caller closes it.
func (h *Hub) Attach(info control.DeviceInfo) *Lamp {
	l := &Lamp{hub: h, info: info}
	h.mu.Lock()
	h.lamps = append(h.lamps, l)
	h.mu.Unlock()
	return l
}

// Show makes the lamp show a scene. It returns at once; the lights follow
// as fast as the keyboard takes them.
func (l *Lamp) Show(s Scene) {
	l.mu.Lock()
	if !l.closed {
		l.scene, l.dirty = s, true
	}
	l.mu.Unlock()
	if l.preview {
		// The hub's rounds know nothing of this lamp, and nobody else
		// says that it shows something else now.
		l.hub.opts.Changed()
		return
	}
	l.hub.poke()
}

// Close ends the lamp. The hub lights its keys evenly, as while HIDI is
// off, the next time it looks.
func (l *Lamp) Close() {
	l.mu.Lock()
	l.closed = true
	l.mu.Unlock()
}

// Run keeps the lights in step with the lamps until ctx is cancelled. On
// the way out it lights every keyboard evenly, as while HIDI is off.
func (h *Hub) Run(ctx context.Context) {
	var (
		server    Server
		nextTry   time.Time
		nextBind  time.Time
		announced bool // that the server cannot be reached
	)
	drop := func(err error) {
		h.log.Warn("OpenRGB connection lost", "error", err)
		server.Close()
		server = nil
		h.connected.Store(false)
		h.failed(err) // calls Changed
		nextTry = time.Now().Add(h.opts.Retry)
		open, _ := h.current()
		for _, l := range open {
			l.bound, l.missed = false, false
			h.unlit(l)
		}
	}
	ticker := time.NewTicker(h.opts.Interval)
	defer ticker.Stop()
	// round holds those waiting in Settle for the round under way: they
	// are let go when the next one begins.
	var round []chan struct{}
	defer func() {
		for _, done := range round {
			close(done)
		}
		for {
			select {
			case done := <-h.settles:
				close(done)
			default:
				return
			}
		}
	}()
	for {
		for _, done := range round {
			close(done)
		}
		round = round[:0]
		select {
		case <-ctx.Done():
			if server != nil {
				// Every lamp, also those that are closed already: the
				// instruments end at the same moment and close theirs,
				// and which comes first must not decide whether a
				// keyboard is left in the colours of an instrument.
				h.mu.Lock()
				all := slices.Clone(h.lamps)
				h.mu.Unlock()
				for _, l := range all {
					h.leave(server, l)
				}
				server.Close()
			}
			return
		case <-ticker.C:
		case <-h.wake:
		}
		for waiting := true; waiting; {
			select {
			case done := <-h.settles:
				round = append(round, done)
			default:
				waiting = false
			}
		}
		if len(round) > 0 {
			h.poke() // the next round lets them go
		}
		lamps, closed := h.current()
		if server != nil {
			for _, l := range closed {
				h.leave(server, l)
			}
		}
		if off := h.disabled.Load(); off || h.renew.Swap(false) {
			if server != nil {
				// The keyboards are left evenly lit, and their lamps wait
				// for the next server.
				for _, l := range lamps {
					h.rest(server, l)
				}
				server.Close()
				server = nil
				h.connected.Store(false)
				h.log.Info("disconnected from OpenRGB")
			}
			// What was wrong with the server before says nothing of the
			// next one.
			if h.problem.Swap(nil) != nil {
				h.opts.Changed()
			}
			nextTry, announced = time.Time{}, false
			if off {
				continue
			}
		}
		if len(lamps) == 0 {
			continue
		}
		now := time.Now()
		if server == nil {
			if now.Before(nextTry) {
				continue
			}
			nextTry = now.Add(h.opts.Retry)
			s, err := h.opts.Connect()
			if err != nil {
				h.failed(err)
				if !announced {
					announced = true
					h.log.Info("OpenRGB server not available; waiting for it", "error", err)
				}
				continue
			}
			server, announced = s, false
			h.repeats = h.opts.Repeats
			if k, ok := server.(UpdateKeeper); ok && k.KeepsUpdates() {
				h.repeats = nil
			}
			h.connected.Store(true)
			h.problem.Store(nil)
			h.opts.Changed()
			h.log.Info("connected to OpenRGB")
		}
		// Lamps without lights look for them: at once after connecting,
		// then every so often, since a keyboard may show up later. A
		// server that tells when its list changed is asked then, and
		// seldom besides; every lamp looks again then, since the
		// keyboards may be numbered anew.
		every := h.opts.Retry
		if watch, ok := server.(ListWatcher); ok {
			every = h.opts.Rescan
			if watch.ListChanged() {
				for _, l := range lamps {
					l.bound, l.missed = false, false
				}
			}
		}
		fresh := slices.ContainsFunc(lamps, func(l *Lamp) bool { return !l.bound && !l.missed })
		waiting := slices.ContainsFunc(lamps, func(l *Lamp) bool { return !l.bound })
		if fresh || waiting && !now.Before(nextBind) {
			nextBind = now.Add(every)
			if err := h.bind(server, lamps); err != nil {
				drop(err)
				continue
			}
		}
		for _, l := range lamps {
			if l.bound {
				if err := h.send(server, l, time.Now()); err != nil {
					drop(err)
					break
				}
			}
		}
	}
}

// current returns the lamps that are open. The closed ones are forgotten
// and returned too, once, to be left evenly lit.
func (h *Hub) current() (open, closed []*Lamp) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lamps = slices.DeleteFunc(h.lamps, func(l *Lamp) bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.closed {
			closed = append(closed, l)
		}
		return l.closed
	})
	return slices.Clone(h.lamps), closed
}

// leave lights the keys of a lamp evenly, as while HIDI is off, and ends
// the lamp: whatever its instrument still asks to show comes too late.
func (h *Hub) leave(server Server, l *Lamp) {
	l.mu.Lock()
	l.closed = true
	l.scene.Active, l.scene.Pressed, l.dirty = false, nil, true
	l.mu.Unlock()
	if l.bound {
		h.send(server, l, time.Now())
	}
	h.unlit(l)
}

// rest lights the keys of an open lamp evenly and lets go of its
// keyboard; the lamp keeps its scene and lights up again with the next
// server.
func (h *Hub) rest(server Server, l *Lamp) {
	if l.bound {
		l.mu.Lock()
		scene := l.scene
		l.scene.Active, l.scene.Pressed, l.dirty = false, nil, true
		l.mu.Unlock()
		h.send(server, l, time.Now())
		l.mu.Lock()
		l.scene, l.dirty = scene, true
		l.mu.Unlock()
	}
	l.bound, l.missed, l.sent = false, false, nil
	h.unlit(l)
}

// unlit records that a lamp's keyboard no longer shows what the hub
// sends.
func (h *Hub) unlit(l *Lamp) {
	l.mu.Lock()
	was := l.lit
	l.lit, l.painted = false, nil
	l.mu.Unlock()
	if was {
		h.opts.Changed()
	}
}

// bind gives every lamp without lights the keyboard of the server that is
// its device, if there is one.
func (h *Hub) bind(server Server, lamps []*Lamp) error {
	controllers, err := server.Controllers()
	if err != nil {
		return err
	}
	taken := map[int]bool{}
	for _, l := range lamps {
		if l.bound {
			taken[l.index] = true
		}
	}
	for _, l := range lamps {
		if l.bound {
			continue
		}
		for _, c := range controllers {
			if taken[c.Index] || c.Type != openrgb.TypeKeyboard || !h.opts.Matches(c.Location, l.info) {
				continue
			}
			if err := server.SetCustomMode(c.Index); err != nil {
				return err
			}
			l.bound, l.index, l.name, l.sent = true, c.Index, c.Name, nil
			l.keys = make([]ledKey, len(c.LEDs))
			keys := 0
			for i, led := range c.LEDs {
				if code, ok := KeyOfLED(led); ok {
					l.keys[i] = ledKey{code, true}
					keys++
				}
			}
			l.mu.Lock()
			l.dirty, l.absent = true, false
			l.mu.Unlock()
			taken[c.Index] = true
			h.log.Info("key lighting active", "device", l.info.Name, "openrgb", c.Name, "lights", len(c.LEDs), "keys", keys)
			break
		}
		if !l.bound && !l.missed {
			l.missed = true
			h.unlit(l) // it may have had lights before the list changed
			l.mu.Lock()
			l.absent = true
			l.mu.Unlock()
			h.opts.Changed()
			var offered []string
			for _, c := range controllers {
				if c.Type == openrgb.TypeKeyboard {
					offered = append(offered, c.Name+" at "+c.Location)
				}
			}
			h.log.Info("device not found in OpenRGB", "device", l.info.Name, "keyboards", strings.Join(offered, "; "))
		}
	}
	return nil
}

// send sets the lights of a lamp if its scene changed and the colours are
// not what the lights have already, and repeats what was last sent when
// that is due. It returns when the server has taken what was sent.
func (h *Hub) send(server Server, l *Lamp, now time.Time) error {
	l.mu.Lock()
	scene, dirty := l.scene, l.dirty
	l.dirty = false
	l.mu.Unlock()
	// The key of learning mode blinks with HIDI's icon: a scene that
	// shows it is painted anew whenever the blinking turns.
	scene.Blink = blink.Lit(now)
	if scene.blinks() && scene.Blink != l.blinked {
		dirty = true
	}
	if !dirty {
		if l.sent == nil || l.repeated >= len(h.repeats) || now.Sub(l.sentAt) < h.repeats[l.repeated] {
			return nil
		}
		l.repeated++
		if err := server.SetLEDs(l.index, l.sent); err != nil {
			return err
		}
		return h.sync(server, l)
	}
	c := *h.colours.Load()
	painted, rest := Paint(scene, c), restColour(scene, c)
	l.blinked = scene.Blink
	colours := make([]openrgb.RGB, len(l.keys))
	for i, key := range l.keys {
		switch colour, bound := painted[key.code]; {
		case !key.isKey:
			// A light that is not under a key stays dark.
		case bound:
			colours[i] = openrgb.RGB(colour)
		default:
			colours[i] = openrgb.RGB(rest)
		}
	}
	if slices.Equal(colours, l.sent) {
		return nil
	}
	if err := server.SetLEDs(l.index, colours); err != nil {
		return err
	}
	l.sent, l.sentAt, l.repeated = colours, now, 0
	l.mu.Lock()
	l.lit, l.painted, l.rest = true, painted, rest
	l.mu.Unlock()
	h.opts.Changed()
	// Not before the server has taken this: what comes next is then the
	// newest scene, not one of a row that waits for the keyboard.
	return h.sync(server, l)
}

// sync waits until the server has taken what was sent to a lamp's
// keyboard. A keyboard that takes long, or a server busy with other
// hardware, keeps the connection: only the wait ends.
func (h *Hub) sync(server Server, l *Lamp) error {
	err := server.Sync(l.index)
	if errors.Is(err, openrgb.ErrNoAnswer) {
		h.log.Debug("OpenRGB is responding slowly", "device", l.info.Name)
		return nil
	}
	return err
}
