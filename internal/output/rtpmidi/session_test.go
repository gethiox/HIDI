package rtpmidi

import (
	"context"
	"net"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
)

// other is a program on the other side, as the test plays it.
type other struct {
	t             *testing.T
	control, data *net.UDPConn
	name          string
	ssrc          uint32
	got           *receiver
}

func newOther(t *testing.T, name string, ssrc uint32) *other {
	control, data, _, err := listen(20000 + int(ssrc%100)*20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close(); data.Close() })
	return &other{t: t, control: control, data: data, name: name, ssrc: ssrc, got: &receiver{state: map[string]int{}}}
}

func (o *other) address() string {
	return netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(o.control.LocalAddr().(*net.UDPAddr).Port)).String()
}

// read returns the next packet on a port, or nil if there is none.
func (o *other) read(conn *net.UDPConn) ([]byte, netip.AddrPort) {
	buf := make([]byte, 2000)
	conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	n, from, err := conn.ReadFromUDPAddrPort(buf)
	if err != nil {
		return nil, from
	}
	// Where there is IPv6 as well, an IPv4 address comes in its form.
	return buf[:n], netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
}

// command returns the next packet on a port, which has to be this command.
func (o *other) command(conn *net.UDPConn, name string) (command, netip.AddrPort) {
	o.t.Helper()
	b, from := o.read(conn)
	c, err := parseCommand(b)
	if err != nil || c.name != name {
		o.t.Fatalf("got % x (%q, %v), want %q", b, c.name, err, name)
	}
	return c, from
}

// quiet makes sure that nothing more came.
func (o *other) quiet() {
	o.t.Helper()
	for _, conn := range []*net.UDPConn{o.control, o.data} {
		if b, _ := o.read(conn); b != nil {
			o.t.Fatalf("got % x, want nothing", b)
		}
	}
}

// midi takes in all MIDI that came and returns how many packets it was.
func (o *other) midi() (packets int) {
	o.t.Helper()
	for {
		b, _ := o.read(o.data)
		if b == nil {
			return packets
		}
		if isCommand(b) {
			o.t.Fatalf("got % x, want MIDI", b)
		}
		packets++
		if err := o.got.take(b); err != nil {
			o.t.Fatal(err)
		}
	}
}

// stage is a session whose clock and packets the test moves.
type stage struct {
	t *testing.T
	*run
	ctx context.Context
}

func newStage(t *testing.T) *stage {
	control, data, port, err := listen(21000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { control.Close(); data.Close() })
	s := New(Options{Name: "HIDI test"})
	return &stage{t: t, run: s.begin(control, data, port, time.Now()), ctx: t.Context()}
}

func (s *stage) at(port int) netip.AddrPort {
	return netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(s.port+port))
}

// from hands the session a packet of the other side.
func (s *stage) from(o *other, port int, c command) {
	c.ssrc, c.peerName = o.ssrc, o.name
	conn := []*net.UDPConn{o.control, o.data}[port]
	at := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(conn.LocalAddr().(*net.UDPAddr).Port))
	s.receive(packet{data: c.append(nil), from: at, midi: port == onData})
	s.show()
}

// wait lets time go by, with everything that is due in it.
func (s *stage) wait(d time.Duration) {
	end := s.now.Add(d)
	for due := s.due(); !due.After(end); due = s.due() {
		s.now = due
		s.tick(s.ctx)
	}
	s.now = end
	s.tick(s.ctx)
	s.show()
}

// invite has the other side invite HIDI.
func (s *stage) invite(o *other, token uint32) {
	s.t.Helper()
	for port, conn := range []*net.UDPConn{o.control, o.data} {
		s.from(o, port, command{name: cmdInvite, token: token})
		c, from := o.command(conn, cmdAccept)
		if c.token != token || c.ssrc != s.ssrc || c.peerName != "HIDI test" || from != s.at(port) {
			s.t.Fatalf("answered %+v from %v", c, from)
		}
	}
}

