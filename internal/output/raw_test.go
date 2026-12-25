package output

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// rawPortsAt are n raw MIDI ports, the first on the client given.
func rawPortsAt(client, n int) []Port {
	out := make([]Port, n)
	for i := range out {
		out[i] = Port{ID: fmt.Sprintf("%d:0", client+i), Name: fmt.Sprintf("Virtual Raw MIDI 2-%d: VirMIDI 2-%d", i, i)}
	}
	return out
}

// rawRig is a router with devices that come and go, a clock that is moved
// by hand, and a memory that outlives a restart.
type rawRig struct {
	t      *testing.T
	s      *system
	r      *Router
	log    *bytes.Buffer
	time   time.Time
	wishes map[string]RawWish
	ends   map[string]Endpoint
	conns  map[string]*fakeDisconnector
	memory []RawMemory
	mode   RawMode
	// changes counts the calls that say something changed.
	changes int
}

func newRawRig(t *testing.T, ports ...Port) *rawRig {
	g := &rawRig{t: t, s: &system{ports: ports}, time: time.Unix(1000, 0), mode: RawAutomatic}
	g.restart()
	return g
}

// restart is HIDI stopping and starting again, with no device yet. What
// the user chose stays.
func (g *rawRig) restart() {
	g.r, g.log = newTestRouter(g.s)
	g.r.now = func() time.Time { return g.time }
	g.ends, g.conns = map[string]Endpoint{}, map[string]*fakeDisconnector{}
	if g.wishes == nil {
		g.wishes = map[string]RawWish{}
	}
	g.r.SetRawMemory(g.memory, func(m []RawMemory) { g.memory = m })
	g.r.FollowRaw(func() map[string]RawWish { return maps.Clone(g.wishes) }, func() { g.changes++ })
	g.r.SetRawMode(g.mode)
}

func (g *rawRig) add(names ...string) {
	for _, name := range names {
		if _, known := g.wishes[name]; !known {
			g.wishes[name] = RawWish{Device: RawDevice{Name: name, Type: "keyboard", Location: "at " + name}}
		}
		g.conns[name] = &fakeDisconnector{}
		g.ends[name] = g.r.Add(name, g.conns[name])
	}
}

func (g *rawRig) remove(name string) {
	g.ends[name].Close()
	delete(g.ends, name)
	g.r.Sync()
}

func (g *rawRig) choose(name string, port int) {
	w := g.wishes[name]
	w.Port = port
	g.wishes[name] = w
	g.r.Sync()
}

// settle lets enough time pass for everything to be given out.
func (g *rawRig) settle() {
	for range 3 {
		g.time = g.time.Add(time.Second)
		g.r.Sync()
	}
}

// has says who has which port, by its number, 0 for none, and checks that
// the connections made are those.
func (g *rawRig) has() string {
	g.t.Helper()
	_, names := g.r.RawPorts()
	var out []string
	for _, name := range slices.Sorted(maps.Keys(g.ends)) {
		at := slices.Index(names, g.r.RawPort(name)) + 1
		out = append(out, fmt.Sprintf("%s%d", name, at))
		var want []string
		if at > 0 {
			want = []string{g.s.ports[at-1].ID}
		}
		if got := slices.Sorted(maps.Keys(g.conns[name].connected)); !slices.Equal(got, want) {
			g.t.Errorf("%s is connected to %v, want %v", name, got, want)
		}
	}
	return strings.Join(out, " ")
}

func (g *rawRig) want(when, want string) {
	g.t.Helper()
	if got := g.has(); got != want {
		g.t.Fatalf("%s: %s, want %s\nremembered: %+v\n%s", when, got, want, g.memory, g.log)
	}
}

// Devices that have never been here get ports in the order of their names,
// in whatever order they arrive.
func TestRawFirstStart(t *testing.T) {
	for range 50 {
		g := newRawRig(t, append(rawPortsAt(24, 3), synth)...)
		names := []string{"C", "A", "B", "D"}
		rand.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		for _, name := range names {
			g.add(name)
			g.want("before all of them came", strings.Join(slices.Collect(func(yield func(string) bool) {
				for _, n := range slices.Sorted(maps.Keys(g.ends)) {
					if !yield(n + "0") {
						return
					}
				}
			}), " "))
			g.time = g.time.Add(300 * time.Millisecond)
		}
		g.settle()
		g.want("at the first start", "A1 B2 C3 D0")
		if n := strings.Count(g.log.String(), "no free raw MIDI port"); n != 1 {
			t.Errorf("that there is none for D was said %d times", n)
		}
	}
}

