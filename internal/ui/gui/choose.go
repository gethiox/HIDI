package gui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gethiox/HIDI/internal/ipc"
	"github.com/gethiox/HIDI/internal/output"
	"github.com/gethiox/HIDI/internal/output/rtpmidi"
)

// maxToggleKeys is the most keys a toggle combination is taken to have.
const maxToggleKeys = 4

// capture takes a key combination from what the user presses: the keys
// that were down together on one keyboard, from the first one pressed
// until all are let go again. One keyboard, because the combination is
// later looked for on each device by itself: Ctrl on one keyboard and a
// key on another would be a combination nobody can press.
type capture struct {
	device string   // the keyboard the first key was pressed on
	keys   []string // in the order they went down
}

// step takes the keys that are down now, by keyboard, and reports whether
// the combination is complete: at least one key was pressed and none is
// down any more.
func (c *capture) step(down map[string][]string) bool {
	if c.device == "" {
		// The first keyboard with a key down is the one; by name, so that
		// two that begin at once give the same answer every time.
		for _, device := range slices.Sorted(maps.Keys(down)) {
			if len(down[device]) > 0 {
				c.device = device
				break
			}
		}
	}
	now := down[c.device]
	for _, key := range now {
		if !slices.Contains(c.keys, key) && len(c.keys) < maxToggleKeys {
			c.keys = append(c.keys, key)
		}
	}
	return len(c.keys) > 0 && len(now) == 0
}

// keysDown returns the keys that are down on each keyboard among the
// instruments, by their [EntryKey]: what is pressed on one of two alike is
// not taken for a combination with what is pressed on the other.
func keysDown(state *ipc.Snapshot) map[string][]string {
	down := map[string][]string{}
	if state == nil {
		return down
	}
	for _, in := range state.Instruments {
		if in.Type != "keyboard" {
			continue
		}
		device := EntryKey(in)
		for _, b := range in.Buttons {
			if b.Down && b.Part == "" && strings.HasPrefix(b.Name, "KEY_") {
				down[device] = append(down[device], b.Name)
			}
		}
	}
	return down
}

// portChosen reports whether the settings name a port.
func portChosen(connect []string, port output.Port) bool {
	return output.MatchPorts(connect)(port)
}

// togglePort returns the list of ports to send to with one port added, or
// with the entries that name it exactly taken out if it was in. An entry
// may be a part of a name that selects several ports; such an entry is
// left alone, since taking it out would drop the others with it, and
// returned as still, for telling the user.
func togglePort(connect []string, port output.Port) (out []string, still string) {
	if !portChosen(connect, port) {
		return append(slices.Clone(connect), port.Name), ""
	}
	for _, pattern := range connect {
		switch {
		case pattern == port.ID || strings.EqualFold(pattern, port.Name):
		default:
			out = append(out, pattern)
			if output.MatchPorts([]string{pattern})(port) {
				still = pattern
			}
		}
	}
	return out, still
}

// absentPorts returns the entries of the settings that name no port that
// exists now.
func absentPorts(connect []string, ports []output.Port) []string {
	var out []string
	for _, pattern := range connect {
		match := output.MatchPorts([]string{pattern})
		if !slices.ContainsFunc(ports, match) {
			out = append(out, pattern)
		}
	}
	return out
}

// flip adds a name to a list, or removes it if it is there.
func flip(list []string, name string) []string {
	if i := slices.Index(list, name); i >= 0 {
		return slices.Delete(slices.Clone(list), i, i+1)
	}
	return append(slices.Clone(list), name)
}

// addAddress adds the address of a network receiver to a list and reports
// whether that could be done: it has to be an address, and a new one.
func addAddress(list []string, address string) ([]string, bool) {
	if _, _, err := rtpmidi.SplitAddress(address); err != nil || slices.Contains(list, address) {
		return list, false
	}
	return append(slices.Clone(list), address), true
}

// bluetoothText says in a line how HIDI stands as a Bluetooth MIDI device, and
// whether that is a problem.
func bluetoothText(b *ipc.Bluetooth) (text string, problem bool) {
	switch {
	case b == nil:
		return "disabled", false
	case b.Problem != "":
		return b.Problem, true
	case !b.Ready:
		return "starting", false
	case b.Pairing:
		return fmt.Sprintf("pairing allowed; connect to %q from the other device", b.Name), false
	case len(b.Receivers) == 0:
		return "no receivers connected", false
	}
	return "connected: " + strings.Join(b.Receivers, ", "), false
}

// serialPorts are the serial ports to choose from: those that exist, and the
// chosen one if it does not.
func serialPorts(chosen string, exist []string) []string {
	if slices.Contains(exist, chosen) {
		return exist
	}
	return append([]string{chosen}, exist...)
}

// serialName is a serial port as the window writes it, without the directory.
func serialName(port string) string { return port[strings.LastIndexByte(port, '/')+1:] }

// serialText says in a line how the serial port stands, and whether that is a
// problem.
func serialText(p *ipc.Serial) (text string, problem bool) {
	version := "MIDI 1.0"
	if p.MIDI2 {
		version = "MIDI 2.0"
	}
	switch {
	case p.Problem != "":
		return p.Problem, true
	case !p.Ready:
		return "starting", false
	}
	return fmt.Sprintf("sending %s at %d baud", version, p.Baud), false
}

// midiVersion returns the version of MIDI in use, what there is to say about it,
// and whether it is another one than the settings ask for.
func midiVersion(s *ipc.Snapshot) (label, about string, problem bool) {
	others := ""
	if s.Network != nil || s.Bluetooth != nil || s.NoLocalMIDI && s.Serial == nil {
		others = "\n\nNetwork and Bluetooth MIDI always use MIDI 1.0."
	}
	serial2 := s.Serial != nil && s.Serial.MIDI2
	switch {
	case serial2:
		others += "\n\nSerial MIDI uses MIDI 2.0."
	case s.Serial != nil:
		others += "\n\nSerial MIDI uses MIDI 1.0."
	}
	switch {
	case s.NoLocalMIDI && serial2:
		return "MIDI 2.0", strings.TrimSpace(others), false
	case s.NoLocalMIDI:
		return "MIDI 1.0", strings.TrimSpace(others), false
	case s.MIDI2:
		return "MIDI 2.0", "Local MIDI devices use MIDI 2.0. Applications without MIDI 2.0 support receive MIDI 1.0." + others, false
	case s.MIDI2Problem != "":
		return "MIDI 1.0", "MIDI 2.0 is enabled but unavailable. MIDI 1.0 is used instead.\n\nReason: " + s.MIDI2Problem + others, true
	case serial2:
		return "MIDI 1.0", "Local MIDI devices use MIDI 1.0. MIDI 2.0 can be enabled in the settings." + others, false
	}
	return "MIDI 1.0", "Instruments use MIDI 1.0. MIDI 2.0 can be enabled in the settings." + others, false
}

// networkText says in a line how MIDI over the network stands, and whether
// that is a problem.
func networkText(n *ipc.Network) (text string, problem bool) {
	switch {
	case n == nil:
		return "disabled", false
	case n.Problem != "":
		return n.Problem, true
	case n.Port == 0:
		return "starting", false
	case len(n.Receivers) == 0:
		return fmt.Sprintf("visible as %q, no receivers connected", n.Name), false
	}
	var names []string
	for _, r := range n.Receivers {
		name := r.Name
		if r.DelayMS > 0 {
			name += fmt.Sprintf(" (%.1f ms)", r.DelayMS)
		}
		names = append(names, name)
	}
	return "connected: " + strings.Join(names, ", "), false
}
