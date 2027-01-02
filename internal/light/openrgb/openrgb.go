// Package openrgb talks to an OpenRGB server, the program that controls
// the lights of keyboards and other hardware, through its network
// protocol. It knows as much of the protocol as lighting single keys
// takes: listing the controllers with their lights, and setting the
// colour of every light of one.
//
// The protocol is described in OpenRGB's Documentation/OpenRGBSDK.md. The
// client asks for version 1 of it, which every server since OpenRGB 0.5
// speaks and which has all that is needed here.
package openrgb

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// TypeKeyboard is the type of a controller that is a keyboard.
const TypeKeyboard = 5

// Packet identifiers.
const (
	packetControllerCount = 0
	packetControllerData  = 1
	packetProtocolVersion = 40
	packetSetClientName   = 50
	packetListChanged     = 100
	packetUpdateLEDs      = 1050
	packetSetCustomMode   = 1100
)

// answerWait is how long a question waits for its answer, and askAgain
// how often a question about a controller is asked again meanwhile (see
// [Client.ask]).
var (
	answerWait = 3 * time.Second
	askAgain   = 20 * time.Millisecond
)

const (
	// version is the protocol version asked for.
	version = 1
	// timeout limits connecting and writing.
	timeout = 3 * time.Second
	// maxPacket bounds what the server may send in one packet.
	maxPacket = 4 << 20
)

// RGB is a colour.
type RGB struct{ R, G, B uint8 }

// Controller is a piece of hardware whose lights OpenRGB controls.
type Controller struct {
	// Index identifies the controller to the server.
	Index int
	// Type is the kind of hardware; [TypeKeyboard] for a keyboard.
	Type int
	Name string
	// Vendor, Description and Version, of the firmware, are as OpenRGB has
	// them, each often empty.
	Vendor, Description, Version string
	// Location says how OpenRGB reaches the hardware, such as
	// "HID: /dev/hidraw3".
	Location string
	// LEDs are the names of the lights, in the order their colours are
	// sent; a keyboard names them by key, such as "Key: A".
	LEDs []string
}

// Client is a connection to an OpenRGB server. It is safe for concurrent
// use.
//
// An answer that is late does not end the connection: a server answers a
// question about a controller only when it is done with what was sent to
// the controller before, and a slow keyboard, or a device that hangs,
// keeps it waiting. The client gives up on the answer, takes the next one
// to the same question for the late one, and goes on.
type Client struct {
	conn net.Conn
	// version is the protocol version in use: the lower of the server's
	// and this client's; server is the server's own.
	version, server uint32
	// describe is the data of a question for a controller's description:
	// the version it is to be in, from version 1; none before.
	describe []byte
	// listChanged says that the server told of a change to its list of
	// controllers since [Client.ListChanged] was last asked.
	listChanged atomic.Bool

	// mu lets one question, or one packet, out at a time.
	mu sync.Mutex

	// The fields below are shared with the goroutine that reads what the
	// server sends.
	wmu sync.Mutex
	// waiting is the question that waits for its answer, if any.
	waiting *waiter
	// late counts the answers still to come to questions given up on, by
	// question: they are thrown away when they come.
	late map[question]int
	// done is closed once nothing more can be read, err says why.
	done chan struct{}
	err  error
}

// question is what an answer is known by: the controller asked about and
// the kind of packet.
type question struct{ device, id uint32 }

type waiter struct {
	question
	answer chan []byte
	// sent counts the times the question was sent; each is answered.
	sent int
}

// Connect opens a connection to the server at address and introduces
// HIDI by name.
func Connect(address, name string) (*Client, error) {
	conn, err := net.DialTimeout("tcp", address, timeout)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, late: map[question]int{}, done: make(chan struct{})}
	go c.read()
	// A server that does not know the question does not answer it: that
	// is version 0.
	reply, err := c.ask(0, packetProtocolVersion, binary.LittleEndian.AppendUint32(nil, version), time.Second)
	switch {
	case err == nil && len(reply) >= 4:
		c.server = binary.LittleEndian.Uint32(reply)
		c.version = min(c.server, version)
		if c.version >= 1 {
			c.describe = binary.LittleEndian.AppendUint32(nil, c.version)
		}
	case errors.Is(err, ErrNoAnswer):
		c.version = 0
	default:
		conn.Close()
		return nil, fmt.Errorf("requesting the OpenRGB protocol version: %w", err)
	}
	if err := c.send(0, packetSetClientName, append([]byte(name), 0)); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

// Close ends the connection.
func (c *Client) Close() error { return c.conn.Close() }

// ErrNoAnswer is the error of a question the server did not answer in
// time. The connection still stands.
var ErrNoAnswer = errors.New("OpenRGB server timed out")

// send writes one packet.
func (c *Client) send(device uint32, id uint32, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.write(device, id, data)
}

