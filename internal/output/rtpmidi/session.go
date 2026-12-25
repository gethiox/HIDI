package rtpmidi

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gethiox/HIDI/internal/mdns"
	"github.com/gethiox/HIDI/internal/midi"
)

// DefaultPort is the first of the two ports a session usually has.
const DefaultPort = 5004

// Config is what the user chooses.
type Config struct {
	Enabled bool
	// Connect are the addresses HIDI invites, each a host with or without
	// a port.
	Connect []string
}

func (c Config) equal(d Config) bool {
	return c.Enabled == d.Enabled && slices.Equal(c.Connect, d.Connect)
}

// Peer is somebody who receives what HIDI sends.
type Peer struct {
	Name    string
	Address string
	// Delay is how long a packet takes to get there, half the way there and
	// back; zero until it is known.
	Delay time.Duration
}

// Status is how the session stands.
type Status struct {
	Enabled bool
	// Port is where others reach the session, 0 while it has none, for
	// which Problem then is the reason.
	Port    int
	Problem string
	Peers   []Peer
	// Missing are the addresses of the settings nobody answers from.
	Missing []string
}

// Options are what a session is made with.
type Options struct {
	// Name is what the others see.
	Name string
	// Port is the first port tried; DefaultPort if 0.
	Port int
	// Announce makes the session known on the network until ctx ends. It
	// may be nil.
	Announce func(ctx context.Context, port int)
	// Resolve finds the address of a host; nil for the system's way.
	Resolve func(ctx context.Context, host string) (netip.Addr, error)
	// Changed is called when the status is another. It may be nil.
	Changed func()
	Logger  *slog.Logger
}

// Session is the network side of all instruments. It is safe for concurrent
// use.
type Session struct {
	opts Options
	log  *slog.Logger

	mu     sync.Mutex
	config Config
	status Status
	// queue is what waits to be sent. Nothing is kept while nobody
	// listens.
	queue   []midi.Message
	heard   bool
	changed chan struct{} // holds a value after config changed
	waiting chan struct{} // holds a value while queue has something
}

// New returns a session that does nothing until [Session.Run].
func New(opts Options) *Session {
	if opts.Port == 0 {
		opts.Port = DefaultPort
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Changed == nil {
		opts.Changed = func() {}
	}
	if opts.Resolve == nil {
		opts.Resolve = Resolve
	}
	opts.Name = shortName(opts.Name)
	return &Session{opts: opts, log: opts.Logger, changed: make(chan struct{}, 1), waiting: make(chan struct{}, 1)}
}

// Set changes what the user chose. It takes effect at once.
func (s *Session) Set(c Config) {
	c.Connect = slices.Clone(c.Connect)
	s.mu.Lock()
	same := s.config.equal(c)
	s.config = c
	s.mu.Unlock()
	if !same {
		poke(s.changed)
	}
}

// Status returns how the session stands.
func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.status
	out.Enabled = s.config.Enabled
	out.Peers, out.Missing = slices.Clone(out.Peers), slices.Clone(out.Missing)
	return out
}

// Send passes messages on to everybody in the session. It never waits for
// the network.
func (s *Session) Send(msgs []midi.Message) {
	s.mu.Lock()
	heard := s.heard
	if heard {
		s.queue = append(s.queue, msgs...)
	}
	s.mu.Unlock()
	if heard {
		poke(s.waiting)
	}
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (s *Session) take() []midi.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	queue := s.queue
	s.queue = nil
	return queue
}

func (s *Session) wanted() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config
}

// setStatus shows how the session stands, and says so if that is new.
func (s *Session) setStatus(now Status) {
	s.mu.Lock()
	was := s.status
	same := was.Port == now.Port && was.Problem == now.Problem && slices.Equal(was.Peers, now.Peers) && slices.Equal(was.Missing, now.Missing)
	s.status = now
	s.heard = len(now.Peers) > 0
	if !s.heard {
		s.queue = nil
	}
	s.mu.Unlock()
	if !same {
		s.opts.Changed()
	}
}

// retryPorts is how long after a failure the ports are tried again.
const retryPorts = 10 * time.Second

