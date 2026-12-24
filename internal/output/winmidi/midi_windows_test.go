package winmidi

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/gethiox/HIDI/internal/midi"
)

// The MIDI input of Windows that programs have used since the nineties. It
// sees HIDI's devices as they do.
var (
	winmm           = windows.NewLazySystemDLL("winmm.dll")
	midiInNumDevs   = winmm.NewProc("midiInGetNumDevs")
	midiInDevCaps   = winmm.NewProc("midiInGetDevCapsW")
	midiInOpen      = winmm.NewProc("midiInOpen")
	midiInStart     = winmm.NewProc("midiInStart")
	midiInReset     = winmm.NewProc("midiInReset")
	midiInClose     = winmm.NewProc("midiInClose")
	midiInReceived  = make(chan string, 1024)
	midiInOnMessage = windows.NewCallback(func(_, what, _, data, _ uintptr) uintptr {
		const short = 0x3C3 // MIM_DATA
		if what == short {
			midiInReceived <- fmt.Sprintf("%02x %02x %02x", byte(data), byte(data>>8), byte(data>>16))
		}
		return 0
	})
)

// midiInputs lists the names of the MIDI inputs programs are offered.
func midiInputs() (names []string) {
	n, _, _ := midiInNumDevs.Call()
	for id := range n {
		var caps struct {
			manufacturer, product uint16
			version               uint32
			name                  [32]uint16
			support               uint32
		}
		if r, _, _ := midiInDevCaps.Call(id, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps)); r == 0 {
			names = append(names, windows.UTF16ToString(caps.name[:]))
		}
	}
	return names
}

func await(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !cond(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; MIDI inputs: %q", what, midiInputs())
		}
	}
}

// A device of HIDI's is there for the programs of Windows, what it sends
// reaches them, to the last message, and it goes away when it is closed:
// twice after the program that listened, and once before it.
//
// It needs Windows 11 25H2 with Windows.Devices.Midi2.dll beside the test
// program; HIDI_REQUIRE_WINMIDI makes it a failure if that is missing.
//
// The MIDI service of a Windows without the repair [errStuck] speaks of may
// stop answering once a device is removed. The test then ends there, without
// asking anything more of Windows.
func TestWindowsProgramsReceive(t *testing.T) {
	if st, err := Check(); err != nil {
		if os.Getenv("HIDI_REQUIRE_WINMIDI") != "" {
			t.Fatalf("Windows MIDI Services are not there: %+v, %v", st, err)
		}
		t.Skipf("Windows MIDI Services are not there: %v", err)
	}
	const name, rounds = "HIDI Test Keys", 3
	for round := range rounds {
		e, err := OpenTraced(name, t.Output())
		if err != nil {
			t.Fatal(err)
		}
		id := -1
		await(t, name, func() bool { id = slices.Index(midiInputs(), name); return id >= 0 })
		var in uintptr
		const callbackFunction = 0x30000
		if r, _, _ := midiInOpen.Call(uintptr(unsafe.Pointer(&in)), uintptr(id), midiInOnMessage, 0, callbackFunction); r != 0 {
			t.Fatalf("round %d: opening the MIDI input: error %d", round, r)
		}
		midiInStart.Call(in)

		var want []string
		for n := range uint8(50) {
			note := midi.Note(40 + n)
			if err := e.Send([]midi.Message{midi.NoteOn(1, note, midi.From7(100)), midi.NoteOff(1, note, 0)}); err != nil {
				t.Fatal(err)
			}
			want = append(want, fmt.Sprintf("91 %02x 64", 40+n), fmt.Sprintf("81 %02x 00", 40+n))
		}
		if err := e.Send([]midi.Message{midi.ControlChange(0, 64, midi.From7(127)), midi.PitchBend(15, midi.From14(0))}); err != nil {
			t.Fatal(err)
		}
		expect(t, append(want, "b0 40 7f", "ef 00 00")...)

		// stopListening ends the program that listened, as far as Windows
		// answers it.
		stopListening := func() bool {
			return within(closeTimeout, func() { midiInReset.Call(in); midiInClose.Call(in) })
		}
		if round < rounds-1 && !stopListening() {
			t.Skipf("round %d: Windows does not close the MIDI input", round)
		}
		if err := e.Send([]midi.Message{midi.NoteOff(0, 60, 0)}); err != nil {
			t.Fatal(err)
		}
		if err := e.Close(); err != nil {
			if round == rounds-1 {
				expect(t, "80 3c 00") // sent just before
			}
			t.Skipf("round %d: the MIDI service of this Windows does not remove the device: %v", round, err)
		}
		if round == rounds-1 {
			expect(t, "80 3c 00")
			stopListening()
		}
		await(t, name+" to go away", func() bool { return !slices.Contains(midiInputs(), name) })
	}
}

// expect waits for exactly these messages, in this order.
func expect(t *testing.T, want ...string) {
	t.Helper()
	for i, w := range want {
		select {
		case got := <-midiInReceived:
			if got != w {
				t.Fatalf("message %d of %d: received %s, want %s", i+1, len(want), got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("message %d of %d did not come: %s", i+1, len(want), w)
		}
	}
}
