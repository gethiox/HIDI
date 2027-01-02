package backend

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"github.com/gethiox/HIDI/internal/input"
	"github.com/gethiox/HIDI/internal/input/rawinput"
	"github.com/gethiox/HIDI/internal/input/xinput"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/output/winmidi"
)

// Devices starts watching for input devices: keyboards, game controllers,
// and the pointer, which turns knobs. Xbox controllers, and those that imitate one, are read
// through XInput; keyboards and every other controller through Raw Input.
// Should XInput not be there, Raw Input reads all of them.
func Devices(problem func(what string, err error)) (*Source, error) {
	pads, err := xinput.Watch()
	if err != nil {
		if problem != nil {
			problem("XInput unavailable; both triggers of Xbox controllers share one axis", err)
		}
		pads = nil
	}
	w, err := rawinput.Watch(rawinput.Options{SkipXInput: pads != nil, Problem: problem})
	if err != nil {
		if pads != nil {
			pads.Close()
		}
		return nil, err
	}
	// The pointer turns the knobs of profiles: one device for every mouse
	// and touchpad, as Windows moves the pointer by them all.
	pointers := make(chan *rawinput.Pointer, 1)
	if pointer, err := rawinput.OpenPointer(); err != nil {
		if problem != nil {
			problem("pointer control of virtual knobs unavailable", err)
		}
	} else {
		pointers <- pointer
	}
	close(pointers)
	devices := make(chan input.Device)
	source := newSource(devices, func() error {
		if pads != nil {
			pads.Close()
		}
		return w.Close()
	})
	var wg sync.WaitGroup
	wg.Go(func() { forward(source, w.Devices(), devices) })
	wg.Go(func() { forward(source, pointers, devices) })
	if pads != nil {
		wg.Go(func() { forward(source, pads.Devices(), devices) })
	}
	go func() {
		wg.Wait()
		close(devices)
	}()
	return source, nil
}

// Examine looks at every input device there is and says what HIDI makes of
// it.
func Examine() ([]input.Examined, error) {
	return rawinput.Examine(xinput.Available())
}

// System names the system and its version, for a report.
func System() string {
	major, minor, build := windows.RtlGetNtVersionNumbers()
	return fmt.Sprintf("Windows %d.%d, build %d", major, minor, build)
}

// Ports lists the existing MIDI ports an instrument can be connected to. It
// is not implemented for Windows yet.
func Ports() ([]output.Port, error) {
	return nil, errors.New("HIDI cannot list MIDI ports on Windows yet")
}

// OpenEndpoint creates a virtual MIDI device with the given name.
func OpenEndpoint(name string) (output.Endpoint, error) {
	return winmidi.Open(name)
}

// OpenDuplexEndpoint creates a virtual MIDI device. Receiving what other
// programs send to it is not implemented for Windows yet, so the device
// only sends.
func OpenDuplexEndpoint(name string) (output.Endpoint, error) {
	return winmidi.Open(name)
}

// CheckInput reports to w whether the input devices can be read. Here
// there is nothing that could keep HIDI from them.
func CheckInput(w io.Writer) bool { return true }

// GuardName is the name of a process there only is on Linux.
const GuardName = "midi-guard"

// StartGuard does nothing here: a MIDI device of Windows MIDI Services
// belongs to the program that made it alone, and is gone with it.
func StartGuard() error { return nil }

// RunGuard is not to be called here.
func RunGuard() int { return 2 }

// SetRemoval chooses how MIDI devices are given up: "session",
// "disconnect", "release" or "none", and how long a device is left alone
// before that; a negative time keeps the usual one. It is for the
// diagnostic command.
func SetRemoval(how string, wait time.Duration) error {
	switch r := winmidi.Removal(how); r {
	case winmidi.RemoveBySession, winmidi.RemoveByDisconnect, winmidi.RemoveByRelease, winmidi.RemoveNot:
		winmidi.HowToRemove = r
	default:
		return fmt.Errorf("unknown way to remove a device %q; it is session, disconnect, release or none", how)
	}
	if wait >= 0 {
		winmidi.Settle = wait
	}
	return nil
}

// OpenTraced creates a virtual MIDI device and reports every stage to w.
func OpenTraced(w io.Writer, name string) (output.Endpoint, error) {
	fmt.Fprintf(w, "Creating the MIDI device %q:\n", name)
	return winmidi.OpenTraced(name, w)
}

// CheckOutput reports to w whether virtual MIDI devices can be created, and
// creates one, saying at which stage it fails if it does.
func CheckOutput(w io.Writer, name string) (output.Endpoint, error) {
	st, err := winmidi.Check()
	fmt.Fprintf(w, "Windows build %d\n", st.Build)
	fmt.Fprintf(w, "Windows MIDI Services API found in: %s\n", st.Found)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(w, "The API is part of Windows: %v\n", st.SystemProvided)
	fmt.Fprintf(w, "The MIDI service is available: %v\n", st.ServiceAvailable)
	fmt.Fprintf(w, "Creating the MIDI device %q:\n", name)
	return winmidi.OpenTraced(name, w)
}

// Container returns the identifier of the piece of hardware the device at
// a path belongs to, the one a keyboard has as its location, or an empty
// string where Windows does not tell.
func Container(path string) string { return rawinput.Container(path) }