// write writes one packet; the caller holds mu.
func (c *Client) write(device uint32, id uint32, data []byte) error {
	packet := make([]byte, 0, 16+len(data))
	packet = append(packet, "ORGB"...)
	packet = binary.LittleEndian.AppendUint32(packet, device)
	packet = binary.LittleEndian.AppendUint32(packet, id)
	packet = binary.LittleEndian.AppendUint32(packet, uint32(len(data)))
	packet = append(packet, data...)
	c.conn.SetWriteDeadline(time.Now().Add(timeout))
	_, err := c.conn.Write(packet)
	return err
}

// read reads what the server sends, as long as the connection stands, and
// hands each answer to the question that waits for it. Everything else,
// such as the news that the server's list of devices changed, and
// answers that come too late, is passed over.
func (c *Client) read() {
	var err error
	defer func() {
		c.wmu.Lock()
		c.err = err
		c.wmu.Unlock()
		close(c.done)
	}()
	for {
		var header [16]byte
		if _, err = io.ReadFull(c.conn, header[:]); err != nil {
			return
		}
		if string(header[:4]) != "ORGB" {
			err = errors.New("invalid response; not an OpenRGB server")
			return
		}
		size := binary.LittleEndian.Uint32(header[12:])
		if size > maxPacket {
			err = fmt.Errorf("invalid packet size from the OpenRGB server: %d bytes", size)
			return
		}
		body := make([]byte, size)
		if _, err = io.ReadFull(c.conn, body); err != nil {
			return
		}
		q := question{binary.LittleEndian.Uint32(header[4:]), binary.LittleEndian.Uint32(header[8:])}
		if q.id == packetListChanged {
			c.listChanged.Store(true)
		}
		c.wmu.Lock()
		switch w := c.waiting; {
		case c.late[q] > 0:
			if c.late[q]--; c.late[q] == 0 {
				delete(c.late, q)
			}
		case w != nil && w.question == q:
			// The answers to the times it was asked again come too.
			if w.sent > 1 {
				c.late[q] += w.sent - 1
			}
			c.waiting = nil
			w.answer <- body
		}
		c.wmu.Unlock()
	}
}

