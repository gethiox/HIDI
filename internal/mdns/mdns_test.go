package mdns

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

var service = Service{Name: "HIDI pi", Type: "_apple-midi._udp", Host: "hidi-pi", Port: 5004}

func query(t testing.TB, h dnsmessage.Header, known []dnsmessage.Resource, asked ...string) []byte {
	m := dnsmessage.Message{Header: h, Answers: known}
	for _, q := range asked {
		name, kind, _ := strings.Cut(q, "|")
		types := map[string]dnsmessage.Type{"PTR": dnsmessage.TypePTR, "SRV": dnsmessage.TypeSRV, "TXT": dnsmessage.TypeTXT, "A": dnsmessage.TypeA, "ANY": dnsmessage.TypeALL, "AAAA": dnsmessage.TypeAAAA}
		m.Questions = append(m.Questions, dnsmessage.Question{Name: dnsmessage.MustNewName(name), Type: types[kind], Class: dnsmessage.ClassINET})
	}
	b, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAsked(t *testing.T) {
	n, err := service.names()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		asked []string
		want  question
	}{
		{[]string{"_apple-midi._udp.local.|PTR"}, askKind},
		{[]string{"_Apple-MIDI._udp.local.|ANY"}, askKind},
		{[]string{"_services._dns-sd._udp.local.|PTR"}, askKinds},
		{[]string{"HIDI pi._apple-midi._udp.local.|SRV", "HIDI pi._apple-midi._udp.local.|TXT"}, askInstance},
		{[]string{"hidi-pi.local.|A", "_apple-midi._udp.local.|PTR"}, askHost | askKind},
		{[]string{"hidi-pi.local.|AAAA"}, 0},
		{[]string{"other.local.|A", "_http._tcp.local.|PTR"}, 0},
	} {
		if got, _, _ := n.asked(query(t, dnsmessage.Header{}, nil, c.asked...)); got != c.want {
			t.Errorf("%q: %b, want %b", c.asked, got, c.want)
		}
	}
	if got, _, _ := n.asked(query(t, dnsmessage.Header{Response: true}, nil, "hidi-pi.local.|A")); got != 0 {
		t.Error("an answer was taken for a question")
	}
	// What the other side knows already is not told again.
	for life, want := range map[uint32]question{lifeLong: 0, 60: askKind} {
		known := []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: n.kind, Class: dnsmessage.ClassINET, TTL: life}, Body: &dnsmessage.PTRResource{PTR: n.instance}}}
		if got, _, _ := n.asked(query(t, dnsmessage.Header{}, known, "_apple-midi._udp.local.|PTR")); got != want {
			t.Errorf("known for %d s: %b, want %b", life, got, want)
		}
	}
}

// records writes the answers of a message as text.
func records(t *testing.T, b []byte) (h dnsmessage.Header, out []string) {
	var m dnsmessage.Message
	if err := m.Unpack(b); err != nil {
		t.Fatal(err)
	}
	for _, a := range m.Answers {
		text := fmt.Sprintf("%s %x %d ", a.Header.Name, uint16(a.Header.Class), a.Header.TTL)
		switch r := a.Body.(type) {
		case *dnsmessage.PTRResource:
			text += r.PTR.String()
		case *dnsmessage.SRVResource:
			text += fmt.Sprint(r.Target, " ", r.Port)
		case *dnsmessage.TXTResource:
			text += fmt.Sprintf("%q", r.TXT)
		case *dnsmessage.AResource:
			text += netip.AddrFrom4(r.A).String()
		}
		out = append(out, text)
	}
	return m.Header, out
}

