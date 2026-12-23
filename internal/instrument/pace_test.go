package instrument

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gethiox/HIDI/internal/config"
	"github.com/gethiox/HIDI/internal/control"
	"github.com/gethiox/HIDI/internal/engine"
	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
)

// The tests here run in a bubble of [synctest]: the time in it passes only
// while everything waits, so they count exactly and take no time.

// cable is a MIDI 1.0 connection that takes the time one takes, and holds
// back what it was sent too early, as the buffer of a hardware interface
// does. It knows how full that buffer was at worst.
type cable struct {
	line *output.Line

	mu    sync.Mutex
	done  time.Time
	most  time.Duration
	sent  []wired
	began time.Time
}

// wired is a message on a cable: when it was sent, and when it had arrived
// at the other end.
type wired struct {
	from        string
	at, arrives time.Time
	msg         midi.Message
}

func newCable() *cable { return &cable{line: output.NewLine(), began: time.Now()} }

func (c *cable) send(from string, msgs []midi.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for _, m := range msgs {
		if c.done.Before(now) {
			c.done = now
		}
		c.done = c.done.Add(time.Duration(len(m.AppendBytes(nil))) * byteTime)
		c.most = max(c.most, c.done.Sub(now))
		c.sent = append(c.sent, wired{from: from, at: now, arrives: c.done, msg: m})
	}
}

// name is a signal as it is on the cable.
func (w wired) name() string {
	if w.msg.Kind == midi.KindPitchBend {
		return fmt.Sprintf("%s bend %d", w.from, w.msg.Channel+1)
	}
	return fmt.Sprintf("%s cc%d", w.from, w.msg.Index)
}

// counts returns how often each controller and pitch bend was sent from a
// time on, and until another.
func (c *cable) counts(from, to time.Time) map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]int{}
	for _, w := range c.sent {
		if (w.msg.Kind == midi.KindControlChange || w.msg.Kind == midi.KindPitchBend) && !w.at.Before(from) && w.at.Before(to) {
			out[w.name()]++
		}
	}
	return out
}

// last returns the last value sent of each controller, in seven bits.
func (c *cable) last() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]int{}
	for _, w := range c.sent {
		if w.msg.Kind == midi.KindControlChange {
			out[w.name()] = int(midi.To7(w.msg.Value))
		}
	}
	return out
}

// all returns what was sent.
func (c *cable) all() []wired {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.sent)
}

func (c *cable) bytes() (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.sent {
		n += len(w.msg.AppendBytes(nil))
	}
	return n
}

// wiredEndpoint is the MIDI device of an instrument at the end of a cable.
type wiredEndpoint struct {
	name  string
	cable *cable
}

func (e *wiredEndpoint) Send(msgs []midi.Message) error { e.cable.send(e.name, msgs); return nil }
func (e *wiredEndpoint) Close() error                   { return nil }
func (e *wiredEndpoint) Line() *output.Line             { return e.cable.line }

// wiredStage plays instruments in a bubble.
type wiredStage struct {
	t       *testing.T
	manager *Manager
	devices chan input.Device
}

// axisProfile is a profile of axes that each send a controller of their
// number, positions passed on rate times a second, with more bindings and
// tables behind them.
func axisProfile(t *testing.T, axes, rate int, bindings, more string) *config.Profile {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "schema = 1\nname = \"Axes\"\n[match]\ntype = \"gamepad\"\n[defaults]\naxis_rate = %d\naxis_threshold = 0\n%s\n[[layout]]\nname = \"Main\"\n[layout.bindings]\n", rate, more)
	for n := range axes {
		fmt.Fprintf(&b, "%s = { cc = %d }\n", control.Axis(uint16(n)), n+1)
	}
	b.WriteString(bindings)
	p, err := config.Parse([]byte(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// onWire runs f in a bubble with a manager whose instruments send to the
// cable that wire gives for their name.
func onWire(t *testing.T, p *config.Profile, wire func(name string) *cable, f func(s *wiredStage)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := &wiredStage{t: t, devices: make(chan input.Device)}
		s.manager = NewManager(Options{Profiles: []*config.Profile{p}, OpenEndpoint: func(name string) (output.Endpoint, error) {
			return &wiredEndpoint{strings.TrimPrefix(name, EndpointPrefix), wire(name)}, nil
		}})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); s.manager.Run(ctx, s.devices) }()
		f(s)
		cancel()
		<-done
	})
}