// Run is the session until ctx ends. What was sent before that still goes
// out.
func (s *Session) Run(ctx context.Context) {
	said := ""
	for ctx.Err() == nil {
		if !s.wanted().Enabled {
			s.setStatus(Status{})
			select {
			case <-ctx.Done():
			case <-s.changed:
			}
			continue
		}
		err := s.serve(ctx)
		if err == nil {
			said = ""
			continue
		}
		if err.Error() != said {
			said = err.Error()
			s.log.Error("network MIDI unavailable; retrying", "error", err)
		}
		s.setStatus(Status{Problem: err.Error()})
		select {
		case <-ctx.Done():
		case <-s.changed:
		case <-time.After(retryPorts):
		}
	}
	s.setStatus(Status{})
}

// listen opens the two ports: those asked for or, where another program has
// them, the next that are free. The announcement tells which.
func listen(first int) (control, data *net.UDPConn, port int, err error) {
	const tries = 10
	for i := range tries {
		port = first + 2*i
		if control, err = net.ListenUDP("udp", &net.UDPAddr{Port: port}); err != nil {
			continue
		}
		if data, err = net.ListenUDP("udp", &net.UDPAddr{Port: port + 1}); err == nil {
			return control, data, port, nil
		}
		control.Close()
	}
	return nil, nil, 0, err
}

// packet is something that arrived.
type packet struct {
	data []byte
	from netip.AddrPort
	midi bool // on the second port
}

// receive passes on what arrives on a port until it is closed.
func receive(conn *net.UDPConn, isData bool, to chan<- packet, done <-chan struct{}) {
	buf := make([]byte, 2048)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// Windows says here that somebody HIDI wrote to was not
			// there. The port is as good as before.
			select {
			case <-done:
				return
			case <-time.After(10 * time.Millisecond):
			}
			continue
		}
		p := packet{data: slices.Clone(buf[:n]), from: netip.AddrPortFrom(from.Addr().Unmap(), from.Port()), midi: isData}
		select {
		case to <- p:
		case <-done:
			return
		}
	}
}

// The times of the protocol.
const (
	// inviteEvery is how long an invitation waits for its answer before it
	// is sent again, inviteTries how often it is, and callAgain how long
	// after that an address is tried anew. Somebody who ended the session,
	// or did not want it, is left alone for longer.
	inviteEvery  = time.Second
	inviteTries  = 5
	callAgain    = 5 * time.Second
	callAgainLet = 30 * time.Second
	// Who invited keeps the clocks in step, which is also how both sides
	// see that the other is there: a few times fast, then every syncEvery.
	syncFirst = 1500 * time.Millisecond
	syncFast  = 6
	syncEvery = 10 * time.Second
	// silentCalled is how long somebody HIDI invited may leave that
	// unanswered, and silentCaller how long one who invited HIDI may be
	// silent: some ask only once a minute.
	silentCalled = 35 * time.Second
	silentCaller = 150 * time.Second
	// halfway is how long an invitation may stop after the first port.
	halfway = 10 * time.Second
	// Something that was sent and not confirmed is told again when
	// nothing follows it, first after guardFirst, then after twice as long
	// each time up to guardMost. Somebody who never confirms anything gets
	// it guardTries times.
	guardFirst = 30 * time.Millisecond
	guardMost  = time.Second
	guardTries = 5
	// maxPeers is how many can take part.
	maxPeers = 16
)

// peer is somebody in the session, or about to be.
type peer struct {
	ssrc, token   uint32
	name          string
	control, data netip.AddrPort
	live          bool // both ports are through
	called        bool // HIDI invited it
	since, heard  time.Time
	delay         time.Duration

	journal *journal
	// confirms says that it ever sent a feedback.
	confirms bool
	guardAt  time.Time // zero while there is nothing to tell again
	guards   int

	syncAt time.Time // for one HIDI invited
	syncs  int
}

// call is an address HIDI invites.
type call struct {
	address string
	state   callState
	target  netip.AddrPort
	token   uint32
	tries   int
	at      time.Time // when the next step is due
	peer    uint32    // who answered, while called
	missing bool      // nobody was there, and that was logged
}

type callState uint8

const (
	callIdle callState = iota
	callResolving
	callControl // the first port was invited
	callData    // and the second
	callDone
)

// resolved is the address of a call.
type resolved struct {
	call *call
	to   netip.AddrPort
	err  error
}

// run is a session that has its ports. Only its own goroutine uses it.
type run struct {
	*Session
	conns   [2]*net.UDPConn // for the session, for MIDI
	port    int
	ssrc    uint32
	began   time.Time
	now     time.Time
	peers   map[uint32]*peer
	calls   []*call
	answers chan resolved
	buf     []byte
}

