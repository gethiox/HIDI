package output

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

type fakeConnector struct {
	mu         sync.Mutex
	connected  map[string]int // port ID to number of Connect calls
	connectErr error
	closed     bool
}

func (c *fakeConnector) Send([]midi.Message) error { return nil }

func (c *fakeConnector) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

func (c *fakeConnector) Connect(id string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.connectErr != nil {
		return false, c.connectErr
	}
	if c.connected == nil {
		c.connected = map[string]int{}
	}
	c.connected[id]++
	return c.connected[id] > 1, nil
}

func (c *fakeConnector) calls(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected[id]
}

// plain is an endpoint that cannot be connected to ports.
type plain struct{}

func (plain) Send([]midi.Message) error { return nil }
func (plain) Close() error              { return nil }

type system struct {
	mu    sync.Mutex
	ports []Port
	err   error
}

func (s *system) list() ([]Port, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Port(nil), s.ports...), s.err
}

func (s *system) set(err error, ports ...Port) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ports, s.err = ports, err
}

var (
	usb   = Port{ID: "24:0", Name: "USB MIDI Interface: MIDI 1"}
	synth = Port{ID: "128:0", Name: "FluidSynth"}
)

func newTestRouter(s *system, patterns ...string) (*Router, *bytes.Buffer) {
	var log bytes.Buffer
	h := slog.NewTextHandler(&log, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})
	return NewRouter(s.list, MatchPorts(patterns), slog.New(h)), &log
}

func TestMatchPorts(t *testing.T) {
	match := MatchPorts([]string{"usb midi", "128:0"})
	for port, want := range map[Port]bool{
		usb:                                  true, // by a part of its name, ignoring case
		synth:                                true, // by its ID
		{ID: "129:0", Name: "Other"}:         false,
		{ID: "1128:0", Name: "ID is longer"}: false,
	} {
		if match(port) != want {
			t.Errorf("match(%+v) = %v, want %v", port, !want, want)
		}
	}
	if MatchPorts(nil)(usb) {
		t.Error("no patterns match a port")
	}
}

func TestRouterConnectsChosenPorts(t *testing.T) {
	s := &system{ports: []Port{usb, synth}}
	r, log := newTestRouter(s, "usb")
	c := &fakeConnector{}
	e := r.Add("Keyboard", c)

	if c.calls(usb.ID) != 1 || c.calls(synth.ID) != 0 {
		t.Fatalf("after Add: usb %d, synth %d connections; want 1 and 0", c.calls(usb.ID), c.calls(synth.ID))
	}
	// Looking again connects again, which is harmless, and logs nothing new.
	r.Sync()
	r.Sync()
	if got := strings.Count(log.String(), "connected to MIDI port"); got != 1 {
		t.Errorf("the connection was logged %d times:\n%s", got, log)
	}

	if err := e.Close(); err != nil || !c.closed {
		t.Errorf("Close: %v, closed %v", err, c.closed)
	}
	before := c.calls(usb.ID)
	r.Sync()
	if c.calls(usb.ID) != before {
		t.Error("a closed endpoint is still being connected")
	}
}

func TestRouterFollowsPortsComingAndGoing(t *testing.T) {
	s := &system{}
	r, log := newTestRouter(s, "usb")
	c := &fakeConnector{}
	r.Add("Keyboard", c)
	if c.calls(usb.ID) != 0 {
		t.Fatal("connected to a port that is not there")
	}

	s.set(nil, usb)
	r.Sync()
	if c.calls(usb.ID) != 1 {
		t.Fatal("the port that appeared was not connected")
	}
	s.set(nil)
	r.Sync()
	if !strings.Contains(log.String(), "MIDI port no longer available") {
		t.Errorf("the port going was not logged:\n%s", log)
	}
	s.set(nil, usb)
	r.Sync()
	if got := strings.Count(log.String(), "connected to MIDI port"); got != 2 {
		t.Errorf("%d connections logged, want one for each time the port appeared:\n%s", got, log)
	}
}

