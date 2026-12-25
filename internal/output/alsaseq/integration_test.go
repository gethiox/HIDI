//go:build linux

package alsaseq

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output"
)

// requireSequencer skips the test on a machine without the ALSA sequencer.
// CI sets HIDI_REQUIRE_ALSA so that a missing sequencer fails there instead
// of silently skipping the only tests that exercise the kernel.
func requireSequencer(t *testing.T) {
	t.Helper()
	fd, err := unix.Open(devicePath, unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err == nil {
		unix.Close(fd)
		return
	}
	if os.Getenv("HIDI_REQUIRE_ALSA") != "" {
		t.Fatalf("HIDI_REQUIRE_ALSA is set but the sequencer cannot be opened: %v", err)
	}
	t.Skipf("the ALSA sequencer is not available: %v", err)
}

// receiver is a second sequencer client that listens to an endpoint, the way
// a synthesizer or a DAW would.
type receiver struct {
	t      *testing.T
	client *client
}

func newReceiver(t *testing.T, from addr) *receiver {
	t.Helper()
	r, port := newListener(t, "HIDI test receiver", "in")
	if err := r.client.subscribe(from, port); err != nil {
		t.Fatal(err)
	}
	return r
}

// newListener creates a client with a port that accepts MIDI, connected to
// nothing: what a hardware MIDI output or a synthesizer looks like before
// anything is routed to it.
func newListener(t *testing.T, clientName, portName string) (*receiver, addr) {
	t.Helper()
	c, err := openClient(clientName, unix.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.close() })
	port, err := c.createPort(portName, portCapWrite|portCapSubsWrite, portTypeMIDIGeneric|portTypeApplication)
	if err != nil {
		t.Fatal(err)
	}
	return &receiver{t, c}, port
}

// read returns the next n events, failing the test if they do not arrive.
func (r *receiver) read(n int) []event {
	r.t.Helper()
	var events []event
	buf := make([]byte, 64*eventSize)
	deadline := time.Now().Add(2 * time.Second)
	for len(events) < n {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			r.t.Fatalf("received %d of %d events before the timeout", len(events), n)
		}
		fds := []unix.PollFd{{Fd: int32(r.client.fd), Events: unix.POLLIN}}
		if _, err := unix.Poll(fds, int(remaining.Milliseconds())+1); err != nil && !errors.Is(err, unix.EINTR) {
			r.t.Fatalf("poll: %v", err)
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			continue
		}
		got, err := unix.Read(r.client.fd, buf)
		if err != nil {
			r.t.Fatalf("read: %v", err)
		}
		for off := 0; off+eventSize <= got; off += eventSize {
			events = append(events, *(*event)(unsafe.Pointer(&buf[off])))
		}
	}
	return events
}

// clientExists asks the sequencer whether a client id is in use.
func (r *receiver) clientExists(id uint8) bool {
	info := clientInfo{Client: int32(id)}
	return r.client.ioctl(ioctlGetClientInfo, unsafe.Pointer(&info)) == nil
}

// clientName returns the name the sequencer reports for a client.
func (r *receiver) clientName(id uint8) string {
	r.t.Helper()
	info := clientInfo{Client: int32(id)}
	if err := r.client.ioctl(ioctlGetClientInfo, unsafe.Pointer(&info)); err != nil {
		r.t.Fatalf("reading client info: %v", err)
	}
	return unix.ByteSliceToString(info.Name[:])
}

// An endpoint must deliver every kind of message, unchanged and in order, to
// a program connected to it.
func TestEndpointDelivers(t *testing.T) {
	requireSequencer(t)

	ep, err := Open("HIDI test instrument")
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()
	rx := newReceiver(t, ep.port)

	if got := rx.clientName(ep.port.Client); got != "HIDI test instrument" {
		t.Errorf("the device is named %q, want %q", got, "HIDI test instrument")
	}

	msgs := make([]midi.Message, len(messages))
	for i, tt := range messages {
		msgs[i] = tt.msg
	}
	if err := ep.Send(msgs); err != nil {
		t.Fatalf("Send: %v", err)
	}

	for i, ev := range rx.read(len(messages)) {
		if got, want := decodeEvent(ev), messages[i].want; got != want {
			t.Errorf("%s: received %+v, want %+v", messages[i].name, got, want)
		}
		if ev.Source != ep.port {
			t.Errorf("%s: received from %+v, want %+v", messages[i].name, ev.Source, ep.port)
		}
	}
}

