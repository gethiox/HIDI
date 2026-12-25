//go:build linux

package alsaseq

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/gethiox/HIDI/internal/midi"
)

// Endpoint is a virtual MIDI device: a sequencer client with one port that
// other programs can read from. It implements [output.Endpoint].
type Endpoint struct {
	mu     sync.Mutex
	client *client // nil once closed
	port   addr
	buf    events
	// sent is when something was sent last.
	sent time.Time
	// notes is where the guard finds what sounds, if there is a guard.
	notes *sounding

	// For an endpoint that also receives: wake is a pipe that Close
	// writes to, to end a Receive that waits; receiving holds the lock on
	// what Receive uses.
	duplex    bool
	wake      [2]int
	receiving sync.Mutex
	inbuf     []byte
}

// Open creates a virtual MIDI device with the given name. The device is
// visible to other programs until the endpoint is closed or the process
// exits.
//
// The endpoint only sends. It does not offer a port to write to, because a
// client that accepts events must also read them; [OpenDuplex] makes one
// that does.
func Open(name string) (*Endpoint, error) {
	c, port, err := openDevice(name, unix.O_WRONLY, portCapRead|portCapSubsRead, false)
	if err != nil {
		return nil, err
	}
	return &Endpoint{client: c, port: port, notes: guard.Load().hold(c, port)}, nil
}

// OpenDuplex creates a virtual MIDI device that other programs can read
// from and also send to. What they send is read with [Endpoint.Receive],
// and has to be: the sequencer keeps what is not read, up to a limit.
//
// With midi2 the device sends MIDI 2.0 messages, and the kernel translates for
// the programs that know only MIDI 1.0. On a kernel that cannot, the device
// is one of MIDI 1.0; [CheckMIDI2] tells.
func OpenDuplex(name string, midi2 bool) (*Endpoint, error) {
	const capability = portCapRead | portCapSubsRead | portCapWrite | portCapSubsWrite
	c, port, err := openDevice(name, unix.O_RDWR, capability, midi2)
	if errors.Is(err, ErrNoMIDI2) {
		c, port, err = openDevice(name, unix.O_RDWR, capability, false)
	}
	if err != nil {
		return nil, err
	}
	e := &Endpoint{client: c, port: port, duplex: true, inbuf: make([]byte, 64*umpEventSize)}
	if err := unix.Pipe2(e.wake[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		c.close()
		return nil, fmt.Errorf("making the pipe that ends a waiting read: %w", err)
	}
	e.notes = guard.Load().hold(c, port)
	return e, nil
}

// ErrNoMIDI2 says that the kernel has no MIDI 2.0.
var ErrNoMIDI2 = errors.New("not supported by this Linux kernel; needs 6.5 or newer, built with CONFIG_SND_SEQ_UMP")

// CheckMIDI2 returns an error where MIDI devices cannot send MIDI 2.0
// messages.
func CheckMIDI2() error {
	c, _, err := openDevice("HIDI", unix.O_WRONLY, portCapNoExport, true)
	if err != nil {
		return err
	}
	return c.close()
}

// ErrSendOnly is returned by [Endpoint.Receive] for an endpoint that was
// not opened with [OpenDuplex].
var ErrSendOnly = errors.New("MIDI endpoint does not receive")

// Receive waits for MIDI that another program sends to the device and
// appends the messages to out. It may return without any, when what
// arrived was not a MIDI message HIDI knows. Where more arrived than the
// sequencer keeps and some of it is lost, it returns the end of all notes
// on every channel, for no note to go on for good. After [Endpoint.Close] it
// returns [ErrClosed]. Receive must not be called from several goroutines
// at once.
func (e *Endpoint) Receive(out []midi.Message) ([]midi.Message, error) {
	if !e.duplex {
		return out, ErrSendOnly
	}
	e.receiving.Lock()
	defer e.receiving.Unlock()
	e.mu.Lock()
	c := e.client
	e.mu.Unlock()
	if c == nil {
		return out, ErrClosed
	}
	fds := []unix.PollFd{{Fd: int32(c.fd), Events: unix.POLLIN}, {Fd: int32(e.wake[0]), Events: unix.POLLIN}}
	for {
		if _, err := unix.Poll(fds, -1); err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return out, fmt.Errorf("waiting for the ALSA sequencer: %w", err)
		}
		if fds[1].Revents != 0 {
			return out, ErrClosed
		}
		if fds[0].Revents&unix.POLLIN == 0 {
			if fds[0].Revents != 0 {
				return out, ErrClosed // the sequencer hung up
			}
			continue
		}
		n, err := unix.Read(c.fd, e.inbuf)
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
			continue
		}
		// ENOSPC says that more arrived than the kernel kept for this
		// client; it has thrown the lot away and goes on from here. The
		// end of any note may have been in it.
		if errors.Is(err, unix.ENOSPC) {
			return allNotesOff(out), nil
		}
		if err != nil {
			return out, fmt.Errorf("reading from the ALSA sequencer: %w", err)
		}
		return decodeAll(e.inbuf[:n], c.midi2, out), nil
	}
}

