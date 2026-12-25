//go:build linux

package alsaseq

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/gethiox/HIDI/internal/midi"
)

// A program that is killed, or that crashes, ends no notes: whatever it
// played goes on sounding in the synthesizer. Nothing in the program itself
// can help that, so another small process stands by, the guard. It holds a
// second handle on the sequencer connection of every MIDI device. The
// device therefore outlives HIDI for a moment, with everything that is
// connected to it, and the guard ends the notes through that very device,
// just as HIDI would have. Then it closes the handles, and with them go the
// devices.
//
// Which notes sound is in memory that both processes see. HIDI notes it
// there as it plays, which costs no call into the system.

// GuardName is what the process of the guard is called. It is not "hidi",
// for a "killall -9 hidi" to leave it alone.
const GuardName = "midi-guard"

// guardAnswer is how long the guard is given to let go of a device. While it
// holds one, the device does not go away.
const guardAnswer = time.Second

// What HIDI asks of the guard: a letter and the number of the device. To
// hold a device takes its address and, passed along, the sequencer
// connection and the memory. The guard answers when it has let go of one.
const (
	guardHold   = 'h'
	guardLetGo  = 'l'
	guardAsking = 8 // bytes: the letter, client, port, nothing, the number
)

// The guard of this process, if it was started.
var guard atomic.Pointer[guardian]

// guardian is HIDI's end of the connection to the guard.
type guardian struct {
	mu   sync.Mutex // for one question at a time
	fd   int
	last uint32
	cmd  *exec.Cmd
	dead bool
}

// StartGuard starts the guard, for the devices opened from now on.
func StartGuard() error {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("making the connection to the helper process: %w", err)
	}
	theirs := os.NewFile(uintptr(pair[1]), "guard")
	defer theirs.Close()
	wait := unix.NsecToTimeval(guardAnswer.Nanoseconds())
	unix.SetsockoptTimeval(pair[0], unix.SOL_SOCKET, unix.SO_RCVTIMEO, &wait)
	unix.SetsockoptTimeval(pair[0], unix.SOL_SOCKET, unix.SO_SNDTIMEO, &wait)
	// The running program, also where its file was replaced by a newer
	// version.
	cmd := exec.Command("/proc/self/exe")
	cmd.Args = []string{GuardName}
	cmd.ExtraFiles = []*os.File{theirs}
	// In a session of its own, nothing that ends the programs of a
	// terminal ends the guard as well.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		unix.Close(pair[0])
		return fmt.Errorf("starting the helper process: %w", err)
	}
	go cmd.Wait()
	guard.Store(&guardian{fd: pair[0], cmd: cmd})
	return nil
}