// serve is the session for as long as it is turned on. It returns an error if
// it has no ports.
func (s *Session) serve(ctx context.Context) error {
	control, data, port, err := listen(s.opts.Port)
	if err != nil {
		return err
	}
	r := s.begin(control, data, port, time.Now())
	s.log.Info("network MIDI enabled", "name", s.opts.Name, "port", port)

	inner, cancel := context.WithCancel(ctx)
	var helpers sync.WaitGroup
	packets := make(chan packet, 64)
	helpers.Go(func() { receive(control, false, packets, inner.Done()) })
	helpers.Go(func() { receive(data, true, packets, inner.Done()) })
	if s.opts.Announce != nil {
		helpers.Go(func() { s.opts.Announce(inner, port) })
	}
	defer helpers.Wait()
	defer func() {
		control.Close()
		data.Close()
	}()
	defer cancel()

	r.dial(s.wanted().Connect)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		r.show()
		timer.Reset(time.Until(r.due()))
		select {
		case <-ctx.Done():
			r.now = time.Now()
			r.end()
			return nil
		case <-s.changed:
			r.now = time.Now()
			c := s.wanted()
			if !c.Enabled {
				r.end()
				s.log.Info("network MIDI disabled")
				return nil
			}
			r.dial(c.Connect)
		case <-s.waiting:
			r.now = time.Now()
			r.send(s.take())
		case p := <-packets:
			r.now = time.Now()
			r.receive(p)
		case a := <-r.answers:
			r.now = time.Now()
			r.resolved(a)
		case <-timer.C:
			r.now = time.Now()
		}
		r.tick(inner)
	}
}

func (s *Session) begin(control, data *net.UDPConn, port int, now time.Time) *run {
	return &run{Session: s, conns: [2]*net.UDPConn{control, data}, port: port, ssrc: rand.Uint32(), began: now, now: now,
		peers: map[uint32]*peer{}, answers: make(chan resolved)}
}

// clock is the time as the session counts it, in tenths of a millisecond.
func (r *run) clock() uint64 { return uint64(r.now.Sub(r.began) / (100 * time.Microsecond)) }

const (
	onControl = iota
	onData
)

// write sends a packet. One that cannot be sent is as good as lost, which the
// other side has to cope with anyway.
func (r *run) write(port int, to netip.AddrPort, b []byte) {
	conn := r.conns[port]
	conn.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
	conn.WriteToUDPAddrPort(b, to)
}

func (r *run) command(port int, to netip.AddrPort, c command) {
	c.ssrc = r.ssrc
	if c.name == cmdInvite || c.name == cmdAccept {
		c.peerName = r.opts.Name
	}
	r.write(port, to, c.append(nil))
}

// receive looks at a packet that arrived.
func (r *run) receive(p packet) {
	port := onControl
	if p.midi {
		port = onData
	}
	if !isCommand(p.data) {
		// MIDI, of which only the sender matters.
		if len(p.data) >= 12 {
			ssrc := uint32(p.data[8])<<24 | uint32(p.data[9])<<16 | uint32(p.data[10])<<8 | uint32(p.data[11])
			r.known(ssrc, p.from)
		}
		return
	}
	c, err := parseCommand(p.data)
	if err != nil {
		return
	}
	switch c.name {
	case cmdInvite:
		r.invited(port, p.from, c)
	case cmdAccept:
		r.accepted(port, p.from, c)
	case cmdReject:
		for _, call := range r.calls {
			if (call.state == callControl || call.state == callData) && call.token == c.token && call.target.Addr() == p.from.Addr() {
				r.missing(call, "invitation rejected", callAgainLet)
			}
		}
	case cmdEnd:
		if peer := r.known(c.ssrc, p.from); peer != nil {
			r.drop(peer, "session ended by the receiver", callAgainLet)
		}
	case cmdSync:
		peer := r.known(c.ssrc, p.from)
		if peer == nil {
			return
		}
		switch c.count {
		case 0:
			r.command(port, p.from, command{name: cmdSync, count: 1, times: [3]uint64{c.times[0], r.clock()}})
		case 1:
			peer.syncs++
			peer.measured(r.clock() - c.times[0])
			r.command(port, p.from, command{name: cmdSync, count: 2, times: [3]uint64{c.times[0], c.times[1], r.clock()}})
		case 2:
			peer.measured(r.clock() - c.times[1])
		}
	case cmdFeedback:
		if peer := r.known(c.ssrc, p.from); peer != nil && peer.live {
			peer.confirms = true
			peer.journal.confirm(c.received)
			if !peer.journal.pending() {
				peer.guardAt = time.Time{}
			}
		}
	}
}