// plug connects a device whose axes stand at rest.
func (s *wiredStage) plug(name string) *fakeDevice {
	d := newFakeDevice(name, control.DeviceGamepad)
	d.events = make(chan control.Event, 4096)
	d.has = nil
	s.devices <- d
	synctest.Wait()
	return d
}

// wave is where axis n stands at a time: every axis moves on at every
// report, so that each has something new to say.
func wave(n int, i int) float64 { return float64((i*(2*n+3))%128) / 127 }

// report has a device report the positions of its axes every period, until
// the time is over, and then the last position given.
func report(d *fakeDevice, axes int, every, long time.Duration, last float64) {
	for i := 0; time.Duration(i)*every < long; i++ {
		for n := range axes {
			move(d, n, wave(n, i))
		}
		time.Sleep(every)
	}
	for n := range axes {
		move(d, n, last)
	}
}

// move has axis n of a device report a position now.
func move(d *fakeDevice, n int, value float64) {
	d.events <- control.Event{Code: control.Axis(uint16(n)), Value: value, Time: time.Now()}
}

// even checks that all signals were sent, and about equally often.
func even(t *testing.T, what string, counts map[string]int, signals int, apart float64) {
	t.Helper()
	if len(counts) != signals {
		t.Errorf("%s: %d signals were sent, want %d: %v", what, len(counts), signals, counts)
		return
	}
	low, high := 1<<30, 0
	for _, n := range counts {
		low, high = min(low, n), max(high, n)
	}
	if float64(high) > float64(low)*(1+apart)+1 {
		t.Errorf("%s: signals were sent from %d to %d times: %v", what, low, high, counts)
	}
}

// within checks that a cable was never sent more than it can carry, but for
// the slack and what cannot wait.
func (c *cable) within(t *testing.T, what string, extra time.Duration) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.most > slack+updateTime+extra {
		t.Errorf("%s: %v of messages were waiting to go out on the cable, want at most %v", what, c.most, slack+updateTime+extra)
	}
}

// full checks that a connection that has enough to carry carries as much as
// it can.
func (c *cable) full(t *testing.T, what string, long time.Duration) {
	t.Helper()
	if used := time.Duration(c.bytes()) * byteTime; used < long*95/100 {
		t.Errorf("%s: the cable was in use for %v of %v", what, used, long)
	}
}

// Any number of axes of one device, reporting more than a MIDI connection
// carries, are passed on equally often, the connection is used and not
// overrun, and each axis ends where it stands.
func TestAxesShareTheConnection(t *testing.T) {
	for _, rate := range []int{0, 1000, 500, 120} {
		for _, axes := range []int{1, 2, 3, 5, 8, 13, 24, 40} {
			t.Run(fmt.Sprintf("%d axes at %d", axes, rate), func(t *testing.T) {
				t.Parallel()
				what := fmt.Sprintf("%d axes at a rate of %d", axes, rate)
				c := (*cable)(nil)
				onWire(t, axisProfile(t, axes, rate, "", ""), func(string) *cable { c = newCable(); return c }, func(s *wiredStage) {
					d := s.plug("Pad")
					const long = 2 * time.Second
					began := time.Now()
					report(d, axes, time.Millisecond, long, 1)
					time.Sleep(time.Second)
					even(t, what, c.counts(began, began.Add(long)), axes, 0.02)
					c.within(t, what, 0)
					each := 1000
					if rate > 0 {
						each = min(each, rate)
					}
					if axes*each >= 1100 {
						c.full(t, what, long)
					}
					for name, value := range c.last() {
						if value != 127 {
							t.Errorf("%s: %s ended at %d, want 127", what, name, value)
						}
					}
				})
			})
		}
	}
}

