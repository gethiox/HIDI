package mdns

import (
	"context"
	"fmt"
	"log/slog"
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

// Announced and found, over the network this machine is on.
func TestAnnounceAndLookup(t *testing.T) {
	if len(interfaces()) == 0 {
		t.Skip("not on a network")
	}
	s := service
	s.Host = fmt.Sprintf("hidi-test-%d", time.Now().UnixNano())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); Announce(ctx, s, slog.New(slog.DiscardHandler)) }()
	at, err := Lookup(ctx, s.Host+".local")
	if err != nil {
		t.Skip("multicast does not come back here: ", err)
	}
	if !slices.ContainsFunc(slices.Collect(faces()), func(a netip.Addr) bool { return a == at }) {
		t.Errorf("found at %v, which is not here", at)
	}
	cancel()
	<-done
	ctx, cancel = context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if at, err := Lookup(ctx, s.Host+".local"); err == nil {
		t.Errorf("still found at %v", at)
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
