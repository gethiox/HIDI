// Package mdns makes a service known on the local network and finds hosts
// there, without a server that would know them: multicast DNS (RFC 6762) and
// DNS service discovery (RFC 6763), as far as HIDI needs them.
//
// Other programs of the system may do the same for theirs, such as Avahi on
// Linux. They share the port, and each answers for what it announced.
package mdns

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// group is where multicast DNS takes place.
var group = netip.MustParseAddrPort("224.0.0.251:5353")

// Service is something that can be found on the network.
type Service struct {
	// Name is what the user sees. Type is what it is, such as
	// "_apple-midi._udp".
	Name, Type string
	// Host is the name of this machine, without ".local", under which the
	// service gives its addresses. It has to be one that no other program
	// answers for.
	Host string
	Port int
}

// HostLabel makes a name one that can be a part of a host's name.
func HostLabel(name string) string {
	name, _, _ = strings.Cut(name, ".")
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			return r
		}
		return '-'
	}, name)
	return strings.Trim(name[:min(len(name), 50)], "-")
}

// label makes text one part of a name: dots would take it apart.
func label(text string) string {
	text = strings.ReplaceAll(text, ".", " ")
	for len(text) > 63 {
		r := []rune(text)
		text = string(r[:len(r)-1])
	}
	return text
}

// names are those of a service, as the records have them.
type names struct{ kinds, kind, instance, host dnsmessage.Name }

func (s Service) names() (n names, err error) {
	for _, one := range []struct {
		to   *dnsmessage.Name
		text string
	}{
		{&n.kinds, "_services._dns-sd._udp.local."},
		{&n.kind, s.Type + ".local."},
		{&n.instance, label(s.Name) + "." + s.Type + ".local."},
		{&n.host, HostLabel(s.Host) + ".local."},
	} {
		name, nerr := dnsmessage.NewName(one.text)
		*one.to = name
		err = errors.Join(err, nerr)
	}
	return n, err
}

// How long others may remember the records, in seconds: those with an
// address for a shorter time, as it may change.
const (
	lifeLong  = 75 * 60
	lifeShort = 120
	// lifeLegacy is for those who asked in the old way.
	lifeLegacy = 10
)

const (
	// unique marks a record that no other host has another of: what was
	// known before is to be forgotten.
	unique = 1 << 15
	in     = dnsmessage.ClassINET
)

// question is what is asked about a service.
type question uint8

const (
	askKinds question = 1 << iota
	askKind
	askInstance
	askHost
)

// message writes the answers to these questions. Life bounds how long they
// are to be remembered; 0 says that they are no longer true.
func (n names) message(s Service, what question, addrs []netip.Addr, life uint32, h dnsmessage.Header, asked []dnsmessage.Question) ([]byte, error) {
	h.Response, h.Authoritative = true, true
	b := dnsmessage.NewBuilder(nil, h)
	b.EnableCompression()
	var err error
	try := func(e error) { err = errors.Join(err, e) }
	try(b.StartQuestions())
	for _, q := range asked {
		try(b.Question(q))
	}
	flush := dnsmessage.Class(unique)
	if len(asked) > 0 {
		flush = 0 // the old way has no such mark
	}
	head := func(name dnsmessage.Name, class dnsmessage.Class, most uint32) dnsmessage.ResourceHeader {
		return dnsmessage.ResourceHeader{Name: name, Class: in | class, TTL: min(life, most)}
	}
	try(b.StartAnswers())
	if what&askKinds != 0 {
		try(b.PTRResource(head(n.kinds, 0, lifeLong), dnsmessage.PTRResource{PTR: n.kind}))
	}
	if what&askKind != 0 {
		try(b.PTRResource(head(n.kind, 0, lifeLong), dnsmessage.PTRResource{PTR: n.instance}))
		what |= askInstance
	}
	if what&askInstance != 0 {
		try(b.SRVResource(head(n.instance, flush, lifeShort), dnsmessage.SRVResource{Port: uint16(s.Port), Target: n.host}))
		try(b.TXTResource(head(n.instance, flush, lifeLong), dnsmessage.TXTResource{TXT: []string{""}}))
		what |= askHost
	}
	if what&askHost != 0 {
		for _, a := range addrs {
			try(b.AResource(head(n.host, flush, lifeShort), dnsmessage.AResource{A: a.As4()}))
		}
	}
	if err != nil {
		return nil, err
	}
	return b.Finish()
}