// An axis that reports far more often than another gets no more of the
// connection, and one that reports seldom gets all of it through.
func TestFastAndSlowAxes(t *testing.T) {
	c := (*cable)(nil)
	onWire(t, axisProfile(t, 6, 0, "", ""), func(string) *cable { c = newCable(); return c }, func(s *wiredStage) {
		d := s.plug("Pad")
		began := time.Now()
		const long = 4 * time.Second
		every := []time.Duration{125, 500, 1000, 1000, 2000, 50000} // microseconds
		var wg sync.WaitGroup
		for n, us := range every {
			wg.Go(func() {
				for i := 0; time.Since(began) < long; i++ {
					d.set(control.Axis(uint16(n)), wave(n, i))
					time.Sleep(us * time.Microsecond)
				}
			})
		}
		wg.Wait()
		time.Sleep(time.Second)
		counts := c.counts(began, began.Add(long))
		slow := counts["Pad cc6"]
		delete(counts, "Pad cc6")
		even(t, "the axes with more to say than there is room", counts, 5, 0.02)
		if slow != 80 {
			t.Errorf("the slow axis was passed on %d times, want all 80", slow)
		}
		c.within(t, "axes of any speed", 0)
		c.full(t, "axes of any speed", long)
	})
}

// Instruments connected to one port share its connection by signal and not
// by instrument, whichever they are, and those with a connection of their
// own have it to themselves.
func TestInstrumentsShareTheConnection(t *testing.T) {
	for _, sizes := range [][]int{{1, 1}, {1, 6}, {6, 6, 6}, {1, 2, 3, 8}, {8, 8, 8, 8, 8, 8}} {
		t.Run(fmt.Sprint(sizes), func(t *testing.T) {
			t.Parallel()
			what := fmt.Sprintf("instruments with %v axes on one port", sizes)
			c := (*cable)(nil)
			all := 0
			onWire(t, axisProfile(t, 8, 0, "", ""), func(string) *cable {
				if c == nil {
					c = newCable()
				}
				return c
			}, func(s *wiredStage) {
				const long = 3 * time.Second
				var devices []*fakeDevice
				for i := range sizes {
					devices = append(devices, s.plug(fmt.Sprintf("Pad %c", 'A'+i)))
				}
				began := time.Now()
				var wg sync.WaitGroup
				for i, d := range devices {
					all += sizes[i]
					wg.Go(func() { report(d, sizes[i], time.Millisecond, long, 1) })
				}
				wg.Wait()
				time.Sleep(time.Second)
				even(t, what, c.counts(began, began.Add(long)), all, 0.02)
				c.within(t, what, 0)
				c.full(t, what, long)
				for name, value := range c.last() {
					if value != 127 {
						t.Errorf("%s: %s ended at %d, want 127", what, name, value)
					}
				}
			})
		})
	}

	cables := map[string]*cable{}
	onWire(t, axisProfile(t, 8, 0, "", ""), func(name string) *cable {
		cables[name] = newCable()
		return cables[name]
	}, func(s *wiredStage) {
		const long = time.Second
		a, b := s.plug("Pad A"), s.plug("Pad B")
		var wg sync.WaitGroup
		wg.Go(func() { report(a, 8, time.Millisecond, long, 1) })
		wg.Go(func() { report(b, 1, time.Millisecond, long, 1) })
		wg.Wait()
		if n := len(cables["HIDI Pad B"].all()); n < 990 {
			t.Errorf("an instrument with a connection of its own passed on %d positions of 1000", n)
		}
		cables["HIDI Pad A"].full(t, "a device of its own", long)
	})
}