// The devices are the same and arrive in another order at every start:
// each has the port it had, also with more devices than ports, with ports
// that belong to devices long gone, and when the cards have other numbers.
func TestRawSameAtEveryStart(t *testing.T) {
	for _, c := range []struct {
		name  string
		had   []string // here once, before
		names []string
		ports int
	}{
		{"enough ports", nil, []string{"A", "B", "C"}, 4},
		{"more devices than ports", nil, []string{"A", "B", "C", "D", "E", "F"}, 4},
		{"ports of devices long gone", []string{"X", "Y", "A", "B"}, []string{"A", "B", "E", "F"}, 4},
		{"every port of a device long gone", []string{"W", "X", "Y", "Z"}, []string{"A", "B", "C"}, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newRawRig(t, rawPortsAt(24, c.ports)...)
			g.add(c.had...)
			g.settle()
			first := ""
			for start := range 100 {
				g.s.set(nil, rawPortsAt(20+start%7*4, c.ports)...)
				g.restart()
				for _, i := range rand.Perm(len(c.names)) {
					g.add(c.names[i])
					g.time = g.time.Add(time.Duration(rand.IntN(1000)) * time.Millisecond)
					g.r.Sync()
				}
				g.settle()
				if first == "" {
					first = g.has()
				}
				g.want(fmt.Sprintf("start %d", start), first)
			}
		})
	}
}

// Whatever happened while HIDI ran, devices coming and going and the user
// choosing ports, the next start with the devices that were there at the
// end gives them the ports they had then.
func TestRawStartIsTheLastEnd(t *testing.T) {
	names := []string{"A", "B", "C", "D", "E", "F"}
	for seed := range uint64(500) {
		rnd := rand.New(rand.NewPCG(seed, 1))
		g := newRawRig(t, rawPortsAt(24, 1+rnd.IntN(5))...)
		var steps []string
		for range 25 {
			name := names[rnd.IntN(len(names))]
			_, here := g.ends[name]
			switch rnd.IntN(4) {
			case 0, 1:
				if here {
					steps = append(steps, "-"+name)
					g.remove(name)
				} else {
					steps = append(steps, "+"+name)
					g.add(name)
				}
			case 2:
				if here {
					port := rnd.IntN(len(g.s.ports)+2) - 1
					steps = append(steps, fmt.Sprintf("%s=%d", name, port))
					g.choose(name, port)
				}
			case 3:
				steps = append(steps, "wait")
				g.settle()
			}
		}
		g.settle()
		end := g.has()
		here := slices.Collect(maps.Keys(g.ends))
		before := g.memory
		for range 3 {
			g.restart()
			for _, i := range rnd.Perm(len(here)) {
				g.add(here[i])
			}
			g.settle()
			if got := g.has(); got != end {
				t.Fatalf("seed %d: ended with %s, started with %s\nsteps %v\nwishes %+v\nremembered %+v", seed, end, got, steps, g.wishes, before)
			}
		}
		// Nobody shares a port without the user's choice, and nobody is
		// without one while one is free.
		free := len(g.s.ports)
		for _, p := range g.s.ports {
			var by []string
			chosen := 0
			for name := range g.ends {
				if g.r.RawPort(name) == p.Name {
					by = append(by, name)
					if g.wishes[name].Port > 0 {
						chosen++
					}
				}
			}
			if len(by) > 0 {
				free--
			}
			if len(by) > 1 && chosen != len(by) {
				t.Fatalf("seed %d: %v share %s, of which %d by choice", seed, by, p.Name, chosen)
			}
		}
		for name := range g.ends {
			if g.wishes[name].Port == RawByMode && g.r.RawPort(name) == "" && free > 0 {
				t.Fatalf("seed %d: %s has no port and %d are free: %s", seed, name, free, end)
			}
		}
	}
}

// A device that comes late has its own port back from the one it was lent
// to, and at once.
func TestRawOwnerComesLate(t *testing.T) {
	g := newRawRig(t, rawPortsAt(24, 2)...)
	g.add("A", "B")
	g.settle()
	g.restart()
	g.add("B", "C")
	g.settle()
	g.want("without A", "B2 C1")
	g.add("A")
	g.want("as A comes", "A1 B2 C0")
	g.remove("A")
	g.settle()
	g.want("when A has left", "B2 C1")
}

