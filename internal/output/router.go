package output

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Router keeps endpoints connected to the existing ports the user chose,
// such as the output of a hardware MIDI interface. A port that appears
// later, or disappears and comes back, is connected when it is there, so a
// MIDI interface can be plugged in at any time.
//
// The router looks at the list of ports at intervals instead of waiting
// for announcements. Connecting what is connected already is harmless, so
// it needs to remember nothing to be correct.
type Router struct {
	list  func() ([]Port, error)
	match func(Port) bool
	log   *slog.Logger

	// syncing is held for all of a Sync, so that the newest wishes and the
	// newest memory are what counts when two overlap. It comes before mu.
	syncing sync.Mutex

	mu   sync.Mutex // guards what follows, and match
	none bool       // no port is chosen; see Choose
	rawState
	endpoints map[*routed]struct{}
	listErr   string // the last failure to list ports that was logged
}

// NewRouter returns a router that connects every endpoint it is given to
// every port that list returns and match accepts.
func NewRouter(list func() ([]Port, error), match func(Port) bool, log *slog.Logger) *Router {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Router{list: list, match: match, log: log, endpoints: map[*routed]struct{}{}, rawState: rawState{now: time.Now}}
}

// SetMatch changes which ports the endpoints are connected to, and brings
// the connections in line at once: new ones are made, and those to ports
// that are no longer chosen are ended where the endpoint can end them.
func (r *Router) SetMatch(match func(Port) bool) {
	r.mu.Lock()
	r.match = match
	r.mu.Unlock()
	r.Sync()
}

// Choose is SetMatch for the ports a user named; see [MatchPorts]. With
// none named, an endpoint that cannot be connected to ports is no cause
// for complaint.
func (r *Router) Choose(patterns []string) {
	r.mu.Lock()
	r.none = len(patterns) == 0
	r.mu.Unlock()
	r.SetMatch(MatchPorts(patterns))
}

// MatchPorts returns a match function for the ports a user named. A
// pattern selects a port if it is the port's ID, or if the port's name
// contains it, ignoring case.
func MatchPorts(patterns []string) func(Port) bool {
	return func(p Port) bool {
		name := strings.ToLower(p.Name)
		for _, pattern := range patterns {
			if pattern == p.ID || strings.Contains(name, strings.ToLower(pattern)) {
				return true
			}
		}
		return false
	}
}

// routed is an endpoint the router looks after.
type routed struct {
	Connector
	router *Router
	name   string
	// connected and failed hold what was logged, by port ID, so that it
	// is said once and not at every look.
	connected map[string]string // port ID to port name
	failed    map[string]bool
	rawSide
	// own is the endpoint's line while it shares no port with another,
	// and line the one it sends on: see [Router.share].
	own  *Line
	line atomic.Pointer[Line]
}

// Line implements [Shared].
func (e *routed) Line() *Line { return e.line.Load() }

// Close stops the router from looking after the endpoint, and closes it.
func (e *routed) Close() error {
	e.router.mu.Lock()
	delete(e.router.endpoints, e)
	e.router.mu.Unlock()
	return e.Connector.Close()
}

// Add puts an endpoint under the router's care, connects it to the ports
// that are there now, and returns the endpoint to use in its place.
// Closing that one ends the care. An endpoint that cannot be connected to
// ports is returned as it is.
func (r *Router) Add(name string, e Endpoint) Endpoint {
	c, ok := e.(Connector)
	if !ok {
		r.mu.Lock()
		none := r.none
		r.mu.Unlock()
		if !none {
			r.log.Warn("this kind of MIDI device cannot be connected to existing ports", "instrument", name)
		}
		return e
	}
	added := &routed{Connector: c, router: r, name: name, connected: map[string]string{}, failed: map[string]bool{}, own: NewLine()}
	added.line.Store(added.own)
	r.mu.Lock()
	r.endpoints[added] = struct{}{}
	r.arrived = r.now()
	r.mu.Unlock()
	r.Sync()
	if receiver, ok := e.(Receiver); ok {
		// Keep what the endpoint can do besides sending.
		return routedReceiver{added, receiver}
	}
	return added
}

// routedReceiver is a routed endpoint that also receives.
type routedReceiver struct {
	*routed
	Receiver
}

// Run calls [Router.Sync] at every interval until ctx is cancelled.
func (r *Router) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.Sync()
		}
	}
}