// Notes go out at once, however many axes move, on this instrument or on
// another at the same port, and none is lost.
func TestNotesDoNotWait(t *testing.T) {
	var shared *cable
	onWire(t, axisProfile(t, 16, 0, "BTN_SOUTH = \"C3\"\n", ""), func(string) *cable {
		if shared == nil {
			shared = newCable()
		}
		return shared
	}, func(s *wiredStage) {
		const long = 2 * time.Second
		a, b := s.plug("Pad A"), s.plug("Pad B")
		var wg sync.WaitGroup
		wg.Go(func() { report(a, 16, time.Millisecond, long, 1) })
		var pressed []time.Time
		wg.Go(func() {
			rnd := rand.New(rand.NewSource(1))
			for i := range 200 {
				from := []*fakeDevice{a, b}[i%2]
				time.Sleep(time.Duration(rnd.Intn(8000)) * time.Microsecond)
				for _, v := range []float64{1, 0} {
					pressed = append(pressed, time.Now())
					from.set(control.Key(0x130), v)
					time.Sleep(time.Millisecond)
				}
			}
		})
		wg.Wait()
		time.Sleep(time.Second)
		var notes []wired
		for _, w := range shared.all() {
			if w.msg.Kind == midi.KindNoteOn || w.msg.Kind == midi.KindNoteOff {
				notes = append(notes, w)
			}
		}
		if len(notes) != len(pressed) {
			t.Fatalf("%d notes were sent, want %d", len(notes), len(pressed))
		}
		for i, w := range notes {
			if !w.at.Equal(pressed[i]) {
				t.Fatalf("note %d was sent %v after its key moved", i, w.at.Sub(pressed[i]))
			}
			if late := w.arrives.Sub(w.at); late > slack+3*updateTime {
				t.Errorf("note %d arrived after %v", i, late)
			}
		}
		even(t, "axes beside notes", shared.counts(shared.began, shared.began.Add(long)), 16, 0.02)
	})
}

// A knob that a held key turns, one that glides and the pointer have the
// share of one signal each, beside axes that move.
func TestKnobsShareTheConnection(t *testing.T) {
	// Both are endless, so that they have something to send at any time.
	const knobs = `
[vknobs.a]
cc = 101
output = "endless"
[vknobs.b]
cc = 102
output = "endless"
`
	const keys = `
BTN_SOUTH = { vknob = "a", turn = "up" }
BTN_WEST = { vknob = "b" }
`
	c := (*cable)(nil)
	onWire(t, axisProfile(t, 12, 1000, keys, knobs), func(string) *cable { c = newCable(); return c }, func(s *wiredStage) {
		s.manager.SetPlaying(Playing{Pace: engine.Pace{Turn: 50 * time.Millisecond}})
		d := s.plug("Pad")
		const long = 2 * time.Second
		d.set(control.Key(0x134), 1) // grips b
		d.set(control.Key(0x130), 1) // turns a
		synctest.Wait()
		began := time.Now()
		var wg sync.WaitGroup
		wg.Go(func() { report(d, 12, time.Millisecond, long, 1) })
		wg.Go(func() {
			for time.Since(began) < long {
				s.manager.pointer.move(0, 0.002)
				time.Sleep(125 * time.Microsecond) // a mouse for games
			}
		})
		wg.Wait()
		time.Sleep(time.Second)
		counts := c.counts(began, began.Add(long))
		turned, gripped := counts["Pad cc101"], counts["Pad cc102"]
		delete(counts, "Pad cc101")
		delete(counts, "Pad cc102")
		even(t, "the axes", counts, 12, 0.02)
		each := counts["Pad cc1"]
		for what, n := range map[string]int{"a key turns": turned, "the pointer turns": gripped} {
			if n < each-2 || n > each+2 {
				t.Errorf("the knob that %s was sent %d times, an axis %d times", what, n, each)
			}
		}
		c.within(t, "knobs and axes", 0)
		c.full(t, "knobs and axes", long)
	})
}

