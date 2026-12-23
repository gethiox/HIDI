package gui

import (
	"fmt"
	"strings"

	"github.com/gethiox/HIDI/internal/ipc"
)

// What the user can choose for the raw MIDI port of an instrument, beside
// the number of one, as a snapshot and the "device_raw_midi" request write
// it.
const (
	RawPortByHIDI = 0
	RawPortNone   = -1
)

// RawPortLabel is what the button of an instrument's raw MIDI port says:
// the port it has, "Virtual Raw MIDI 2-0" without its first word, and in
// the short form only what tells it from the others.
func RawPortLabel(in ipc.Instrument, short bool) string {
	name := in.RawMIDI
	if name == "" {
		if short {
			return "no raw"
		}
		return "no raw MIDI"
	}
	if tail, ok := strings.CutPrefix(name, "Virtual Raw MIDI "); ok {
		if short {
			return "raw " + tail
		}
		return "Raw MIDI " + tail
	}
	return name
}

// RawPortMissing reports whether the user chose a port for the instrument
// that it does not have.
func RawPortMissing(in ipc.Instrument) bool { return in.RawPort > 0 && in.RawMIDI == "" }

// RawPortNote is the note on that button: what the instrument has, and why.
func RawPortNote(in ipc.Instrument, raw ipc.RawMIDI) string {
	const click = "\nclick to choose"
	switch {
	case RawPortMissing(in):
		return fmt.Sprintf("the port chosen for this device, number %d, is not there", in.RawPort) + click
	case len(raw.Ports) == 0:
		return "there are no Virtual Raw MIDI ports: the kernel module snd-virmidi makes them"
	case in.RawMIDI != "" && in.RawPort > 0:
		return in.RawMIDI + ", chosen by you" + click
	case in.RawMIDI != "":
		return in.RawMIDI + ", given by HIDI" + click
	case in.RawPort == RawPortNone:
		return "no Virtual Raw MIDI port, chosen by you" + click
	case raw.Manual:
		return "no Virtual Raw MIDI port is chosen for this device" + click
	}
	return "no Virtual Raw MIDI port is free for this device" + click
}

// RawPortChoice is an item of the menu for the raw MIDI port of an
// instrument.
type RawPortChoice struct {
	// Port is what the item chooses.
	Port int
	// Label names it, and Note says who has it.
	Label, Note string
	// On says that it is the choice in force.
	On bool
}

// RawPortChoices are the items of that menu for one instrument, named by
// its MIDI device; none if it is not there or no raw MIDI ports are used.
func RawPortChoices(s *ipc.Snapshot, name string) []RawPortChoice {
	if s == nil || s.RawMIDI == nil {
		return nil
	}
	var in *ipc.Instrument
	has := map[string][]string{}
	for i := range s.Instruments {
		o := &s.Instruments[i]
		if o.MIDIName == name {
			in = o
			continue
		}
		if o.RawMIDI != "" {
			has[o.RawMIDI] = append(has[o.RawMIDI], o.Name)
		}
	}
	if in == nil {
		return nil
	}
	var out []RawPortChoice
	if s.RawMIDI.Manual {
		// Without a choice there is none, so both are one item; and a
		// device left at it gets a port when HIDI gives them out again.
		out = append(out, RawPortChoice{Port: RawPortByHIDI, Label: "None", On: in.RawPort <= 0})
	} else {
		auto := RawPortChoice{Port: RawPortByHIDI, Label: "Automatic", On: in.RawPort == RawPortByHIDI}
		if auto.On && in.RawMIDI != "" {
			auto.Note = in.RawMIDI
		}
		out = append(out, auto, RawPortChoice{Port: RawPortNone, Label: "None", On: in.RawPort == RawPortNone})
	}
	for i, name := range s.RawMIDI.Ports {
		out = append(out, RawPortChoice{Port: i + 1, Label: fmt.Sprintf("%d  %s", i+1, name),
			Note: strings.Join(has[name], ", "), On: in.RawPort == i+1})
	}
	if in.RawPort > len(s.RawMIDI.Ports) {
		out = append(out, RawPortChoice{Port: in.RawPort, Label: fmt.Sprintf("%d", in.RawPort), Note: "not there now", On: true})
	}
	return out
}
