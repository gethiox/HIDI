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
		{ipc.Instrument{RawMIDI: ports.Ports[0]}, ports, "(automatic)"},
		{ipc.Instrument{RawMIDI: ports.Ports[0], RawPort: 1}, ports, "(manual)"},
		{ipc.Instrument{RawPort: 7}, ports, "port 7 is not available"},
		{ipc.Instrument{RawPort: RawPortNone}, ports, "Raw MIDI disabled for this device"},
		{ipc.Instrument{}, ports, "No free raw MIDI port"},
		{ipc.Instrument{}, manual, "No raw MIDI port selected"},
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
		{MIDIName: "a", Name: "Pad", RawMIDI: names[0]},
		{MIDIName: "b", Name: "Keyboard", RawMIDI: names[1], RawPort: 2},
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
		{2, "2  " + names[1], "Keyboard", false}, {5, "5", "unavailable", true},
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

// The menu of the second of two devices that share an ID is its own.
func TestRawPortChoicesTwins(t *testing.T) {
	names := []string{"Virtual Raw MIDI 2-0", "Virtual Raw MIDI 2-1"}
	s := &ipc.Snapshot{RawMIDI: &ipc.RawMIDI{Ports: names}, Instruments: []ipc.Instrument{
		{ID: "K", MIDIName: "HIDI K", Name: "K", RawMIDI: names[0]},
		{ID: "K", MIDIName: "HIDI K 2", Name: "K", RawMIDI: names[1]},
	}}
	for i, name := range []string{"HIDI K", "HIDI K 2"} {
		if got := RawPortChoices(s, name); len(got) == 0 || got[0].Note != names[i] {
			t.Errorf("%s: %+v, want its port %s", name, got, names[i])
		}
	}
}

func TestEntryKeyTwins(t *testing.T) {
	keys := map[string]bool{}
	for _, in := range []ipc.Instrument{
		{Name: "K", Type: "keyboard", Location: "x"}, {Name: "K", Type: "keyboard", Location: "x", Twin: 1},
		{Name: "K", Type: "keyboard", Location: "x", Twin: 2}, {Name: "K", Type: "keyboard", Location: "y"},
		{Name: "K", Type: "gamepad", Location: "x"},
	} {
		if key := EntryKey(in); keys[key] {
			t.Errorf("%+v has the key %q of another", in, key)
		} else {
			keys[key] = true
		}
	}
}