func TestRouterReportsFailuresOnce(t *testing.T) {
	s := &system{err: errors.New("no sequencer")}
	r, log := newTestRouter(s, "usb")
	c := &fakeConnector{connectErr: errors.New("refused")}
	r.Add("Keyboard", c)
	r.Sync()
	if got := strings.Count(log.String(), "failed to list MIDI ports"); got != 1 {
		t.Errorf("the listing failure was logged %d times", got)
	}

	s.set(nil, usb)
	r.Sync()
	r.Sync()
	if got := strings.Count(log.String(), "failed to connect to MIDI port"); got != 1 {
		t.Errorf("the connection failure was logged %d times:\n%s", got, log)
	}

	// Once it works, it is connected and said so.
	c.mu.Lock()
	c.connectErr = nil
	c.mu.Unlock()
	r.Sync()
	if !strings.Contains(log.String(), "connected to MIDI port") {
		t.Errorf("no connection after the failure went away:\n%s", log)
	}
}

func TestRouterLeavesOtherEndpointsAlone(t *testing.T) {
	r, log := newTestRouter(&system{ports: []Port{usb}}, "usb")
	e := plain{}
	if got := r.Add("Keyboard", e); got != Endpoint(e) {
		t.Error("an endpoint without Connect was wrapped")
	}
	if !strings.Contains(log.String(), "does not support connections") {
		t.Errorf("nothing was said about it:\n%s", log)
	}
}

func TestRouterRun(t *testing.T) {
	s := &system{}
	r, _ := newTestRouter(s, "usb")
	c := &fakeConnector{}
	r.Add("Keyboard", c)
	done := make(chan struct{})
	go func() {
		r.Run(t.Context(), time.Millisecond)
		close(done)
	}()
	s.set(nil, usb)
	deadline := time.Now().Add(2 * time.Second)
	for c.calls(usb.ID) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the running router did not connect a port that appeared")
		}
		time.Sleep(time.Millisecond)
	}
}

// fakeDisconnector is a connector that can also end connections.
type fakeDisconnector struct {
	fakeConnector
	ended []string
	// refuse is how many disconnections fail before they work.
	refuse int
}

func (c *fakeDisconnector) Disconnect(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refuse > 0 {
		c.refuse--
		return errors.New("busy")
	}
	c.ended = append(c.ended, id)
	delete(c.connected, id)
	return nil
}

func TestRouterChangesItsPorts(t *testing.T) {
	s := &system{ports: []Port{usb, synth}}
	r, log := newTestRouter(s, "usb")
	c := &fakeDisconnector{}
	r.Add("Keyboard", c)
	if c.calls(usb.ID) != 1 || c.calls(synth.ID) != 0 {
		t.Fatalf("at first: usb %d, synth %d", c.calls(usb.ID), c.calls(synth.ID))
	}
	// Another port is chosen while the router runs: the new one is
	// connected and the old one, which is still there, let go of.
	r.SetMatch(MatchPorts([]string{"synth"}))
	if c.calls(synth.ID) != 1 || len(c.ended) != 1 || c.ended[0] != usb.ID {
		t.Fatalf("after the change: synth %d, ended %v", c.calls(synth.ID), c.ended)
	}
	if !strings.Contains(log.String(), "disconnected from MIDI port") || strings.Contains(log.String(), "MIDI port no longer available") {
		t.Errorf("the log:\n%s", log)
	}
	// None chosen: everything is let go of, once.
	r.SetMatch(MatchPorts(nil))
	r.Sync()
	if len(c.ended) != 2 || c.ended[1] != synth.ID {
		t.Errorf("after choosing none: ended %v", c.ended)
	}
}

// A port that cannot be let go of is tried again, not forgotten while the
// instrument still sends to it.
func TestRouterTriesAgainToDisconnect(t *testing.T) {
	s := &system{ports: []Port{usb}}
	r, log := newTestRouter(s, "usb")
	c := &fakeDisconnector{refuse: 1}
	r.Add("Keyboard", c)
	r.SetMatch(MatchPorts(nil))
	if len(c.ended) != 0 || !strings.Contains(log.String(), "failed to disconnect from MIDI port") {
		t.Fatalf("the first try: ended %v\n%s", c.ended, log)
	}
	r.Sync()
	if len(c.ended) != 1 || c.ended[0] != usb.ID {
		t.Errorf("the second try: ended %v", c.ended)
	}
}

