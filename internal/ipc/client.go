package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"syscall"
	"time"
)

// ErrNotRunning is returned when no HIDI answers on the control socket.
var ErrNotRunning = errors.New("HIDI is not running")

// Client talks to a running HIDI.
type Client struct {
	path string
	// SnapshotEvery is the least time between two snapshots [Client.Watch]
	// asks for. Zero leaves it to HIDI, which then sends twenty a second
	// at most.
	SnapshotEvery time.Duration
}

// NewClient returns a client for the HIDI that listens at path. Nothing is
// connected until a method is called.
func NewClient(path string) *Client { return &Client{path: path} }

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || refused(err) {
			return nil, ErrNotRunning
		}
		return nil, fmt.Errorf("connecting to HIDI at %s: %w", c.path, err)
	}
	return conn, nil
}

// requestTimeout is the longest one request may take, when the context
// given allows longer.
const requestTimeout = 5 * time.Second

// bound makes a connection give up when ctx ends, or after requestTimeout
// at the most, and returns what ends the watch on ctx.
func bound(ctx context.Context, conn net.Conn) (stop func() bool) {
	conn.SetDeadline(time.Now().Add(requestTimeout))
	return context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
}

// ask sends a request that is answered with one snapshot.
func (c *Client) ask(ctx context.Context, op string) (Snapshot, error) {
	return c.send(ctx, request{Op: op})
}

// ErrRefused is what a request fails with that reached HIDI, where HIDI does
// not do it, or does not know it: it may be an older one that still runs.
var ErrRefused = errors.New("HIDI returned an error")

// send makes one request and returns the state HIDI answers with.
func (c *Client) send(ctx context.Context, req request) (Snapshot, error) {
	resp, err := c.exchange(ctx, func(w io.Writer) error { return json.NewEncoder(w).Encode(req) })
	if err != nil {
		return Snapshot{}, err
	}
	if resp.Snapshot == nil {
		return Snapshot{}, errors.New("invalid response from HIDI: missing state")
	}
	return named(*resp.Snapshot), nil
}

// named gives the instruments of a HIDI that does not tell their
// [Instrument.MIDIName], one of 2.1.0 that still runs while its successor's
// window is opened, their [Instrument.ID] for it, which that HIDI knows
// them by.
func named(s Snapshot) Snapshot {
	for i := range s.Instruments {
		if in := &s.Instruments[i]; in.MIDIName == "" {
			in.MIDIName = in.ID
		}
	}
	return s
}

// exchange makes one request, which write puts on the connection, and
// returns the answer. An answer that is an error is returned as one.
func (c *Client) exchange(ctx context.Context, write func(io.Writer) error) (response, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return response{}, err
	}
	defer conn.Close()
	defer bound(ctx, conn)()
	if err := write(conn); err != nil {
		return response{}, fmt.Errorf("sending request to HIDI: %w", err)
	}
	var resp response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return response{}, fmt.Errorf("reading response from HIDI: %w", err)
	}
	if resp.Error != "" {
		return response{}, fmt.Errorf("%w: %s", ErrRefused, resp.Error)
	}
	return resp, nil
}

// Preview makes the running HIDI use text in place of a profile file,
// without the file being written: for trying a change before it is saved.
// It lasts until the file says the same or is deleted, or HIDI ends; an empty
// text ends it at once.
func (c *Client) Preview(ctx context.Context, file, text string) error {
	return c.long(ctx, previewHead, struct {
		File string `json:"file"`
		Text string `json:"text"`
	}{file, text})
}

// Unsaved returns the profiles the running HIDI uses in place of their
// files, as [Client.Preview] gave them.
func (c *Client) Unsaved(ctx context.Context) ([]UnsavedProfile, error) {
	resp, err := c.exchange(ctx, func(w io.Writer) error { return json.NewEncoder(w).Encode(request{Op: "unsaved"}) })
	return resp.Unsaved, err
}

// TrySettings makes HIDI behave by settings, written as the settings file
// is, without saving them.
func (c *Client) TrySettings(ctx context.Context, text string) error {
	return c.long(ctx, settingsHead, struct {
		Text string `json:"text"`
	}{text})
}

// Settings returns the settings the running HIDI goes by, written as the
// settings file is. They are the file's unless something was changed
// since and not saved.
func (c *Client) Settings(ctx context.Context) (string, error) {
	resp, err := c.exchange(ctx, func(w io.Writer) error { return json.NewEncoder(w).Encode(request{Op: "current_settings"}) })
	return resp.Settings, err
}