func TestMessage(t *testing.T) {
	n, _ := service.names()
	addrs := []netip.Addr{netip.MustParseAddr("10.0.0.7")}
	b, err := n.message(service, askKind, addrs, lifeLong, dnsmessage.Header{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h, got := records(t, b)
	want := []string{
		"_apple-midi._udp.local. 1 4500 HIDI pi._apple-midi._udp.local.",
		"HIDI pi._apple-midi._udp.local. 8001 120 hidi-pi.local. 5004",
		`HIDI pi._apple-midi._udp.local. 8001 4500 [""]`,
		"hidi-pi.local. 8001 120 10.0.0.7",
	}
	if !slices.Equal(got, want) || !h.Response || !h.Authoritative {
		t.Errorf("%+v\n%s", h, strings.Join(got, "\n"))
	}
	for what, want := range map[question]int{askKinds: 1, askInstance: 3, askHost: 1} {
		b, _ := n.message(service, what, addrs, lifeLong, dnsmessage.Header{}, nil)
		if _, got := records(t, b); len(got) != want {
			t.Errorf("asked for %b: %q", what, got)
		}
	}
	// The old way: with the question, and no mark that the records are all.
	question := dnsmessage.Question{Name: n.host, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
	b, _ = n.message(service, askHost, addrs, lifeLegacy, dnsmessage.Header{ID: 77}, []dnsmessage.Question{question})
	if h, got := records(t, b); h.ID != 77 || !slices.Equal(got, []string{fmt.Sprintf("hidi-pi.local. 1 %d 10.0.0.7", lifeLegacy)}) {
		t.Errorf("the old way: %+v %q", h, got)
	}
	// That it is gone.
	b, _ = n.message(service, askKind, addrs, 0, dnsmessage.Header{}, nil)
	if _, got := records(t, b); !strings.Contains(got[0], " 1 0 ") || !strings.Contains(got[3], " 8001 0 ") {
		t.Errorf("%q", got)
	}
}

func TestNames(t *testing.T) {
	long := Service{Name: strings.Repeat("ö.", 60), Type: "_apple-midi._udp", Host: "Süd.example.com", Port: 1}
	if n, err := long.names(); err != nil || n.host.String() != "S-d.local." || strings.Count(n.instance.String(), ".") != 4 {
		t.Errorf("%v, %v", n, err)
	}
}

// observer takes part in multicast DNS with nothing but sockets, on one of the
// networks of this machine. The test is skipped if there is none on which a
// program hears another one here.
func observer(t *testing.T) (*net.UDPConn, face) {
	for _, i := range interfaces() {
		conn, err := net.ListenMulticastUDP("udp4", &i.Interface, net.UDPAddrFromAddrPort(group))
		if err != nil {
			continue
		}
		t.Cleanup(func() { conn.Close() })
		prepare(conn) // to hear this network alone, and be heard by others here
		out, err := net.ListenUDP("udp4", &net.UDPAddr{IP: i.addrs[0].AsSlice()})
		if err != nil {
			continue
		}
		defer out.Close()
		probe := query(t, dnsmessage.Header{ID: uint16(time.Now().UnixNano())}, nil)
		if _, err := out.WriteToUDPAddrPort(probe, group); err != nil {
			continue
		}
		conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		buf := make([]byte, 9000)
		for {
			n, _, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				break
			}
			if bytes.Equal(buf[:n], probe) {
				return conn, i
			}
		}
	}
	t.Skip("no network on which multicast comes back")
	return nil, face{}
}

// Announced, asked for, found and gone, over the network this machine is on.
func TestAnnounceAndLookup(t *testing.T) {
	conn, on := observer(t)
	unique := time.Now().UnixNano()
	s := Service{Name: fmt.Sprint("HIDI test ", unique), Type: "_hidi-test._udp", Host: fmt.Sprint("hidi-test-", unique), Port: 5004}
	// told waits for a message about the service, and returns how long it is
	// to be remembered.
	told := func(what string) uint32 {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		buf := make([]byte, 9000)
		for {
			n, _, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil || !m.Response || len(m.Answers) == 0 || m.Answers[0].Header.Name.String() != "_hidi-test._udp.local." {
				continue
			}
			if a, ok := addressOf(dnsmessage.MustNewName(s.Host+".local."), buf[:n]); !ok || !slices.Contains(on.addrs, a) {
				t.Errorf("%s: the address is %v, want one of %v", what, a, on.addrs)
			}
			return m.Answers[0].Header.TTL
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); Announce(ctx, s, slog.New(slog.DiscardHandler)) }()
	began := time.Now()
	if life := told("the announcement"); life != lifeLong {
		t.Errorf("announced for %d s", life)
	}
	if told("the second one"); time.Since(began) < 500*time.Millisecond {
		t.Error("announced twice at once")
	}
	conn.WriteToUDPAddrPort(query(t, dnsmessage.Header{}, nil, "_hidi-test._udp.local.|PTR"), group)
	if life := told("the answer"); life != lifeLong {
		t.Errorf("answered for %d s", life)
	}

	at, err := Lookup(ctx, s.Host+".local")
	if err != nil || !slices.ContainsFunc(slices.Collect(faces()), func(a netip.Addr) bool { return a == at }) {
		t.Errorf("found at %v, %v, which is not here", at, err)
	}
	cancel()
	if life := told("the end"); life != 0 {
		t.Errorf("left with a life of %d s", life)
	}
	<-done
	ctx, cancel = context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if at, err := Lookup(ctx, s.Host+".local"); err != ErrNotFound {
		t.Errorf("still found at %v, %v", at, err)
	}
}

// Who asks on one network is told the address HIDI has there, and not those it
// has on others, where nobody else may get to.
func TestAnswersWithTheAddressOfTheNetwork(t *testing.T) {
	observer(t)
	unique := time.Now().UnixNano()
	s := Service{Name: fmt.Sprint("HIDI test ", unique), Type: "_hidi-test._udp", Host: fmt.Sprint("hidi-test-", unique), Port: 5004}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); Announce(ctx, s, slog.New(slog.DiscardHandler)) }()
	defer func() { cancel(); <-done }()
	if _, err := Lookup(ctx, s.Host+".local"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // until it is on every network
	host := s.Host + ".local."
	for _, on := range interfaces() {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: on.addrs[0].AsSlice()})
		if err != nil {
			continue
		}
		defer conn.Close()
		prepare(conn)
		conn.WriteToUDPAddrPort(query(t, dnsmessage.Header{}, nil, host+"|A"), group)
		conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		buf := make([]byte, 9000)
		for {
			n, _, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				break
			}
			if a, ok := addressOf(dnsmessage.MustNewName(host), buf[:n]); ok && !slices.Contains(on.addrs, a) {
				t.Errorf("asked on %s, which has %v, the answer is %v", on.Name, on.addrs, a)
			}
		}
	}
}