// allNotesOff appends the message that ends every note of a channel, for
// all channels.
func allNotesOff(out []midi.Message) []midi.Message {
	for ch := range uint8(16) {
		out = append(out, midi.ControlChange(ch, ccAllNotesOff, 0))
	}
	return out
}

const ccAllNotesOff = 123

// ErrClosed is returned by the methods of an [Endpoint] or an [Input]
// after it was closed.
var ErrClosed = errors.New("MIDI endpoint is closed")

// Send delivers the messages, in order, to every program connected to the
// device. With nothing connected the messages are discarded.
func (e *Endpoint) Send(msgs []midi.Message) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.client == nil {
		return ErrClosed
	}
	e.buf = e.buf[:0]
	for _, m := range msgs {
		e.buf = e.buf.appendMessage(m, e.port, e.client.midi2)
	}
	e.notes.before(msgs)
	err := e.client.write(e.buf)
	e.notes.after(msgs)
	if len(e.buf) > 0 {
		e.sent = time.Now()
	}
	return err
}

// hearing is how long a device stays after what it sent last. PipeWire and
// a2jmidid, which brings the sequencer to JACK, learn at once that a device
// is gone and forget it, but only pick up what it sent once per period of
// theirs, and throw away what comes from a device they forgot: the end of
// notes, when a device is unplugged or HIDI stops. A period is 21 ms as
// PipeWire comes, and hardly anywhere above 85 ms, 4096 frames at 48 kHz.
const hearing = 150 * time.Millisecond

// Close removes the device, once those connected to it had the time to hear
// what it sent last. Closing an endpoint twice is not an error.
func (e *Endpoint) Close() error {
	e.mu.Lock()
	c := e.client
	notes, sent := e.notes, e.sent
	e.client, e.notes = nil, nil
	e.mu.Unlock()
	if c == nil {
		return nil
	}
	if e.duplex {
		// End a Receive that waits, and let it leave before what it
		// uses is closed.
		unix.Write(e.wake[1], []byte{0})
		e.receiving.Lock()
		unix.Close(e.wake[0])
		unix.Close(e.wake[1])
		e.receiving.Unlock()
	}
	time.Sleep(time.Until(sent.Add(hearing)))
	notes.letGo()
	return c.close()
}

// appendMessage appends the event for a message, sent from the given port to
// all of its subscribers: a MIDI 2.0 packet for one that has such a form, if
// midi2 says so. The kernel makes of the others, for programs that know MIDI
// 2.0, what they are there: a bank and a program for instance become one
// message. A message that has no sequencer equivalent appends nothing.
func (e events) appendMessage(m midi.Message, source addr, midi2 bool) events {
	ev, ok := encode(m, source)
	if !ok {
		return e
	}
	if midi2 {
		if words, ok := m.UMP2(0); ok {
			ev.Type, ev.Flags, ev.Data = 0, flagUMP, [12]byte{}
			native.PutUint32(ev.Data[0:], words[0])
			native.PutUint32(ev.Data[4:], words[1])
			return e.appendPacket(umpEvent{event: ev})
		}
	}
	return e.append(ev)
}

// encode converts a message to a sequencer event sent from the given port to
// all of its subscribers, for immediate delivery. It reports false for a
// message that has no sequencer equivalent.
func encode(m midi.Message, source addr) (event, bool) {
	// The MIDI 1.0 encoding supplies the scaled-down values, including the
	// rule that a note on never carries velocity zero.
	var raw [3]byte
	b := m.AppendBytes(raw[:0])
	if len(b) < 2 {
		return event{}, false
	}
	channel, d1 := b[0]&0x0F, b[1]
	var d2 uint8
	if len(b) == 3 {
		d2 = b[2]
	}

	ev := event{
		Queue:  queueDirect,
		Source: source,
		Dest:   addr{Client: addressSubscribers, Port: addressUnknown},
	}
	// note fills struct snd_seq_ev_note; ctrl fills struct snd_seq_ev_ctrl.
	note := func(typ uint8) {
		ev.Type = typ
		ev.Data[0], ev.Data[1], ev.Data[2] = channel, d1, d2
	}
	ctrl := func(typ uint8, param uint32, value int32) {
		ev.Type = typ
		ev.Data[0] = channel
		native.PutUint32(ev.Data[4:], param)
		native.PutUint32(ev.Data[8:], uint32(value))
	}

	switch m.Kind {
	case midi.KindNoteOn:
		note(eventNoteOn)
	case midi.KindNoteOff:
		note(eventNoteOff)
	case midi.KindPolyPressure:
		note(eventKeyPress)
	case midi.KindControlChange:
		ctrl(eventController, uint32(d1), int32(d2))
	case midi.KindProgramChange:
		ctrl(eventPgmChange, 0, int32(d1))
	case midi.KindChannelPressure:
		ctrl(eventChanPress, 0, int32(d1))
	case midi.KindPitchBend:
		// The sequencer centers pitch bend on zero.
		ctrl(eventPitchBend, 0, int32(d2)<<7|int32(d1)-8192)
	default:
		return event{}, false
	}
	return ev, true
}