func TestRawChosen(t *testing.T) {
	g := newRawRig(t, rawPortsAt(24, 3)...)
	g.add("A", "B")
	g.settle()
	g.want("without a choice", "A1 B2")
	// B is given the port of A, which gets another at once.
	g.choose("B", 1)
	g.want("B on the first port", "A2 B1")
	// Two may share a port, if the user says so.
	g.choose("A", 1)
	g.want("both on the first port", "A1 B1")
	// Back to the automatic one, B has to leave A alone there.
	g.choose("B", RawByMode)
	g.want("B by itself again", "A1 B2")
	g.choose("A", RawNone)
	g.want("A without a port", "A0 B2")
	// The choice outlives a restart, and so does the port of B.
	g.restart()
	g.add("B", "A")
	g.settle()
	g.want("after a restart", "A0 B2")
	// A port that is not there: none, and that is said once.
	g.choose("A", 7)
	g.settle()
	g.want("A on a port that is not there", "A0 B2")
	if n := strings.Count(g.log.String(), "selected raw MIDI port is not available"); n != 1 {
		t.Errorf("said %d times:\n%s", n, g.log)
	}
}

// A port chosen for a device stays its own when the choice is taken back,
// though it was another's before, which goes without.
func TestRawChoiceMovesOwnership(t *testing.T) {
	g := newRawRig(t, rawPortsAt(24, 1)...)
	g.add("A", "B")
	g.settle()
	g.want("at first", "A1 B0")
	g.choose("B", 1)
	g.want("B chosen", "A0 B1")
	g.choose("B", RawByMode)
	g.want("the choice taken back", "A0 B1")
	for range 3 {
		g.restart()
		g.add("A", "B")
		g.settle()
		g.want("after a restart", "A0 B1")
	}
}

func TestRawManual(t *testing.T) {
	g := newRawRig(t, rawPortsAt(24, 3)...)
	g.add("A", "B")
	g.settle()
	g.want("automatically", "A1 B2")
	g.mode = RawManual
	g.r.SetRawMode(RawManual)
	g.want("by hand, with nothing chosen", "A0 B0")
	g.choose("B", 3)
	g.want("by hand", "A0 B3")
	g.restart()
	g.add("B", "A")
	g.want("by hand, after a restart", "A0 B3") // at once
	g.settle()
	g.want("by hand, after a restart and a while", "A0 B3")
	g.r.SetRawMode(RawOff)
	g.want("turned off", "A0 B0")
	before := g.changes
	g.r.SetRawMode(RawAutomatic)
	g.want("automatically again", "A1 B3")
	if g.changes == before {
		t.Error("nobody was told that the ports changed")
	}
}

// The module is loaded, or loaded anew, while HIDI runs: its ports come
// one by one, and nothing is given out until all of them are there.
func TestRawPortsComeAndGo(t *testing.T) {
	g := newRawRig(t)
	g.add("A", "B", "C")
	g.settle()
	g.want("without ports", "A0 B0 C0")
	all := rawPortsAt(24, 4)
	come := func() {
		for n := range all {
			g.s.set(nil, all[:n+1]...)
			g.time = g.time.Add(500 * time.Millisecond)
			g.r.Sync()
			g.want("while the ports come", "A0 B0 C0")
		}
		g.settle()
	}
	come()
	g.want("with the ports", "A1 B2 C3")
	g.choose("A", 4)
	g.choose("A", RawByMode)
	g.want("A was moved", "A4 B2 C3")
	g.s.set(nil)
	for _, c := range g.conns {
		clear(c.connected) // the kernel's doing
	}
	g.r.Sync()
	g.want("the module is gone", "A0 B0 C0")
	come()
	g.want("the module is back", "A4 B2 C3")
}

