package output

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// This file gives the endpoints of a [Router] raw MIDI ports: the
// sequencer's side of the raw MIDI devices that the kernel module
// snd-virmidi makes, for programs that read raw MIDI devices only, and not
// the ports of other programs, which is how Bitwig Studio reads MIDI on
// Linux.
//
// A program that reads such a device knows it by its place in the list of
// devices, so which instrument is on which port has to be the same from one
// start to the next. The devices, though, arrive in an order that is
// anybody's guess, a moment apart from each other. So what a device gets
// never depends on when it came:
//
//   - A port the user chose for a device is that device's, whatever
//     another one was given before.
//   - A device that was given a port owns it from then on. It has it back
//     as soon as it is there, also from one that borrowed it.
//   - A device without a port of its own waits until no device has arrived
//     for a moment. Those that wait are then served in the order of their
//     names: with a port nobody owns, which they own from then on, or else
//     with one whose owner is not here, which they borrow. What was
//     borrowed is remembered as well, and borrowed again.

// RawMode says how endpoints come by raw MIDI ports.
type RawMode int

const (
	// RawOff gives no endpoint a raw MIDI port.
	RawOff RawMode = iota
	// RawAutomatic gives every endpoint one, but for those the user
	// chose otherwise for.
	RawAutomatic
	// RawManual gives one only to the endpoints the user chose one for.
	RawManual
)

// What the user can choose for one device, beside the number of a port,
// which counts from 1 in the order of the ports' addresses. The number
// stays the same when the cards the ports are on get other numbers.
const (
	// RawByMode leaves it to the [RawMode].
	RawByMode = 0
	// RawNone gives the device no raw MIDI port.
	RawNone = -1
)

// RawDevice is the device an endpoint plays for, as far as it takes to
// know it again at the next start.
type RawDevice struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Location string `json:"location,omitempty"`
}

// RawWish is what the router needs to know of the device of an endpoint:
// which one it is, and what the user chose for it, a port's number,
// [RawByMode] or [RawNone].
type RawWish struct {
	Device RawDevice
	Port   int
}

// RawMemory is which raw MIDI port a device had last, by its number. A
// lent one belongs to another device, which was not there.
type RawMemory struct {
	RawDevice
	Port int  `json:"port"`
	Lent bool `json:"lent,omitempty"`
}

// rawSettle is how long nothing has to arrive, no device and no raw MIDI
// port, before ports are given to devices that own none.
const rawSettle = 1500 * time.Millisecond

// rawState is what a router keeps to give out raw MIDI ports. The router's
// lock guards it, and what its functions are is set before there are
// endpoints.
type rawState struct {
	mode RawMode
	// memory is what every device had last, those that are not here too.
	memory []RawMemory
	// save keeps the memory for the next start.
	save func([]RawMemory)
	// wishes tells of the devices of the endpoints, by the endpoints'
	// names.
	wishes func() map[string]RawWish
	// changed is called when an endpoint has another port, or there are
	// other ports.
	changed func()
	// ports are the raw MIDI ports there are, in their order, once looked
	// says that they were listed. arrived is when the last endpoint came,
	// and moved when the ports last changed.
	ports          []Port
	looked         bool
	arrived, moved time.Time
	now            func() time.Time
}

// rawSide is what a router keeps of one endpoint for its raw MIDI port.
type rawSide struct {
	device RawDevice
	known  bool // the device was told by the wishes
	wish   int
	// raw is the ID of the port the endpoint was given, and rawName its
	// name; both are empty while it has none.
	raw, rawName string
	// told is why it has none, as was logged, to say it once.
	told string
}

// SetRawMode changes how the endpoints come by raw MIDI ports; see
// [RawMode]. An endpoint that is to have none any more lets go of its
// port.
func (r *Router) SetRawMode(mode RawMode) {
	r.mu.Lock()
	r.mode = mode
	r.mu.Unlock()
	r.Sync()
}

// SetRawMemory gives the router what it remembered at the last start of
// which device had which raw MIDI port. save is called with all of it
// whenever it changes, one call at a time, and must not call the router.
// It is to be called before an endpoint is added.
func (r *Router) SetRawMemory(memory []RawMemory, save func([]RawMemory)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.memory, r.save = slices.Clone(memory), save
}

