//go:build linux

package backend

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/input/evdev"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/output/alsaseq"
)

// Devices starts watching for input devices. problem, if not nil, is called
// when a device cannot be opened, most often for lack of permission.
func Devices(problem func(what string, err error)) (*Source, error) {
	w, err := evdev.Watch(evdev.WatchOptions{Problem: problem})
	if err != nil {
		return nil, err
	}
	devices := make(chan input.Device)
	source := newSource(devices, w.Close)
	go func() {
		defer close(devices)
		forward(source, w.Devices(), devices)
	}()
	return source, nil
}

// Ports lists the existing MIDI ports an instrument can be connected to.
func Ports() ([]output.Port, error) {
	return alsaseq.Ports()
}

// CheckInput reports to w whether the input devices can be read, and what
// to do if they cannot. It returns false if none can.
func CheckInput(w io.Writer) bool {
	nodes, _ := filepath.Glob("/dev/input/event*")
	if len(nodes) == 0 {
		fmt.Fprintln(w, "Input devices: none found in /dev/input")
		return false
	}
	readable := 0
	var why error
	for _, node := range nodes {
		f, err := os.OpenFile(node, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			why = err
			continue
		}
		f.Close()
		readable++
	}
	fmt.Fprintf(w, "Input devices: %d of %d can be read\n", readable, len(nodes))
	if readable == len(nodes) {
		return true
	}
	fmt.Fprintf(w, "  the others fail with: %v\n", why)
	fmt.Fprintln(w, "  To grant access to the logged-in user, install the udev")
	fmt.Fprintln(w, "  rule 70-HIDI.rules (instructions are in the file), or add your")
	fmt.Fprintln(w, "  user to the input group: sudo usermod -aG input \"$USER\", then log in again.")
	return readable > 0
}

// CheckOutput reports to w whether virtual MIDI devices can be created, and
// creates one.
func CheckOutput(w io.Writer, name string) (output.Endpoint, error) {
	fmt.Fprintf(w, "Creating the MIDI device %q through the ALSA sequencer\n", name)
	return alsaseq.Open(name)
}

// OpenEndpoint creates a virtual MIDI device with the given name.
func OpenEndpoint(name string) (output.Endpoint, error) {
	return alsaseq.Open(name)
}

// OpenDuplexEndpoint creates a virtual MIDI device that other programs
// can also send to; it is an [output.Receiver]. With midi2 it sends MIDI 2.0
// messages, where [CheckMIDI2] finds nothing against it.
func OpenDuplexEndpoint(name string, midi2 bool) (output.Endpoint, error) {
	return alsaseq.OpenDuplex(name, midi2)
}

// CheckMIDI2 returns an error where MIDI devices cannot send MIDI 2.0.
func CheckMIDI2() error { return alsaseq.CheckMIDI2() }

// GuardName is the name the process of the guard runs by, in place of the
// program's.
const GuardName = alsaseq.GuardName

// StartGuard has another process end the notes of the MIDI devices opened
// from now on, should this one die.
func StartGuard() error { return alsaseq.StartGuard() }

// RunGuard is that process. It returns the exit code.
func RunGuard() int { return alsaseq.RunGuard() }

// SetRemoval chooses how MIDI devices are given up, where there is a
// choice; here there is none.
func SetRemoval(how string, wait time.Duration) error { return nil }

// OpenTraced creates a virtual MIDI device and says so on w.
func OpenTraced(w io.Writer, name string) (output.Endpoint, error) {
	fmt.Fprintf(w, "Creating the MIDI device %q\n", name)
	return alsaseq.Open(name)
}

// Container is for Windows, where the path of a device does not tell which
// piece of hardware it belongs to; here it returns an empty string.
func Container(path string) string { return "" }