// A device plugged in elsewhere takes along what is remembered of it; its
// twin, which is there, keeps its own. Two devices nothing tells apart get
// a port each.
func TestRawSameModel(t *testing.T) {
	pad := func(at string) RawWish { return RawWish{Device: RawDevice{Name: "Pad", Type: "gamepad", Location: at}} }
	g := newRawRig(t, rawPortsAt(24, 4)...)
	g.wishes["Pad"], g.wishes["Pad 2"] = pad("usb-1"), pad("usb-2")
	g.add("Key", "Pad", "Pad 2")
	g.settle()
	g.want("at first", "Key1 Pad2 Pad 23")
	// The names of the twins go by who comes first; the ports do not.
	g.restart()
	g.wishes["Pad"], g.wishes["Pad 2"] = pad("usb-2"), pad("usb-1")
	g.add("Pad", "Pad 2")
	g.settle()
	g.want("the twins the other way round", "Pad3 Pad 22")
	g.restart()
	g.wishes["Pad"], g.wishes["Pad 2"] = pad("usb-2"), pad("usb-5")
	g.add("Pad 2", "Pad")
	g.settle()
	g.want("one of them in another place", "Pad3 Pad 22")

	g = newRawRig(t, rawPortsAt(24, 4)...)
	g.wishes["Pad"], g.wishes["Pad 2"] = pad(""), pad("")
	g.add("Pad", "Pad 2")
	g.settle()
	g.want("two alike", "Pad1 Pad 22")
}

// What HIDI 2.1.0 remembered, the names of the MIDI devices alone, counts.
func TestRawMemoryOf210(t *testing.T) {
	g := newRawRig(t, rawPortsAt(24, 4)...)
	g.memory = []RawMemory{{RawDevice{Name: "Pad"}, 4, false}, {RawDevice{Name: "Pad 2"}, 2, false}, {RawDevice{Name: "Key"}, 3, false}}
	g.restart()
	for i, name := range []string{"Pad", "Pad 2"} {
		g.wishes[name] = RawWish{Device: RawDevice{Name: "Pad", Type: "gamepad", Location: fmt.Sprint(i)}}
	}
	g.add("Pad 2", "Key", "New", "Pad")
	g.settle()
	g.want("the memory of 2.1.0", "Key3 New1 Pad4 Pad 22")
	for _, m := range g.memory {
		if m.Type == "" {
			t.Errorf("still remembered by its name alone: %+v", m)
		}
	}
}

// A port that cannot be let go of stays with its instrument and is tried
// again; one that cannot be connected is said once.
func TestRawFailures(t *testing.T) {
	g := newRawRig(t, rawPortsAt(24, 2)...)
	g.add("A")
	g.settle()
	g.conns["A"].refuse = 1
	g.choose("A", RawNone)
	g.want("the port cannot be let go of", "A1")
	g.r.Sync()
	g.want("at the next look", "A0")

	g.conns["A"].connectErr = errors.New("refused")
	g.choose("A", 2)
	g.settle()
	g.want("cannot be connected", "A0")
	if n := strings.Count(g.log.String(), "failed to connect to raw MIDI port"); n != 1 {
		t.Errorf("said %d times:\n%s", n, g.log)
	}
	g.conns["A"].connectErr = nil
	g.r.Sync()
	g.want("once it can", "A2")
}

func TestIsRawBridge(t *testing.T) {
	if !IsRawBridge(Port{Name: "Virtual Raw MIDI 2-0: VirMIDI 2-0"}) || IsRawBridge(synth) || IsRawBridge(usb) {
		t.Error("raw MIDI ports are told by VirMIDI in their name")
	}
}

