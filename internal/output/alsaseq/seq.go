//go:build linux

package alsaseq

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

// devicePath is the character device of the ALSA sequencer.
const devicePath = "/dev/snd/seq"

// ioctl request numbers from sound/asequencer.h. They encode the size of
// their argument. That is the same on every architecture Linux supports
// except for struct snd_seq_port_info, which holds a pointer: 168 bytes
// where a pointer has 8, 164 where it has 4, as on the 32-bit ARM of a
// Raspberry Pi. The requests for it are worked out from its size, and the
// kernel answers only the one that fits.
const (
	ioctlVersion       = 0x80045300
	ioctlClientID      = 0x80045301
	ioctlUserVersion   = 0x40045304
	ioctlGetClientInfo = 0xc0bc5310
	ioctlSetClientInfo = 0x40bc5311
	ioctlCreatePort    = 0xc0005320 | unsafe.Sizeof(portInfo{})<<16
	ioctlSubscribePort = 0x40505330
	ioctlUnsubscribe   = 0x40505331
	ioctlNextClient    = 0xc0bc5351
	ioctlNextPort      = 0xc0005352 | unsafe.Sizeof(portInfo{})<<16
)

// Port capabilities and types.
const (
	portCapRead      = 1 << 0 // the port can be read from
	portCapWrite     = 1 << 1 // the port can be written to
	portCapSubsRead  = 1 << 5 // other clients may subscribe to read from it
	portCapSubsWrite = 1 << 6 // other clients may subscribe to write to it
	portCapNoExport  = 1 << 7 // only its owner may connect it

	portTypeMIDIGeneric = 1 << 1
	portTypeSoftware    = 1 << 17
	portTypeApplication = 1 << 20
)

// Event types.
const (
	eventNoteOn     = 6
	eventNoteOff    = 7
	eventKeyPress   = 8
	eventController = 10
	eventPgmChange  = 11
	eventChanPress  = 12
	eventPitchBend  = 13
)

// Special addresses and queues.
const (
	queueDirect        = 253 // deliver immediately, without a queue
	addressSubscribers = 254 // deliver to every subscriber of the source port
	addressUnknown     = 253
)

// addr is struct snd_seq_addr: a port of a client.
type addr struct {
	Client, Port uint8
}

// event is struct snd_seq_event with a fixed-length payload.
type event struct {
	Type   uint8
	Flags  uint8
	Tag    uint8
	Queue  uint8
	Time   [8]byte
	Source addr
	Dest   addr
	// Data holds struct snd_seq_ev_note or struct snd_seq_ev_ctrl.
	Data [12]byte
}

// umpEvent is struct snd_seq_ump_event, which holds a Universal MIDI Packet
// in place of the event's data. The bit flagUMP of its flags tells it from an
// event, in what is written and in what is read.
type umpEvent struct {
	event         // Type and Data unused
	_     [4]byte // the packet is longer than Data
}

const (
	eventSize    = int(unsafe.Sizeof(event{}))
	umpEventSize = int(unsafe.Sizeof(umpEvent{}))
	flagUMP      = 1 << 5
)

// clientInfo is struct snd_seq_client_info.
type clientInfo struct {
	Client      int32
	Type        int32
	Name        [64]byte
	Filter      uint32
	_           [56]byte // what else is filtered, and what is only read
	MIDIVersion uint32
	_           [52]byte // group_filter, reserved
}

const (
	// filterNoConvert has a client be sent what others send as it is,
	// instead of everything as Universal MIDI Packets.
	filterNoConvert = 1 << 30
	// clientMIDI2 is the MIDI version of a client that speaks MIDI 2.0.
	clientMIDI2 = 2
	// versionUMP is the version of the sequencer's interface that came with
	// Universal MIDI Packets, 1.0.3 of Linux 6.5.
	versionUMP = 1<<16 | 0<<8 | 3
)

// portInfo is struct snd_seq_port_info. Only the leading fields are used;
// the pointer the kernel keeps to itself is there for the size and the
// places of what follows it.
type portInfo struct {
	Addr       addr
	Name       [64]byte
	Capability uint32
	Type       uint32
	_          [5]int32       // midi_channels to write_use
	_          unsafe.Pointer // kernel
	_          [64]byte       // flags, time_queue, direction, ump_group, reserved
}

// portSubscribe is struct snd_seq_port_subscribe.
type portSubscribe struct {
	Sender addr
	Dest   addr
	_      [76]byte
}

