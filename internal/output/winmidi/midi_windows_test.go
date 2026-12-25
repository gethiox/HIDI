package winmidi

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/gethiox/HIDI/internal/midi"
	"github.com/gethiox/HIDI/internal/output/winmidi/winmm"
)

// A device of HIDI's is there for the programs of Windows, what it sends
// reaches them, to the last message, and it goes away when it is closed:
// twice after the program that listened, and once before it.
//
// It needs Windows 11 25H2 with Windows.Devices.Midi2.dll beside the test
// program, and is skipped otherwise; scripts/windows-midi-test.sh sees to
// that, and has it fail instead.
//
// The MIDI service of a Windows without the repair [errStuck] speaks of may
// stop answering once a device is removed, by this program or an earlier one.
// The test then ends there, without asking anything more of Windows.
func TestWindowsProgramsReceive(t *testing.T) {
	if st, err := Check(); err != nil {
		if os.Getenv("HIDI_REQUIRE_WINMIDI") != "" {
			t.Fatalf("Windows MIDI Services are not there: %+v, %v", st, err)
		}
		t.Skipf("Windows MIDI Services are not there: %v", err)
	}
	if !playMIDI2(t) {
		return
	}
	const name, rounds = "HIDI Test Keys", 3
	for round := range rounds {
		e, err := OpenTraced(name, false, t.Output())
		// A service that has only just started refuses the first device.
		for try := 0; err != nil && !errors.Is(err, errStuck) && try < 5; try++ {
			time.Sleep(2 * time.Second)
			e, err = OpenTraced(name, false, t.Output())
		}
		if errors.Is(err, errStuck) {
			t.Skipf("round %d: %v", round, err)
		}
		if err != nil {
			t.Fatal(err)
		}
		in, err := winmm.Listen(name, 15*time.Second)
		if err != nil {
			t.Fatal(err)
		}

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

		last := round == rounds-1
		if !last && !within(closeTimeout, in.Close) {
			t.Skipf("round %d: Windows does not close the MIDI input", round)
		}
		if err := e.Send([]midi.Message{midi.NoteOff(0, 60, 0)}); err != nil {
			t.Fatal(err)
		}
		err = e.Close()
		if last {
			expect(t, "80 3c 00") // sent just before the end
		}
		if err != nil {
			t.Skipf("round %d: the MIDI service of this Windows does not remove the device: %v", round, err)
		}
		if last {
			within(closeTimeout, in.Close)
		}
		for deadline := time.Now().Add(15 * time.Second); slices.Contains(winmm.Inputs(), name); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("round %d: the device is still there after it was closed", round)
			}
		}
	}
}

// playMIDI2 checks that a device that sends MIDI 2.0 is heard by a program that
// knows only MIDI 1.0. The device goes with the test program, as the service may
// stop answering once one is removed. Nothing listens any more then: a program
// with an input that Windows does not close never ends. It reports false where
// the service did not answer from the start.
func playMIDI2(t *testing.T) bool {
	const name = "HIDI Test MIDI 2"
	e, err := OpenTraced(name, true, t.Output())
	for try := 0; err != nil && !errors.Is(err, errStuck) && try < 5; try++ {
		time.Sleep(2 * time.Second)
		e, err = OpenTraced(name, true, t.Output())
	}
	if errors.Is(err, errStuck) {
		t.Logf("MIDI 2.0: %v", err)
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	in, err := winmm.Listen(name, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Send([]midi.Message{
		midi.NoteOn(1, 60, midi.From7(100)),
		midi.ControlChange(1, 74, midi.From7(20)+1<<20),
		midi.PitchBend(1, midi.From14(5000)+1<<10),
		midi.NoteOff(1, 60, 0),
		midi.ProgramChange(1, 12),
	}); err != nil {
		t.Fatal(err)
	}
	expect(t, "91 3c 64", "b1 4a 14", "e1 08 27", "81 3c 00", "c1 0c 00")
	return within(closeTimeout, in.Close)
}

// expect waits for exactly these messages, in this order.
func expect(t *testing.T, want ...string) {
	t.Helper()
	for i, w := range want {
		select {
		case got := <-winmm.Received():
			if got != w {
				t.Fatalf("message %d of %d: received %s, want %s", i+1, len(want), got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("message %d of %d did not come: %s", i+1, len(want), w)
		}
	}
}