// hold has the guard look after a device, and returns where to note what
// sounds on it; nil if nobody looks after it.
func (g *guardian) hold(c *client, port addr) *sounding {
	if g == nil {
		return nil
	}
	fd, err := unix.MemfdCreate("hidi notes", unix.MFD_CLOEXEC)
	if err != nil {
		return nil
	}
	defer unix.Close(fd)
	if err := unix.Ftruncate(fd, int64(soundingSize)); err != nil {
		return nil
	}
	mem, err := unix.Mmap(fd, 0, soundingSize, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last++
	s := &sounding{mem: mem, id: g.last, guard: g}
	if g.dead || unix.Sendmsg(g.fd, guardMessage(guardHold, port, s.id), unix.UnixRights(c.fd, fd), nil, unix.MSG_NOSIGNAL) != nil {
		unix.Munmap(mem)
		return nil
	}
	return s
}

func guardMessage(what byte, port addr, id uint32) []byte {
	return binary.NativeEndian.AppendUint32([]byte{what, port.Client, port.Port, 0}, id)
}

// letGo has the guard close its handles on a device, and returns once it
// did: only then the device goes away with HIDI's own handle. A guard that
// does not answer is ended, which closes them as well.
func (s *sounding) letGo() {
	if s == nil {
		return
	}
	g := s.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.dead {
		var answer [guardAsking]byte
		err := unix.Sendmsg(g.fd, guardMessage(guardLetGo, addr{}, s.id), nil, nil, unix.MSG_NOSIGNAL)
		for err == nil {
			var n int
			n, err = unix.Read(g.fd, answer[:])
			if err == unix.EINTR {
				err = nil
				continue
			}
			if err == nil && n == guardAsking && binary.NativeEndian.Uint32(answer[4:]) == s.id {
				break
			}
			if err == nil && n < guardAsking {
				err = unix.EPIPE
			}
		}
		if err != nil {
			g.dead = true
			g.cmd.Process.Kill()
		}
	}
	unix.Munmap(s.mem)
	s.mem = nil
}

// sounding is what a device plays, in memory shared with the guard: a byte
// for every note of every channel, and one for each of the controllers that
// keep notes sounding and for the pitch bend.
type sounding struct {
	mem   []byte
	id    uint32
	guard *guardian
}

const (
	soundingPedals = 16 * 128                        // where the pedals begin
	soundingBend   = soundingPedals + 16*len(pedals) // and the pitch bends
	soundingSize   = soundingBend + 16
)

// pedals are the controllers that keep notes sounding while they are on.
var pedals = [2]uint8{64, 66} // sustain and sostenuto

// before notes what starts to sound with the messages, before they are
// sent, and after how things are once they were. A process that dies in
// between leaves a note marked that does not sound, never one that does
// without a mark.
func (s *sounding) before(msgs []midi.Message) { s.note(msgs, true) }
func (s *sounding) after(msgs []midi.Message)  { s.note(msgs, false) }

func (s *sounding) note(msgs []midi.Message, onlyBegins bool) {
	if s == nil {
		return
	}
	for _, m := range msgs {
		var raw [3]byte
		b := m.AppendBytes(raw[:0])
		if len(b) < 3 {
			continue
		}
		channel := int(b[0] & 0x0F)
		at, on := -1, false
		switch m.Kind {
		case midi.KindNoteOn, midi.KindNoteOff:
			at, on = channel*128+int(b[1]), m.Kind == midi.KindNoteOn && b[2] > 0
		case midi.KindControlChange:
			for i, p := range pedals {
				if b[1] == p {
					at, on = soundingPedals+channel*len(pedals)+i, b[2] > 0
				}
			}
		case midi.KindPitchBend:
			at, on = soundingBend+channel, b[1] != 0 || b[2] != 64
		}
		if at < 0 || onlyBegins && !on {
			continue
		}
		s.mem[at] = 0
		if on {
			s.mem[at] = 1
		}
	}
}

// ends returns the messages that end everything that is marked.
func ends(mem []byte) (out []midi.Message) {
	for i, on := range mem[:soundingPedals] {
		if on != 0 {
			out = append(out, midi.NoteOff(uint8(i/128), midi.Note(i%128), 0))
		}
	}
	for i, on := range mem[soundingPedals:soundingBend] {
		if on != 0 {
			out = append(out, midi.ControlChange(uint8(i/len(pedals)), pedals[i%len(pedals)], 0))
		}
	}
	for i, on := range mem[soundingBend:soundingSize] {
		if on != 0 {
			out = append(out, midi.PitchBend(uint8(i), midi.From14(8192)))
		}
	}
	return out
}

// held is a device in the hands of the guard.
type held struct {
	client *client
	port   addr
	mem    []byte
}

// RunGuard is the process of the guard: it holds what it is given until
// HIDI's end of the connection closes, which happens however HIDI ends.
func RunGuard() int {
	// The names a process is found by: "killall" and "pkill" go by it.
	os.WriteFile("/proc/self/comm", []byte(GuardName), 0)
	// Whatever asks HIDI to stop may ask everything around it to. The
	// guard ends with HIDI, not before.
	signal.Ignore(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	devices := map[uint32]*held{}
	const conn = 3 // the first of the files passed on
	buf, oob := make([]byte, guardAsking), make([]byte, unix.CmsgSpace(2*4))
	for {
		n, oobn, _, _, err := unix.Recvmsg(conn, buf, oob, unix.MSG_CMSG_CLOEXEC)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n < guardAsking {
			break
		}
		id := binary.NativeEndian.Uint32(buf[4:])
		switch buf[0] {
		case guardHold:
			if d := receive(oob[:oobn]); d != nil {
				d.port = addr{Client: buf[1], Port: buf[2]}
				devices[id] = d
			}
		case guardLetGo:
			if d := devices[id]; d != nil {
				d.client.close()
				unix.Munmap(d.mem)
				delete(devices, id)
			}
			unix.Sendmsg(conn, buf, nil, nil, unix.MSG_NOSIGNAL)
		}
	}
	ended := false
	for _, d := range devices {
		// Those of MIDI 1.0 will do, also from a device that sends MIDI
		// 2.0 ones.
		var buf events
		for _, m := range ends(d.mem) {
			buf = buf.appendMessage(m, d.port, false)
		}
		if len(buf) > 0 {
			d.client.write(buf)
			ended = true
		}
	}
	if ended {
		time.Sleep(hearing) // the devices go with this process
	}
	return 0
}

// receive takes the handles that came with a message.
func receive(oob []byte) *held {
	messages, err := unix.ParseSocketControlMessage(oob)
	if err != nil || len(messages) != 1 {
		return nil
	}
	fds, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(fds) != 2 {
		for _, fd := range fds {
			unix.Close(fd)
		}
		return nil
	}
	mem, err := unix.Mmap(fds[1], 0, soundingSize, unix.PROT_READ, unix.MAP_SHARED)
	unix.Close(fds[1])
	if err != nil {
		unix.Close(fds[0])
		return nil
	}
	return &held{client: &client{fd: fds[0]}, mem: mem}
}