func TestAddressOf(t *testing.T) {
	n, _ := service.names()
	addr := netip.MustParseAddr("10.0.0.7")
	b, _ := n.message(service, askKind, []netip.Addr{addr}, lifeLong, dnsmessage.Header{}, nil)
	if got, ok := addressOf(dnsmessage.MustNewName("HIDI-pi.local."), b); !ok || got != addr {
		t.Errorf("%v, %v", got, ok)
	}
	if got, ok := addressOf(dnsmessage.MustNewName("other.local."), b); ok {
		t.Errorf("another host is at %v", got)
	}
	// Somebody else's question, of which the known answers are no answer.
	if got, ok := addressOf(n.host, query(t, dnsmessage.Header{}, nil, "hidi-pi.local.|A")); ok {
		t.Errorf("a question says %v", got)
	}
}

func faces() func(func(netip.Addr) bool) {
	return func(yield func(netip.Addr) bool) {
		for _, f := range interfaces() {
			for _, a := range f.addrs {
				if !yield(a) {
					return
				}
			}
		}
	}
}

func FuzzAsked(f *testing.F) {
	n, _ := service.names()
	f.Add(query(f, dnsmessage.Header{}, nil, "_apple-midi._udp.local.|PTR"))
	b, _ := n.message(service, askKind, []netip.Addr{netip.MustParseAddr("10.0.0.7")}, lifeLong, dnsmessage.Header{}, nil)
	f.Add(b)
	f.Fuzz(func(t *testing.T, b []byte) {
		what, h, questions := n.asked(b)
		if what != 0 {
			n.message(service, what, nil, lifeLegacy, dnsmessage.Header{ID: h.ID}, questions)
		}
		addressOf(n.host, b)
	})
}