func (s *stage) peersAre(want ...string) {
	s.t.Helper()
	var got []string
	for _, p := range s.Status().Peers {
		got = append(got, p.Name)
	}
	if !slices.Equal(got, want) {
		s.t.Fatalf("receivers are %q, want %q", got, want)
	}
}

func on(note uint8) midi.Message  { return midi.NoteOn(0, midi.Note(note), midi.From7(100)) }
func off(note uint8) midi.Message { return midi.NoteOff(0, midi.Note(note), 0) }

func TestInvited(t *testing.T) {
	s, o := newStage(t), newOther(t, "phone", 1)
	s.from(o, onControl, command{name: cmdInvite, token: 7})
	o.command(o.control, cmdAccept)
	s.peersAre() // only one port is through
	s.from(o, onData, command{name: cmdInvite, token: 7})
	o.command(o.data, cmdAccept)
	s.peersAre("phone")

	s.send([]midi.Message{on(60), on(61)})
	if o.midi() != 1 || o.got.state["note 0 60"] != 100 || o.got.state["note 0 61"] != 100 {
		t.Errorf("received %v", o.got.state)
	}

	// The clocks: HIDI answers with its own.
	s.now = s.now.Add(3 * time.Second)
	s.from(o, onData, command{name: cmdSync, times: [3]uint64{1234}})
	c, _ := o.command(o.data, cmdSync)
	if c.count != 1 || c.times[0] != 1234 || c.times[1] < 30_000 || c.ssrc != s.ssrc {
		t.Errorf("answered %+v", c)
	}
	s.now = s.now.Add(6 * time.Millisecond)
	s.from(o, onData, command{name: cmdSync, count: 2, times: c.times})
	if d := s.Status().Peers[0].Delay; d != 3*time.Millisecond {
		t.Errorf("delay is %v", d)
	}
	o.quiet()

	s.from(o, onControl, command{name: cmdEnd, token: 7})
	s.peersAre()
	s.send([]midi.Message{off(60)})
	o.quiet()
}

// What was sent last and got lost is told again, until it is confirmed.
func TestTellsAgain(t *testing.T) {
	for _, confirms := range []bool{false, true} {
		s, o := newStage(t), newOther(t, "phone", 1)
		s.invite(o, 7)
		s.send([]midi.Message{on(60)})
		if o.midi() != 1 {
			t.Fatal("no MIDI")
		}
		s.wait(time.Second) // about the note on
		o.midi()
		if confirms {
			s.from(o, onControl, command{name: cmdFeedback, received: uint32(o.got.highest)})
		}
		s.send([]midi.Message{off(60)})
		if b, _ := o.read(o.data); b == nil { // lost
			t.Fatal("no MIDI")
		}
		s.wait(40 * time.Millisecond)
		if n := o.midi(); n != 1 {
			t.Errorf("told %d times", n)
		}
		if v := o.got.state["note 0 60"]; v != 0 {
			t.Errorf("the note still sounds: %d", v)
		}
		if confirms {
			// It says that it can confirm: HIDI goes on until it does.
			s.wait(20 * time.Second)
			if n := o.midi(); n < 15 || n > 30 {
				t.Errorf("told another %d times", n)
			}
			s.from(o, onControl, command{name: cmdFeedback, received: uint32(o.got.highest)})
		} else {
			s.wait(20 * time.Second)
			if n := o.midi(); n != guardTries-1 {
				t.Errorf("told another %d times", n)
			}
		}
		s.wait(20 * time.Second)
		o.quiet()
	}
}