// Sending with nothing connected, and sending nothing, must both succeed.
func TestEndpointWithoutListeners(t *testing.T) {
	requireSequencer(t)
	ep, err := Open("HIDI test instrument")
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()
	if err := ep.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(100))}); err != nil {
		t.Errorf("Send with no listeners: %v", err)
	}
	if err := ep.Send(nil); err != nil {
		t.Errorf("Send of nothing: %v", err)
	}
}

// Closing the endpoint must make the device disappear.
func TestEndpointClose(t *testing.T) {
	requireSequencer(t)
	ep, err := Open("HIDI test instrument")
	if err != nil {
		t.Fatal(err)
	}
	rx := newReceiver(t, ep.port)
	id := ep.port.Client
	if !rx.clientExists(id) {
		t.Fatal("the device is not visible while the endpoint is open")
	}

	if err := ep.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if rx.clientExists(id) {
		t.Error("the device is still visible after Close")
	}
	if err := ep.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if err := ep.Send([]midi.Message{midi.NoteOn(0, 60, 1)}); !errors.Is(err, ErrClosed) {
		t.Errorf("Send after Close: err = %v, want ErrClosed", err)
	}
}

// Several endpoints must coexist as separate devices.
func TestEndpointsAreIndependent(t *testing.T) {
	requireSequencer(t)
	a, err := Open("HIDI test A")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open("HIDI test B")
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.port.Client == b.port.Client {
		t.Fatal("two endpoints share a sequencer client")
	}

	rxA, rxB := newReceiver(t, a.port), newReceiver(t, b.port)
	if err := a.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(1))}); err != nil {
		t.Fatal(err)
	}
	if err := b.Send([]midi.Message{midi.NoteOn(0, 72, midi.From7(1))}); err != nil {
		t.Fatal(err)
	}
	if got := decodeEvent(rxA.read(1)[0]).note; got != 60 {
		t.Errorf("listener of A received note %d, want 60", got)
	}
	if got := decodeEvent(rxB.read(1)[0]).note; got != 72 {
		t.Errorf("listener of B received note %d, want 72", got)
	}
}

func findPort(t *testing.T, name string) (output.Port, bool) {
	t.Helper()
	ports, err := Ports()
	if err != nil {
		t.Fatalf("Ports: %v", err)
	}
	for _, p := range ports {
		if p.Name == name {
			return p, true
		}
	}
	return output.Port{}, false
}

// Ports must list what can be connected to, and nothing else.
func TestPorts(t *testing.T) {
	requireSequencer(t)

	_, in := newListener(t, "HIDI test synth", "MIDI in")
	ep, err := Open("HIDI test instrument")
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()

	p, ok := findPort(t, "HIDI test synth: MIDI in")
	if !ok {
		t.Fatal("a port that accepts MIDI is not listed")
	}
	if p.ID != formatAddr(in) {
		t.Errorf("the port has ID %q, want %q", p.ID, formatAddr(in))
	}
	ports, _ := Ports()
	for _, p := range ports {
		if strings.HasPrefix(p.ID, "0:") {
			t.Errorf("a port of the sequencer itself is listed: %+v", p)
		}
		// An instrument's own port only sends.
		if p.Name == "HIDI test instrument" {
			t.Errorf("an endpoint is listed as a destination: %+v", p)
		}
	}
}

