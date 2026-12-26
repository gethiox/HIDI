package serialmidi

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// Supported says whether HIDI can send to serial ports on this system.
const Supported = true

type linuxPort struct{ *os.File }

// open opens a serial port for bytes as they are, at any speed: that of a MIDI
// cable is none of the usual ones.
func open(name string, baud int) (port, error) {
	fd, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, unopened(name, err)
	}
	fail := func(err error) (port, error) {
		unix.Close(fd)
		return nil, err
	}
	t, err := unix.IoctlGetTermios(fd, unix.TCGETS2)
	if errors.Is(err, unix.ENOTTY) || errors.Is(err, unix.EINVAL) {
		return fail(fmt.Errorf("%s is not a serial port", name))
	}
	if err != nil {
		return fail(fmt.Errorf("failed to read the state of %s: %w", name, err))
	}
	// Eight bits, no parity, one to end; no handshake, since a MIDI cable has
	// none. Without HUPCL the port stays as it is when it is closed: many
	// boards restart when it changes.
	t.Iflag, t.Oflag, t.Lflag = unix.IGNPAR, 0, 0
	t.Cflag = unix.CS8 | unix.CREAD | unix.CLOCAL | unix.BOTHER | unix.BOTHER<<unix.IBSHIFT
	t.Ispeed, t.Ospeed = uint32(baud), uint32(baud)
	t.Cc[unix.VMIN], t.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, unix.TCSETS2, t); err != nil {
		return fail(fmt.Errorf("%s cannot be set to %d baud: %w", name, baud, err))
	}
	// A port sets the nearest speed it can, and says which. A receiver bears
	// about three percent.
	if now, err := unix.IoctlGetTermios(fd, unix.TCGETS2); err == nil && now.Ospeed != 0 {
		if off := float64(now.Ospeed)/float64(baud) - 1; off > 0.03 || off < -0.03 {
			return fail(fmt.Errorf("%s does not support %d baud", name, baud))
		}
	}
	// Two programs would mix up their messages.
	unix.IoctlSetInt(fd, unix.TIOCEXCL, 0)
	return linuxPort{os.NewFile(uintptr(fd), name)}, nil
}

// unopened explains why a port cannot be opened. Serial ports belong to a
// group, whose name depends on the distribution, that users have to be added
// to.
func unopened(name string, err error) error {
	var about unix.Stat_t
	if errors.Is(err, unix.EACCES) && unix.Stat(name, &about) == nil && about.Gid != 0 {
		if group, gerr := user.LookupGroupId(strconv.Itoa(int(about.Gid))); gerr == nil {
			return fmt.Errorf("no permission to open %s; add your user to the group %q and log in again", name, group.Name)
		}
	}
	return &os.PathError{Op: "open", Path: name, Err: err}
}

// stuck is how long a port may take no more.
const stuck = time.Second

func (p linuxPort) Write(b []byte) (int, error) {
	p.SetWriteDeadline(time.Now().Add(stuck))
	n, err := p.File.Write(b)
	var path *os.PathError
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded):
		err = errors.New("the port accepts no data")
	case errors.As(err, &path):
		err = path.Err // the name is said already
	}
	return n, err
}

// Close lets what was written go out first. What a board does not take is
// dropped after a while: the system would wait for it for half a minute, even
// when HIDI ends.
func (p linuxPort) Close() error {
	conn, err := p.SyscallConn()
	if err != nil {
		return p.File.Close()
	}
	for end := time.Now().Add(stuck / 4); ; time.Sleep(time.Millisecond) {
		left := 0
		conn.Control(func(fd uintptr) { left, err = unix.IoctlGetInt(int(fd), unix.TIOCOUTQ) })
		if err != nil || left == 0 {
			break
		}
		if time.Now().After(end) {
			conn.Control(func(fd uintptr) { unix.IoctlSetInt(int(fd), unix.TCFLSH, unix.TCOFLUSH) })
			break
		}
	}
	return p.File.Close()
}

// Ports lists the serial ports a user may want: the one on the pins of a
// Raspberry Pi, and those of adapters and boards on USB, by the names that stay
// the same wherever they are plugged in.
func Ports() []string {
	var out []string
	if _, err := os.Stat("/dev/serial0"); err == nil {
		out = append(out, "/dev/serial0")
	}
	usb, _ := filepath.Glob("/dev/serial/by-id/*")
	if len(usb) == 0 {
		for _, pattern := range []string{"/dev/ttyACM*", "/dev/ttyUSB*"} {
			more, _ := filepath.Glob(pattern)
			usb = append(usb, more...)
		}
	}
	return append(out, usb...)
}