func TestCalls(t *testing.T) {
	s, o := newStage(t), newOther(t, "mac", 1)
	s.dial([]string{o.address()})
	// step has the session look for the address, which takes a moment.
	find := func() {
		s.tick(s.ctx)
		s.resolved(<-s.answers)
		s.tick(s.ctx)
	}
	find()
	c, from := o.command(o.control, cmdInvite)
	if from != s.at(onControl) || c.peerName != "HIDI test" {
		t.Fatalf("invited by %+v from %v", c, from)
	}
	// Asked again as long as nobody answers, and later once more.
	s.wait(20 * time.Second / 5)
	for range inviteTries - 1 {
		o.command(o.control, cmdInvite)
	}
	o.quiet()
	s.wait(time.Second)
	if got := s.Status().Missing; !slices.Equal(got, []string{o.address()}) {
		t.Errorf("missing are %q", got)
	}
	s.wait(callAgain)
	s.resolved(<-s.answers)
	s.tick(s.ctx)
	c, _ = o.command(o.control, cmdInvite)

	s.from(o, onControl, command{name: cmdAccept, token: c.token + 1}) // of another invitation
	o.quiet()
	s.from(o, onControl, command{name: cmdAccept, token: c.token})
	s.tick(s.ctx)
	if c2, from := o.command(o.data, cmdInvite); c2.token != c.token || from != s.at(onData) {
		t.Fatalf("invited with %+v from %v", c2, from)
	}
	s.peersAre()
	s.from(o, onData, command{name: cmdAccept, token: c.token})
	s.peersAre("mac")
	if got := s.Status().Missing; len(got) > 0 {
		t.Errorf("missing are %q", got)
	}

	// HIDI keeps the clocks in step, and measures how far away the other is.
	s.tick(s.ctx)
	sync, _ := o.command(o.data, cmdSync)
	s.now = s.now.Add(10 * time.Millisecond)
	s.from(o, onData, command{name: cmdSync, count: 1, times: [3]uint64{sync.times[0], 99}})
	if a, _ := o.command(o.data, cmdSync); a.count != 2 || a.times[1] != 99 || a.times[2] != sync.times[0]+100 {
		t.Errorf("answered %+v", a)
	}
	if d := s.Status().Peers[0].Delay; d != 5*time.Millisecond {
		t.Errorf("delay is %v", d)
	}

	// Silence for long enough counts as gone, and HIDI invites again.
	s.wait(silentCalled - time.Second)
	s.peersAre("mac")
	s.wait(time.Second)
	s.peersAre()
	for b, _ := o.read(o.data); b != nil; b, _ = o.read(o.data) {
	}
	s.wait(callAgain)
	s.resolved(<-s.answers)
	s.tick(s.ctx)
	c, _ = o.command(o.control, cmdInvite)

	// Who says no is asked again much later.
	s.from(o, onControl, command{name: cmdReject, token: c.token})
	s.wait(callAgainLet - time.Second)
	o.quiet()
	s.wait(time.Second)
	s.resolved(<-s.answers)
	s.tick(s.ctx)
	o.command(o.control, cmdInvite)

	// An address that is taken out of the settings is left alone.
	s.dial(nil)
	s.wait(time.Minute)
	o.quiet()
}

// Somebody who invited HIDI and is in its settings too gets everything once.
func TestNobodyTwice(t *testing.T) {
	s, o := newStage(t), newOther(t, "mac", 1)
	s.invite(o, 7)
	s.dial([]string{o.address(), o.address()})
	s.tick(s.ctx)
	s.resolved(<-s.answers)
	s.wait(20 * time.Second)
	o.quiet()
	s.peersAre("mac")

	// Taken out of the settings, it stays: it came by itself.
	s.dial(nil)
	s.show()
	s.peersAre("mac")
}

// A program that was started again may come before the old session is over.
func TestInvitedAnew(t *testing.T) {
	s, o := newStage(t), newOther(t, "phone", 1)
	s.invite(o, 7)
	s.send([]midi.Message{on(60)})
	o.midi()
	s.invite(o, 8)
	o.got = &receiver{state: map[string]int{}}
	s.peersAre("phone")
	s.send([]midi.Message{on(61)})
	o.midi()
	if want := map[string]int{"note 0 61": 100}; !reflect.DeepEqual(o.got.state, want) {
		t.Errorf("received %v", o.got.state)
	}
	// The same invitation again is only an answer that got lost.
	s.invite(o, 8)
	s.send([]midi.Message{off(61)})
	o.midi()
	if o.got.state["note 0 61"] != 0 {
		t.Error("the note still sounds")
	}
}