// Random instruments on random ports with axes of random speeds, of which
// some are unplugged, turned off and on, and given another profile while
// everything moves: whatever has more to say than there is room for is
// passed on equally often, no connection is overrun, and all that remain
// end where their axes stand.
func TestPacingFuzz(t *testing.T) {
	for seed := range int64(40) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			rnd := rand.New(rand.NewSource(seed))
			ports := make([]*cable, 1+rnd.Intn(3))
			at := map[string]int{}
			onWire(t, axisProfile(t, 10, []int{0, 60, 120, 1000}[rnd.Intn(4)], "BTN_SOUTH = \"C3\"\n", ""), func(name string) *cable {
				i := at[name]
				if ports[i] == nil {
					ports[i] = newCable()
				}
				return ports[i]
			}, func(s *wiredStage) {
				type player struct {
					d     *fakeDevice
					axes  int
					every time.Duration
					gone  bool
				}
				var players []*player
				for i := range 1 + rnd.Intn(6) {
					name := fmt.Sprintf("Pad %c", 'A'+i)
					at[EndpointPrefix+name] = rnd.Intn(len(ports))
					players = append(players, &player{d: s.plug(name), axes: 1 + rnd.Intn(10), every: time.Duration(500+rnd.Intn(2500)) * time.Microsecond})
				}
				const long = time.Second
				var wg sync.WaitGroup
				for _, p := range players {
					wg.Go(func() { report(p.d, p.axes, p.every, long, 1) })
				}
				disturb := rnd.Intn(4)
				time.Sleep(long / 2)
				middle := time.Now()
				switch disturb {
				case 1:
					s.manager.SetActive(false)
					time.Sleep(20 * time.Millisecond)
					s.manager.SetActive(true)
				case 2:
					s.manager.SetProfiles([]*config.Profile{axisProfile(t, 10, 0, "", "")})
				}
				wg.Wait()
				if disturb == 3 {
					players[0].gone = true
					players[0].d.stop(errUnplugged)
				}
				time.Sleep(time.Second)
				for i, c := range ports {
					if c == nil {
						continue
					}
					what := fmt.Sprintf("seed %d, port %d, disturbed by %d", seed, i, disturb)
					switch disturb {
					case 1: // turning off and on is not measured here
					case 3:
						// An instrument that ends returns its controllers
						// to rest at once: it is gone afterwards.
						c.within(t, what, time.Duration(players[0].axes)*updateTime)
					default:
						c.within(t, what, 6*updateTime)
					}
					last := c.last()
					for _, p := range players {
						if at[EndpointPrefix+p.d.info.Name] != i || p.gone {
							continue
						}
						for n := range p.axes {
							if name := fmt.Sprintf("%s cc%d", p.d.info.Name, n+1); last[name] != 127 {
								t.Errorf("%s: %s ended at %d, want 127", what, name, last[name])
							}
						}
					}
					if disturb == 0 {
						// Of one device all axes report alike.
						counts := c.counts(middle.Add(-long/4), middle.Add(long/4))
						for _, p := range players {
							mine := map[string]int{}
							for name, n := range counts {
								if strings.HasPrefix(name, p.d.info.Name+" ") {
									mine[name] = n
								}
							}
							if at[EndpointPrefix+p.d.info.Name] == i {
								even(t, what+", "+p.d.info.Name, mine, p.axes, 0.05)
							}
						}
					}
				}
				s.manager.pacer.mu.Lock()
				defer s.manager.pacer.mu.Unlock()
				if n := len(s.manager.pacer.waiting); n != 0 {
					t.Errorf("seed %d: %d signals still wait", seed, n)
				}
			})
		})
	}
}

// heldKnobProfile is axisProfile with a knob that a key grips and an axis
// that plays a note.
func heldKnobProfile(t *testing.T, axes int) *config.Profile {
	return axisProfile(t, axes, 0, "BTN_SOUTH = { vknob = \"a\" }\n\"ABS_RUDDER+\" = \"C4\"\n\"ABS_RUDDER-\" = { cc = 99 }\n", "[vknobs.a]\ncc = 101\n")
}

// What the pointer moved before the key that grips a knob is let go of
// still counts, though it waited for its turn.
func TestGripEndsWhereThePointerIs(t *testing.T) {
	for wait := range 12 {
		var c *cable
		onWire(t, heldKnobProfile(t, 6), func(string) *cable { c = newCable(); return c }, func(s *wiredStage) {
			d := s.plug("Pad")
			var wg sync.WaitGroup
			wg.Go(func() { report(d, 6, time.Millisecond, 500*time.Millisecond, 1) })
			time.Sleep(200*time.Millisecond + time.Duration(wait)*300*time.Microsecond)
			d.set(control.Key(0x130), 1)
			synctest.Wait()
			for range 10 {
				s.manager.pointer.move(0, 60) // 600 are the whole travel
			}
			synctest.Wait()
			d.set(control.Key(0x130), 0)
			synctest.Wait()
			if got := c.last()["Pad cc101"]; got != 127 {
				t.Errorf("the knob stands at %d as its key is let go of, want 127", got)
			}
			wg.Wait()
		})
	}
}