// Sync connects every endpoint to every chosen port that exists now, and
// disconnects it from the ports that are no longer chosen where the
// endpoint can end a connection.
func (r *Router) Sync() {
	r.syncing.Lock()
	defer r.syncing.Unlock()
	// What the devices are and wish is asked for, and what changed is said
	// and saved, without the lock: that may take its time.
	r.mu.Lock()
	ask, save, changed := r.wishes, r.save, r.changed
	r.mu.Unlock()
	var wishes map[string]RawWish
	if ask != nil {
		wishes = ask()
	}
	remembered, moved := r.sync(wishes)
	if remembered != nil && save != nil {
		save(remembered)
	}
	if moved && changed != nil {
		changed()
	}
}

// sync is [Router.Sync] under the lock. It returns what is remembered of
// the raw MIDI ports, if that changed, and whether anything about them did.
func (r *Router) sync(wishes map[string]RawWish) (remembered []RawMemory, moved bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.endpoints) == 0 {
		return nil, false
	}
	ports, err := r.list()
	if err != nil {
		if r.listErr != err.Error() {
			r.listErr = err.Error()
			r.log.Warn("MIDI ports cannot be listed", "error", err)
		}
		return nil, false
	}
	r.listErr = ""

	chosen, there := map[string]string{}, map[string]bool{}
	for _, p := range ports {
		there[p.ID] = true
		if r.match(p) {
			chosen[p.ID] = p.Name
		}
	}
	noted, moved := r.giveRaw(ports, wishes)
	if noted {
		remembered = append([]RawMemory{}, r.memory...)
	}
	for e := range r.endpoints {
		for id, name := range e.connected {
			if _, still := chosen[id]; still {
				continue
			}
			if !there[id] {
				delete(e.connected, id)
				r.log.Info("MIDI port is gone", "instrument", e.name, "port", name)
				continue
			}
			// The port is there and no longer chosen. One that cannot be
			// let go of stays connected, and is tried again the next
			// time: forgotten, the instrument would go on sending to it
			// with nobody to know.
			if d, ok := e.Connector.(Disconnector); ok {
				if err := d.Disconnect(id); err != nil {
					r.log.Warn("disconnecting from the MIDI port failed; trying again", "instrument", e.name, "port", name, "error", err)
					continue
				}
			}
			delete(e.connected, id)
			r.log.Info("disconnected from MIDI port", "instrument", e.name, "port", name)
		}
		for id := range e.failed {
			if _, there := chosen[id]; !there {
				delete(e.failed, id)
			}
		}
		for id, name := range chosen {
			_, err := e.Connect(id)
			switch {
			case err != nil:
				if !e.failed[id] {
					e.failed[id] = true
					r.log.Warn("connecting to the MIDI port failed", "instrument", e.name, "port", name, "error", err)
				}
			case e.connected[id] != name:
				// Also after a connection someone removed by hand:
				// HIDI puts it back and says so once.
				delete(e.failed, id)
				e.connected[id] = name
				r.log.Info("connected to MIDI port", "instrument", e.name, "port", name, "id", id)
			}
		}
	}
	r.share()
	return remembered, moved
}

// share puts the endpoints that are connected to the same port on one line:
// what they send there goes through one MIDI connection. The caller holds
// r.mu.
func (r *Router) share() {
	endpoints := make([]*routed, 0, len(r.endpoints))
	for e := range r.endpoints {
		endpoints = append(endpoints, e)
	}
	slices.SortFunc(endpoints, func(a, b *routed) int { return cmp.Compare(a.name, b.name) })
	lines := make([]*Line, len(endpoints)) // of each endpoint
	of := map[string]*Line{}               // of each port
	for i, e := range endpoints {
		lines[i] = e.own
		join := func(port string) {
			other, taken := of[port]
			if !taken {
				of[port] = lines[i]
				return
			}
			// Two that were apart so far may meet in this endpoint.
			mine := lines[i]
			for j := range lines[:i+1] {
				if lines[j] == mine {
					lines[j] = other
				}
			}
			for p, l := range of {
				if l == mine {
					of[p] = other
				}
			}
		}
		// In order, for the lines to be the same ones at every look.
		for _, port := range slices.Sorted(maps.Keys(e.connected)) {
			join(port)
		}
		if e.raw != "" {
			join(e.raw)
		}
	}
	for i, e := range endpoints {
		e.line.Store(lines[i])
	}
}