func TestNotEverybody(t *testing.T) {
	s := newStage(t)
	itself := newOther(t, "itself", s.ssrc)
	itself.ssrc = s.ssrc
	s.from(itself, onControl, command{name: cmdInvite, token: 1})
	itself.command(itself.control, cmdReject)

	o := newOther(t, "phone", 1)
	s.from(o, onData, command{name: cmdInvite, token: 7}) // not without the first port
	o.command(o.data, cmdReject)
	s.from(o, onControl, command{name: cmdEnd, token: 7})
	s.from(o, onControl, command{name: cmdFeedback, received: 1})
	s.from(o, onData, command{name: cmdSync})
	o.quiet()

	// One who stops halfway makes room again.
	for i := range uint32(maxPeers) {
		o.ssrc = 100 + i
		s.from(o, onControl, command{name: cmdInvite, token: 7})
		o.command(o.control, cmdAccept)
	}
	o.ssrc = 1
	s.from(o, onControl, command{name: cmdInvite, token: 7})
	o.command(o.control, cmdReject)
	s.wait(halfway)
	s.invite(o, 7)
	s.peersAre("phone")
	s.wait(silentCaller)
	s.peersAre()
}

// Leaving ends what sounds, and says so.
func TestLeaves(t *testing.T) {
	s, o := newStage(t), newOther(t, "phone", 1)
	s.invite(o, 7)
	s.send([]midi.Message{on(60), on(61), off(61), midi.ControlChange(3, 7, midi.From7(5))})
	s.Send([]midi.Message{on(62)}) // still waiting
	s.end()
	if n := o.midi(); n < 3 {
		t.Errorf("%d packets", n)
	}
	if want := map[string]int{"note 0 60": 0, "note 0 61": 0, "note 0 62": 0, "cc 3 7": 5}; !reflect.DeepEqual(o.got.state, want) {
		t.Errorf("received %v", o.got.state)
	}
	if c, _ := o.command(o.control, cmdEnd); c.token != 7 || c.ssrc != s.ssrc {
		t.Errorf("ended with %+v", c)
	}
}

// The whole of it, with the clock running.
func TestRun(t *testing.T) {
	announced := make(chan int, 4)
	changed := make(chan struct{}, 1)
	s := New(Options{Name: "HIDI test", Port: 22000, Changed: func() { poke(changed) },
		Announce: func(ctx context.Context, port int) { announced <- port; <-ctx.Done(); announced <- 0 }})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	status := func(what string, is func(Status) bool) {
		t.Helper()
		late := time.After(5 * time.Second)
		for !is(s.Status()) {
			select {
			case <-changed:
			case <-late:
				t.Fatalf("%s: %+v", what, s.Status())
			}
		}
	}
	s.Send([]midi.Message{on(1)}) // to nobody

	o := newOther(t, "mac", 1)
	taken, err := net.ListenUDP("udp", &net.UDPAddr{Port: 22001})
	if err != nil {
		t.Skip(err)
	}
	defer taken.Close()
	s.Set(Config{Enabled: true, Connect: []string{o.address()}})
	port := <-announced
	if port != 22002 {
		t.Errorf("the port is %d, though half of 22000 is taken", port)
	}
	var c command
	for port, conn := range []*net.UDPConn{o.control, o.data} {
		buf := make([]byte, 100)
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			t.Fatal(err)
		}
		if c, err = parseCommand(buf[:n]); err != nil || c.name != cmdInvite {
			t.Fatalf("%+v, %v", c, err)
		}
		_ = port
		conn.WriteToUDPAddrPort(command{name: cmdAccept, token: c.token, ssrc: o.ssrc, peerName: o.name}.append(nil), from)
	}
	status("not connected", func(s Status) bool { return s.Enabled && s.Port == port && len(s.Peers) == 1 })
	s.Send([]midi.Message{on(60)})
	time.Sleep(20 * time.Millisecond)
	s.Set(Config{})
	status("not turned off", func(s Status) bool { return !s.Enabled && s.Port == 0 && len(s.Peers) == 0 })
	if <-announced != 0 {
		t.Error("still announced")
	}
	o.command(o.data, cmdSync)
	o.midi()
	if want := map[string]int{"note 0 60": 0}; !reflect.DeepEqual(o.got.state, want) {
		t.Errorf("received %v", o.got.state)
	}
	o.command(o.control, cmdEnd)

	s.Set(Config{Enabled: true})
	<-announced
	status("not on again", func(s Status) bool { return s.Port != 0 })
	cancel()
	<-done
}