// An axis of which a half plays a note is a key there, and waits for nothing,
// though its other half drives a controller that does.
func TestAxisAsButtonDoesNotWait(t *testing.T) {
	var c *cable
	onWire(t, heldKnobProfile(t, 7), func(string) *cable { c = newCable(); return c }, func(s *wiredStage) {
		d := s.plug("Pad")
		rudder, _ := control.ParseCode("ABS_RUDDER")
		d.set(rudder, 0.5)
		var wg sync.WaitGroup
		wg.Go(func() { report(d, 6, time.Millisecond, time.Second, 1) })
		var moved []time.Time
		for i := range 60 {
			time.Sleep(13700 * time.Microsecond)
			moved = append(moved, time.Now())
			d.set(rudder, []float64{1, 0.1}[i%2]) // over to its other half
		}
		wg.Wait()
		var notes []time.Time
		for _, w := range c.all() {
			if w.msg.Kind == midi.KindNoteOn || w.msg.Kind == midi.KindNoteOff {
				notes = append(notes, w.at)
			}
		}
		if !slices.EqualFunc(notes, moved, time.Time.Equal) {
			t.Errorf("%d notes for %d movements, or late: %v and %v", len(notes), len(moved), notes, moved)
		}
	})
}

// One controller as HIDI comes, with every axis of it moving, is never held
// up: each position is out the moment the rate of its axis allows it.
func TestOneControllerIsNotSlowedDown(t *testing.T) {
	var c *cable
	onWire(t, axisProfile(t, 6, config.DefaultAxisRate, "", ""), func(string) *cable { c = newCable(); return c }, func(s *wiredStage) {
		d := s.plug("Pad")
		began := time.Now()
		report(d, 6, 4*time.Millisecond, 2*time.Second, 1)
		time.Sleep(time.Second)
		for name, n := range c.counts(began, began.Add(2*time.Second)) {
			if n < 2*config.DefaultAxisRate-2 {
				t.Errorf("%s was sent %d times in two seconds, want %d", name, n, 2*config.DefaultAxisRate)
			}
		}
		times := map[time.Time]int{}
		for _, w := range c.all() {
			times[w.at]++
		}
		if len(times) > 2*2*config.DefaultAxisRate+4 {
			t.Errorf("the axes went out at %d different moments: they waited for each other", len(times))
		}
	})
}

// The positions of an axis go out in the order they were in: it never goes
// back to one that is older.
func TestAxesKeepTheirOrder(t *testing.T) {
	for _, rate := range []int{0, 120} {
		var c *cable
		onWire(t, axisProfile(t, 12, rate, "", ""), func(string) *cable { c = newCable(); return c }, func(s *wiredStage) {
			d := s.plug("Pad")
			for i := range 128 {
				for n := range 12 {
					d.set(control.Axis(uint16(n)), float64(i)/127)
				}
				time.Sleep(3 * time.Millisecond)
			}
			time.Sleep(time.Second)
			was := map[string]int{}
			for _, w := range c.all() {
				v := int(midi.To7(w.msg.Value))
				if v < was[w.name()] {
					t.Fatalf("rate %d: %s went back from %d to %d", rate, w.name(), was[w.name()], v)
				}
				was[w.name()] = v
			}
		})
	}
}

// movable is an endpoint whose line changes while it is used, as when the
// user chooses another port.
type movable struct {
	wiredEndpoint
	to *atomic.Pointer[cable]
}

func (e *movable) Send(msgs []midi.Message) error { e.to.Load().send(e.name, msgs); return nil }
func (e *movable) Line() *output.Line             { return e.to.Load().line }