// FollowRaw connects the router with who knows the devices: wishes returns
// them, by the names the endpoints were added with, and is called at
// every [Router.Sync], without the router's lock; changed is called
// whenever [Router.RawPort] or [Router.RawPorts] would say something else,
// and must return quickly. Either may be nil. It is to be called before an
// endpoint is added.
func (r *Router) FollowRaw(wishes func() map[string]RawWish, changed func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.wishes, r.changed = wishes, changed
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

// RawPorts returns how the endpoints come by raw MIDI ports, and the names
// of those ports as they last were, in the order that numbers them.
func (r *Router) RawPorts() (RawMode, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	names := make([]string, len(r.ports))
	for i, p := range r.ports {
		names[i] = p.Name
	}
	return r.mode, names
}

// giveRaw brings the raw MIDI ports of the endpoints in line with the ports
// there are, the mode and the wishes. It reports whether what is remembered
// changed, and whether what is there or who has it did. The caller holds
// r.mu.
func (r *Router) giveRaw(ports []Port, wishes map[string]RawWish) (remembered, changed bool) {
	var raw []Port
	for _, p := range ports {
		if IsRawBridge(p) {
			raw = append(raw, p)
		}
	}
	slices.SortFunc(raw, func(a, b Port) int { return cmp.Compare(addrOrder(a.ID), addrOrder(b.ID)) })
	now := r.now()
	if !slices.Equal(raw, r.ports) {
		// The first look finds what is there; a change later may be the
		// module being loaded, with more ports to come.
		if r.looked {
			r.moved = now
		}
		r.ports, changed = raw, true
	}
	r.looked = true

	endpoints := make([]*routed, 0, len(r.endpoints))
	for e := range r.endpoints {
		endpoints = append(endpoints, e)
	}
	slices.SortFunc(endpoints, func(a, b *routed) int { return cmp.Compare(a.name, b.name) })
	g := &rawGiver{r: r, endpoints: endpoints, changed: changed}
	before := slices.Clone(r.memory)
	g.meet(wishes)
	g.release()
	if r.mode != RawOff && now.Sub(r.moved) >= rawSettle {
		g.keep()
		g.chosen()
		if r.mode == RawAutomatic {
			settled := now.Sub(r.arrived) >= rawSettle
			if settled {
				g.inherit()
			}
			g.owners()
			if settled {
				g.others()
			}
		}
	}
	return !slices.Equal(before, r.memory), g.changed
}

// rawGiver gives out the raw MIDI ports once: its methods are the steps of
// [Router.giveRaw]. It works under the router's lock.
type rawGiver struct {
	r         *Router
	endpoints []*routed // in the order of their names
	changed   bool
}

// meet takes in which device every endpoint plays for and what the user
// chose for it. Two devices nothing tells apart are numbered.
func (g *rawGiver) meet(wishes map[string]RawWish) {
	for _, e := range g.endpoints {
		w, ok := wishes[e.name]
		if ok {
			e.wish = w.Port
		}
		if e.known || !ok && e.device != (RawDevice{}) {
			continue
		}
		if !ok {
			w.Device = RawDevice{Name: e.name}
		}
		e.device, e.known = RawDevice{}, ok
		device := w.Device
		for n := 2; g.here(device); n++ {
			device.Location = w.Device.Location + " #" + strconv.Itoa(n)
		}
		e.device = device
	}
}

// here reports whether an endpoint plays for the device.
func (g *rawGiver) here(d RawDevice) bool {
	return slices.ContainsFunc(g.endpoints, func(e *routed) bool { return e.device == d })
}

// memoryOf returns what is remembered of a device, or nil.
func (g *rawGiver) memoryOf(d RawDevice) *RawMemory {
	if i := slices.IndexFunc(g.r.memory, func(m RawMemory) bool { return m.RawDevice == d }); i >= 0 {
		return &g.r.memory[i]
	}
	return nil
}

// owns reports whether the endpoint's device owns a port.
func (g *rawGiver) owns(e *routed) bool {
	m := g.memoryOf(e.device)
	return m != nil && !m.Lent
}

// note remembers that a device has a port. A port has one owner, and one
// device that borrowed it last.
func (g *rawGiver) note(d RawDevice, port int, lent bool) {
	g.r.memory = slices.DeleteFunc(g.r.memory, func(m RawMemory) bool {
		return m.RawDevice != d && m.Port == port && m.Lent && lent
	})
	if !lent {
		for i := range g.r.memory {
			if m := &g.r.memory[i]; m.RawDevice != d && m.Port == port {
				m.Lent = true
			}
		}
	}
	if m := g.memoryOf(d); m != nil {
		m.Port, m.Lent = port, lent
	} else {
		g.r.memory = append(g.r.memory, RawMemory{RawDevice: d, Port: port, Lent: lent})
	}
}

// holders returns the endpoints that have a port.
func (g *rawGiver) holders(id string) []*routed {
	var out []*routed
	for _, e := range g.endpoints {
		if e.raw == id {
			out = append(out, e)
		}
	}
	return out
}

func (g *rawGiver) free(i int) bool { return len(g.holders(g.r.ports[i].ID)) == 0 }

// let has an endpoint let go of its port, and reports whether it did.
func (g *rawGiver) let(e *routed) bool {
	if d, ok := e.Connector.(Disconnector); ok {
		if err := d.Disconnect(e.raw); err != nil {
			g.r.log.Warn("letting go of the raw MIDI port failed; trying again", "instrument", e.name, "port", e.rawName, "error", err)
			return false
		}
	}
	e.raw, e.rawName = "", ""
	g.changed = true
	return true
}

// give connects an endpoint to the port with a place in the list, and
// remembers it as the device's own or as lent.
func (g *rawGiver) give(e *routed, i int, lent bool) {
	p := g.r.ports[i]
	if _, err := e.Connect(p.ID); err != nil {
		g.tell(e, "connecting to the raw MIDI port failed", "port", p.Name, "error", err)
		return
	}
	e.raw, e.rawName, e.told = p.ID, p.Name, ""
	g.changed = true
	g.note(e.device, i+1, lent)
	g.r.log.Info("the instrument is a raw MIDI device too", "instrument", e.name, "port", p.Name)
}

// tell logs once why an endpoint has no port.
func (g *rawGiver) tell(e *routed, why string, args ...any) {
	if e.told != why {
		e.told = why
		g.r.log.Warn(why, append([]any{"instrument", e.name}, args...)...)
	}
}

// release takes the ports back that are gone or that an endpoint is not to
// have any more.
func (g *rawGiver) release() {
	mode := g.r.mode
	for _, e := range g.endpoints {
		if e.wish == RawNone && mode != RawOff {
			// The port the device had is anybody's.
			g.r.memory = slices.DeleteFunc(g.r.memory, func(m RawMemory) bool { return m.RawDevice == e.device })
		}
		if e.raw == "" {
			continue
		}
		if !slices.ContainsFunc(g.r.ports, func(p Port) bool { return p.ID == e.raw }) {
			g.r.log.Info("the raw MIDI port is gone", "instrument", e.name, "port", e.rawName)
			e.raw, e.rawName = "", ""
			g.changed = true
			continue
		}
		if mode == RawOff || e.wish == RawNone || mode == RawManual && e.wish == RawByMode {
			g.let(e)
		}
	}
}

// keep connects again whoever has a port, which is harmless, and puts back
// a connection someone removed by hand. Of two that were given the same
// port by the user's choice, which is no more for one of them, one keeps
// it.
func (g *rawGiver) keep() {
	for _, e := range g.endpoints {
		if e.raw == "" {
			continue
		}
		if e.wish == RawByMode && slices.ContainsFunc(g.holders(e.raw), func(o *routed) bool {
			switch {
			case o == e:
				return false
			case o.wish > 0 || g.owns(o) != g.owns(e):
				return o.wish > 0 || g.owns(o)
			}
			return o.name < e.name
		}) {
			g.let(e)
			continue
		}
		e.Connect(e.raw)
	}
}

// chosen gives the ports the user chose. Whoever was given one of them
// without a choice makes room, and two devices the user chose one port for
// share it.
func (g *rawGiver) chosen() {
	for _, e := range g.endpoints {
		if e.wish <= 0 {
			continue
		}
		there := e.wish <= len(g.r.ports)
		if e.raw != "" {
			if there && g.r.ports[e.wish-1].ID == e.raw {
				// Chosen while the device had it already: its own now.
				g.note(e.device, e.wish, false)
				continue
			}
			if !g.let(e) {
				continue
			}
		}
		if !there {
			g.tell(e, "the raw MIDI port chosen for the instrument is not there", "chosen", e.wish, "raw ports", len(g.r.ports))
			continue
		}
		if g.clear(e.wish-1, func(o *routed) bool { return o.wish == RawByMode }) {
			g.give(e, e.wish-1, false)
		}
	}
}

// clear has those who hold a port and may be moved let go of it, and
// reports whether all of them did.
func (g *rawGiver) clear(i int, may func(*routed) bool) bool {
	done := true
	for _, o := range g.holders(g.r.ports[i].ID) {
		if may(o) && !g.let(o) {
			done = false
		}
	}
	return done
}

// inherit has a device nothing is remembered of take over from one of its
// kind that is not here: it is most likely the same one, plugged in
// elsewhere. HIDI 2.1 remembered the names of the MIDI devices alone.
func (g *rawGiver) inherit() {
	for _, e := range g.endpoints {
		if e.wish != RawByMode || g.memoryOf(e.device) != nil {
			continue
		}
		i := slices.IndexFunc(g.r.memory, func(m RawMemory) bool {
			return m.Type == "" && m.Location == "" && m.Name == e.name && !g.here(m.RawDevice)
		})
		if i < 0 {
			i = slices.IndexFunc(g.r.memory, func(m RawMemory) bool {
				return m.Name == e.device.Name && m.Type == e.device.Type && !g.here(m.RawDevice)
			})
		}
		if i >= 0 {
			g.r.memory[i].RawDevice = e.device
		}
	}
}

// waits reports whether an endpoint is to be given a port and has none.
func waits(e *routed) bool { return e.raw == "" && e.wish == RawByMode }

// owners gives the devices that own a port theirs, from one that borrowed
// it where need be.
func (g *rawGiver) owners() {
	for _, e := range g.endpoints {
		if !waits(e) || !g.owns(e) {
			continue
		}
		i := g.memoryOf(e.device).Port - 1
		if i < 0 || i >= len(g.r.ports) {
			continue
		}
		if g.clear(i, func(o *routed) bool { return o.wish == RawByMode && !g.owns(o) }) && g.free(i) {
			g.give(e, i, false)
		}
	}
}

// others gives ports to the devices that are left: first what they
// borrowed last, then what nobody owns, and then what belongs to one that
// is not here.
func (g *rawGiver) others() {
	for _, e := range g.endpoints {
		if m := g.memoryOf(e.device); waits(e) && m != nil && m.Lent && m.Port >= 1 && m.Port <= len(g.r.ports) && g.free(m.Port-1) {
			g.give(e, m.Port-1, true)
		}
	}
	for _, e := range g.endpoints {
		if !waits(e) {
			continue
		}
		unowned, free := -1, -1
		for i := range g.r.ports {
			if !g.free(i) {
				continue
			}
			if free < 0 {
				free = i
			}
			if unowned < 0 && !slices.ContainsFunc(g.r.memory, func(m RawMemory) bool { return m.Port == i+1 && !m.Lent }) {
				unowned = i
			}
		}
		switch {
		case unowned >= 0:
			g.give(e, unowned, false)
		case free >= 0:
			g.give(e, free, true)
		default:
			g.tell(e, "no free raw MIDI port for the instrument; snd-virmidi makes at most 4 on a card: modprobe snd-virmidi enable=1,1 midi_devs=4,4 makes 8", "raw ports", len(g.r.ports))
		}
	}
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