// An endpoint connected to an existing port delivers there, connecting twice
// is harmless, and the port going away breaks nothing.
func TestEndpointConnect(t *testing.T) {
	requireSequencer(t)

	rx, in := newListener(t, "HIDI test synth", "MIDI in")
	ep, err := Open("HIDI test instrument")
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()

	p, ok := findPort(t, "HIDI test synth: MIDI in")
	if !ok {
		t.Fatal("the port is not listed")
	}
	if already, err := ep.Connect(p.ID); err != nil || already {
		t.Fatalf("Connect = %v, %v; want a new connection", already, err)
	}
	if already, err := ep.Connect(p.ID); err != nil || !already {
		t.Fatalf("second Connect = %v, %v; want the existing connection reported", already, err)
	}

	if err := ep.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(100))}); err != nil {
		t.Fatal(err)
	}
	// The sequencer first tells a port that something connected to it; the
	// note follows that announcement.
	// One read may return both, so nothing read is thrown away.
	var got event
	for pending := rx.read(1); ; pending = append(pending, rx.read(1)...) {
		for len(pending) > 0 && pending[0].Source.Client == systemClient {
			pending = pending[1:]
		}
		if len(pending) > 0 {
			got = pending[0]
			break
		}
	}
	if got.Type != eventNoteOn || got.Source != ep.port || got.Dest != in {
		t.Errorf("received %+v", got)
	}

	// Disconnected, the port hears nothing more; and that can be said
	// twice.
	for range 2 {
		if err := ep.Disconnect(p.ID); err != nil {
			t.Fatalf("Disconnect: %v", err)
		}
	}
	if already, err := ep.Connect(p.ID); err != nil || already {
		t.Errorf("Connect after Disconnect = %v, %v; want a new connection", already, err)
	}

	if _, err := ep.Connect("not a port"); err == nil {
		t.Error("a malformed port ID was accepted")
	}
	if _, err := ep.Connect("200:0"); err == nil {
		t.Error("connecting to a port that does not exist succeeded")
	}

	rx.client.close()
	if _, ok := findPort(t, "HIDI test synth: MIDI in"); ok {
		t.Error("the port is still listed after its client went away")
	}
	if err := ep.Send([]midi.Message{midi.NoteOff(0, 60, 0)}); err != nil {
		t.Errorf("Send after the connected port went away: %v", err)
	}

	ep.Close()
	if _, err := ep.Connect(p.ID); !errors.Is(err, ErrClosed) {
		t.Errorf("Connect on a closed endpoint = %v, want ErrClosed", err)
	}
}

// An input connected to an instrument receives what the instrument sends.
func TestInputReceives(t *testing.T) {
	requireSequencer(t)

	ep, err := Open("HIDI test instrument")
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()
	in, err := OpenInput("HIDI test input")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()

	sources, err := Sources()
	if err != nil {
		t.Fatal(err)
	}
	var id string
	for _, s := range sources {
		if s.Name == "HIDI test instrument" {
			id = s.ID
		}
		if s.Name == "HIDI test input" {
			t.Errorf("an input is listed as a source: %+v", s)
		}
	}
	if id == "" {
		t.Fatalf("the instrument is not among the sources: %+v", sources)
	}
	if already, err := in.Connect(id); err != nil || already {
		t.Fatalf("Connect = %v, %v", already, err)
	}
	if already, err := in.Connect(id); err != nil || !already {
		t.Fatalf("second Connect = %v, %v", already, err)
	}

	sent := make([]midi.Message, len(messages))
	for i, tt := range messages {
		sent[i] = tt.msg
	}
	if err := ep.Send(sent); err != nil {
		t.Fatal(err)
	}
	var got []midi.Message
	deadline := time.Now().Add(5 * time.Second)
	for len(got) < len(sent) {
		if time.Now().After(deadline) {
			t.Fatalf("received %d of %d messages", len(got), len(sent))
		}
		if got, err = in.Read(got); err != nil {
			t.Fatal(err)
		}
	}
	for i := range sent {
		want, have := sent[i].AppendBytes(nil), got[i].AppendBytes(nil)
		if string(want) != string(have) {
			t.Errorf("%s: received % x, want % x", messages[i].name, have, want)
		}
	}
}

// Close must end a Read that is waiting.
func TestInputCloseInterruptsRead(t *testing.T) {
	requireSequencer(t)
	in, err := OpenInput("HIDI test input")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := in.Read(nil)
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	in.Close()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Errorf("Read returned %v, want ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Read did not return after Close")
	}
	if _, err := in.Connect("128:0"); !errors.Is(err, ErrClosed) {
		t.Errorf("Connect on a closed input = %v", err)
	}
}