func TestSplitAddress(t *testing.T) {
	for _, c := range []struct {
		in, host string
		port     int
	}{
		{"192.168.1.5", "192.168.1.5", 5004},
		{"192.168.1.5:5010", "192.168.1.5", 5010},
		{"mac.local", "mac.local", 5004},
		{"mac.local:6000", "mac.local", 6000},
		{"fe80::1", "fe80::1", 5004},
		{"[fe80::1]:5010", "fe80::1", 5010},
	} {
		if host, port, err := SplitAddress(c.in); err != nil || host != c.host || port != c.port {
			t.Errorf("%q: %q, %d, %v", c.in, host, port, err)
		}
	}
	for _, bad := range []string{"", ":5004", "a:", "a:x", "a:0", "a:65535", "a b", "http://a", "a:1:2", "[a"} {
		if host, port, err := SplitAddress(bad); err == nil {
			t.Errorf("%q is taken for %q, %d", bad, host, port)
		}
	}
}

func TestParseCommand(t *testing.T) {
	for _, c := range []command{
		{name: cmdInvite, token: 1, ssrc: 2, peerName: "Köln"},
		{name: cmdAccept, token: 1 << 31, ssrc: 1<<32 - 1},
		{name: cmdReject, token: 1, ssrc: 2},
		{name: cmdEnd, token: 1, ssrc: 2},
		{name: cmdSync, ssrc: 3, count: 2, times: [3]uint64{1, 1 << 40, 1<<64 - 1}},
		{name: cmdFeedback, ssrc: 3, received: 77},
	} {
		b := c.append(nil)
		if got, err := parseCommand(b); err != nil || got != c {
			t.Errorf("%+v came back as %+v, %v", c, got, err)
		}
		if _, err := parseCommand(b[:7]); err == nil {
			t.Errorf("half of %q was taken", c.name)
		}
	}
	// What macOS sends, name and all.
	b := []byte("\xff\xffIN\x00\x00\x00\x02\x11\x22\x33\x44\xaa\xbb\xcc\xddMacBook\x00")
	if got, _ := parseCommand(b); got.token != 0x11223344 || got.ssrc != 0xaabbccdd || got.peerName != "MacBook" {
		t.Errorf("%+v", got)
	}
	if got := shortName(strings.Repeat("ö", 40)); len(got) > 63 || !strings.HasPrefix(got, "öö") || strings.ContainsRune(got, 0xFFFD) {
		t.Errorf("%q", got)
	}
}

func FuzzReceive(f *testing.F) {
	f.Add(command{name: cmdInvite, token: 1, ssrc: 2, peerName: "a"}.append(nil), false)
	f.Add(command{name: cmdInvite, token: 7, ssrc: 1, peerName: "a"}.append(nil), true)
	f.Add(command{name: cmdSync, ssrc: 1}.append(nil), true)
	f.Add(command{name: cmdFeedback, ssrc: 1, received: 1 << 16}.append(nil), false)
	control, data, port, err := listen(23000)
	if err != nil {
		f.Skip(err)
	}
	f.Cleanup(func() { control.Close(); data.Close() })
	s := New(Options{Name: "HIDI test"})
	from := netip.MustParseAddrPort("127.0.0.1:9") // nobody is there
	f.Fuzz(func(t *testing.T, b []byte, isData bool) {
		r := s.begin(control, data, port, time.Now())
		for _, isData := range []bool{false, true} {
			r.receive(packet{data: command{name: cmdInvite, token: 7, ssrc: 1}.append(nil), from: from, midi: isData})
		}
		r.send([]midi.Message{on(60)})
		r.receive(packet{data: b, from: from, midi: isData})
		r.now = r.now.Add(time.Second)
		r.tick(t.Context())
		r.send([]midi.Message{off(60)})
		r.end()
	})
}