// measured takes in how long a packet took there and back, in the session's
// time. The shortest counts, with the others moving it slowly: a wireless
// network holds single packets back.
func (p *peer) measured(ticks uint64) {
	if ticks > 100_000 {
		return // ten seconds: a clock that jumped, or nonsense
	}
	delay := time.Duration(ticks) * 100 * time.Microsecond / 2
	if delay = max(delay, 100*time.Microsecond); p.delay == 0 || delay < p.delay {
		p.delay = delay
		return
	}
	p.delay += (delay - p.delay) / 8
	p.delay = p.delay.Round(100 * time.Microsecond)
}

// known returns who sent something, and notes that they are there.
func (r *run) known(ssrc uint32, from netip.AddrPort) *peer {
	p := r.peers[ssrc]
	if p == nil || p.control.Addr() != from.Addr() {
		return nil
	}
	p.heard = r.now
	return p
}

// invited answers an invitation.
func (r *run) invited(port int, from netip.AddrPort, c command) {
	p := r.peers[c.ssrc]
	reject := func() { r.command(port, from, command{name: cmdReject, token: c.token}) }
	if p != nil && p.control.Addr() != from.Addr() {
		r.drop(p, "connected from another address", callAgain)
		p = nil
	}
	switch {
	case c.ssrc == r.ssrc:
		reject() // HIDI's own address is among those it calls
		return
	case port == onControl:
		if p == nil {
			if len(r.peers) >= maxPeers {
				r.log.Warn("network MIDI invitation rejected; too many receivers", "receiver", c.peerName, "address", from)
				reject()
				return
			}
			p = &peer{ssrc: c.ssrc, token: c.token, since: r.now}
			r.peers[c.ssrc] = p
		}
		if p.token != c.token && p.live {
			// It began anew, and has forgotten the session it had.
			p.live, p.called, p.since = false, false, r.now
		}
		p.token, p.control, p.heard = c.token, from, r.now
		p.name = c.peerName
	default:
		if p == nil || p.token != c.token {
			reject()
			return
		}
		p.data, p.heard = from, r.now
		if !p.live {
			r.join(p)
		}
	}
	r.command(port, from, command{name: cmdAccept, token: c.token})
}

// join lets somebody take part from now on.
func (r *run) join(p *peer) {
	p.live, p.since, p.heard = true, r.now, r.now
	p.journal = newJournal(uint16(rand.Uint32()))
	p.guardAt, p.guards, p.confirms, p.syncs, p.delay = time.Time{}, 0, false, 0, 0
	r.log.Info("network MIDI receiver connected", "receiver", p.shown(), "address", p.control)
}

// shown is what a peer is called for the user.
func (p *peer) shown() string { return cmp.Or(p.name, p.control.String()) }

// drop takes somebody out of the session. Whoever is in the settings is
// invited again after a while.
func (r *run) drop(p *peer, why string, again time.Duration) {
	delete(r.peers, p.ssrc)
	if p.live {
		r.log.Info("network MIDI receiver disconnected", "receiver", p.shown(), "address", p.control, "reason", why)
	}
	for _, c := range r.calls {
		if c.state == callDone && c.peer == p.ssrc {
			c.state, c.at = callIdle, r.now.Add(again)
		}
	}
}

// send passes messages on to everybody.
func (r *run) send(msgs []midi.Message) {
	for len(msgs) > 0 {
		var list []byte
		var taken []midi.Message
		list, taken, msgs = takeCommands(r.buf[:0], msgs)
		r.buf = list
		for _, p := range r.peers {
			if p.live {
				r.sendTo(p, list, taken)
				p.guardAt, p.guards = r.now.Add(guardFirst), 0
			}
		}
	}
}

// sendTo sends one packet, with what went before it as the journal.
func (r *run) sendTo(p *peer, list []byte, msgs []midi.Message) {
	r.write(onData, p.data, p.journal.packet(list, msgs, uint32(r.clock()), r.ssrc, r.now))
}