// An endpoint opened for both directions sends like any other, receives
// what another program sends to it, and Close ends a Receive that waits.
func TestDuplexEndpoint(t *testing.T) {
	requireSequencer(t)

	ep, err := OpenDuplex("HIDI test duplex", false)
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()

	// It is listed among the ports that can be sent to.
	if _, ok := findPort(t, "HIDI test duplex"); !ok {
		t.Error("the device is not listed as a port to send to")
	}

	// Another program sends to it.
	daw, err := Open("HIDI test sender")
	if err != nil {
		t.Fatal(err)
	}
	defer daw.Close()
	if _, err := daw.Connect(formatAddr(ep.port)); err != nil {
		t.Fatalf("connecting the sender: %v", err)
	}
	want := []midi.Message{midi.NoteOn(3, 64, midi.From7(90)), midi.NoteOff(3, 64, 0)}
	if err := daw.Send(want); err != nil {
		t.Fatal(err)
	}
	var got []midi.Message
	deadline := time.Now().Add(5 * time.Second)
	for len(got) < len(want) && time.Now().Before(deadline) {
		if got, err = ep.Receive(got); err != nil {
			t.Fatalf("Receive: %v", err)
		}
	}
	if len(got) != 2 || got[0].Kind != midi.KindNoteOn || got[0].Channel != 3 || got[0].Note() != 64 || got[1].Kind != midi.KindNoteOff {
		t.Errorf("received %v, want %v", got, want)
	}

	// It still sends.
	rx := newReceiver(t, ep.port)
	if err := ep.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(100))}); err != nil {
		t.Fatal(err)
	}
	if evs := rx.read(1); len(evs) == 0 || evs[len(evs)-1].Type != eventNoteOn {
		t.Errorf("the listener read %+v", evs)
	}

	// Close ends a Receive that waits.
	done := make(chan error, 1)
	go func() {
		// The sequencer's own news, such as that a listener connected,
		// makes Receive return without a message; only the end counts.
		for {
			if _, err := ep.Receive(nil); err != nil {
				done <- err
				return
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	if err := ep.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Errorf("the waiting Receive returned %v, want ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end the waiting Receive")
	}
	if _, err := ep.Receive(nil); !errors.Is(err, ErrClosed) {
		t.Errorf("Receive after Close = %v", err)
	}

	plain, err := Open("HIDI test plain")
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Close()
	if _, err := plain.Receive(nil); !errors.Is(err, ErrSendOnly) {
		t.Errorf("Receive on an endpoint that only sends = %v", err)
	}
}

// More MIDI than the sequencer keeps arrives before it is read, and the
// kernel throws it away: the ends of notes may have been in it, so that
// every note ends. What comes after that is received as ever.
func TestReceivingTooMuchEndsAllNotes(t *testing.T) {
	requireSequencer(t)

	ep, err := OpenDuplex("HIDI test flooded", false)
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()
	daw, err := Open("HIDI test flood")
	if err != nil {
		t.Fatal(err)
	}
	defer daw.Close()
	if _, err := daw.Connect(formatAddr(ep.port)); err != nil {
		t.Fatalf("connecting the sender: %v", err)
	}
	// Nobody receives meanwhile.
	for i := range 3000 {
		if err := daw.Send([]midi.Message{midi.NoteOn(3, midi.Note(i%128), midi.From7(90))}); err != nil {
			t.Fatal(err)
		}
	}
	sounding := map[[2]uint8]bool{}
	ended := map[uint8]bool{}
	receive := func(until func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !until(); {
			if time.Now().After(deadline) {
				t.Fatal("waited in vain")
			}
			got, err := ep.Receive(nil)
			if err != nil {
				t.Fatalf("Receive: %v", err)
			}
			for _, m := range got {
				switch {
				case m.Kind == midi.KindNoteOn:
					sounding[[2]uint8{m.Channel, m.Index}] = true
				case m.Kind == midi.KindControlChange && m.Index == ccAllNotesOff:
					ended[m.Channel] = true
					for n := range sounding {
						if n[0] == m.Channel {
							delete(sounding, n)
						}
					}
				}
			}
		}
	}
	receive(func() bool { return len(ended) == 16 })
	if len(sounding) != 0 {
		t.Errorf("%d notes still sound", len(sounding))
	}
	if err := daw.Send([]midi.Message{midi.NoteOn(5, 60, midi.From7(90))}); err != nil {
		t.Fatal(err)
	}
	receive(func() bool { return sounding[[2]uint8{5, 60}] })
}

// A program that listens and stops reading, a DAW frozen while it loads a
// project for instance, fills up. Sending must go on for everyone else,
// and the instrument must not take that for its own failure.
func TestFrozenListenerDoesNotStopSending(t *testing.T) {
	requireSequencer(t)

	ep, err := Open("HIDI test instrument")
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()
	frozen := newReceiver(t, ep.port) // never reads
	_ = frozen

	// More than the kernel keeps for one listener, one note at a time and
	// in one piece.
	note := []midi.Message{midi.NoteOn(0, 60, midi.From7(100))}
	for i := range 300 {
		if err := ep.Send(note); err != nil {
			t.Fatalf("Send %d with a frozen listener: %v", i, err)
		}
	}
	batch := make([]midi.Message, 300)
	for i := range batch {
		batch[i] = note[0]
	}
	if err := ep.Send(batch); err != nil {
		t.Fatalf("Send of a batch with a frozen listener: %v", err)
	}
	if ep.client.dropped.Load() == 0 {
		t.Fatal("600 notes fitted into a listener that never reads; the test shows nothing")
	}

	// A listener that reads still gets what is sent now.
	alive := newReceiver(t, ep.port)
	if err := ep.Send([]midi.Message{midi.NoteOn(1, 62, midi.From7(90))}); err != nil {
		t.Fatalf("Send with a frozen and a reading listener: %v", err)
	}
	if got := decodeEvent(alive.read(1)[0]); got.typ != eventNoteOn || got.channel != 1 || got.note != 62 {
		t.Errorf("the reading listener received %+v", got)
	}
}

// What an instrument sends to a Virtual Raw MIDI port arrives as bytes on
// its raw MIDI device, where a program such as Bitwig Studio, which reads
// raw MIDI devices only, reads it. It needs the kernel module snd-virmidi;
// CI loads it and sets HIDI_REQUIRE_VIRMIDI so that its absence fails
// there.
func TestVirtualRawMIDI(t *testing.T) {
	requireSequencer(t)
	ports, err := Ports()
	if err != nil {
		t.Fatal(err)
	}
	var raw *output.Port
	for i := range ports {
		if output.IsRawBridge(ports[i]) {
			raw = &ports[i]
			break
		}
	}
	if raw == nil {
		if os.Getenv("HIDI_REQUIRE_VIRMIDI") != "" {
			t.Fatalf("HIDI_REQUIRE_VIRMIDI is set but there is no Virtual Raw MIDI port among %v", ports)
		}
		t.Skip("no Virtual Raw MIDI port: snd-virmidi is not loaded")
	}
	// "Virtual Raw MIDI 2-0: VirMIDI 2-0" is card 2, device 0.
	var card, device int
	at := strings.LastIndex(raw.Name, "VirMIDI ")
	if n, err := fmt.Sscanf(raw.Name[at+len("VirMIDI "):], "%d-%d", &card, &device); n != 2 || err != nil {
		t.Fatalf("cannot tell the card and device of %q: %v", raw.Name, err)
	}
	// The raw device is opened first, as a DAW has it open: snd-virmidi
	// passes on what arrives only while it is.
	path := "/dev/snd/midiC" + strconv.Itoa(card) + "D" + strconv.Itoa(device)
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("opening the raw MIDI device %s: %v", path, err)
	}
	defer unix.Close(fd)
	// And it reads: snd-virmidi passes an event on to a raw device only
	// once its input has been started, which the first read or poll does.
	// Bitwig reads all along.
	buf := make([]byte, 64)
	unix.Read(fd, buf)

	e, err := Open("HIDI raw MIDI test")
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, err := e.Connect(raw.ID); err != nil {
		t.Fatalf("connecting to %s: %v", raw.Name, err)
	}
	if err := e.Send([]midi.Message{midi.NoteOn(0, 60, midi.From7(100))}); err != nil {
		t.Fatal(err)
	}
	var got []byte
	deadline := time.Now().Add(2 * time.Second)
	for len(got) < 3 && time.Now().Before(deadline) {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		unix.Poll(fds, 100)
		if n, err := unix.Read(fd, buf); n > 0 && err == nil {
			got = append(got, buf[:n]...)
		}
	}
	if want := []byte{0x90, 60, 100}; string(got) != string(want) {
		t.Errorf("the raw MIDI device read % x, want % x", got, want)
	}
}