// Two instruments are connected to one port, and apart again, while their
// axes move: what they share follows.
func TestInstrumentsMeetAndPart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		one, two := newCable(), newCable()
		at := map[string]*atomic.Pointer[cable]{"Pad A": {}, "Pad B": {}}
		at["Pad A"].Store(one)
		at["Pad B"].Store(two)
		s := &wiredStage{t: t, devices: make(chan input.Device)}
		s.manager = NewManager(Options{Profiles: []*config.Profile{axisProfile(t, 4, 0, "", "")}, OpenEndpoint: func(name string) (output.Endpoint, error) {
			name = strings.TrimPrefix(name, EndpointPrefix)
			return &movable{wiredEndpoint{name: name}, at[name]}, nil
		}})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); s.manager.Run(ctx, s.devices) }()
		a, b := s.plug("Pad A"), s.plug("Pad B")
		var wg sync.WaitGroup
		wg.Go(func() { report(a, 4, time.Millisecond, 3*time.Second, 1) })
		wg.Go(func() { report(b, 4, time.Millisecond, 3*time.Second, 1) })
		start := time.Now()
		check := func(when string, from time.Duration, each int) {
			counts := one.counts(start.Add(from), start.Add(from+800*time.Millisecond))
			maps.Copy(counts, two.counts(start.Add(from), start.Add(from+800*time.Millisecond)))
			even(t, when, counts, 8, 0.03)
			for name, n := range counts {
				if n < each*95/100 || n > each*105/100 {
					t.Errorf("%s: %s was sent %d times, want about %d", when, name, n, each)
				}
			}
		}
		time.Sleep(time.Second)
		at["Pad B"].Store(one)
		time.Sleep(time.Second)
		at["Pad B"].Store(two)
		wg.Wait()
		time.Sleep(time.Second)
		check("apart", 100*time.Millisecond, 208)
		check("together", 1100*time.Millisecond, 104)
		check("apart again", 2100*time.Millisecond, 208)
		one.within(t, "the first port", 0)
		two.within(t, "the second port", 0)
		cancel()
		<-done
	})
}

// brokenAfter is an endpoint that stops working after a while.
type brokenAfter struct {
	wiredEndpoint
	at time.Time
}

func (e *brokenAfter) Send(msgs []midi.Message) error {
	if !time.Now().Before(e.at) {
		return errors.New("gone")
	}
	return e.wiredEndpoint.Send(msgs)
}

// An instrument whose MIDI device breaks while its axes wait does not hold
// up another at the same port, and takes part again with its next one.
func TestBrokenOutputGivesUpItsTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCable()
		began, opened := time.Now(), 0
		s := &wiredStage{t: t, devices: make(chan input.Device)}
		s.manager = NewManager(Options{Profiles: []*config.Profile{axisProfile(t, 5, 0, "", "")}, OpenEndpoint: func(name string) (output.Endpoint, error) {
			e := wiredEndpoint{strings.TrimPrefix(name, EndpointPrefix), c}
			if e.name == "Pad A" {
				if opened++; opened == 1 {
					return &brokenAfter{e, began.Add(time.Second)}, nil
				}
			}
			return &e, nil
		}})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { defer close(done); s.manager.Run(ctx, s.devices) }()
		a, b := s.plug("Pad A"), s.plug("Pad B")
		var wg sync.WaitGroup
		wg.Go(func() { report(a, 5, time.Millisecond, 6*time.Second, 1) })
		wg.Go(func() { report(b, 5, time.Millisecond, 6*time.Second, 1) })
		wg.Wait()
		time.Sleep(time.Second)
		count := func(from, to time.Duration) map[string]int { return c.counts(began.Add(from), began.Add(to)) }
		even(t, "both", count(0, time.Second), 10, 0.05)
		alone := count(1100*time.Millisecond, 1900*time.Millisecond)
		even(t, "one alone", alone, 5, 0.03)
		if n := alone["Pad B cc1"]; n < 160 {
			t.Errorf("alone at the port an axis was sent %d times in 0.8s, want about 167", n)
		}
		even(t, "both again", count(4*time.Second, 6*time.Second), 10, 0.03)
		for name, value := range c.last() {
			if value != 127 {
				t.Errorf("%s ended at %d, want 127", name, value)
			}
		}
		cancel()
		<-done
	})
}

