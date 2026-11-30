package output

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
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

	mu   sync.Mutex // guards what follows, and match
	none bool       // no port is chosen; see Choose
	raw  bool       // each endpoint gets a raw MIDI port; see SetRaw
	// remembered is which raw MIDI port each endpoint had, by its name,
	// as its place among the raw MIDI ports; remember keeps it for the
	// next start. See SetRawMemory.
	remembered map[string]int
	remember   func(map[string]int)
	endpoints  map[*routed]struct{}
	listErr    string // the last failure to list ports that was logged
}

// SetRaw turns on or off that every endpoint also sends to a port of its
// own among those that are raw MIDI devices on their other side (see
// [IsRawBridge]): for programs that read raw MIDI devices only, and not
// the ports of other programs, which is how Bitwig Studio reads MIDI on
// Linux. Each endpoint takes the free one with the lowest address, and
// keeps it for as long as both are there. Turned off, the endpoints let go
// of them.
func (r *Router) SetRaw(on bool) {
	r.mu.Lock()
	r.raw = on
	r.mu.Unlock()
	r.Sync()
}

// SetRawMemory gives the router what it remembered of the raw MIDI ports:
// which one each endpoint had, by the endpoint's name, as the port's place
// among the raw MIDI ports in the order of their addresses (the first is
// 0). A place stays the same when the cards the ports are on get other
// numbers. An endpoint gets its own port back whenever that one is free;
// another one takes a port no endpoint remembers before one that is
// remembered, so that a device that is unplugged, or left out, finds its
// port free when it comes back. save is called with all that is
// remembered whenever it changes, and must not call the router.
func (r *Router) SetRawMemory(remembered map[string]int, save func(map[string]int)) {
	r.mu.Lock()
	r.remembered = maps.Clone(remembered)
	if r.remembered == nil {
		r.remembered = map[string]int{}
	}
	r.remember = save
	r.mu.Unlock()
}

// IsRawBridge reports whether a port is the sequencer's side of a raw MIDI
// device that the kernel module snd-virmidi made: what is sent to the
// port can be read from the raw device, as a hardware interface's input.
// Its client is called "Virtual Raw MIDI" and its port "VirMIDI", followed
// by the card and the device ("VirMIDI 2-0").
func IsRawBridge(p Port) bool {
	return strings.Contains(p.Name, "VirMIDI")
}

// RawPort returns the name of the raw MIDI port an endpoint was given,
// by the name it was added with; empty while it has none.
func (r *Router) RawPort(name string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	for e := range r.endpoints {
		if e.name == name {
			return e.rawName
		}
	}
	return ""
}

// NewRouter returns a router that connects every endpoint it is given to
// every port that list returns and match accepts.
func NewRouter(list func() ([]Port, error), match func(Port) bool, log *slog.Logger) *Router {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Router{list: list, match: match, log: log, endpoints: map[*routed]struct{}{}, remembered: map[string]int{}}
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
	// raw is the ID of the raw MIDI port the endpoint was given, and
	// rawName its name; noRaw says that none was free, as was logged.
	raw, rawName string
	noRaw        bool
}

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
	added := &routed{Connector: c, router: r, name: name, connected: map[string]string{}, failed: map[string]bool{}}
	r.mu.Lock()
	r.endpoints[added] = struct{}{}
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
	// What is remembered is saved once the lock is let go of: the saving
	// may take its time.
	var save map[string]int
	var remember func(map[string]int)
	defer func() {
		if save != nil {
			remember(save)
		}
	}()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.endpoints) == 0 {
		return
	}
	ports, err := r.list()
	if err != nil {
		if r.listErr != err.Error() {
			r.listErr = err.Error()
			r.log.Warn("MIDI ports cannot be listed", "error", err)
		}
		return
	}
	r.listErr = ""

	chosen, there := map[string]string{}, map[string]bool{}
	for _, p := range ports {
		there[p.ID] = true
		if r.match(p) {
			chosen[p.ID] = p.Name
		}
	}
	if r.giveRaw(ports, there) && r.remember != nil {
		save, remember = maps.Clone(r.remembered), r.remember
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
}