// The rules that meet only now and then, one by one.
func TestRawCorners(t *testing.T) {
	t.Run("a chosen port moves its owner for good", func(t *testing.T) {
		g := newRawRig(t, rawPortsAt(24, 3)...)
		g.add("A", "B")
		g.settle()
		g.choose("B", 1)
		g.want("chosen", "A2 B1")
		// Chosen where it already is, the port is its own from then on.
		g.choose("A", 2)
		g.choose("A", RawByMode)
		g.restart()
		g.add("C", "A", "B")
		g.settle()
		g.want("after a restart", "A2 B1 C3")
	})
	t.Run("a connection taken away by hand comes back", func(t *testing.T) {
		g := newRawRig(t, rawPortsAt(24, 1)...)
		g.add("A")
		g.settle()
		clear(g.conns["A"].connected)
		g.r.Sync()
		g.want("at the next look", "A1")
	})
	t.Run("a port that cannot be let go of holds up the next", func(t *testing.T) {
		g := newRawRig(t, rawPortsAt(24, 2)...)
		g.add("A")
		g.settle()
		g.conns["A"].refuse = 1
		g.choose("A", 2)
		g.want("refused", "A1")
		g.r.Sync()
		g.want("at the next look", "A2")
	})
	t.Run("without a port nothing is remembered", func(t *testing.T) {
		g := newRawRig(t, rawPortsAt(24, 2)...)
		g.add("A")
		g.settle()
		g.choose("A", RawNone)
		if len(g.memory) != 0 {
			t.Errorf("remembered: %+v", g.memory)
		}
		// While the ports are turned off the memory stays.
		g.choose("A", RawByMode)
		g.settle()
		g.choose("A", RawNone)
		g.choose("A", RawByMode)
		g.settle()
		g.r.SetRawMode(RawOff)
		g.choose("A", RawNone)
		if len(g.memory) != 1 {
			t.Errorf("turned off, remembered: %+v", g.memory)
		}
	})
	t.Run("a remembered port that is not there", func(t *testing.T) {
		device := func(n string) RawDevice { return RawDevice{Name: n, Type: "keyboard", Location: "at " + n} }
		g := newRawRig(t, rawPortsAt(24, 2)...)
		// The numbers of files changed by hand, too.
		g.memory = []RawMemory{{device("A"), 3, false}, {device("B"), 0, false}, {device("C"), -1, true}, {device("D"), 9, true}}
		g.restart()
		g.add("A", "B", "C", "D")
		g.settle()
		if got := g.has(); strings.Count(got, "0") != 2 {
			t.Errorf("two ports for four: %s", got)
		}
	})
	t.Run("every change is told", func(t *testing.T) {
		g := newRawRig(t, rawPortsAt(24, 2)...)
		g.add("A")
		g.settle()
		for _, change := range []struct {
			what string
			do   func()
		}{
			{"a port is given", func() { g.choose("A", 2) }},
			{"the ports go", func() { g.s.set(nil); clear(g.conns["A"].connected); g.r.Sync() }},
		} {
			before := g.changes
			if change.do(); g.changes == before {
				t.Errorf("%s: nobody was told", change.what)
			}
		}
		before := g.changes
		g.r.Sync()
		g.r.Sync()
		if g.changes != before {
			t.Error("told of a change where nothing changed")
		}
	})
	t.Run("nothing is given out before its time", func(t *testing.T) {
		g := newRawRig(t, rawPortsAt(24, 2)...)
		g.add("A")
		for step := time.Duration(0); step < rawSettle; step += rawSettle / 4 {
			g.r.Sync()
			g.want("just arrived", "A0")
			g.time = g.time.Add(rawSettle / 4)
		}
		g.r.Sync()
		g.want("settled", "A1")
	})
}

// While nothing changes nobody loses a port, not even for a moment, and
// nothing is said: a port taken and given back at every look would cut
// what is playing.
func TestRawStaysAsItIs(t *testing.T) {
	for _, mode := range []RawMode{RawAutomatic, RawManual} {
		// The system lists the ports in any order: they go by their number.
		ports := rawPortsAt(98, 5)
		ports[0], ports[1], ports[2], ports[4] = ports[2], ports[4], ports[1], ports[0]
		g := newRawRig(t, ports...)
		g.mode = mode
		g.r.SetRawMode(mode)
		g.add("A", "B", "C", "D", "E", "F")
		if _, names := g.r.RawPorts(); len(names) != 5 {
			t.Fatalf("ports: %v", names)
		}
		g.choose("B", 3)
		g.choose("C", 3)
		g.choose("D", RawNone)
		g.choose("F", 9)
		g.settle()
		log, changes, had := g.log.String(), g.changes, map[string]string{}
		for name := range g.ends {
			had[name] = g.r.RawPort(name)
		}
		if had["B"] != had["C"] || had["B"] == "" || (had["A"] == "") != (mode == RawManual) {
			t.Errorf("mode %v: %v", mode, had)
		}
		if mode == RawAutomatic && (!strings.HasSuffix(had["A"], "2-0") || !strings.HasSuffix(had["B"], "2-2")) {
			t.Errorf("the ports do not go by their numbers: %v", had)
		}
		for _, c := range g.conns {
			c.ended = nil
		}
		g.settle()
		for name := range g.ends {
			if now := g.r.RawPort(name); now != had[name] {
				t.Errorf("mode %v: %s had %q and has %q", mode, name, had[name], now)
			}
			if n := len(g.conns[name].ended); n != 0 {
				t.Errorf("mode %v: %s was disconnected %d times", mode, name, n)
			}
		}
		if g.changes != changes || g.log.String() != log {
			t.Errorf("mode %v: %d changes were told, and said:\n%s", mode, g.changes-changes, strings.TrimPrefix(g.log.String(), log))
		}
	}
}