// Endpoints share a line, and with it what a MIDI connection carries, for
// as long as they are connected to the same port, directly or through
// another that is connected to both.
func TestRouterLines(t *testing.T) {
	s := &system{ports: []Port{synth}}
	r, _ := newTestRouter(s, "usb")
	a, b := r.Add("A", &fakeDisconnector{}).(Shared), r.Add("B", &fakeDisconnector{}).(Shared)
	apart := func(when string) {
		t.Helper()
		if a.Line() == nil || a.Line() == b.Line() {
			t.Errorf("%s: two that share no port are on lines %p and %p", when, a.Line(), b.Line())
		}
	}
	together := func(when string) {
		t.Helper()
		if a.Line() == nil || a.Line() != b.Line() {
			t.Errorf("%s: two at one port are on lines %p and %p", when, a.Line(), b.Line())
		}
	}
	apart("without the port")
	s.set(nil, usb, synth)
	r.Sync()
	together("with the port")
	line := a.Line()
	for range 20 {
		r.Sync()
		if a.Line() != line || b.Line() != line {
			t.Fatal("the line is another at every look")
		}
	}
	s.set(errors.New("busy"))
	r.Sync()
	together("while the ports cannot be listed")
	s.set(nil, synth)
	r.Sync()
	apart("with the port gone")
	r.SetMatch(MatchPorts([]string{"synth"}))
	together("another port chosen")
	// The one whose line it was goes.
	a.Close()
	c := r.Add("C", &fakeDisconnector{}).(Shared)
	if b.Line() != c.Line() || b.Line() == nil {
		t.Error("the others are on different lines when one is gone")
	}
	r.SetMatch(MatchPorts(nil))
	if b.Line() == c.Line() {
		t.Error("no port chosen, and still one line")
	}
}

// Two instruments the user gives one raw MIDI port are on one line; the
// wrapper of an endpoint that receives tells of it as well.
func TestRouterLinesOfRawPorts(t *testing.T) {
	g := newRawRig(t, rawPortsAt(24, 3)...)
	g.add("a", "b", "c")
	g.settle()
	line := func(name string) *Line { return g.ends[name].(Shared).Line() }
	if line("a") == line("b") || line("b") == line("c") || line("a") == line("c") {
		t.Error("each has a port of its own, and some share a line")
	}
	g.choose("a", 3)
	g.choose("c", 3)
	g.settle()
	if line("a") != line("c") || line("a") == line("b") {
		t.Errorf("a and c have the port 3 (%s), on lines %p, %p; b on %p", g.has(), line("a"), line("c"), line("b"))
	}
	r, _ := newTestRouter(&system{ports: []Port{usb}}, "usb")
	x := r.Add("X", struct {
		*fakeConnector
		Receiver
	}{&fakeConnector{}, nil})
	y := r.Add("Y", &fakeConnector{})
	if x.(Shared).Line() != y.(Shared).Line() {
		t.Error("an endpoint that receives is on a line of its own")
	}
}

// Endpoints that hang together through a chain of ports are on one line,
// whichever way the chain goes.
func TestRouterLinesOfChains(t *testing.T) {
	r, _ := newTestRouter(&system{})
	add := func(name, raw string, ports ...string) *routed {
		e := &routed{router: r, name: name, connected: map[string]string{}, own: NewLine()}
		e.raw = raw
		for _, p := range ports {
			e.connected[p] = p
		}
		r.endpoints[e] = struct{}{}
		return e
	}
	a, b, c := add("a", "", "1"), add("b", "", "2"), add("c", "", "3")
	d, alone := add("d", "3", "2", "1"), add("e", "5", "4")
	r.share()
	if a.Line() != b.Line() || b.Line() != c.Line() || c.Line() != d.Line() {
		t.Error("a chain of ports is on several lines")
	}
	if alone.Line() == a.Line() || alone.Line() != alone.own {
		t.Error("one that is not in the chain is on its line")
	}
}

// What went wrong and was right again in between is said again.
func TestRouterSaysItAgain(t *testing.T) {
	s := &system{ports: []Port{usb}}
	r, log := newTestRouter(s, "usb")
	c := &fakeDisconnector{}
	c.connectErr = errors.New("refused")
	r.Add("Keyboard", c)
	for range 2 {
		s.set(errors.New("no list"))
		r.Sync()
		r.Sync()
		s.set(nil) // the port is gone, and is back at the next look
		r.Sync()
		s.set(nil, usb)
		r.Sync()
		r.Sync()
	}
	if n := strings.Count(log.String(), "failed to list MIDI ports"); n != 2 {
		t.Errorf("failed to list, said %d times:\n%s", n, log)
	}
	if n := strings.Count(log.String(), "failed to connect to MIDI port"); n != 3 {
		t.Errorf("failed to connect, said %d times:\n%s", n, log)
	}
}