// giveRaw hands out the raw MIDI ports while that is on: an endpoint whose
// port is gone gets another, and one without gets its own port back where
// that is free, or else the free port with the lowest address that no
// endpoint remembers, or else any free one; endpoints are served in the
// order of their names. Turned off, every endpoint lets go of its port.
// It reports whether what is remembered changed. The caller holds r.mu.
func (r *Router) giveRaw(ports []Port, there map[string]bool) (changed bool) {
	var raw []Port
	for _, p := range ports {
		if IsRawBridge(p) {
			raw = append(raw, p)
		}
	}
	slices.SortFunc(raw, func(a, b Port) int { return cmp.Compare(addrOrder(a.ID), addrOrder(b.ID)) })
	endpoints := make([]*routed, 0, len(r.endpoints))
	for e := range r.endpoints {
		endpoints = append(endpoints, e)
	}
	slices.SortFunc(endpoints, func(a, b *routed) int { return cmp.Compare(a.name, b.name) })

	taken := map[string]bool{}
	for _, e := range endpoints {
		switch {
		case e.raw == "":
		case !r.raw || !there[e.raw]:
			if r.raw {
				r.log.Info("the raw MIDI port is gone", "instrument", e.name, "port", e.rawName)
			} else if d, ok := e.Connector.(Disconnector); ok {
				if err := d.Disconnect(e.raw); err != nil {
					r.log.Warn("letting go of the raw MIDI port failed; trying again", "instrument", e.name, "port", e.rawName, "error", err)
					taken[e.raw] = true
					continue
				}
			}
			e.raw, e.rawName = "", ""
		default:
			taken[e.raw] = true
		}
	}
	if !r.raw {
		return false
	}
	// Places that some endpoint remembers as its own, whether it is here
	// or not.
	claimed := map[int]bool{}
	for _, place := range r.remembered {
		claimed[place] = true
	}
	free := func(place int) bool { return place >= 0 && place < len(raw) && !taken[raw[place].ID] }
	// give connects an endpoint to the port at a place, and remembers it
	// as the endpoint's unless the port is only lent.
	give := func(e *routed, place int, lent bool) bool {
		p := raw[place]
		if _, err := e.Connect(p.ID); err != nil {
			r.log.Warn("connecting to the raw MIDI port failed", "instrument", e.name, "port", p.Name, "error", err)
			return false
		}
		taken[p.ID] = true
		e.raw, e.rawName, e.noRaw = p.ID, p.Name, false
		if was, ok := r.remembered[e.name]; !lent && (!ok || was != place) {
			r.remembered[e.name] = place
			changed = true
		}
		r.log.Info("the instrument is a raw MIDI device too", "instrument", e.name, "port", p.Name)
		return true
	}
	var waiting []*routed
	for _, e := range endpoints {
		switch place, ok := r.remembered[e.name]; {
		case e.raw != "":
			// Connecting again is harmless, and puts back a connection
			// someone removed by hand.
			e.Connect(e.raw)
		case ok && free(place) && give(e, place, false):
		default:
			waiting = append(waiting, e)
		}
	}
	for _, e := range waiting {
		place, lent := -1, false
		for i := range raw {
			if !taken[raw[i].ID] && !claimed[i] {
				place = i
				break
			}
		}
		if place < 0 {
			// Every free port is remembered by an endpoint that is not
			// here: one is lent, and not remembered for this one, so
			// that the other has it back when it comes.
			place, lent = slices.IndexFunc(raw, func(p Port) bool { return !taken[p.ID] }), true
		}
		if place < 0 {
			if !e.noRaw {
				e.noRaw = true
				r.log.Warn("no free raw MIDI port for the instrument; snd-virmidi makes at most 4 on a card: modprobe snd-virmidi enable=1,1 midi_devs=4,4 makes 8", "instrument", e.name, "raw ports", len(raw))
			}
			continue
		}
		give(e, place, lent)
	}
	return changed
}

// addrOrder orders port addresses written "client:port" by their numbers;
// an ID that is not one sorts last.
func addrOrder(id string) int {
	client, port, ok := strings.Cut(id, ":")
	c, err1 := strconv.Atoi(client)
	p, err2 := strconv.Atoi(port)
	if !ok || err1 != nil || err2 != nil {
		return 1 << 30
	}
	return c<<8 | p
}