// long makes a request that may be longer than a line of the ordinary
// kind: it begins with head, by which the server tells, and goes on with
// the fields.
func (c *Client) long(ctx context.Context, head string, fields any) error {
	// Written by hand so that it begins the way the server tells it by.
	rest, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	line := append([]byte(head+","), append(rest[1:], '\n')...)
	_, err = c.exchange(ctx, func(w io.Writer) error {
		_, err := w.Write(line)
		return err
	})
	return err
}

// ToggleLearning turns learning mode on if it is off and off if it is on,
// and returns the state afterwards.
func (c *Client) ToggleLearning(ctx context.Context) (Snapshot, error) { return c.ask(ctx, "learn") }

// Reload asks HIDI to look at its profile files now: one of them was
// written, and waiting for HIDI to notice by itself takes a second or two.
func (c *Client) Reload(ctx context.Context) error {
	_, err := c.send(ctx, request{Op: "reload"})
	return err
}

// SetLights sets what HIDI does with the lights of one keyboard, named by
// its [Instrument.ID]: "on" lights them where OpenRGB has the keyboard,
// "off" leaves them alone, and "simulated" leaves them alone and says in
// the snapshot what they would show.
func (c *Client) SetLights(ctx context.Context, id, mode string) error {
	_, err := c.send(ctx, request{Op: "device_lights", ID: id, Mode: mode})
	return err
}

// SetRawPort chooses the Virtual Raw MIDI port of one device, named by its
// [Instrument.ID]: the number of one in [RawMIDI.Ports], from 1, 0 to leave
// it to HIDI, or -1 for none.
func (c *Client) SetRawPort(ctx context.Context, id string, port int) error {
	_, err := c.send(ctx, request{Op: "device_raw_midi", ID: id, Port: port})
	return err
}

// ToggleDevice turns one device off if it is on by itself and on if it is
// off, and returns the state afterwards. The device is named by its
// [Instrument.ID]; it may be one that is not connected.
func (c *Client) ToggleDevice(ctx context.Context, id string) (Snapshot, error) {
	return c.send(ctx, request{Op: "device_toggle", ID: id})
}

// DeviceCommand makes one device, named by its [Instrument.MIDIName],
// carry out a command named as in a profile, such as "octave_up", as a key
// of its own would. The [Instrument.ID] names every device that shares it.
// A device that does not play ignores it.
func (c *Client) DeviceCommand(ctx context.Context, id, command string) error {
	_, err := c.send(ctx, request{Op: "device_command", ID: id, Command: command})
	return err
}

// Status returns the current state.
func (c *Client) Status(ctx context.Context) (Snapshot, error) { return c.ask(ctx, "status") }

// SetActive turns HIDI on or off and returns the state afterwards.
func (c *Client) SetActive(ctx context.Context, active bool) (Snapshot, error) {
	if active {
		return c.ask(ctx, "on")
	}
	return c.ask(ctx, "off")
}

// Toggle turns HIDI off if it is on and on if it is off, and returns the
// state afterwards.
func (c *Client) Toggle(ctx context.Context) (Snapshot, error) { return c.ask(ctx, "toggle") }

// Watch follows the running HIDI: it calls onSnapshot with the state now
// and after every change. With logs above zero it also calls onLog with
// the last so many log lines and then with every new one. The functions
// are called one at a time. Watch returns nil when ctx is cancelled, and
// an error when the connection fails or HIDI stops.
func (c *Client) Watch(ctx context.Context, logs int, onSnapshot func(Snapshot), onLog func(LogLine)) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	if err := json.NewEncoder(conn).Encode(request{Op: "watch", Logs: logs, EveryMS: int(c.SnapshotEvery / time.Millisecond)}); err != nil {
		return fmt.Errorf("sending request to HIDI: %w", err)
	}
	in := json.NewDecoder(bufio.NewReader(conn))
	for {
		var resp response
		if err := in.Decode(&resp); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, io.EOF) {
				return errors.New("HIDI stopped")
			}
			return fmt.Errorf("reading from HIDI: %w", err)
		}
		switch {
		case resp.Error != "":
			return errors.New("HIDI returned an error: " + resp.Error)
		case resp.Snapshot != nil && onSnapshot != nil:
			onSnapshot(named(*resp.Snapshot))
		case resp.Log != nil && onLog != nil:
			onLog(*resp.Log)
		}
	}
}

// refused reports whether a connection failed because nothing listens: the
// socket file of a HIDI that stopped without removing it.
func refused(err error) bool {
	const wsaECONNREFUSED = 10061 // what Windows reports instead
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == syscall.ECONNREFUSED || errno == wsaECONNREFUSED)
}