// ask sends a question and returns the data of its answer, which has the
// same identifier and is about the same controller. Without an answer in
// the given time it returns [ErrNoAnswer].
//
// A question about a controller is asked again every [askAgain] while
// there is no answer. OpenRGB 1.x hands such a question to a thread of
// the controller's own, and wakes the thread for it; a thread that is
// busy with the one before misses being woken, and the question then
// waits until something else is sent to that controller. Asking again
// wakes it. The answers to the questions asked again are thrown away.
func (c *Client) ask(device, id uint32, data []byte, wait time.Duration) ([]byte, error) {
	w := &waiter{question: question{device, id}, answer: make(chan []byte, 1), sent: 1}
	c.mu.Lock() // one question at a time
	defer c.mu.Unlock()
	c.wmu.Lock()
	c.waiting = w
	c.wmu.Unlock()
	err := c.write(device, id, data)
	if err == nil {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		var again <-chan time.Time
		if id == packetControllerData {
			ticker := time.NewTicker(askAgain)
			defer ticker.Stop()
			again = ticker.C
		}
	wait:
		for {
			select {
			case answer := <-w.answer:
				return answer, nil
			case <-c.done:
				err = c.err
				break wait
			case <-timer.C:
				err = ErrNoAnswer
				break wait
			case <-again:
				c.wmu.Lock()
				waiting := c.waiting == w
				if waiting {
					w.sent++
				}
				c.wmu.Unlock()
				if !waiting {
					continue // the answer is on its way to w.answer
				}
				if err = c.write(device, id, data); err != nil {
					break wait
				}
			}
		}
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.waiting != w {
		return <-w.answer, nil // it came after all
	}
	c.waiting = nil
	if errors.Is(err, ErrNoAnswer) {
		c.late[w.question] += w.sent
	}
	return nil, err
}

// ListChanged reports whether the server told of a change to its list of
// controllers, by a rescan or a device plugged in or out, since it was
// last asked: what [Client.Controllers] said may be out of date, and a
// controller's index another.
func (c *Client) ListChanged() bool { return c.listChanged.Swap(false) }

// KeepsUpdates reports whether the server takes every update of the
// lights it is sent. Before protocol version 6 (OpenRGB 1.0) a controller
// noted that there was something to write and forgot the note when the
// write in progress ended, so an update that came during a write was
// lost. OpenRGB 1.0 stores a controller's colours only between its
// writes and notes the next write after that, so the last update always
// reaches the hardware.
func (c *Client) KeepsUpdates() bool { return c.server >= 6 }

// Controllers lists the hardware the server controls. A controller the
// server does not describe in time, because it is busy with the hardware,
// is left out, and may be there when asked again; so is one whose
// description cannot be read. Neither ends the connection, nor keeps the
// others from being lit.
func (c *Client) Controllers() ([]Controller, error) {
	answers, err := c.Describe(0)
	if err != nil {
		return nil, err
	}
	controllers := make([]Controller, 0, len(answers))
	for _, a := range answers {
		if a.Err == nil {
			controllers = append(controllers, a.Controller)
		}
	}
	return controllers, nil
}

// Answer is what the server said of one controller. With Err, which says what
// went wrong, only the index is known.
type Answer struct {
	Controller
	Err error
}

// Protocol returns the version of the protocol the server speaks; 0 is also
// that of a server that does not say.
func (c *Client) Protocol() int { return int(c.server) }

// Describe asks the server about every controller there is. Once limit has
// passed, if it is not 0, it asks about no more of them.
func (c *Client) Describe(limit time.Duration) ([]Answer, error) {
	began := time.Now()
	reply, err := c.ask(0, packetControllerCount, nil, answerWait)
	if err != nil {
		return nil, err
	}
	if len(reply) < 4 {
		return nil, errors.New("incomplete response from the OpenRGB server")
	}
	count := binary.LittleEndian.Uint32(reply)
	if count > 1024 {
		return nil, fmt.Errorf("invalid number of controllers reported by the OpenRGB server: %d", count)
	}
	answers := make([]Answer, count)
	for i := range count {
		a := &answers[i]
		a.Index = int(i)
		if limit > 0 && time.Since(began) > limit {
			a.Err = errors.New("not requested; the OpenRGB server is too slow")
			continue
		}
		reply, err := c.ask(i, packetControllerData, c.describe, answerWait)
		if errors.Is(err, ErrNoAnswer) {
			a.Err = err
			continue
		}
		if err != nil {
			return nil, err
		}
		a.Controller, a.Err = parseController(reply, c.version)
		a.Index = int(i)
	}
	return answers, nil
}

// SetCustomMode puts a controller into the mode in which each light takes
// the colour it is sent.
func (c *Client) SetCustomMode(index int) error {
	return c.send(uint32(index), packetSetCustomMode, nil)
}

// SetLEDs sets the colour of every light of a controller, in the order of
// [Controller.LEDs].
func (c *Client) SetLEDs(index int, colours []RGB) error {
	size := 4 + 2 + 4*len(colours)
	data := make([]byte, 0, size)
	data = binary.LittleEndian.AppendUint32(data, uint32(size))
	data = binary.LittleEndian.AppendUint16(data, uint16(len(colours)))
	for _, colour := range colours {
		data = append(data, colour.R, colour.G, colour.B, 0)
	}
	return c.send(uint32(index), packetUpdateLEDs, data)
}

// Sync returns once the server has taken everything sent to a controller
// so far. It asks for the controller's description, a question the server
// answers in the order it gets to it: newer servers take an update of the
// lights only when the keyboard is done with the one before, so the answer
// also tells that the keyboard keeps up. The protocol has no lighter
// question that waits its turn. It returns [ErrNoAnswer] after a while of
// waiting.
func (c *Client) Sync(index int) error {
	_, err := c.ask(uint32(index), packetControllerData, c.describe, answerWait)
	return err
}

// reader walks through the description of a controller.
type reader struct {
	data []byte
	err  error
}

func (r *reader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.data) {
		r.err = errors.New("incomplete controller description")
		return nil
	}
	out := r.data[:n]
	r.data = r.data[n:]
	return out
}

func (r *reader) u16() int {
	if b := r.take(2); b != nil {
		return int(binary.LittleEndian.Uint16(b))
	}
	return 0
}

func (r *reader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *reader) skip(n int) { r.take(n) }

// text reads a string: its length, then its bytes with a zero at the end.
func (r *reader) text() string {
	b := r.take(r.u16())
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return string(b)
}

// parseController reads the description of a controller as the server
// sends it for the given protocol version, 0 or 1.
func parseController(data []byte, version uint32) (Controller, error) {
	r := &reader{data: data}
	r.u32() // the size of the whole description
	ctl := Controller{Type: int(int32(r.u32())), Name: r.text()}
	if version >= 1 {
		ctl.Vendor = r.text()
	}
	ctl.Description = r.text()
	ctl.Version = r.text()
	r.text() // serial
	ctl.Location = r.text()

	modes := r.u16()
	r.u32() // the active mode
	for range modes {
		r.text()            // name
		r.skip(9 * 4)       // value, flags, speeds, colour counts, direction, colour mode
		r.skip(4 * r.u16()) // colours
	}
	for range r.u16() { // zones
		r.text()        // name
		r.skip(4 * 4)   // type, least, most and present number of lights
		r.skip(r.u16()) // the map of a zone that is a grid
	}
	leds := r.u16()
	for range leds {
		ctl.LEDs = append(ctl.LEDs, r.text())
		r.u32() // value
	}
	if r.err != nil {
		return Controller{}, r.err
	}
	return ctl, nil
}