// dial makes the calls those to these addresses.
func (r *run) dial(addresses []string) {
	was := r.calls
	r.calls = nil
	for _, a := range addresses {
		i := slices.IndexFunc(was, func(c *call) bool { return c.address == a })
		if i >= 0 {
			r.calls = append(r.calls, was[i])
			was = slices.Delete(was, i, i+1)
		} else if !slices.ContainsFunc(r.calls, func(c *call) bool { return c.address == a }) {
			r.calls = append(r.calls, &call{address: a, at: r.now})
		}
	}
	// The others are no longer asked for. One who invited HIDI stays.
	for _, c := range was {
		if p := r.peers[c.peer]; c.state == callDone && p != nil && p.called {
			r.bye(p)
			r.drop(p, "removed from the settings", 0)
		}
	}
}

// resolved goes on with a call whose address is known now, or not.
func (r *run) resolved(a resolved) {
	c := a.call
	if c.state != callResolving {
		return
	}
	if a.err != nil {
		r.missing(c, a.err.Error(), callAgain)
		return
	}
	// Whoever is here already, having invited HIDI, is not to get
	// everything twice.
	for _, p := range r.peers {
		if p.live && p.control == a.to {
			r.reached(c, p)
			return
		}
	}
	c.target, c.token, c.state = a.to, rand.Uint32(), callControl
	c.tries, c.at = 0, r.now
}

func (r *run) reached(c *call, p *peer) { c.state, c.peer, c.missing = callDone, p.ssrc, false }

// missing notes that nobody was reached at an address, says so once, and has
// it tried again.
func (r *run) missing(c *call, why string, again time.Duration) {
	if !c.missing {
		c.missing = true
		r.log.Warn("network MIDI receiver unavailable; retrying", "address", c.address, "reason", why)
	}
	c.state, c.at = callIdle, r.now.Add(again)
}

// accepted goes on after somebody took an invitation.
func (r *run) accepted(port int, from netip.AddrPort, a command) {
	for _, c := range r.calls {
		if c.token != a.token || c.target.Addr() != from.Addr() {
			continue
		}
		switch {
		case c.state == callControl && port == onControl:
			c.state, c.tries, c.at, c.peer = callData, 0, r.now, a.ssrc
		case c.state == callData && port == onData && a.ssrc == c.peer:
			p := r.peers[a.ssrc]
			if p != nil && p.live {
				r.reached(c, p) // it invited HIDI meanwhile
				return
			}
			if p == nil {
				p = &peer{ssrc: a.ssrc}
				r.peers[a.ssrc] = p
			}
			p.token, p.name, p.called = c.token, a.peerName, true
			p.control, p.data = c.target, from
			r.join(p)
			p.syncAt = r.now
			r.reached(c, p)
		}
		return
	}
}

// second returns the port after that of an address, the one for MIDI.
func second(a netip.AddrPort) netip.AddrPort { return netip.AddrPortFrom(a.Addr(), a.Port()+1) }

// due returns when something is to be done next.
func (r *run) due() time.Time {
	next := r.now.Add(time.Hour)
	at := func(t time.Time) {
		if t.Before(next) {
			next = t
		}
	}
	for _, p := range r.peers {
		at(p.expires())
		if p.live && p.called {
			at(p.syncAt)
		}
		if !p.guardAt.IsZero() {
			at(p.guardAt)
		}
	}
	for _, c := range r.calls {
		if c.state == callIdle || c.state == callControl || c.state == callData {
			at(c.at)
		}
	}
	return next
}

// expires returns when a peer counts as gone if it stays silent.
func (p *peer) expires() time.Time {
	switch {
	case !p.live:
		return p.since.Add(halfway)
	case p.called:
		return p.heard.Add(silentCalled)
	}
	return p.heard.Add(silentCaller)
}

// tick does what is due.
func (r *run) tick(ctx context.Context) {
	for _, p := range r.peers {
		if !r.now.Before(p.expires()) {
			r.drop(p, "no answer", callAgain)
			continue
		}
		if p.live && p.called && !r.now.Before(p.syncAt) {
			r.command(onData, p.data, command{name: cmdSync, times: [3]uint64{r.clock()}})
			p.syncAt = r.now.Add(syncEvery)
			if p.syncs < syncFast {
				p.syncAt = r.now.Add(syncFirst)
			}
		}
		if !p.guardAt.IsZero() && !r.now.Before(p.guardAt) {
			r.guard(p)
		}
	}
	for _, c := range r.calls {
		if r.now.Before(c.at) {
			continue
		}
		switch c.state {
		case callIdle:
			c.state = callResolving
			go func() {
				look, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				to, err := r.find(look, c.address)
				select {
				case r.answers <- resolved{c, to, err}:
				case <-ctx.Done():
				}
			}()
		case callControl, callData:
			if c.tries == inviteTries {
				r.missing(c, "no answer", callAgain)
				continue
			}
			c.tries++
			c.at = r.now.Add(inviteEvery)
			port, to := onControl, c.target
			if c.state == callData {
				port, to = onData, second(c.target)
			}
			r.command(port, to, command{name: cmdInvite, token: c.token})
		}
	}
}