// asked reads what a query asks about the service, except for what the
// asking side says it knows.
func (n names) asked(b []byte) (what question, h dnsmessage.Header, questions []dnsmessage.Question) {
	var p dnsmessage.Parser
	h, err := p.Start(b)
	if err != nil || h.Response || h.OpCode != 0 {
		return 0, h, nil
	}
	questions, err = p.AllQuestions()
	if err != nil {
		return 0, h, nil
	}
	same := func(a, b dnsmessage.Name) bool { return strings.EqualFold(a.String(), b.String()) }
	for _, q := range questions {
		is := func(types ...dnsmessage.Type) bool {
			return q.Type == dnsmessage.TypeALL || slices.Contains(types, q.Type)
		}
		switch {
		case same(q.Name, n.kinds) && is(dnsmessage.TypePTR):
			what |= askKinds
		case same(q.Name, n.kind) && is(dnsmessage.TypePTR):
			what |= askKind
		case same(q.Name, n.instance) && is(dnsmessage.TypeSRV, dnsmessage.TypeTXT):
			what |= askInstance
		case same(q.Name, n.host) && is(dnsmessage.TypeA):
			what |= askHost
		}
	}
	for {
		a, err := p.Answer()
		if err != nil {
			return what, h, questions
		}
		if ptr, ok := a.Body.(*dnsmessage.PTRResource); ok && same(a.Header.Name, n.kind) && same(ptr.PTR, n.instance) && a.Header.TTL >= lifeLong/2 {
			what &^= askKind
		}
	}
}

// look is how often the network is looked at for interfaces that came, went
// or have another address: a wireless one may be there long after HIDI.
const look = 3 * time.Second

// Announce makes the service known until ctx ends, on every network there is
// and comes to be.
func Announce(ctx context.Context, s Service, log *slog.Logger) {
	n, err := s.names()
	if err != nil {
		log.Error("failed to announce on the network", "error", err)
		return
	}
	on := map[string]*link{}
	defer func() {
		for _, l := range on {
			l.leave()
		}
	}()
	timer := time.NewTicker(look)
	defer timer.Stop()
	for {
		there := interfaces()
		for key, l := range on {
			if _, ok := there[key]; !ok {
				l.leave()
				delete(on, key)
			}
		}
		for key, i := range there {
			if on[key] != nil {
				continue
			}
			l, err := join(i, s, n)
			if err != nil {
				log.Debug("failed to announce on a network interface", "interface", i.Name, "error", err)
				continue // tried again at the next look
			}
			log.Debug("announced on the network", "interface", i.Name, "name", s.Name)
			on[key] = l
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

// face is a network interface with its addresses.
type face struct {
	net.Interface
	addrs []netip.Addr
}

// interfaces returns those that reach a network, by name and addresses: one
// that got another address counts as another.
func interfaces() map[string]face {
	out := map[string]face{}
	all, err := net.Interfaces()
	if err != nil {
		return out
	}
	const need = net.FlagUp | net.FlagMulticast
	for _, i := range all {
		if i.Flags&need != need || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		f, key := face{Interface: i}, i.Name
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
				f.addrs = append(f.addrs, p.Addr())
				key += " " + p.Addr().String()
			}
		}
		if len(f.addrs) > 0 {
			out[key] = f
		}
	}
	return out
}

// link announces the service on one network.
type link struct {
	conn    *net.UDPConn
	service Service
	names   names
	addrs   []netip.Addr
	quit    chan struct{}
	done    chan struct{}
}

func join(i face, s Service, n names) (*link, error) {
	conn, err := net.ListenMulticastUDP("udp4", &i.Interface, net.UDPAddrFromAddrPort(group))
	if err != nil {
		return nil, err
	}
	prepare(conn)
	l := &link{conn: conn, service: s, names: n, addrs: i.addrs, quit: make(chan struct{}), done: make(chan struct{})}
	go l.answer()
	go func() {
		// Twice, a second apart: one may get lost.
		defer close(l.done)
		l.say(askKind, lifeLong)
		select {
		case <-time.After(time.Second):
			l.say(askKind, lifeLong)
		case <-l.quit:
		}
	}()
	return l, nil
}

// leave says that the service is gone, and stops.
func (l *link) leave() {
	close(l.quit)
	<-l.done
	l.say(askKind, 0)
	l.conn.Close()
}

// say tells everybody.
func (l *link) say(what question, life uint32) {
	b, err := l.names.message(l.service, what, l.addrs, life, dnsmessage.Header{}, nil)
	if err == nil {
		l.conn.WriteToUDPAddrPort(b, group)
	}
}

// answer answers the queries on the network until the link is closed.
func (l *link) answer() {
	buf := make([]byte, 9000)
	for {
		size, from, err := l.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			select {
			case <-l.quit:
				return
			case <-time.After(100 * time.Millisecond):
				continue
			}
		}
		what, h, questions := l.names.asked(buf[:size])
		switch {
		case what == 0:
		case from.Port() == group.Port():
			l.say(what, lifeLong)
		default:
			// Asked in the old way, by a program that knows nothing of
			// multicast: it waits for an answer of its own.
			b, err := l.names.message(l.service, what, l.addrs, lifeLegacy, dnsmessage.Header{ID: h.ID}, questions)
			if err == nil {
				l.conn.WriteToUDPAddrPort(b, from)
			}
		}
	}
}