// An axis that has news less often than its share, and trembles in between,
// gets all of it through.
func TestTremblingAxis(t *testing.T) {
	const fresh = 9 // milliseconds between two steps of the slow axis
	var c *cable
	onWire(t, axisProfile(t, 8, 0, "", ""), func(string) *cable { c = newCable(); return c }, func(s *wiredStage) {
		d := s.plug("Pad")
		began := time.Now()
		for i := range 3000 {
			for n := range 8 {
				if n == 3 {
					move(d, n, (float64((i/fresh)%100)+0.1*float64(i%2))/127)
					continue
				}
				move(d, n, wave(n, i))
			}
			time.Sleep(time.Millisecond)
		}
		counts := c.counts(began, time.Now())
		if n := counts["Pad cc4"]; n < 3000/fresh*98/100 {
			t.Errorf("of %d steps of the slow axis %d were sent", 3000/fresh, n)
		}
		delete(counts, "Pad cc4")
		even(t, "the others", counts, 7, 0.03)
	})
}

// An instrument that is unplugged while its axes wait leaves nothing
// behind: neither a turn nor room that is kept for one.
func TestUnpluggedGivesUpItsTurns(t *testing.T) {
	var c *cable
	onWire(t, axisProfile(t, 8, 0, "", ""), func(string) *cable {
		if c == nil {
			c = newCable()
		}
		return c
	}, func(s *wiredStage) {
		a, b := s.plug("Pad A"), s.plug("Pad B")
		for i := range 100 {
			for n := range 8 {
				move(a, n, wave(n, i))
				move(b, n, wave(n, i))
			}
			time.Sleep(time.Millisecond)
		}
		a.stop(errUnplugged)
		synctest.Wait()
		p := s.manager.pacer
		p.mu.Lock()
		defer p.mu.Unlock()
		if len(p.waiting) > 8 {
			t.Errorf("%d signals wait, of an instrument that has 8", len(p.waiting))
		}
		for line, l := range p.lines {
			if len(l.turns) > 8 {
				t.Errorf("the turns of %d signals are remembered, of an instrument that has 8", len(l.turns))
			}
			if line != c.line {
				t.Error("something was sent on another connection")
			}
		}
	})
}

// The same under the real clock, with everything at once, for the race
// detector and for what a timer that fires late does.
func TestPacingInRealTime(t *testing.T) {
	c := newCable()
	devices := make(chan input.Device)
	m := NewManager(Options{Profiles: []*config.Profile{axisProfile(t, 6, 0, "BTN_SOUTH = \"C3\"\n", "")}, OpenEndpoint: func(name string) (output.Endpoint, error) {
		return &wiredEndpoint{strings.TrimPrefix(name, EndpointPrefix), c}, nil
	}})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx, devices) }()
	var wg sync.WaitGroup
	for i := range 3 {
		d := newFakeDevice(fmt.Sprintf("Pad %c", 'A'+i), control.DeviceGamepad)
		d.has = nil
		devices <- d
		wg.Go(func() { report(d, 6, time.Millisecond, time.Second, 1) })
		wg.Go(func() {
			for range 50 {
				d.set(control.Key(0x130), 1)
				time.Sleep(5 * time.Millisecond)
				d.set(control.Key(0x130), 0)
				time.Sleep(5 * time.Millisecond)
				m.Status()
			}
		})
	}
	wg.Wait()
	eventually(t, "every axis to be where it stands", func() bool {
		last := c.last()
		for _, v := range last {
			if v != 127 {
				return false
			}
		}
		return len(last) == 18
	})
	c.mu.Lock()
	notes := 0
	for _, w := range c.sent {
		if w.msg.Kind == midi.KindNoteOn || w.msg.Kind == midi.KindNoteOff {
			notes++
		}
	}
	c.mu.Unlock()
	if notes != 300 {
		t.Errorf("%d notes were sent, want 300", notes)
	}
	cancel()
	<-done
}