// client is an open connection to the sequencer.
type client struct {
	fd int
	id uint8
	// midi2 says that the client speaks MIDI 2.0; see speakMIDI2.
	midi2 bool
	// dropped counts the events a listener had no room for; see write.
	dropped atomic.Uint64
}

// openClient connects to the sequencer and names the client. flags is
// unix.O_WRONLY for a client that only sends, which spares the kernel from
// keeping an input queue for it, or unix.O_RDWR.
func openClient(name string, flags int) (*client, error) {
	fd, err := unix.Open(devicePath, flags|unix.O_CLOEXEC, 0)
	if err != nil {
		switch {
		case errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENODEV):
			return nil, fmt.Errorf("the ALSA sequencer is not available (%s: %w); load the snd-seq kernel module", devicePath, err)
		case errors.Is(err, unix.EACCES):
			return nil, fmt.Errorf("no permission to use the ALSA sequencer (%s: %w); add your user to the audio group", devicePath, err)
		}
		return nil, fmt.Errorf("opening %s: %w", devicePath, err)
	}
	c := &client{fd: fd}

	var id int32
	if err := c.ioctl(ioctlClientID, unsafe.Pointer(&id)); err != nil {
		c.close()
		return nil, fmt.Errorf("reading the sequencer client id: %w", err)
	}
	c.id = uint8(id)

	info := clientInfo{Client: id}
	if err := c.ioctl(ioctlGetClientInfo, unsafe.Pointer(&info)); err != nil {
		c.close()
		return nil, fmt.Errorf("reading the sequencer client info: %w", err)
	}
	setName(&info.Name, name)
	if err := c.ioctl(ioctlSetClientInfo, unsafe.Pointer(&info)); err != nil {
		c.close()
		return nil, fmt.Errorf("naming the sequencer client: %w", err)
	}
	return c, nil
}

func (c *client) ioctl(request uintptr, arg unsafe.Pointer) error {
	for {
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(c.fd), request, uintptr(arg))
		switch errno {
		case 0:
			return nil
		case unix.EINTR:
			continue
		}
		return errno
	}
}

// speakMIDI2 has the client send Universal MIDI Packets, those of MIDI 2.0
// among them. The kernel translates for the clients that know only MIDI 1.0.
// Reading, the client gets events as well as packets, all of the size of a
// packet's event.
func (c *client) speakMIDI2() error {
	var version int32
	if err := c.ioctl(ioctlVersion, unsafe.Pointer(&version)); err != nil {
		return fmt.Errorf("reading the version of the ALSA sequencer: %w", err)
	}
	if version < versionUMP {
		return ErrNoMIDI2
	}
	if err := c.ioctl(ioctlUserVersion, unsafe.Pointer(&version)); err != nil {
		return fmt.Errorf("choosing the version of the ALSA sequencer: %w", err)
	}
	info := clientInfo{Client: int32(c.id)}
	if err := c.ioctl(ioctlGetClientInfo, unsafe.Pointer(&info)); err != nil {
		return fmt.Errorf("reading the sequencer client info: %w", err)
	}
	info.MIDIVersion = clientMIDI2
	info.Filter |= filterNoConvert
	if err := c.ioctl(ioctlSetClientInfo, unsafe.Pointer(&info)); err != nil {
		if errors.Is(err, unix.EINVAL) {
			return ErrNoMIDI2
		}
		return fmt.Errorf("switching the sequencer client to MIDI 2.0: %w", err)
	}
	c.midi2 = true
	return nil
}

// takesPackets reports whether the kernel takes packets from a port that
// nothing is connected to yet. Built without the support for them, some
// versions let a client speak MIDI 2.0 and then read a packet as an empty
// event, which is shorter: that is how it shows.
func (c *client) takesPackets(port addr) bool {
	empty := umpEvent{event: event{Flags: flagUMP, Queue: queueDirect, Source: port, Dest: addr{Client: addressSubscribers, Port: addressUnknown}}}
	for {
		n, err := unix.Write(c.fd, unsafe.Slice((*byte)(unsafe.Pointer(&empty)), umpEventSize))
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err == nil && n == umpEventSize
	}
}