// A device stays for a moment after what it sent last, for those who hear
// of its end sooner than they read what it sent; one that said nothing
// lately goes at once.
func TestCloseLeavesTimeToHear(t *testing.T) {
	requireSequencer(t)
	for _, talks := range []bool{true, false} {
		e, err := Open("HIDI test hearing")
		if err != nil {
			t.Fatal(err)
		}
		if talks {
			if err := e.Send([]midi.Message{midi.NoteOff(0, 60, 0)}); err != nil {
				t.Fatal(err)
			}
		}
		before := time.Now()
		if err := e.Close(); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(before); took > hearing/2 != talks {
			t.Errorf("closing took %v, having sent something just before: %t", took, talks)
		}
	}
}

// A device that sends MIDI 2.0 messages reaches a program that speaks MIDI
// 2.0 with every bit, and one that knows only MIDI 1.0 as any other device
// does. It still receives from both.
func TestMIDI2(t *testing.T) {
	requireSequencer(t)
	if err := CheckMIDI2(); err != nil {
		if os.Getenv("HIDI_REQUIRE_ALSA") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	ep, err := OpenDuplex("HIDI test MIDI 2.0", true)
	if err != nil {
		t.Fatal(err)
	}
	defer ep.Close()
	if !ep.client.midi2 {
		t.Fatal("the device speaks MIDI 1.0")
	}

	const capability = portCapWrite | portCapSubsWrite | portCapRead | portCapSubsRead
	listen := func(midi2 bool) (*client, addr) {
		c, port, err := openDevice("HIDI test program", unix.O_RDWR, capability, midi2)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.close() })
		if err := c.subscribe(ep.port, port); err != nil {
			t.Fatal(err)
		}
		return c, port
	}
	program1, port1 := listen(false)
	program2, port2 := listen(true)
	read := func(c *client, n int) (got []midi.Message) {
		t.Helper()
		buf := make([]byte, 64*umpEventSize)
		for deadline := time.Now().Add(2 * time.Second); len(got) < n && time.Now().Before(deadline); {
			fds := []unix.PollFd{{Fd: int32(c.fd), Events: unix.POLLIN}}
			if unix.Poll(fds, 100); fds[0].Revents == 0 {
				continue
			}
			size, err := unix.Read(c.fd, buf)
			if err != nil {
				t.Fatal(err)
			}
			got = decodeAll(buf[:size], c.midi2, got)
		}
		return got
	}

	sent := []midi.Message{
		midi.NoteOn(1, 60, 0x81230000),
		midi.PolyPressure(1, 60, 0x12345678),
		midi.ControlChange(1, 74, 0x23456789),
		midi.ChannelPressure(1, 0x3456789A),
		midi.PitchBend(1, 0x456789AB),
		midi.NoteOff(1, 60, 0x56780000),
		midi.NoteOn(1, 61, 0), // still a note on
		midi.NoteOff(1, 61, 0),
		midi.ProgramChange(1, 12),
	}
	if err := ep.Send(sent); err != nil {
		t.Fatal(err)
	}
	want1, want2 := slices.Clone(sent), slices.Clone(sent)
	want2[6].Value = midi.From7(1)
	for i, m := range want1 {
		want1[i], _ = midi.DecodeBytes(m.AppendBytes(nil))
	}
	if got := read(program1, len(sent)); !slices.Equal(got, want1) {
		t.Errorf("a MIDI 1.0 program received\n%v, want\n%v", got, want1)
	}
	if got := read(program2, len(sent)); !slices.Equal(got, want2) {
		t.Errorf("a MIDI 2.0 program received\n%#v, want\n%#v", got, want2)
	}
	if n := ep.client.dropped.Load(); n != 0 {
		t.Errorf("%d events were dropped", n)
	}

	// The other way.
	for c, port := range map[*client]addr{program1: port1, program2: port2} {
		if err := c.subscribe(port, ep.port); err != nil {
			t.Fatal(err)
		}
		m := midi.NoteOn(3, 64, midi.From7(90))
		if err := c.write(events(nil).appendMessage(m, port, c.midi2)); err != nil {
			t.Fatal(err)
		}
		got, err := ep.Receive(nil)
		if err != nil || len(got) != 1 || got[0].AppendBytes(nil)[2] != 90 || got[0].Index != 64 {
			t.Errorf("received %v, %v from a program (MIDI 2.0: %t), want %v", got, err, c.midi2, m)
		}
	}

	// The end of notes as the guard sends it, which are MIDI 1.0 events.
	if err := ep.client.write(events(nil).appendMessage(midi.NoteOff(1, 60, 0), ep.port, false)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*client{program1, program2} {
		if got := read(c, 1); len(got) != 1 || got[0] != midi.NoteOff(1, 60, 0) {
			t.Errorf("received %v (MIDI 2.0: %t), want the end of the note", got, c.midi2)
		}
	}
}
