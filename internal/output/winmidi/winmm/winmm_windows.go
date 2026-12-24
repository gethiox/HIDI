// Package winmm receives MIDI as programs for Windows have done since the
// nineties. Tests hear with it what other programs hear of HIDI's devices.
package winmm

import (
	"fmt"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	dll       = windows.NewLazySystemDLL("winmm.dll")
	numDevs   = dll.NewProc("midiInGetNumDevs")
	devCaps   = dll.NewProc("midiInGetDevCapsW")
	open      = dll.NewProc("midiInOpen")
	start     = dll.NewProc("midiInStart")
	reset     = dll.NewProc("midiInReset")
	closeIn   = dll.NewProc("midiInClose")
	received  = make(chan string, 4096)
	onMessage = windows.NewCallback(func(_, what, _, data, _ uintptr) uintptr {
		const short = 0x3C3 // MIM_DATA
		if what == short {
			received <- fmt.Sprintf("%02x %02x %02x", byte(data), byte(data>>8), byte(data>>16))
		}
		return 0
	})
)

// Inputs lists the names of the MIDI inputs programs are offered.
func Inputs() (names []string) {
	n, _, _ := numDevs.Call()
	for id := range n {
		var caps struct {
			manufacturer, product uint16
			version               uint32
			name                  [32]uint16
			support               uint32
		}
		if r, _, _ := devCaps.Call(id, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps)); r == 0 {
			names = append(names, windows.UTF16ToString(caps.name[:]))
		}
	}
	return names
}

// Input is a MIDI input that is listened to.
type Input struct{ handle uintptr }

// Listen waits for the input of that name and listens to it.
func Listen(name string, wait time.Duration) (*Input, error) {
	id := -1
	for deadline := time.Now().Add(wait); id < 0; time.Sleep(50 * time.Millisecond) {
		names := Inputs()
		if id = slices.Index(names, name); id < 0 && time.Now().After(deadline) {
			return nil, fmt.Errorf("there is no MIDI input %q, but %q", name, names)
		}
	}
	in := &Input{}
	const callbackFunction = 0x30000
	if r, _, _ := open.Call(uintptr(unsafe.Pointer(&in.handle)), uintptr(id), onMessage, 0, callbackFunction); r != 0 {
		return nil, fmt.Errorf("opening the MIDI input %q: error %d", name, r)
	}
	if r, _, _ := start.Call(in.handle); r != 0 {
		return nil, fmt.Errorf("starting the MIDI input %q: error %d", name, r)
	}
	return in, nil
}

// Close stops listening. It may never return if the MIDI service of
// Windows is stuck.
func (in *Input) Close() {
	reset.Call(in.handle)
	closeIn.Call(in.handle)
}

// Received are the messages of all inputs that are listened to, as bytes in
// hexadecimal: "90 3c 64".
func Received() <-chan string { return received }