// ErrNotFound says that nobody on the network has the name.
var ErrNotFound = errors.New("host not found on the local network")

// Lookup finds the IPv4 address of a host whose name ends in ".local", by
// asking on every network at once.
func Lookup(ctx context.Context, host string) (netip.Addr, error) {
	name, err := dnsmessage.NewName(strings.TrimSuffix(host, ".") + ".")
	if err != nil {
		return netip.Addr{}, err
	}
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: uint16(time.Now().UnixNano())})
	if err := errors.Join(b.StartQuestions(), b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: in})); err != nil {
		return netip.Addr{}, err
	}
	query, err := b.Finish()
	if err != nil {
		return netip.Addr{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	found := make(chan netip.Addr, 1)
	asked := 0
	for _, i := range interfaces() {
		// Sent from an address of the interface, it goes out there.
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: i.addrs[0].AsSlice()})
		if err != nil {
			continue
		}
		asked++
		prepare(conn)
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		go func() {
			defer conn.Close()
			go func() {
				for ctx.Err() == nil {
					conn.WriteToUDPAddrPort(query, group)
					select {
					case <-ctx.Done():
					case <-time.After(500 * time.Millisecond):
					}
				}
			}()
			buf := make([]byte, 9000)
			for {
				size, _, err := conn.ReadFromUDPAddrPort(buf)
				if err != nil {
					if errors.Is(err, net.ErrClosed) {
						return
					}
					time.Sleep(50 * time.Millisecond)
					continue
				}
				if a, ok := addressOf(name, buf[:size]); ok {
					select {
					case found <- a:
					default:
					}
					return
				}
			}
		}()
	}
	if asked == 0 {
		return netip.Addr{}, ErrNotFound
	}
	select {
	case a := <-found:
		return a, nil
	case <-ctx.Done():
		return netip.Addr{}, ErrNotFound
	}
}

// addressOf reads the address of a host from an answer.
func addressOf(name dnsmessage.Name, b []byte) (netip.Addr, bool) {
	var p dnsmessage.Parser
	if h, err := p.Start(b); err != nil || !h.Response || p.SkipAllQuestions() != nil {
		return netip.Addr{}, false
	}
	for {
		a, err := p.Answer()
		if err != nil {
			return netip.Addr{}, false
		}
		if r, ok := a.Body.(*dnsmessage.AResource); ok && strings.EqualFold(a.Header.Name.String(), name.String()) {
			return netip.AddrFrom4(r.A), true
		}
	}
}