// guard tells again how things stand, with a packet that has no commands but
// a journal: if the last packet got lost, nothing else would tell.
func (r *run) guard(p *peer) {
	p.guardAt = time.Time{}
	if !p.journal.pending() || !p.confirms && p.guards >= guardTries {
		return
	}
	r.sendTo(p, nil, nil)
	p.guards++
	p.guardAt = r.now.Add(min(guardFirst<<min(p.guards, 10), guardMost))
}

func (r *run) bye(p *peer) {
	if !p.live {
		return
	}
	// Whatever sounds is ended, and said again in case it gets lost.
	if msgs := p.journal.sounding(); len(msgs) > 0 {
		for len(msgs) > 0 {
			var list []byte
			var taken []midi.Message
			list, taken, msgs = takeCommands(r.buf[:0], msgs)
			r.sendTo(p, list, taken)
			r.buf = list
		}
	}
	if p.journal.pending() {
		for range 2 {
			r.sendTo(p, nil, nil)
		}
	}
	r.command(onControl, p.control, command{name: cmdEnd, token: p.token})
}

// end takes leave of everybody.
func (r *run) end() {
	r.send(r.take())
	for _, p := range r.peers {
		r.bye(p)
	}
	r.setStatus(Status{})
}

// show brings the status up to date.
func (r *run) show() {
	s := Status{Port: r.port}
	for _, p := range r.peers {
		if p.live {
			s.Peers = append(s.Peers, Peer{Name: p.shown(), Address: p.control.String(), Delay: p.delay})
		}
	}
	slices.SortFunc(s.Peers, func(a, b Peer) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Address, b.Address))
	})
	for _, c := range r.calls {
		if c.missing {
			s.Missing = append(s.Missing, c.address)
		}
	}
	r.setStatus(s)
}

// SplitAddress takes an address of the settings apart: a host, or a host and
// a port.
func SplitAddress(address string) (host string, port int, err error) {
	if a, err := netip.ParseAddr(address); err == nil {
		return a.String(), DefaultPort, nil // also one with colons of its own
	}
	host, port = address, DefaultPort
	if strings.Contains(address, ":") {
		var number string
		if host, number, err = net.SplitHostPort(address); err != nil {
			return "", 0, fmt.Errorf("invalid address %q", address)
		}
		if port, err = strconv.Atoi(number); err != nil || port < 1 || port > 65534 {
			return "", 0, fmt.Errorf("invalid port in address %q", address)
		}
	}
	if host == "" || strings.ContainsFunc(host, func(r rune) bool { return r <= ' ' || strings.ContainsRune(`/\@[]`, r) }) {
		return "", 0, fmt.Errorf("invalid address %q", address)
	}
	return host, port, nil
}

// find returns where the ports of an address of the settings are.
func (r *run) find(ctx context.Context, address string) (netip.AddrPort, error) {
	host, port, err := SplitAddress(address)
	if err != nil {
		return netip.AddrPort{}, err
	}
	at, err := netip.ParseAddr(host)
	if err != nil {
		if at, err = r.opts.Resolve(ctx, host); err != nil {
			return netip.AddrPort{}, err
		}
	}
	return netip.AddrPortFrom(at.Unmap(), uint16(port)), nil
}

// Resolve finds the address of a host. Names that end in .local are asked for
// on the local network, for which many Linux systems have nothing.
func Resolve(ctx context.Context, host string) (netip.Addr, error) {
	if strings.HasSuffix(strings.ToLower(strings.TrimSuffix(host, ".")), ".local") {
		if at, err := mdns.Lookup(ctx, host); err == nil {
			return at, nil
		}
	}
	all, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(all) == 0 {
		return netip.Addr{}, fmt.Errorf("host %q not found", host)
	}
	for _, a := range all {
		if a.Unmap().Is4() {
			return a.Unmap(), nil
		}
	}
	return all[0], nil
}