// createPort adds a port to the client and returns its address.
func (c *client) createPort(name string, capability, typ uint32) (addr, error) {
	info := portInfo{Addr: addr{Client: c.id}, Capability: capability, Type: typ}
	setName(&info.Name, name)
	if err := c.ioctl(ioctlCreatePort, unsafe.Pointer(&info)); err != nil {
		return addr{}, fmt.Errorf("creating sequencer port %q: %w", name, err)
	}
	return info.Addr, nil
}

// openDevice opens a client with one port, both called name, which is how
// HIDI's MIDI devices appear to other programs. flags are those of
// openClient. midi2 has it speak MIDI 2.0, and fail with [ErrNoMIDI2] where
// the kernel does not.
func openDevice(name string, flags int, capability uint32, midi2 bool) (*client, addr, error) {
	c, err := openClient(name, flags)
	if err != nil {
		return nil, addr{}, err
	}
	if midi2 {
		if err := c.speakMIDI2(); err != nil {
			c.close()
			return nil, addr{}, err
		}
	}
	port, err := c.createPort(name, capability, portTypeMIDIGeneric|portTypeSoftware|portTypeApplication)
	if err != nil {
		c.close()
		return nil, addr{}, err
	}
	if midi2 && !c.takesPackets(port) {
		c.close()
		return nil, addr{}, ErrNoMIDI2
	}
	return c, port, nil
}

// subscribe connects a sender port to a destination port, so that events the
// sender addresses to its subscribers reach the destination. The client must
// own one of the two ports.
func (c *client) subscribe(sender, dest addr) error {
	sub := portSubscribe{Sender: sender, Dest: dest}
	if err := c.ioctl(ioctlSubscribePort, unsafe.Pointer(&sub)); err != nil {
		return fmt.Errorf("connecting sequencer port %d:%d to %d:%d: %w",
			sender.Client, sender.Port, dest.Client, dest.Port, err)
	}
	return nil
}

// unsubscribe ends what subscribe began.
func (c *client) unsubscribe(sender, dest addr) error {
	sub := portSubscribe{Sender: sender, Dest: dest}
	if err := c.ioctl(ioctlUnsubscribe, unsafe.Pointer(&sub)); err != nil {
		return fmt.Errorf("disconnecting sequencer port %d:%d from %d:%d: %w",
			sender.Client, sender.Port, dest.Client, dest.Port, err)
	}
	return nil
}

// events are encoded events one after the other, those with a packet longer
// than the others, as the kernel reads them.
type events []byte

func (e events) append(ev event) events {
	return append(e, unsafe.Slice((*byte)(unsafe.Pointer(&ev)), eventSize)...)
}

func (e events) appendPacket(ev umpEvent) events {
	return append(e, unsafe.Slice((*byte)(unsafe.Pointer(&ev)), umpEventSize)...)
}

// skip returns the events without the first one.
func (e events) skip() events {
	size := eventSize
	if e[1]&flagUMP != 0 {
		size = umpEventSize
	}
	return e[min(size, len(e)):]
}

// write sends events. The kernel accepts any number of whole events per
// write and may accept fewer than offered.
//
// An event goes to every program that listens, and the kernel reports as
// the failure of the write what is the failure of one listener: a program
// that stopped reading, whose queue is full, makes the write stop at that
// event with EAGAIN, after the event has reached every other listener.
// That event is passed over, and the ones after it are still sent. One
// frozen program must not silence an instrument for all the others.
func (c *client) write(buf events) error {
	for len(buf) > 0 {
		n, err := unix.Write(c.fd, buf)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.ENOMEM) || errors.Is(err, unix.ENOSPC) {
			c.dropped.Add(1)
			buf = buf.skip()
			continue
		}
		if err != nil {
			return fmt.Errorf("writing to the ALSA sequencer: %w", err)
		}
		buf = buf[n:]
		if len(buf) > 0 {
			// A short write stopped at an event that a listener had no
			// room for. The other listeners have it, and the kernel
			// does not count it: sent again, they would get it twice,
			// a note played twice. It is dropped, as a refused one is.
			c.dropped.Add(1)
			buf = buf.skip()
		}
	}
	return nil
}

func (c *client) close() error {
	return unix.Close(c.fd)
}

// setName copies name into a fixed-size, NUL-terminated C string field,
// truncating it if necessary.
func setName(field *[64]byte, name string) {
	*field = [64]byte{}
	copy(field[:len(field)-1], name)
}

// The sequencer uses the byte order of the machine.
var native = binary.NativeEndian
