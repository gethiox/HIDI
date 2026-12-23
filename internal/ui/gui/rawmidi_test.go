package gui

import (
	"slices"
	"strings"
	"testing"

	"github.com/gethiox/HIDI/internal/ipc"
)

func TestRawPortLabel(t *testing.T) {
	has := ipc.Instrument{RawMIDI: "Virtual Raw MIDI 2-0"}
	for _, c := range []struct {
		in    ipc.Instrument
		short bool
		want  string
	}{
		{has, false, "Raw MIDI 2-0"},
		{has, true, "raw 2-0"},
		{ipc.Instrument{}, false, "no raw MIDI"},
		{ipc.Instrument{}, true, "no raw"},
		{ipc.Instrument{RawMIDI: "Something"}, true, "Something"},
	} {
		if got := RawPortLabel(c.in, c.short); got != c.want {
			t.Errorf("%+v, short %v: %q, want %q", c.in, c.short, got, c.want)
		}
	}
}

func TestRawPortNote(t *testing.T) {
	ports := ipc.RawMIDI{Ports: []string{"Virtual Raw MIDI 2-0"}}
	manual := ipc.RawMIDI{Ports: ports.Ports, Manual: true}
	for _, c := range []struct {
		in   ipc.Instrument
		raw  ipc.RawMIDI
		want string
	}{
		{ipc.Instrument{RawMIDI: ports.Ports[0]}, ports, "given by HIDI"},
		{ipc.Instrument{RawMIDI: ports.Ports[0], RawPort: 1}, ports, "chosen by you"},
		{ipc.Instrument{RawPort: 7}, ports, "number 7, is not there"},
		{ipc.Instrument{RawPort: RawPortNone}, ports, "no Virtual Raw MIDI port, chosen by you"},
		{ipc.Instrument{}, ports, "is free"},
		{ipc.Instrument{}, manual, "is chosen for this device"},
		{ipc.Instrument{}, ipc.RawMIDI{}, "snd-virmidi"},
	} {
		if got := RawPortNote(c.in, c.raw); !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q, want %q in it", c.in, got, c.want)
		}
	}
}

func TestRawPortChoices(t *testing.T) {
	names := []string{"Virtual Raw MIDI 2-0", "Virtual Raw MIDI 2-1"}
	s := &ipc.Snapshot{RawMIDI: &ipc.RawMIDI{Ports: names}, Instruments: []ipc.Instrument{
		{ID: "a", Name: "Pad", RawMIDI: names[0]},
		{ID: "b", Name: "Keyboard", RawMIDI: names[1], RawPort: 2},
	}}
	want := []RawPortChoice{
		{0, "Automatic", names[0], true}, {-1, "None", "", false},
		{1, "1  " + names[0], "", false}, {2, "2  " + names[1], "Keyboard", false},
	}
	if got := RawPortChoices(s, "a"); !slices.Equal(got, want) {
		t.Errorf("given by HIDI:\n%+v, want\n%+v", got, want)
	}
	want = []RawPortChoice{
		{0, "Automatic", "", false}, {-1, "None", "", false},
		{1, "1  " + names[0], "Pad", false}, {2, "2  " + names[1], "", true},
	}
	if got := RawPortChoices(s, "b"); !slices.Equal(got, want) {
		t.Errorf("chosen:\n%+v, want\n%+v", got, want)
	}

	// By hand there is nothing automatic, and a port that is gone shows.
	s.RawMIDI.Manual = true
	s.Instruments[0].RawPort, s.Instruments[0].RawMIDI = 5, ""
	want = []RawPortChoice{
		{0, "None", "", false}, {1, "1  " + names[0], "", false},
		{2, "2  " + names[1], "Keyboard", false}, {5, "5", "not there now", true},
	}
	if got := RawPortChoices(s, "a"); !slices.Equal(got, want) {
		t.Errorf("by hand:\n%+v, want\n%+v", got, want)
	}
	if got := RawPortChoices(s, "gone"); got != nil {
		t.Errorf("a device that is not there: %+v", got)
	}
	s.RawMIDI = nil
	if got := RawPortChoices(s, "a"); got != nil {
		t.Errorf("no raw MIDI ports in use: %+v", got)
	}
}
